package cmk

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

// Run scaffold tests against the checkout or the unpacked CI release candidate.
func TestMain(m *testing.M) {
	root := os.Getenv("CMK_TEMPLATE_DIR")
	if root == "" {
		root = "../../templates"
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("CMK_TEMPLATE_DIR", abs); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func stubInitDetection(t *testing.T, toolchains []clangup.InstalledToolchain, launcher string) {
	t.Helper()
	prevToolchains := clangupHostToolchains
	prevLookPath := initLookPath
	t.Cleanup(func() {
		clangupHostToolchains = prevToolchains
		initLookPath = prevLookPath
	})
	clangupHostToolchains = func(_ string) ([]clangup.InstalledToolchain, error) {
		return toolchains, nil
	}
	initLookPath = func(file string) (string, error) {
		if launcher != "" && file == launcher {
			return "/usr/bin/" + launcher, nil
		}
		return "", errors.New("not found")
	}
}

func TestInitDetectsEnvironmentAndLoadsCleanly(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "third_party"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/build\ncompile_commands.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "clang", Version: "23.1.7", Release: 1, IsDefault: true, Status: toolchain.Current},
	}, "ccache")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	if code := Run([]string{"init"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("cmk init exited %d: %s", code, errBuf.String())
	}

	raw, err := os.ReadFile(filepath.Join(root, "cmk.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), schemaModeline+"\n") {
		t.Fatalf("missing yaml-language-server schema header:\n%s", string(raw))
	}

	cfg, managed, err := loadConfig(root)
	if err != nil || !managed {
		t.Fatalf("loadConfig failed: managed=%v err=%v", managed, err)
	}
	if cfg.Configure.Version != "" || cfg.Configure.Ninja != "" {
		t.Fatal("init should preserve system tool selection")
	}
	if cfg.Toolchain["default"].Compiler != "clang" {
		t.Fatalf("toolchain.default = %q, want clang", cfg.Toolchain["default"].Compiler)
	}
	if cfg.Configure.CompilerLauncher != "ccache" {
		t.Fatalf("cmake.launcher = %q, want ccache", cfg.Configure.CompilerLauncher)
	}
	if !eqStrings(cfg.Lint.Ignore, []string{"third_party/**"}) {
		t.Fatal(cfg.Lint.Ignore)
	}
	if data, err := os.ReadFile(".clang-format-ignore"); err != nil || string(data) != "third_party/**\n" {
		t.Fatalf("format ignore: %q %v", data, err)
	}
	if !strings.Contains(errBuf.String(), "hint: pass --gitignore") {
		t.Fatalf("expected .gitignore hint on stderr, got: %s", errBuf.String())
	}
}

func TestInitFlagsAsanLibcxxAndGitignoreUpdate(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/build/\ncompile_commands.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubInitDetection(t, nil, "ccache")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	code := Run([]string{"init", "--toolchain", "clang", "--launcher", "none", "--asan", "--gitignore"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk init exited %d: %s", code, errBuf.String())
	}

	cfg, _, err := loadConfig(root)
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if cfg.Toolchain["default"].Compiler != "clang" || cfg.Toolchain["linux"].Compiler != "" {
		t.Fatalf("unexpected toolchain map: %v", cfg.Toolchain)
	}
	if cfg.Configure.CompilerLauncher != "" {
		t.Fatalf("expected empty launcher, got %q", cfg.Configure.CompilerLauncher)
	}
	if len(cfg.Configure.Configurations) != 3 || cfg.Configure.Configurations[2].Name != "Asan" {
		t.Fatalf("unexpected configurations: %+v", cfg.Configure.Configurations)
	}
	wantAsanCompile := []string{"-g", "-O1", "-fsanitize=address,undefined", "-fno-omit-frame-pointer"}
	if !eqStrings(cfg.Configure.Configurations[2].Compile, wantAsanCompile) {
		t.Fatalf("Asan compile flags = %v, want %v", cfg.Configure.Configurations[2].Compile, wantAsanCompile)
	}

	gitignoreData, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	gotGitignore := string(gitignoreData)
	if strings.Count(gotGitignore, "build") != 1 {
		t.Fatalf("duplicated build entry in .gitignore:\n%s", gotGitignore)
	}
	for _, want := range []string{"CMakeUserPresets.json", "cmk.dev.yaml", "cmk.user.yaml"} {
		if !strings.Contains(gotGitignore, want) {
			t.Fatalf(".gitignore missing %s:\n%s", want, gotGitignore)
		}
	}
}

func TestInitInteractiveWizard(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "retired", Version: "22.1.8", Release: 1, IsDefault: true, Status: toolchain.Current},
		{Component: "clang", Version: "23.1.7", Release: 1, Status: toolchain.Current},
	}, "ccache")

	// Pick menu item 2 (pinned release clang@23.1.7-1), disable ccache (n),
	// enable Asan (y), accept default Yes for .gitignore (empty line).
	input := strings.NewReader("2\nn\ny\n\n")
	var errOut bytes.Buffer
	if err := runInit(root, initOptions{}, input, &errOut, true); err != nil {
		t.Fatalf("interactive runInit failed: %v", err)
	}

	cfg, _, err := loadConfig(root)
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if cfg.Toolchain["default"].Compiler != "clang@23.1.7-1" {
		t.Fatalf("toolchain.default = %q, want clang@23.1.7-1", cfg.Toolchain["default"].Compiler)
	}
	if cfg.Configure.CompilerLauncher != "" {
		t.Fatalf("launcher = %q, want empty", cfg.Configure.CompilerLauncher)
	}
	if len(cfg.Configure.Configurations) != 3 || cfg.Configure.Configurations[2].Name != "Asan" {
		t.Fatalf("expected Asan configuration, got %+v", cfg.Configure.Configurations)
	}
	if missing := missingGitignoreEntries(root, cmkGitignoreEntries); len(missing) != 0 {
		t.Fatalf("expected all cmk gitignore entries written, missing: %v", missing)
	}

	// Verify init flag completions include installed selectors and launchers.
	t.Chdir(root)
	if got := runComplete(t, "init", "--toolchain", ""); !eqStrings(got, []string{"clang", "clang@23.1.7-1", "gcc", "system"}) {
		t.Fatalf("init --toolchain completion = %v", got)
	}
	if got := runComplete(t, "init", "--launcher", ""); !eqStrings(got, []string{"ccache", "sccache", "none"}) {
		t.Fatalf("init --launcher completion = %v", got)
	}
}

