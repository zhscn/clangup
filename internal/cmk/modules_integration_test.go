//go:build integration

package cmk

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/cmk/fileapi"
)

func requireModuleTools(t *testing.T) {
	t.Helper()
	requireTools(t)
	if _, err := exec.LookPath("clang++"); err != nil {
		t.Skip("clang++ not on PATH")
	}
	out, err := exec.Command("cmake", "--version").Output()
	if err != nil {
		t.Skipf("cmake --version failed: %v", err)
	}
	firstLine, _, _ := strings.Cut(string(out), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 3 || compareDotVersions(fields[2], "3.28") < 0 {
		t.Skipf("CMake 3.28+ required for CXX_MODULES tests (found %q)", firstLine)
	}
}

func compareDotVersions(a, b string) int {
	aBase, _, _ := strings.Cut(a, "-")
	bBase, _, _ := strings.Cut(b, "-")
	ap := strings.Split(aBase, ".")
	bp := strings.Split(bBase, ".")
	n := max(len(ap), len(bp))
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(ap) {
			for _, ch := range ap[i] {
				if ch >= '0' && ch <= '9' {
					ai = ai*10 + int(ch-'0')
				}
			}
		}
		if i < len(bp) {
			for _, ch := range bp[i] {
				if ch >= '0' && ch <= '9' {
					bi = bi*10 + int(ch-'0')
				}
			}
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return 0
}

func TestIntegrationNewModulesFormat(t *testing.T) {
	// Short module names let clang-format collapse a single-statement main.
	for _, name := range []string{"hello", "hello-modules"} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var out bytes.Buffer
			if code := Run([]string{"new", name, "--modules", "-y", "--toolchain", "system"}, &out, &out, "test"); code != 0 {
				t.Fatal(out.String())
			}
			t.Chdir(name)
			if code := Run([]string{"fmt", "--check", "src", "app", "tests"}, &out, &out, "test"); code != 0 {
				t.Fatal(out.String())
			}
		})
	}
}

