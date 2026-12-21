//go:build integration

package cmk

// Integration tests for the reconfigure machinery, driving real cmake +
// ninja: run with `go test -tags integration`. They cover the flows unit
// tests can't: suppression of the regen rule, staleness detection against
// a real file API reply, CONFIGURE_DEPENDS drift, and preservation of
// ad-hoc configure args.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/cmk/fileapi"
)

func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"cmake", "ninja"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
}

// itProject scaffolds a Ninja Multi-Config project with a
// CONFIGURE_DEPENDS glob and chdirs into it.
func itProject(t *testing.T) (*Project, string) {
	t.Helper()
	requireTools(t)
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.27)
project(it CXX)
file(GLOB_RECURSE SRCS CONFIGURE_DEPENDS "src/*.cc")
add_executable(hello ${SRCS})
`)
	write("src/main.cc", "int main() { return 0; }\n")
	write("cmk.yaml", `version: 1
cmake:
  generator: Ninja Multi-Config
  default-preset: default
  default-configuration: Debug
  presets:
    default: {build-dir: build}
  configurations:
    - {name: Debug}
    - {name: Release}
    - name: Asan
      compile: [-g, -fsanitize=address]
      link: [-fsanitize=address]
`)
	t.Chdir(root)
	p, err := openProject()
	if err != nil {
		t.Fatal(err)
	}
	return p, root
}

// touchAfterStamp bumps rel's mtime to just past the configure stamp's,
// so the edit is unambiguously newer without sleeping.
func touchAfterStamp(t *testing.T, root, dir, rel string) {
	t.Helper()
	st, err := os.Stat(filepath.Join(dir, injectionStampFile))
	if err != nil {
		t.Fatal(err)
	}
	mt := st.ModTime().Add(time.Millisecond)
	if err := os.Chtimes(filepath.Join(root, rel), mt, mt); err != nil {
		t.Fatal(err)
	}
}

func itReason(t *testing.T, p *Project, dir string) string {
	t.Helper()
	tc, err := p.toolchain()
	if err != nil {
		t.Fatal(err)
	}
	return p.treeAt(dir, "").reconfigureReason(tc)
}

func TestIntegrationReconfigureLifecycle(t *testing.T) {
	p, root := itProject(t)

	// Bootstrap: no build dir -> configure the multi-config tree.
	if err := bootstrapIfUnconfigured(p, "", "", configureAuto); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "build")
	if _, err := os.Stat(filepath.Join(dir, "CMakeCache.txt")); err != nil {
		t.Fatalf("bootstrap did not configure: %v", err)
	}
	cache, err := os.ReadFile(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	foundAsanFlags := false
	for line := range strings.Lines(string(cache)) {
		if strings.HasPrefix(line, "CMAKE_CXX_FLAGS_ASAN:STRING=") && strings.Contains(line, "-fsanitize=address") {
			foundAsanFlags = true
		}
	}
	if !foundAsanFlags {
		t.Fatal("custom configuration flags missing from cache")
	}

	// The generated build system must carry no regen or glob-verify
	// rules — cmk owns reconfiguration.
	ninja, err := os.ReadFile(filepath.Join(dir, "build.ninja"))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"RERUN_CMAKE", "verify_globs"} {
		if strings.Contains(string(ninja), marker) {
			t.Errorf("build.ninja still contains %s", marker)
		}
	}

	// Steady state: nothing stale.
	if got := itReason(t, p, dir); got != "" {
		t.Fatalf("fresh configure: unexpected reason %q", got)
	}
	for _, query := range fileapi.ProjectModelQueries {
		if err := fileapi.ReplyAvailable(dir, query); err != nil {
			t.Fatalf("configured tree has no %s file API reply: %v", query, err)
		}
	}
	cacheInfo, err := os.Stat(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	stampInfo, err := os.Stat(filepath.Join(dir, injectionStampFile))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := lockBuildDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	ensured := make(chan error, 1)
	go func() { ensured <- cmdConfig(configOptions{BuildDir: dir, IfStale: true}, nil) }()
	select {
	case err := <-ensured:
		unlockFile(lock)
		t.Fatalf("config --if-stale did not wait for an active configure: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	unlockFile(lock)
	if err := <-ensured; err != nil {
		t.Fatal(err)
	}
	cacheAfter, _ := os.Stat(filepath.Join(dir, "CMakeCache.txt"))
	stampAfter, _ := os.Stat(filepath.Join(dir, injectionStampFile))
	if !cacheAfter.ModTime().Equal(cacheInfo.ModTime()) || !stampAfter.ModTime().Equal(stampInfo.ModTime()) {
		t.Fatal("config --if-stale rewrote a fresh build tree")
	}

	// A CMake input edit is detected and healed.
	touchAfterStamp(t, root, dir, "CMakeLists.txt")
	if got := itReason(t, p, dir); !strings.Contains(got, "CMakeLists.txt changed") {
		t.Fatalf("touched CMakeLists: reason %q", got)
	}
	if err := p.treeAt(dir, "").ensureConfigured(); err != nil {
		t.Fatal(err)
	}
	if got := itReason(t, p, dir); got != "" {
		t.Fatalf("after reconfigure: unexpected reason %q", got)
	}

	// CONFIGURE_DEPENDS drift: a new file matching the glob.
	if err := os.WriteFile(filepath.Join(root, "src/extra.cc"), []byte("int extra() { return 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := itReason(t, p, dir); !strings.Contains(got, "file(GLOB)") {
		t.Fatalf("glob drift: reason %q", got)
	}
	if err := p.treeAt(dir, "").ensureConfigured(); err != nil {
		t.Fatal(err)
	}
	if got := itReason(t, p, dir); got != "" {
		t.Fatalf("after glob reconfigure: unexpected reason %q", got)
	}
}

func TestIntegrationExtraArgsSurviveAutoReconfigure(t *testing.T) {
	p, root := itProject(t)
	dir := filepath.Join(root, "build")

	// An explicit configure with ad-hoc args...
	if err := p.treeAt(dir, "").configure([]string{"-DCMK_IT_EXTRA=yes"}); err != nil {
		t.Fatal(err)
	}
	cache, err := os.ReadFile(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cache), "CMK_IT_EXTRA:") {
		t.Fatal("ad-hoc arg missing from cache after explicit configure")
	}
	if got := itReason(t, p, dir); got != "" {
		t.Fatalf("after explicit configure: unexpected reason %q", got)
	}

	// ...survives the automatic reconfigure triggered by an input edit.
	touchAfterStamp(t, root, dir, "CMakeLists.txt")
	if err := p.treeAt(dir, "").ensureConfigured(); err != nil {
		t.Fatal(err)
	}
	cache, err = os.ReadFile(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cache), "CMK_IT_EXTRA:") {
		t.Fatal("ad-hoc arg dropped by automatic reconfigure")
	}
}

func TestIntegrationLockedFailsInsteadOfHealing(t *testing.T) {
	p, root := itProject(t)
	dir := filepath.Join(root, "build")

	// Locked + nothing configured -> refuse to bootstrap.
	if err := bootstrapIfUnconfigured(p, "", "", configureLocked); err == nil {
		t.Fatal("locked bootstrap must fail on an unconfigured project")
	}
	if err := bootstrapIfUnconfigured(p, "", "", configureAuto); err != nil {
		t.Fatal(err)
	}

	// Locked + current -> fine.
	locked := &buildTree{p: p, dir: dir, policy: configureLocked}
	if err := locked.ensureConfigured(); err != nil {
		t.Fatalf("locked on a current configuration: %v", err)
	}

	// Locked + stale -> error naming the reason, not a reconfigure.
	touchAfterStamp(t, root, dir, "CMakeLists.txt")
	err := locked.ensureConfigured()
	if err == nil || !strings.Contains(err.Error(), "--locked") {
		t.Fatalf("locked on a stale configuration: %v", err)
	}
	t.Chdir(root)
	for _, command := range []string{"run", "test", "install"} {
		var out, log bytes.Buffer
		if code := Run([]string{command, "--locked", "--no-build"}, &out, &log, "test"); code == 0 || !strings.Contains(log.String(), "--locked") {
			t.Fatalf("%s code=%d stdout=%s stderr=%s", command, code, &out, &log)
		}
	}
	reply := filepath.Join(dir, ".cmake/api/v1/reply")
	if err := os.Rename(reply, reply+".old"); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--no-build", "--no-config", "--locked"} {
		var out, log bytes.Buffer
		if code := Run([]string{"run", flag}, &out, &log, "test"); code == 0 {
			t.Fatalf("run %s accepted missing metadata", flag)
		}
		if _, err := os.Stat(reply); !os.IsNotExist(err) {
			t.Fatalf("run %s regenerated File API replies", flag)
		}
	}
	// --no-config skips the check entirely.
	if err := (&buildTree{p: p, dir: dir, policy: configureSkip}).ensureConfigured(); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationForeignProjectLeftAlone(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "CMakeLists.txt"),
		[]byte("cmake_minimum_required(VERSION 3.27)\nproject(f NONE)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Configured by hand, not by cmk — and no cmk.yaml anywhere.
	dir := filepath.Join(root, "build")
	out, err := exec.Command("cmake", "-S", root, "-B", dir, "-G", "Ninja", "-DFOREIGN_OPT=1").CombinedOutput()
	if err != nil {
		t.Fatalf("manual configure: %v\n%s", err, out)
	}
	t.Chdir(root)
	p, err := openProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.treeAt(dir, "").ensureConfigured(); err != nil {
		t.Fatal(err)
	}
	cache, err := os.ReadFile(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cache), "FOREIGN_OPT:") {
		t.Fatal("ensureConfigured wiped a foreign build dir's cache")
	}
	if err := bootstrapIfUnconfigured(p, "", "", configureAuto); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationLintPreparesModuleModmapsAndBMIs(t *testing.T) {
	requireTools(t)
	installed, err := clangup.ListHostToolchains(hostTarget())
	if err != nil {
		t.Fatal(err)
	}
	var selector string
	for _, candidate := range installed {
		tc, err := clangup.Locate(candidate.ExactSelector(), candidate.Target)
		if err != nil {
			t.Fatal(err)
		}
		if tc.Install != nil && tc.Install.Tools["clang-tidy"] != "" && tc.Install.Tools["clang-scan-deps"] != "" {
			selector = candidate.ExactSelector()
			break
		}
	}
	if selector == "" {
		t.Skip("no local clangup toolchain with clang-tidy and clang-scan-deps installed")
	}

	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.28)
project(modlint LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
add_library(base)
target_sources(base PUBLIC FILE_SET CXX_MODULES FILES src/base.cppm)
add_library(m)
target_sources(m PUBLIC FILE_SET CXX_MODULES FILES src/m.cppm)
target_link_libraries(m PUBLIC base)
add_executable(app src/main.cc)
target_link_libraries(app PRIVATE m)
`)
	write("src/base.cppm", "export module base;\nexport int base_val() { return 40; }\n")
	write("src/m.cppm", "export module m;\nimport base;\nexport int answer() { return base_val() + 2; }\n")
	write("src/main.cc", "import m;\n#ifdef __clang_analyzer__\n#ifndef CMK_FROM_PARENT\n#error missing clang-tidy ExtraArgs\n#endif\n#endif\nint main() { return answer() - 42; }\n")
	write(".clang-tidy", "Checks: 'bugprone-*'\nExtraArgs: [-DCMK_FROM_PARENT]\n")
	write("src/.clang-tidy", "InheritParentConfig: true\nChecks: '-bugprone-easily-swappable-parameters'\n")
	write("cmk.yaml", "version: 1\ntoolchain:\n  default: "+selector+"\ncmake:\n  compile-commands: default\n")

	t.Chdir(root)
	if err := cmdConfig(configOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	// Lint an unbuilt tree. cmk can compile module providers to get their
	// BMIs, while the application's object and link steps are unnecessary.
	if err := cmdLint([]string{"src/m.cppm", "src/main.cc"}, lintOptions{}, os.Stdout, os.Stderr); err != nil {
		t.Fatalf("cmdLint on unbuilt C++23 module tree failed: %v", err)
	}
	if fileExists(filepath.Join(root, "build/Debug/app")) || fileExists(filepath.Join(root, "build/CMakeFiles/app.dir/Debug/src/main.cc.o")) {
		t.Fatal("cmdLint ran an application compile or link step")
	}

	// A separate configuration starts cold. Preparing the consumer should
	// build its transitive providers without compiling or linking the app.
	opts := variantOptions{Jobs: 2, treeOptions: treeOptions{Config: "Release"}}
	if err := cmdPrepare([]string{"src/main.cc"}, opts); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"base", "m"} {
		if !fileExists(filepath.Join(root, "build/CMakeFiles", name+".dir/Release", name+".pcm")) {
			t.Fatalf("missing Release module %s", name)
		}
	}
	if err := cmdPrepare(nil, opts); err != nil {
		t.Fatal(err)
	}
	if fileExists("build/Release/app") || fileExists("build/CMakeFiles/app.dir/Release/src/main.cc.o") {
		t.Fatal("prepare compiled or linked the application")
	}
	if err := cmdPrepare([]string{"unlisted.cc"}, opts); err == nil {
		t.Fatal("prepare accepted a source outside the compilation database")
	}
}

