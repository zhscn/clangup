package cmk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

func TestResolveToolchainUsesClangupInProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLANGUP_HOME", home)
	t.Setenv("CMK_CACHE_DIR", t.TempDir())
	target := hostTarget()
	prefix := filepath.Join(home, "toolchains", "clang", "23.1.0-1", target)
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolchain.RuntimeLibDir(prefix, target), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clang", "clang++", "clangd", "clang-format", "clang-tidy", "clang-scan-deps", "llvm-ar", "llvm-ranlib", "llvm-nm"} {
		if err := os.WriteFile(filepath.Join(prefix, "bin", name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Only a selected runtime can supply the module manifest.
	modulesJSON := filepath.Join(toolchain.RuntimeLibDir(prefix, target), "libc++.modules.json")
	if err := os.WriteFile(modulesJSON, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := toolchain.RecordInstall(toolchain.InstallRecord{
		Component:      "clang",
		Version:        "23.1.0",
		Release:        1,
		Target:         target,
		Prefix:         prefix,
		ManifestSHA256: strings.Repeat("a", 64),
		ArtifactSHA256: strings.Repeat("b", 64),
		Driver:         toolchain.Driver{CXXStdlib: toolchain.CXXStdlib{Name: "libc++"}},
	}); err != nil {
		t.Fatal(err)
	}

	var calls []string
	prevEnsure := clangupEnsure
	clangupEnsure = func(selector, requestedTarget string) (*clangup.ResolveResult, error) {
		calls = append(calls, selector+"#"+requestedTarget)
		if selector == "clang" {
			selector = "clang@23.1.0-1"
		}
		return clangup.Ensure(selector, requestedTarget)
	}
	t.Cleanup(func() { clangupEnsure = prevEnsure })

	lock := &Lock{}
	tc, dirty, err := resolveToolchain(compilerSpec{Compiler: "clang"}, lock)
	if err != nil {
		t.Fatal(err)
	}
	toolchainFile := tc.File
	if !strings.HasPrefix(tc.File, filepath.Join(cacheDir(), "toolchains")+string(os.PathSeparator)) || !fileExists(tc.File) || fileExists(filepath.Join(prefix, "toolchain.cmake")) {
		t.Fatalf("expected cmk-owned toolchain file, got %s", tc.File)
	}
	contents, err := os.ReadFile(tc.File)
	if err != nil || !strings.Contains(string(contents), "if(NOT DEFINED CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS)") || strings.Contains(string(contents), "CMAKE_CXX_STDLIB_MODULES_JSON") {
		t.Fatalf("unexpected scanner or manifest defaults: %s (%v)", contents, err)
	}
	if !dirty || tc.Selector != "clang@23.1.0-1" || tc.Config.Compiler.Driver.CXXStdlib.Name != "libc++" {
		t.Fatalf("unexpected toolchain: %#v, dirty=%v", tc, dirty)
	}
	scanner := tc.bundledTool("clang-scan-deps")
	if scanner != filepath.Join(prefix, "bin", "clang-scan-deps") || tc.Config.StdlibModulesJSON != "" {
		t.Fatalf("module paths = (%q, %q)", scanner, tc.Config.StdlibModulesJSON)
	}
	cmakeArgs := strings.Join(tc.cmakeArgs(nil), "\n")
	if !strings.Contains(cmakeArgs, "-DCMAKE_CXX_COMPILER_CLANG_SCAN_DEPS="+scanner) ||
		strings.Contains(cmakeArgs, "CMAKE_CXX_STDLIB_MODULES_JSON") {
		t.Fatalf("unexpected module defaults:\n%s", cmakeArgs)
	}
	for _, name := range []string{"ar", "nm", "ranlib"} {
		if tc.Tools[name] != filepath.Join(prefix, "bin", "llvm-"+name) {
			t.Fatalf("missing tool mapping: %v", tc.Tools)
		}
	}
	if tc.Tools["clangd"] != filepath.Join(prefix, "bin", "clangd") {
		t.Fatalf("clangd missing from toolchain metadata: %v", tc.Tools)
	}
	// User-supplied overrides take precedence over cmk's defaults.
	overridden := tc.cmakeArgs([]string{"-DCMAKE_CXX_STDLIB_MODULES_JSON=/custom/modules.json"})
	for _, arg := range overridden {
		if strings.HasPrefix(arg, "-DCMAKE_CXX_STDLIB_MODULES_JSON=") {
			t.Fatalf("cmakeArgs overrode explicit user CMAKE_CXX_STDLIB_MODULES_JSON: %v", overridden)
		}
	}
	pin := lock.Toolchains[hostPlatform(runtime.GOOS, runtime.GOARCH)]
	if pin == nil || pin.Compiler.Selector != "clang@23.1.0-1" || pin.Target != target {
		t.Fatalf("unexpected lock: %#v", lock.Toolchains)
	}
	if len(calls) != 1 || calls[0] != "clang#"+target {
		t.Fatalf("first resolve calls = %v", calls)
	}
	if tidy, err := tc.command("clang-tidy"); err != nil || tidy != filepath.Join(prefix, "bin", "clang-tidy") {
		t.Fatalf("clang-tidy = %q, %v", tidy, err)
	}

	// Second resolve uses the exact pinned selector directly from CLANGUP_HOME
	// without requiring a clangup binary on PATH or network access.
	t.Setenv("PATH", t.TempDir())
	if _, dirty, err := resolveToolchain(compilerSpec{Compiler: "clang"}, lock); err != nil || dirty {
		t.Fatalf("pinned resolve: dirty=%v, err=%v", dirty, err)
	}
	if len(calls) != 2 || calls[1] != "clang@23.1.0-1#"+target {
		t.Fatalf("pinned resolve calls = %v", calls)
	}

	located, err := locateToolchain(compilerSpec{Compiler: "clang"}, lock)
	if err != nil || located == nil || located.Root != prefix || located.File != toolchainFile {
		t.Fatalf("locateToolchain = %#v, %v", located, err)
	}
}

func TestEffectiveSelectorUsesMatchingComponentPin(t *testing.T) {
	pin := ComponentPin{Selector: "clang@23.1.0-1"}
	if got := effectiveSelector("clang", pin.Selector); got != "clang@23.1.0-1" {
		t.Fatalf("effectiveSelector() = %q", got)
	}
	if got := effectiveSelector("gcc", pin.Selector); got != "gcc" {
		t.Fatalf("effectiveSelector() crossed components: %q", got)
	}
}

func TestToolchainSelectorUsesHostPlatform(t *testing.T) {
	cfg := ToolchainCfg{
		"default": {Compiler: "fallback"}, "linux": {Compiler: "clang"}, "macos": {Compiler: "default"},
		"linux-aarch64": {Compiler: "gcc"},
	}
	if got := cfg.selectorFor("linux", "amd64"); got != "clang" {
		t.Fatalf("linux selector = %q", got)
	}
	if got := cfg.selectorFor("linux", "arm64"); got != "gcc" {
		t.Fatalf("Linux aarch64 selector = %q", got)
	}
	if got := cfg.selectorFor("darwin", "arm64"); got != "default" {
		t.Fatalf("macOS selector = %q", got)
	}
	if got := cfg.selectorFor("freebsd", "amd64"); got != "fallback" {
		t.Fatalf("fallback selector = %q", got)
	}
}

func TestToolchainEnvironmentAndIdentity(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	tc := &Toolchain{Root: root, ID: "first", Tools: map[string]string{}, CC: bin + "/clang", CXX: bin + "/clang++", File: root + "/toolchain.cmake"}
	want := map[string]string{"CC": tc.CC, "CXX": tc.CXX, "CMK_TOOLCHAIN_FILE": tc.File}
	for _, tool := range []string{"ar", "nm", "ranlib"} {
		path := filepath.Join(bin, "llvm-"+tool)
		tc.Tools[tool] = path
		if err := os.WriteFile(path, nil, 0755); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "darwin" {
			want[strings.ToUpper(tool)] = path
		}
	}
	p := &Project{Root: t.TempDir(), Cfg: &Config{}, tools: &BuildTools{CMakeBinDir: "/cmake", NinjaBinDir: "/ninja"}}
	if err := normalizeConfig(p.Cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/host")
	if err := writeUserPresets(p, tc); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.Root, "CMakeUserPresets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var presets presetsFile
	if err := json.Unmarshal(data, &presets); err != nil {
		t.Fatal(err)
	}
	project := p.commandEnvOverrides(p.toolchainEnv(tc, os.Getenv("PATH")))
	recipe, err := recipeEnv(p, "sample", &DepCfg{}, tc, "/prefix", "/work", "")
	if err != nil {
		t.Fatal(err)
	}
	script := map[string]string{}
	for _, item := range recipe {
		k, v, _ := strings.Cut(item, "=")
		if k == "PATH" && script[k] != "" {
			t.Fatal("multiple recipe paths")
		}
		script[k] = v
	}
	shell := map[string]string{}
	for _, e := range composeEnv(p, tc) {
		if e.Key == "PATH" && !e.Prepend {
			t.Fatal("shell PATH should prepend to the caller's PATH")
		}
		shell[e.Key] = e.Val
	}
	for _, test := range []struct {
		name, tail string
		values     map[string]string
	}{
		{"project", ":/host", project}, {"recipe", ":/host", script},
		{"shell", "", shell}, {"preset", ":$penv{PATH}", presets.ConfigurePresets[0].Environment},
	} {
		want["PATH"] = "/cmake:/ninja:" + bin + test.tail
		for key, value := range want {
			if got := test.values[key]; got != value {
				t.Errorf("%s %s = %q, want %q", test.name, key, got, value)
			}
		}
	}
	preset := p.Cfg.Configure.Presets["default"]
	argv, stamp, err := computeInjection(p, tc, preset, nil)
	if err != nil {
		t.Fatal(err)
	}
	tc.ID = "second"
	next, changed, err := computeInjection(p, tc, preset, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, next) || slices.Equal(stamp, changed) {
		t.Fatal("same-path toolchain replacement must change only the stamp")
	}
}

func TestConfiguredModuleSources(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "std.cppm")
	if err := os.WriteFile(source, nil, 0644); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "test (lib).json")
	if err := os.WriteFile(manifest, []byte(`{"modules":[{"logical-name":"std","source-path":"std.cppm"}]}`), 0644); err != nil {
		t.Fatal(err)
	}
	data := []byte("set(CMAKE_CXX_STDLIB_MODULES_JSON \"" + manifest + "\")\nset(CMAKE_CXX_COMPILER_IMPORT_STD_ERROR_MESSAGE  \"\")\n")
	path := compilerSetting(data, "CMAKE_CXX_STDLIB_MODULES_JSON")
	if path != manifest || compilerSetting(data, "CMAKE_CXX_COMPILER_IMPORT_STD_ERROR_MESSAGE") != "" {
		t.Fatalf("unexpected compiler settings: %s", data)
	}
	names, err := moduleSources(path)
	if err != nil || !slices.Equal(names, []string{"std"}) {
		t.Fatalf("module sources = %v, %v", names, err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if _, err := moduleSources(path); err == nil || !strings.Contains(err.Error(), source) {
		t.Fatalf("missing source error = %v", err)
	}
}

func TestOptionalToolchainDefaults(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("LLVM_SYMBOLIZER_PATH", "")
	scanner := filepath.Join(bin, "clang-scan-deps")
	for _, path := range []string{scanner, filepath.Join(bin, "llvm-symbolizer")} {
		if err := os.WriteFile(path, nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	tc := &Toolchain{CC: "cc", CXX: "c++"}
	if got := tc.cmakeArgs(nil); !slices.Equal(got, []string{"-DCMAKE_C_COMPILER=cc", "-DCMAKE_CXX_COMPILER=c++"}) || tc.symbolizer() != "" {
		t.Fatalf("system toolchain picked up optional LLVM tools: %v", got)
	}
	custom := "-DCMAKE_TOOLCHAIN_FILE:FILEPATH=/custom/toolchain.cmake"
	if got := tc.cmakeArgs([]string{custom}); len(got) != 0 {
		t.Fatalf("system compiler overrides custom file: %v", got)
	}

	tc.Root, tc.File = root, filepath.Join(root, "toolchain.cmake")
	const scan = "CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS"
	for _, test := range []struct {
		name       string
		args, want []string
	}{
		{"explicit scanner", []string{"-D" + scan + ":FILEPATH=/custom/scan"}, []string{"-DCMAKE_TOOLCHAIN_FILE=" + tc.File}},
		{"explicit compiler", []string{"-DCMAKE_CXX_COMPILER=/custom/g++"}, []string{"-DCMAKE_C_COMPILER=cc"}},
		{"custom file", []string{custom}, []string{"-DCMAKE_C_COMPILER=cc", "-DCMAKE_CXX_COMPILER=c++"}},
		{"vcpkg", []string{custom, "-DCMAKE_TOOLCHAIN_FILE=/vcpkg/vcpkg.cmake"}, []string{"-DVCPKG_CHAINLOAD_TOOLCHAIN_FILE=" + tc.File, "-D" + scan + "=" + scanner}},
	} {
		if got := tc.cmakeArgs(test.args); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
	args := []string{"--toolchain", "/custom/toolchain.cmake", "-D", scan + ":FILEPATH=/custom/scan"}
	cache := map[string]string{}
	addDefines(cache, tc.cmakeArgs(args))
	addDefines(cache, args)
	if cache["CMAKE_TOOLCHAIN_FILE"] != "/custom/toolchain.cmake" || cache[scan] != "/custom/scan" {
		t.Errorf("preset lost explicit toolchain settings: %v", cache)
	}
	if err := os.Chmod(scanner, 0644); err != nil {
		t.Fatal(err)
	}
	if got := tc.cmakeArgs(nil); definesVar(got, scan) {
		t.Fatalf("non-executable scanner injected: %v", got)
	}
}