func TestIntegrationNewModulesScaffoldLifecycle(t *testing.T) {
	requireModuleTools(t)
	t.Setenv("CC", "clang")
	t.Setenv("CXX", "clang++")

	parent := t.TempDir()
	t.Chdir(parent)

	runCMK := func(args ...string) (string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		if code := Run(args, &out, &errBuf, "test"); code != 0 {
			t.Fatalf("cmk %s exited %d\nstdout:\n%s\nstderr:\n%s",
				strings.Join(args, " "), code, out.String(), errBuf.String())
		}
		return out.String(), errBuf.String()
	}

	runCMK("new", "hello-mod", "--modules", "-y", "--toolchain", "system", "--launcher", "none", "--asan")
	proj := filepath.Join(parent, "hello-mod")
	t.Chdir(proj)

	// Configure, build, run tests, check modules via codemodel-v2, and run doctor.
	runCMK("config")
	runCMK("run", "hello-mod")
	for _, config := range []string{"Debug", "Release", "Asan"} {
		runCMK("test", "-c", config)
		listing, err := exec.Command("ctest", "--test-dir", "build", "-C", config, "-N").CombinedOutput()
		unit := "hello-mod_lib-unit"
		inline := config != "Release"
		if err != nil || !bytes.Contains(listing, []byte("hello-mod_greet_test")) ||
			bytes.Contains(listing, []byte(unit)) != inline {
			t.Fatalf("%s test registration: %v\n%s", config, err, listing)
		}
		runner := filepath.Join("build", config, unit)
		if !inline {
			if _, err := os.Stat(runner); !os.IsNotExist(err) {
				t.Fatalf("unexpected unit runner in %s", config)
			}
			continue
		}
		args := []string{"--exact", "empty name defaults to world", "--isolate", "--timeout", "5s"}
		if output, err := exec.Command(runner, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s mtest: %v\n%s", config, err, output)
		}
	}
	runCMK("modules", "check", "--strict-names")
	docOut, _ := runCMK("doctor")
	if !strings.Contains(docOut, "module layout:") || !strings.Contains(docOut, "no issues") {
		t.Fatalf("expected clean module layout note in doctor output:\n%s", docOut)
	}

	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(proj, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	originalTest, err := os.ReadFile("tests/greet_test.cc")
	if err != nil {
		t.Fatal(err)
	}
	write("src/detail/secret.cppm", "module hello_mod:detail.secret;\nint secret_offset() { return 40; }\n")
	write("src/math.cppm", "export module hello_mod:math;\nexport namespace hello_mod { int answer(); }\n")
	write("src/math.cc", "module hello_mod:math.impl;\nimport :math;\nimport :detail.secret;\nnamespace hello_mod { int answer() { return secret_offset() + 2; } }\n")
	write("src/mod.cppm", "export module hello_mod;\nexport import :greet;\nexport import :math;\n")
	write("tests/greet_test.cc", "import hello_mod;\nint main() { return hello_mod::answer() == 42 ? 0 : 1; }\n")
	runCMK("test")
	runCMK("modules", "check", "--strict-names")

	// Both production targets must remain buildable when tests are disabled.
	runCMK("config", "--", "-DBUILD_TESTING=OFF")
	write("tests/extra.cc", "#error unregistered test\n")
	runCMK("build", "hello-mod_lib", "hello-mod")
	runCMK("build")
	checkTargets := func(testing bool) {
		t.Helper()
		var model fileapi.CodeModel
		if err := fileapi.ReadObject(filepath.Join(proj, "build/.cmake/api/v1/reply"), "codemodel-v2", &model); err != nil {
			t.Fatal(err)
		}
		targets := map[string]bool{}
		for _, target := range model.Configurations[0].Targets {
			targets[target.Name] = true
		}
		if !targets["hello-mod_lib"] || !targets["hello-mod"] || targets["hello-mod_greet_test"] != testing ||
			targets["hello-mod_lib-unit"] != testing || targets["mtest"] != testing {
			t.Fatalf("unexpected targets with BUILD_TESTING=%t: %v", testing, targets)
		}
	}
	checkTargets(false)
	runCMK("config", "--", "-DBUILD_TESTING=ON")
	checkTargets(true)
	runCMK("test")

	// The library owns its sources even when its primary interface is renamed.
	if err := os.Rename("src/mod.cppm", "src/hello_mod.cppm"); err != nil {
		t.Fatal(err)
	}
	runCMK("test")
	checkTargets(true)
	runCMK("modules", "check", "--strict-names")

	// Removing a partition updates the library's file set on the next build.
	write("tests/greet_test.cc", string(originalTest))
	write("src/hello_mod.cppm", "export module hello_mod;\nexport import :greet;\n")
	for _, path := range []string{"src/math.cppm", "src/math.cc", "src/detail/secret.cppm"} {
		if err := os.Remove(filepath.Join(proj, path)); err != nil {
			t.Fatal(err)
		}
	}
	runCMK("test")
	runCMK("modules", "check", "--strict-names")
}

func TestIntegrationCmkModulesStandaloneAndInstall(t *testing.T) {
	requireModuleTools(t)

	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("cmake/CmkModules.cmake", string(cmkModulesCMake))
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.28...4.5)
project(multi_target LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

include(cmake/CmkModules.cmake)
include(GNUInstallDirs)

cmk_module_library(core STATIC
  ROOT targets/core
  ALIAS multi::core
  INTERFACE_EXTENSIONS cppm .ixx
  SOURCE_EXTENSIONS cc .cpp cxx
  EXCLUDE_FILES detail.cc
)
target_sources(core PRIVATE targets/core/detail.cc)

cmk_module_executable(app
  ROOT targets/app
  EXCLUDE_FILES main.cc
)
target_sources(app PRIVATE targets/app/main.cc)
target_link_libraries(app PRIVATE multi::core)

install(TARGETS core
  EXPORT coreTargets
  ARCHIVE DESTINATION ${CMAKE_INSTALL_LIBDIR}
  FILE_SET CXX_MODULES DESTINATION ${CMAKE_INSTALL_DATADIR}/core/modules
)
install(EXPORT coreTargets
  FILE coreTargets.cmake
  CXX_MODULES_DIRECTORY cxx-modules
  DESTINATION ${CMAKE_INSTALL_LIBDIR}/cmake/core
)
`)

	// Public interfaces can share types via interface partitions. Implementation
	// partitions use private helpers which must stay out of the installed tree.
	write("targets/core/mod.cppm", "export module core;\nexport import :internal_pub;\nexport import core.net;\nexport int core_id() { return pub_helper(); }\n")
	write("targets/core/internal_pub.ixx", "export module core:internal_pub;\nint pub_helper() { return 7; }\n")
	write("targets/core/net/mod.cppm", "export module core.net;\nexport import core.net.http;\n")
	write("targets/core/net/http.cppm", "export module core.net.http;\nexport int http_status();\n")
	write("targets/core/net/http.cc", "module core.net.http:impl;\nimport core.net.http;\nimport :codec;\nint http_status() { return codec_ok(); }\n")
	write("targets/core/net/detail/codec.cppm", "module core.net.http:codec;\nint codec_ok();\n")
	write("targets/core/net/detail/codec.cpp", "module core.net.http:codec.impl;\nimport :codec;\nint codec_ok() { return 200; }\n")
	linuxSys := "#error linux file should not compile on this host\nexport module core.sys;\n"
	macosSys := "#error macos file should not compile on this host\nexport module core.sys;\n"
	winSys := "#error windows file should not compile on this host\nexport module core.sys;\n"
	switch runtime.GOOS {
	case "linux":
		linuxSys = "export module core.sys;\nexport int sys_code() { return 1; }\n"
	case "darwin":
		macosSys = "export module core.sys;\nexport int sys_code() { return 1; }\n"
	case "windows":
		winSys = "export module core.sys;\nexport int sys_code() { return 1; }\n"
	default:
		t.Skipf("unsupported host OS %s for platform/ filter test", runtime.GOOS)
	}
	write("targets/core/platform/linux/sys.cppm", linuxSys)
	write("targets/core/platform/macos/sys.cppm", macosSys)
	write("targets/core/platform/windows/sys.cppm", winSys)

	write("targets/app/helper.cppm", "export module app.helper;\nexport int bonus() { return 1; }\n")
	write("targets/app/main.cc", "import core;\nimport core.sys;\nimport app.helper;\nimport app.detail;\nint detail();\nint main() { return (detail() == 1 && app_detail() == 1 && core_id() == 7 && http_status() == 200 && sys_code() == 1 && bonus() == 1) ? 0 : 1; }\n")

	for _, target := range []string{"core", "app"} {
		base := "targets/" + target + "/platform/"
		write(base+"inactive/bad.cc", "#error inactive implementation\n")
		write(base+"inactive/bad.cppm", "#error inactive module\n")
		active := base + runtime.GOOS + "/detail/"
		write(active+"helper.cppm", "export module "+target+".detail;\nexport int "+target+"_detail();\n")
		write(active+"helper.cxx", "module "+target+".detail:impl;\nimport "+target+".detail;\nint "+target+"_detail() { return 1; }\n")
	}
	write("targets/core/detail.cc", "import core.detail;\nint detail() { return core_detail(); }\n")
	// Standalone plain CMake build (zero cmk binary involvement).
	buildDir := filepath.Join(root, "build")
	installDir := filepath.Join(root, "dist")
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s failed: %v\n%s", name, strings.Join(args, " "), err, string(out))
		}
	}

	run("cmake", "-S", root, "-B", buildDir, "-G", "Ninja", "-DCMAKE_CXX_COMPILER=clang++")
	run("cmake", "--build", buildDir)
	run(filepath.Join(buildDir, "app"))
	run("cmake", "--install", buildDir, "--prefix", installDir)

	// Verify installed module tree preserves paths relative to BASE_DIRS (targets/core).
	for _, rel := range []string{
		"share/core/modules/mod.cppm",
		"share/core/modules/net/mod.cppm",
		"share/core/modules/net/http.cppm",
		"share/core/modules/internal_pub.ixx",
	} {
		if _, err := os.Stat(filepath.Join(installDir, rel)); err != nil {
			t.Errorf("expected installed module file %s: %v", rel, err)
		}
	}
	for _, rel := range []string{
		"net/http.cc", "net/detail/codec.cppm", "net/detail/codec.cpp",
		"platform/" + runtime.GOOS + "/detail/helper.cppm",
		"platform/" + runtime.GOOS + "/detail/helper.cxx",
	} {
		if _, err := os.Stat(filepath.Join(installDir, "share/core/modules", rel)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be absent from the installed modules, got %v", rel, err)
		}
	}
}

func TestIntegrationModuleRootGuard(t *testing.T) {
	requireModuleTools(t)
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CmkModules.cmake", string(cmkModulesCMake))
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.28)
project(guard NONE)
include(CmkModules.cmake)
cmk_module_library(foo ROOT "${candidate}")
`)
	if err := os.Symlink(root, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{".", "CMAKE_SOURCE_DIR"}, {"./", "CMAKE_SOURCE_DIR"},
		{"alias", "CMAKE_SOURCE_DIR"}, {"build/.", "CMAKE_BINARY_DIR"},
	} {
		cmd := exec.Command("cmake", "-G", "Ninja", "-B", "build", "-Dcandidate="+tc.path)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("ROOT %s: expected rejection for %s, got %v\n%s", tc.path, tc.want, err, out)
		}
	}
}