func TestIntegrationFormatDiscovery(t *testing.T) {
	if _, err := exec.LookPath("clang-format"); err != nil {
		t.Skip("clang-format not on PATH")
	}
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("src", 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"cmk.yaml":             "version: 1\n",
		".clang-format":        "BasedOnStyle: LLVM\nPointerAlignment: Left\n",
		"src/_clang-format":    "BasedOnStyle: InheritParentConfig\nIndentWidth: 4\n",
		".clang-format-ignore": "src/ignored.cc\n",
		"src/ignored.cc":       "int   x;\n",
		"src/main.cc":          "int * f(){return nullptr;}\n",
	} {
		if err := os.WriteFile(name, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, flag := range []string{"--diff", "--check"} {
		var out, stderr strings.Builder
		if code := Run([]string{"fmt", flag, "src/ignored.cc"}, &out, &stderr, "test"); code != 0 {
			t.Fatalf("%s: %d %s %s", flag, code, out.String(), stderr.String())
		}
	}
	if err := cmdFmt([]string{"src"}, fmtOptions{}, os.Stdout, os.Stderr); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"src/ignored.cc": "int   x;\n", "src/main.cc": "int* f() { return nullptr; }\n"} {
		if data, err := os.ReadFile(name); err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", name, data, err)
		}
	}
}