func TestNewDetectsEnvironmentAndScaffoldsModernTemplate(t *testing.T) {
	root := t.TempDir()
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "clang", Version: "23.1.7", Release: 1, IsDefault: true, Status: toolchain.Current},
	}, "ccache")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	if code := Run([]string{"new", "sub/my-app"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("cmk new exited %d: %s", code, errBuf.String())
	}

	projDir := filepath.Join(root, "sub", "my-app")
	if _, err := os.Stat(filepath.Join(projDir, "vendor/mtest")); !os.IsNotExist(err) {
		t.Fatal("unexpected module test runtime in the plain CMake starter")
	}
	for _, rel := range []string{"CMakeLists.txt", "cmk.yaml", "src/main.cc", ".gitignore", ".clang-format", ".clang-tidy"} {
		if _, err := os.Stat(filepath.Join(projDir, rel)); err != nil {
			t.Fatalf("expected %s to exist: %v", rel, err)
		}
	}

	cmakeData, err := os.ReadFile(filepath.Join(projDir, "CMakeLists.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cmakeText := string(cmakeData)
	if !strings.Contains(cmakeText, "add_executable(my-app src/main.cc)") {
		t.Fatalf("CMakeLists.txt should use basename my-app:\n%s", cmakeText)
	}
	if strings.Contains(cmakeText, "-fsanitize=") {
		t.Fatalf("CMakeLists.txt should not hardcode sanitizers on Debug:\n%s", cmakeText)
	}
	if !strings.Contains(cmakeText, "cmake_minimum_required(VERSION 3.24...4.5)") {
		t.Fatalf("CMakeLists.txt should enable CMake 4.5 policies while supporting 3.24:\n%s", cmakeText)
	}
	if strings.Contains(cmakeText, "CMAKE_CXX_MODULE_STD") {
		t.Fatalf("CMakeLists.txt contains the obsolete CMAKE_CXX_MODULE_STD setting:\n%s", cmakeText)
	}

	cmkYAMLData, err := os.ReadFile(filepath.Join(projDir, "cmk.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cmkYAMLText := string(cmkYAMLData)
	for _, want := range []string{
		schemaModeline,
		"  version: \"4.5.1\"  # Use \"4.5.2-clangup.1\" for the patched build.",
		"  ninja: \"1.13.2\"",
		"# rust:",
		"# install:",
	} {
		if !strings.Contains(cmkYAMLText, want) {
			t.Fatalf("cmk.yaml missing %q:\n%s", want, cmkYAMLText)
		}
	}

	cfg, managed, err := loadConfig(projDir)
	if err != nil || !managed {
		t.Fatalf("loadConfig failed: managed=%v err=%v", managed, err)
	}
	if cfg.Configure.Version != "4.5.1" || cfg.Configure.Ninja != "1.13.2" {
		t.Fatalf("unexpected tool pins: %q %q", cfg.Configure.Version, cfg.Configure.Ninja)
	}
	if cfg.Toolchain["default"].Compiler != "clang" {
		t.Fatalf("toolchain.default = %q, want clang", cfg.Toolchain["default"].Compiler)
	}
	if cfg.Configure.CompilerLauncher != "ccache" {
		t.Fatalf("cmake.launcher = %q, want ccache", cfg.Configure.CompilerLauncher)
	}
	if len(cfg.Configure.Configurations) != 3 || cfg.Configure.Configurations[2].Name != "Asan" {
		t.Fatalf("expected Debug/Release/Asan configurations by default, got %+v", cfg.Configure.Configurations)
	}

	tidyData, err := os.ReadFile(filepath.Join(projDir, ".clang-tidy"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tidyData), "bugprone-exception-escape.CheckMain") {
		t.Fatalf(".clang-tidy missing bugprone-exception-escape.CheckMain:\n%s", string(tidyData))
	}

	if !strings.Contains(errBuf.String(), "cd sub/my-app && cmk run") {
		t.Fatalf("unexpected stderr hint: %s", errBuf.String())
	}
}

func TestNewFlagsAndInteractiveWizard(t *testing.T) {
	root := t.TempDir()
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "gcc", Version: "16.2.0", Release: 1, IsDefault: true, Status: toolchain.Current},
	}, "ccache")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	code := Run([]string{"new", "app-flags", "--toolchain", "gcc", "--linkage", "static", "--launcher", "none", "--asan=false"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk new exited %d: %s", code, errBuf.String())
	}
	cfg, _, err := loadConfig(filepath.Join(root, "app-flags"))
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if cfg.Toolchain["default"].Compiler != "gcc" || cfg.Toolchain["default"].Linkage != "static" || cfg.Toolchain["linux"].Compiler != "" {
		t.Fatalf("unexpected toolchain map for gcc: %v", cfg.Toolchain)
	}
	if cfg.Configure.CompilerLauncher != "" {
		t.Fatalf("expected empty launcher, got %q", cfg.Configure.CompilerLauncher)
	}
	if len(cfg.Configure.Configurations) != 2 {
		t.Fatalf("expected default Debug/Release only with --asan=false, got %+v", cfg.Configure.Configurations)
	}

	// Interactive mode: accept default toolchain (1: gcc), disable launcher (n),
	// disable Asan (n).
	input := strings.NewReader("\nn\nn\n")
	errBuf.Reset()
	if err := runNew(filepath.Join(root, "app-interactive"), newOptions{Asan: true}, input, &errBuf, true); err != nil {
		t.Fatalf("interactive runNew failed: %v", err)
	}
	cfg2, _, err := loadConfig(filepath.Join(root, "app-interactive"))
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if cfg2.Toolchain["default"].Compiler != "gcc" {
		t.Fatalf("interactive toolchain.default = %q, want gcc", cfg2.Toolchain["default"].Compiler)
	}
	if cfg2.Configure.CompilerLauncher != "" {
		t.Fatalf("interactive launcher = %q, want empty", cfg2.Configure.CompilerLauncher)
	}
	if len(cfg2.Configure.Configurations) != 2 {
		t.Fatalf("interactive configurations = %+v, want Debug/Release", cfg2.Configure.Configurations)
	}

	// Verify new flag completions match init flag completions and include --configs.
	if got := runComplete(t, "new", "--toolchain", ""); !eqStrings(got, []string{"gcc", "gcc@16.2.0-1", "clang", "system"}) {
		t.Fatalf("new --toolchain completion = %v", got)
	}
	if got := runComplete(t, "new", "--launcher", ""); !eqStrings(got, []string{"ccache", "sccache", "none"}) {
		t.Fatalf("new --launcher completion = %v", got)
	}
	if got := runComplete(t, "new", "--configs", ""); !eqStrings(got, []string{"asan", "ubsan", "tsan", "fuzz", "hardening", "none"}) {
		t.Fatalf("new --configs completion = %v", got)
	}
	if got := runComplete(t, "new", "--configs", "asan,"); !eqStrings(got, []string{"asan,ubsan", "asan,tsan", "asan,fuzz", "asan,hardening"}) {
		t.Fatalf("new --configs comma completion = %v", got)
	}
}

func TestNewConfigsFlagAndTemplateCombinations(t *testing.T) {
	root := t.TempDir()
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "clang", Version: "23.1.7", Release: 1, IsDefault: true, Status: toolchain.Current},
	}, "")
	t.Chdir(root)

	// Composed libc++ hardening + multiple sanitizers via --configs.
	var out, errBuf bytes.Buffer
	code := Run([]string{"new", "app-clang", "--runtime", "libcxx", "--toolchain", "clang", "--configs", "asan,tsan,fuzz,hardening"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk new exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "configurations: Debug/Release/Asan/Tsan/Fuzz (+hardening)") {
		t.Fatalf("unexpected summary: %s", errBuf.String())
	}
	projLibcxx := filepath.Join(root, "app-clang")
	cfg, _, err := loadConfig(projLibcxx)
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if got := configuredConfigurations(cfg); !eqStrings(got, []string{"Debug", "Release", "Asan", "Tsan", "Fuzz"}) {
		t.Fatalf("configurations = %v", got)
	}
	wantHardening := []string{"-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG"}
	if !eqStrings(cfg.Configure.Configurations[0].Compile, []string{"-g"}) || !eqStrings(cfg.Configure.Configurations[0].CXX, wantHardening) {
		t.Fatalf("Debug flags = compile:%v cxx:%v", cfg.Configure.Configurations[0].Compile, cfg.Configure.Configurations[0].CXX)
	}
	if len(cfg.Configure.Configurations[1].Compile) != 0 || len(cfg.Configure.Configurations[1].CXX) != 0 {
		t.Fatalf("Release should keep CMake defaults, got %+v", cfg.Configure.Configurations[1])
	}
	if !eqStrings(cfg.Configure.Configurations[2].CXX, wantHardening) {
		t.Fatalf("Asan cxx = %v, want %v", cfg.Configure.Configurations[2].CXX, wantHardening)
	}
	if !eqStrings(cfg.Configure.Configurations[3].Link, []string{"-fsanitize=thread"}) || !eqStrings(cfg.Configure.Configurations[3].CXX, wantHardening) {
		t.Fatalf("Tsan = %+v", cfg.Configure.Configurations[3])
	}
	fuzz := cfg.Configure.Configurations[4]
	if !eqStrings(fuzz.Compile, []string{"-g", "-O1", "-fsanitize=fuzzer-no-link,address,undefined", "-fno-omit-frame-pointer"}) ||
		!eqStrings(fuzz.CXX, wantHardening) ||
		!eqStrings(fuzz.Link, []string{"-fsanitize=address,undefined"}) {
		t.Fatalf("Fuzz = %+v", fuzz)
	}
	rawLibcxx, err := os.ReadFile(filepath.Join(projLibcxx, "cmk.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"_LIBCPP_HARDENING_MODE_FAST",
		"# - name: Ubsan",
		"link fuzz targets with -fsanitize=fuzzer",
	} {
		if !strings.Contains(string(rawLibcxx), want) {
			t.Fatalf("cmk.yaml missing %q:\n%s", want, string(rawLibcxx))
		}
	}

	// GCC uses libstdc++ assertions (-D_GLIBCXX_ASSERTIONS) and warns on Fuzz.
	errBuf.Reset()
	code = Run([]string{"new", "app-gcc", "--toolchain", "gcc", "--configs", "hardening,fuzz"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk new gcc exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "not supported by GCC") {
		t.Fatalf("expected GCC fuzz note, got: %s", errBuf.String())
	}
	cfgGCC, _, err := loadConfig(filepath.Join(root, "app-gcc"))
	if err != nil {
		t.Fatalf("loadConfig gcc failed: %v", err)
	}
	if !eqStrings(cfgGCC.Configure.Configurations[0].CXX, []string{"-D_GLIBCXX_ASSERTIONS"}) {
		t.Fatalf("gcc Debug cxx = %v, want [-D_GLIBCXX_ASSERTIONS]", cfgGCC.Configure.Configurations[0].CXX)
	}

	// --configs none leaves only default Debug/Release while embedding commented examples.
	errBuf.Reset()
	code = Run([]string{"new", "app-none", "--toolchain", "clang", "--configs", "none"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk new none exited %d: %s", code, errBuf.String())
	}
	cfgNone, _, err := loadConfig(filepath.Join(root, "app-none"))
	if err != nil {
		t.Fatalf("loadConfig none failed: %v", err)
	}
	if got := configuredConfigurations(cfgNone); !eqStrings(got, []string{"Debug", "Release"}) {
		t.Fatalf("none configurations = %v", got)
	}
	rawNone, err := os.ReadFile(filepath.Join(root, "app-none", "cmk.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# configurations:", "#   - name: Asan", "#   - name: Ubsan", "#   - name: Tsan", "#   - name: Fuzz"} {
		if !strings.Contains(string(rawNone), want) {
			t.Fatalf("none cmk.yaml missing commented %q:\n%s", want, string(rawNone))
		}
	}

	// Invalid values and mutually exclusive flags fail cleanly.
	for _, args := range [][]string{
		{"new", "bad-unknown", "--configs", "bogus"},
		{"new", "bad-none-mix", "--configs", "none,asan"},
		{"new", "bad-mutex", "--asan=false", "--configs", "hardening"},
	} {
		errBuf.Reset()
		if code := Run(args, &out, &errBuf, "test"); code == 0 {
			t.Fatalf("cmk %v unexpectedly succeeded", args)
		}
	}
}

func TestNewInteractiveMultiConfigSelection(t *testing.T) {
	root := t.TempDir()
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "clang", Version: "23.1.7", Release: 1, IsDefault: true, Status: toolchain.Current},
	}, "")

	// Accept default toolchain (1: clang), send invalid choice first then select 1,2,5 (asan, ubsan, hardening).
	input := strings.NewReader("\nbogus\n1,2,5\n")
	var errBuf bytes.Buffer
	if err := runNew(filepath.Join(root, "app-multi"), newOptions{Asan: true, Runtime: "libcxx"}, input, &errBuf, true); err != nil {
		t.Fatalf("interactive runNew failed: %v", err)
	}
	if !strings.Contains(errBuf.String(), "unknown choice \"bogus\"") {
		t.Fatalf("expected reprompt on invalid choice, got:\n%s", errBuf.String())
	}
	cfg, _, err := loadConfig(filepath.Join(root, "app-multi"))
	if err != nil {
		t.Fatalf("loadConfig failed: %v", err)
	}
	if got := configuredConfigurations(cfg); !eqStrings(got, []string{"Debug", "Release", "Asan", "Ubsan"}) {
		t.Fatalf("configurations = %v, want [Debug Release Asan Ubsan]", got)
	}
	wantHardening := []string{"-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG"}
	if !eqStrings(cfg.Configure.Configurations[0].CXX, wantHardening) ||
		!eqStrings(cfg.Configure.Configurations[2].CXX, wantHardening) ||
		!eqStrings(cfg.Configure.Configurations[3].CXX, wantHardening) {
		t.Fatalf("expected hardening applied to Debug/Asan/Ubsan: %+v", cfg.Configure.Configurations)
	}
}

func TestNewRejectsInvalidProjectPath(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, bad := range []string{".", "..", "bad name"} {
		var out, errBuf bytes.Buffer
		if code := Run([]string{"new", bad}, &out, &errBuf, "test"); code == 0 {
			t.Fatalf("cmk new %q unexpectedly succeeded", bad)
		}
	}
}

func TestInitSkipsDeletedDefault(t *testing.T) {
	stubInitDetection(t, []clangup.InstalledToolchain{
		{Component: "clang", Version: "23.1.7", Release: 1, IsDefault: true, Status: toolchain.Deleted},
		{Component: "clang", Version: "23.1.8", Release: 1, Status: toolchain.Current},
		{Component: "clang", Version: "22.1.8", Release: 1, Status: toolchain.Available},
	}, "")
	env := detectHostEnv()
	if len(env.Toolchains) != 2 || env.DefaultToolchain != "clang" || env.Toolchains[1].PreferredSelector() != "clang@22.1.8-1" {
		t.Fatalf("unexpected choices: %+v", env)
	}
}

func TestInitPreservesFormatIgnore(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	stubInitDetection(t, nil, "")
	if err := os.Mkdir("vendor", 0755); err != nil {
		t.Fatal(err)
	}
	const existing = "generated/**\n"
	if err := os.WriteFile(".clang-format-ignore", []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := Run([]string{"init", "-y"}, &out, &stderr, "test"); code != 0 {
		t.Fatalf("init: %d %s", code, stderr.String())
	}
	if b, err := os.ReadFile(".clang-format-ignore"); err != nil || string(b) != existing {
		t.Fatalf("format exclusions changed: %q %v", b, err)
	}
}