func TestIntegrationModuleAdvisory(t *testing.T) {
	requireModuleTools(t)
	t.Setenv("CXX", "clang++")
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmk.yaml", "version: 1\n")
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.28)
project(advisory CXX)
set(CMAKE_CXX_STANDARD 23)
add_library(core STATIC)
target_sources(core PUBLIC FILE_SET CXX_MODULES FILES core.cppm)
add_executable(app main.cc)
target_link_libraries(app PRIVATE core)
`)
	write("core.cppm", "export module core;\n")
	write("main.cc", "#if 0\nimport absent;\n#endif\nint main() {}\n")
	var out, log bytes.Buffer
	if code := Run([]string{"build"}, &out, &log, "test"); code != 0 {
		t.Fatal(log.String())
	}
	model, err := fileapi.ReadCodeModel("build")
	if err != nil {
		t.Fatal(err)
	}
	if !model.HasCompileEdges() {
		t.Skip("requires CMake codemodel 2.9")
	}
	out.Reset()
	if code := Run([]string{"modules", "check", "--advisory", "--json"}, &out, &log, "test"); code != 0 || !strings.Contains(out.String(), "review-module-edge") || !strings.Contains(out.String(), "review-public-module") {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, &out, &log)
	}
}

func TestIntegrationSyntax(t *testing.T) {
	requireModuleTools(t)
	for _, tool := range []string{"clang-check", "clang-scan-deps"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	t.Chdir(t.TempDir())
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.28)
project(syntax LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 20)
add_library(math STATIC)
target_sources(math PUBLIC FILE_SET CXX_MODULES FILES math.cppm)
add_executable(app main.cc)
target_link_libraries(app PRIVATE math)
target_compile_definitions(app PRIVATE "$<$<CONFIG:Debug>:SELECTED>")`)
	write("math.cppm", "export module math;\nexport int square(int x) { return x*x; }")
	write("main.cc", "import math;\n#ifndef SELECTED\n#error wrong config\n#endif\nint main() { return square(2) - 4; }")
	write("unlisted.cc", "#error not a build input")
	t.Setenv("CXX", "clang++")
	configure := exec.Command("cmake", "-G", "Ninja Multi-Config", "-S", ".", "-B", "build", "-DCMAKE_EXPORT_COMPILE_COMMANDS=ON")
	if data, err := configure.CombinedOutput(); err != nil {
		t.Fatalf("configure: %s", data)
	}
	check := func(want int, args ...string) string {
		t.Helper()
		var log bytes.Buffer
		if code := Run(append([]string{"check", "--syntax", "-b", "build", "-c", "Debug"}, args...), &log, &log, "test"); code != want {
			t.Fatalf("check %v: got %d, want %d\n%s", args, code, want, &log)
		}
		return log.String()
	}
	check(0)
	if !fileExists("build/CMakeFiles/math.dir/Debug/math.pcm") || fileExists("build/CMakeFiles/app.dir/Debug/main.cc.o") || fileExists("build/Debug/app") {
		t.Fatal("expected the imported BMI and no application object or executable")
	}
	if out, err := exec.Command("cmake", "--build", "build", "--config", "Debug").CombinedOutput(); err != nil {
		t.Fatalf("build after syntax check: %s", out)
	}
	check(2, "unlisted.cc")
	write("main.cc", "import math;\nint main() { return square(\"invalid\"); }")
	check(0, "math.cppm")
	if out := check(1, "."); !strings.Contains(out, "main.cc:2:") {
		t.Fatal(out)
	}
}