func TestIntegrationUserEnvironmentInvalidatesConfiguration(t *testing.T) {
	p, root := itProject(t)
	dir := filepath.Join(root, "build")
	if err := p.treeAt(dir, "").configure(nil); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		project, err := openProject()
		if err != nil {
			t.Fatal(err)
		}
		if reason := itReason(t, project, dir); reason != "injected configuration changed" {
			t.Fatalf("unexpected reason %q", reason)
		}
		if err := project.treeAt(dir, "").ensureConfigured(); err != nil {
			t.Fatal(err)
		}
		if reason := itReason(t, project, dir); reason != "" {
			t.Fatalf("stale after configure: %s", reason)
		}
	}
	for _, value := range []string{"one", "two"} {
		if err := os.WriteFile(userConfigFileName, []byte("env: {LOCAL_CACHE: "+value+"}\n"), 0644); err != nil {
			t.Fatal(err)
		}
		check()
	}
	if err := os.Remove(userConfigFileName); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestIntegrationSingleConfigPresets(t *testing.T) {
	requireTools(t)
	t.Chdir(t.TempDir())
	for file, body := range map[string]string{
		"CMakeLists.txt": "cmake_minimum_required(VERSION 3.27)\nproject(single NONE)\n",
		"cmk.yaml": `version: 1
cmake:
  generator: Ninja
  default-preset: debug
  presets:
    debug:
      build-dir: build
      variables:
        CMAKE_BUILD_TYPE: Debug
        ENABLE_TESTS: true
    dev:
      inherits: debug
      variables:
        CMAKE_BUILD_TYPE: RelWithDebInfo
`,
	} {
		if err := os.WriteFile(file, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var out, stderr strings.Builder
	if code := Run([]string{"config", "-p", "dev", "--", "-Wno-dev"}, &out, &stderr, "test"); code != 0 {
		t.Fatalf("config: %d %s", code, stderr.String())
	}
	cache, err := readCMakeCache("build/dev/CMakeCache.txt")
	if err != nil || cache["CMAKE_BUILD_TYPE"] != "RelWithDebInfo" || cache["ENABLE_TESTS"] != "ON" || cache["CMAKE_GENERATOR"] != "Ninja" {
		t.Fatalf("unexpected cache: %v %v", cache, err)
	}
}
