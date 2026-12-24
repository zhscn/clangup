package cmk

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModulesCheckDirectory(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Clean layout with dotted submodule, partition, private impl-only partition,
	// and platform-scoped modules (same logical name on linux & macos).
	write("net/mod.cppm", "export module net;\nexport import :addr;\nexport import :sys;\n")
	write("net/addr.cppm", "export module net:addr;\nexport int addr();\n")
	write("net/addr.cc", "module net:addr.impl;\nimport :addr;\nimport :detail.codec;\nint addr() { return codec(); }\n")
	write("net/http/mod.cppm", "export module net.http;\nexport import net.http.client;\n")
	write("net/http/client.cppm", "export module net.http.client;\nexport int get() { return 200; }\n")
	write("net/detail/codec.cppm", "module net:detail.codec;\nint codec() { return 1; }\n")
	write("net/platform/linux/sys.cppm", "export module net:sys;\nexport int os() { return 1; }\n")
	write("net/platform/macos/sys.cppm", "export module net:sys;\nexport int os() { return 2; }\n")
	write("net/http/detail/parser.cppm", "module net:http.detail.parser;\n")
	write("net/http/detail/parser.cpp", "module net:http.detail.parser.impl;\nimport :http.detail.parser;\n")
	write("net/platform/linux/sys.cxx", "module net:sys.impl;\nimport :sys;\n")
	write("net/platform/unscoped.cc", "#error ignored\n")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	if code := Run([]string{"modules", "check", "--strict-names", "net"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("clean directory check exited %d:\nstdout:\n%s\nstderr:\n%s", code, out.String(), errBuf.String())
	}

	write("net/bad_impl.cc", "module net;\nint nope() { return 0; }\n")
	write("net/main.cc", "import net;\nint main() { return addr() - 1; }\n")
	write("net/bad_part.cc", "module net:bad_part;\n")
	write("net/pub_uses_priv.cppm", "export module net:pub_uses_priv;\nimport :detail.codec;\nimport :addr.impl;\nimport :http.detail.parser;\n")
	write("net/dup_addr.cppm", "export module net:addr;\n")

	out.Reset()
	errBuf.Reset()
	code := Run([]string{"modules", "check", "--strict-names", "--json", "net"}, &out, &errBuf, "test")
	if code != 1 {
		t.Fatalf("expected exit code 1, got %d (stderr: %s)", code, errBuf.String())
	}

	var report moduleCheckReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out.String())
	}
	want := map[string]int{
		"non-bmi-in-module-set":          2,
		"public-imports-private":         3,
		"unexported-interface-partition": 1,
		"duplicate-module":               1,
		"module-name-mismatch":           2,
	}
	for _, f := range report.Findings {
		want[f.Code]--
		if f.File == "net/bad_part.cc" && !strings.Contains(f.Message, "net:bad_part.impl") {
			t.Errorf("expected paired implementation name in %q", f.Message)
		}
	}
	for c, count := range want {
		if count != 0 {
			t.Errorf("unexpected count for %q (difference %d) in %+v", c, count, report.Findings)
		}
	}
}

func TestModulesCheckCustomExtensions(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for name, body := range map[string]string{
		"mod.ixx":    "export module demo;\nexport import :math;\n",
		"math.ixx":   "export module demo:math;\n",
		"math.c++":   "module demo:math.impl;\nimport :math;\n",
		"unused.cc":  "int main() {}\n",
		"other.cppm": "module demo;\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out, stderr bytes.Buffer
	args := []string{"modules", "check", ".", "--strict-names", "--module", "demo", "--interface-ext", "ixx", "--source-ext", ".c++", "--json"}
	if code := Run(args, &out, &stderr, "test"); code != 0 {
		t.Fatalf("check exited %d: %s %s", code, out.String(), stderr.String())
	}
	var report moduleCheckReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.ModuleUnits != 3 || report.SourceFiles != 3 {
		t.Errorf("unexpected custom extension selection: %+v", report)
	}
}

func TestModulesCheckBuildTreeAndDoctor(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	write := func(abs, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(buildDir, "CMakeCache.txt"), "CMAKE_GENERATOR:INTERNAL=Ninja\n")
	write(filepath.Join(root, "src/mod.cppm"), "export module demo;\nimport :detail.priv;\n")
	write(filepath.Join(root, "src/detail/priv.cppm"), "module demo:detail.priv;\n")
	write(filepath.Join(root, "src/wrong.cppm"), "module demo;\n")
	write(filepath.Join(root, "src/leak.cc"), "module demo:leak.impl;\n")
	write(filepath.Join(root, "src/extra.cc"), "module demo;\n")

	replyDir := filepath.Join(buildDir, ".cmake/api/v1/reply")
	write(filepath.Join(replyDir, "index-1.json"), `{"cmake":{"version":{"string":"4.5.0"}},"reply":{"codemodel-v2":{"jsonFile":"codemodel.json"}}}`)
	write(filepath.Join(replyDir, "codemodel.json"), `{
  "paths": {"source": `+jsonString(filepath.ToSlash(root))+`, "build": `+jsonString(filepath.ToSlash(buildDir))+`},
  "configurations": [{
    "name": "Debug",
    "targets": [{"name": "demo", "jsonFile": "target-demo.json"}]
  }]
}`)
	write(filepath.Join(replyDir, "target-demo.json"), `{
  "name": "demo",
  "type": "STATIC_LIBRARY",
  "fileSets": [
    {"name": "CXX_MODULES", "type": "CXX_MODULES", "visibility": "PUBLIC", "baseDirectories": ["src"]},
    {"name": "cmk_private_modules", "type": "CXX_MODULES", "visibility": "PRIVATE", "baseDirectories": ["src"]}
  ],
  "compileGroups": [{"language": "CXX"}],
  "sources": [
    {"path": "src/mod.cppm", "compileGroupIndex": 0, "fileSetIndex": 0},
    {"path": "src/wrong.cppm", "compileGroupIndex": 0, "fileSetIndex": 0},
    {"path": "src/detail/priv.cppm", "compileGroupIndex": 0, "fileSetIndex": 1},
    {"path": "src/extra.cc", "compileGroupIndex": 0},
    {"path": "src/leak.cc", "compileGroupIndex": 0}
  ]
}`)

	report, err := checkBuildTreeModules(buildDir, "Debug", moduleCheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.ModuleUnits != 3 || report.SourceFiles != 5 || len(report.Findings) != 3 {
		t.Fatalf("unexpected counts: %+v", report)
	}
	codes := map[string]bool{}
	for _, f := range report.Findings {
		codes[f.Code] = true
	}
	for _, want := range []string{"public-imports-private", "non-bmi-in-module-set", "bmi-outside-module-set"} {
		if !codes[want] {
			t.Errorf("missing finding %q in %+v", want, report.Findings)
		}
	}

	// Verify doctorModuleLayout surfaces warnings without failing doctor.
	var docOut strings.Builder
	c := &doctorChecker{out: &docOut}
	doctorModuleLayout(c, buildDir)
	if c.failed {
		t.Fatalf("doctorModuleLayout unexpectedly set failed=true: %s", docOut.String())
	}
	for _, want := range []string{"public-imports-private", "non-bmi-in-module-set", "bmi-outside-module-set"} {
		if !strings.Contains(docOut.String(), want) {
			t.Errorf("doctor output missing %q:\n%s", want, docOut.String())
		}
	}
	t.Chdir(root)
	checkIncomplete := func(want string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := Run([]string{"modules", "check", "-b", buildDir}, &out, &stderr, "test")
		if code != 2 || !strings.Contains(stderr.String(), want) || !strings.Contains(stderr.String(), "cmk config") {
			t.Errorf("incomplete check returned %d: %s %s", code, out.String(), stderr.String())
		}
		docOut.Reset()
		doctorModuleLayout(c, buildDir)
		if c.failed || !strings.Contains(docOut.String(), want) {
			t.Errorf("expected doctor warning about %s: %s", want, docOut.String())
		}
	}
	if err := os.Remove(filepath.Join(root, "src/mod.cppm")); err != nil {
		t.Fatal(err)
	}
	checkIncomplete("mod.cppm")
	target := filepath.Join(replyDir, "target-demo.json")
	write(target, "{")
	checkIncomplete("target-demo.json")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	checkIncomplete("target-demo.json")
}

func TestModulesCMakeCommand(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	var out, errBuf bytes.Buffer
	if code := Run([]string{"modules", "cmake"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("cmk modules cmake exited %d: %s", code, errBuf.String())
	}
	for _, fn := range []string{"cmk_module_library", "cmk_module_executable"} {
		if !strings.Contains(out.String(), "function("+fn) {
			t.Errorf("CmkModules.cmake output missing %s", fn)
		}
	}

	out.Reset()
	errBuf.Reset()
	dst := filepath.Join(root, "cmake/CmkModules.cmake")
	if code := Run([]string{"modules", "cmake", "-o", dst}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("cmk modules cmake -o exited %d: %s", code, errBuf.String())
	}
	written, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(written, cmkModulesCMake) {
		t.Fatal("written CmkModules.cmake differs from embedded copy")
	}
}

func TestNewModulesScaffold(t *testing.T) {
	parent := t.TempDir()
	stubInitDetection(t, nil, "")
	t.Chdir(parent)

	var out, errBuf bytes.Buffer
	code := Run([]string{"new", "my-app", "--modules", "-y", "--toolchain", "system", "--launcher", "none"}, &out, &errBuf, "test")
	if code != 0 {
		t.Fatalf("cmk new --modules exited %d: %s", code, errBuf.String())
	}

	if !strings.Contains(errBuf.String(), "cd my-app && cmk run my-app\n") {
		t.Fatalf("missing primary target in run hint: %s", errBuf.String())
	}
	proj := filepath.Join(parent, "my-app")
	for _, rel := range []string{
		"CMakeLists.txt",
		"cmk.yaml",
		"cmake/CmkModules.cmake",
		"src/mod.cppm",
		"src/greet.cppm",
		"src/greet.cc",
		"app/main.cc",
		"tests/greet_test.cc",
		"vendor/mtest/CMakeLists.txt",
		"vendor/mtest/cmake/mtest.cmake",
		"vendor/mtest/include/mtest/mtest.h",
		"vendor/mtest/include/mtest/detail/section.h",
		"vendor/mtest/include/mtest/detail/process.h",
		"vendor/mtest/src/main.cc",
		"vendor/mtest/src/mtest.cppm",
		"vendor/mtest/src/runner.cc",
	} {
		if _, err := os.Stat(filepath.Join(proj, rel)); err != nil {
			t.Errorf("missing scaffolded file %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(proj, "vendor/mtest/BUCK")); !os.IsNotExist(err) {
		t.Fatal("CMake project should only receive the CMake adapter")
	}
	if data, err := os.ReadFile(filepath.Join(proj, ".clang-format-ignore")); err != nil || string(data) != "vendor/mtest/**\n" {
		t.Fatalf("format ignores: %q, %v", data, err)
	}
	if cfg, _, err := loadConfig(proj); err != nil || !eqStrings(cfg.Lint.Ignore, []string{"vendor/mtest/**"}) {
		t.Fatalf("expected lint to ignore vendored mtest sources: %v", err)
	}
	modContent, err := os.ReadFile(filepath.Join(proj, "src/mod.cppm"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(modContent), "export module my_app;") {
		t.Fatalf("expected sanitized module identifier my_app in src/mod.cppm, got:\n%s", string(modContent))
	}

	// Static check with --strict-names must pass cleanly on the scaffolded library.
	t.Chdir(proj)
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"modules", "check", "--strict-names", "--module", "my_app", "src"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("cmk modules check on scaffolded project exited %d:\nstdout:\n%s\nstderr:\n%s", code, out.String(), errBuf.String())
	}
}

func TestNewModulesMtestName(t *testing.T) {
	t.Chdir(t.TempDir())
	stubInitDetection(t, nil, "")
	var out bytes.Buffer
	if code := Run([]string{"new", "mtest", "--modules", "-y"}, &out, &out, "test"); code != 0 {
		t.Fatal(out.String())
	}
	if !strings.Contains(out.String(), "cd mtest && cmk run mtest_app") {
		t.Fatal(out.String())
	}
	data, err := os.ReadFile("mtest/src/mod.cppm")
	if err != nil || !bytes.Contains(data, []byte("export module mtest_app;")) {
		t.Fatalf("module name conflicts with the test framework: %s %v", data, err)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestModulePlatformOverlap(t *testing.T) {
	for _, tc := range []struct {
		a, b    string
		overlap bool
	}{
		{"", "linux", true}, {"unix", "linux", true}, {"macos", "darwin", true},
		{"freebsd", "unix", true}, {"linux", "macos", false}, {"windows", "unix", false},
	} {
		t.Run(tc.a+"_"+tc.b, func(t *testing.T) {
			root := t.TempDir()
			write := func(rel, body string) {
				t.Helper()
				path := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			importer := "a.cppm"
			if tc.a != "" {
				importer = "platform/" + tc.a + "/a.cppm"
			}
			write(importer, "export module demo;\nimport helper;")
			write("platform/"+tc.b+"/b.cppm", "export module demo;")
			write("platform/"+tc.b+"/detail/helper.cppm", "export module helper;")
			if tc.b == "linux" {
				// A public Windows provider cannot satisfy the Linux import.
				write("platform/windows/helper.cppm", "export module helper;")
			}
			report, err := checkModuleDirectory(root, root, moduleCheckOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, code := range []string{"duplicate-module", "public-imports-private"} {
				found := false
				for _, f := range report.Findings {
					if f.Code == code {
						found = true
					}
				}
				if found != tc.overlap {
					t.Errorf("want %s=%v, got %+v", code, tc.overlap, report.Findings)
				}
			}
		})
	}
}

func TestConfiguredCMakeVisibility(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "build")
	reply := filepath.Join(build, ".cmake/api/v1/reply")
	if err := os.MkdirAll(reply, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(root, "main.cc")
	api := filepath.Join(root, "core.cppm")
	write(main, "import core;")
	write(api, "export module core;")
	write(filepath.Join(reply, "index-1.json"), `{"reply":{"codemodel-v2":{"jsonFile":"model.json"}}}`)
	write(filepath.Join(reply, "model.json"), `{"paths":{"source":`+jsonString(root)+`,"build":`+jsonString(build)+`},"configurations":[{"name":"Debug","targets":[{"name":"core","jsonFile":"core.json"},{"name":"app","jsonFile":"app.json"}]}]}`)
	write(filepath.Join(reply, "core.json"), `{"id":"core","name":"core","type":"STATIC_LIBRARY","fileSets":[{"type":"CXX_MODULES","visibility":"PRIVATE"}],"sources":[{"path":"core.cppm","fileSetIndex":0}]}`)
	write(filepath.Join(reply, "app.json"), `{"id":"app","name":"app","compileDependencies":[{"id":"core"}],"compileGroups":[{"language":"CXX"}],"sources":[{"path":"main.cc","compileGroupIndex":0}]}`)
	cm, err := checkBuildTreeModules(build, "Debug", moduleCheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cm.Findings) != 1 || cm.Findings[0].Code != "hidden-provider" || cm.Findings[0].Line != 1 || cm.Findings[0].File != "main.cc" {
		t.Fatalf("%+v", cm)
	}
	write(main, "int main() {}")
	write(filepath.Join(reply, "core.json"), `{"id":"core","name":"core","type":"STATIC_LIBRARY","fileSets":[{"type":"CXX_MODULES","visibility":"PUBLIC"}],"sources":[{"path":"core.cppm","fileSetIndex":0}]}`)
	var opts moduleCheckOptions
	opts.Advisory = true
	for _, tc := range []struct {
		name, minor, extra string
		want               int
	}{
		{"old", "8", "", 0}, {"complete", "9", "", 2}, {"generated", "9", `,{"path":"missing.cc","compileGroupIndex":0,"isGenerated":true}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(filepath.Join(reply, "model.json"), `{"version":{"major":2,"minor":`+tc.minor+`},"paths":{"source":`+jsonString(root)+`,"build":`+jsonString(build)+`},"configurations":[{"name":"Debug","targets":[{"name":"core","jsonFile":"core.json"},{"name":"app","jsonFile":"app.json"}]}]}`)
			write(filepath.Join(reply, "app.json"), `{"id":"app","name":"app","compileDependencies":[{"id":"core"}],"interfaceCompileDependencies":[{"id":"core"}],"compileGroups":[{"language":"CXX"}],"sources":[{"path":"main.cc","compileGroupIndex":0}`+tc.extra+`]}`)
			report, err := checkBuildTreeModules(build, "Debug", opts)
			if err != nil || report.HasErrors() || len(report.Findings) != tc.want {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
}

func TestModuleTreeUsesSelectedConfigurationAndFileBase(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/net.cppm", "export module net;\nexport import :bad;\n")
	write("api/foo.cppm", "export module net:bad;\n")
	write("build/CMakeCache.txt", "CMAKE_GENERATOR:INTERNAL=Ninja Multi-Config\nCMAKE_CONFIGURATION_TYPES:STRING=Debug;Release\nCMAKE_DEFAULT_BUILD_TYPE:STRING=Release\n")
	const reply = "build/.cmake/api/v1/reply/"
	write(reply+"index-1.json", `{"reply":{"codemodel-v2":{"jsonFile":"model.json"}}}`)
	write(reply+"net.json", `{"name":"net","type":"STATIC_LIBRARY","fileSets":[{"type":"CXX_MODULES","baseDirectories":["src","api"]}],"sources":[{"path":"src/net.cppm","fileSetIndex":0},{"path":"api/foo.cppm","fileSetIndex":0}]}`)
	for _, build := range []string{filepath.Join(root, "build"), root} {
		write(reply+"model.json", `{"paths":{"source":`+jsonString(root)+`,"build":`+jsonString(build)+`},"configurations":[{"name":"Debug","targets":[]},{"name":"Release","targets":[{"name":"net","jsonFile":"net.json"}]}]}`)
		var out, stderr bytes.Buffer
		if code := Run([]string{"modules", "check", "--strict-names", "--json"}, &out, &stderr, "test"); code != 1 || !strings.Contains(out.String(), "module-name-mismatch") || !strings.Contains(out.String(), "api/foo.cppm") {
			t.Fatalf("%s: %d %s %s", build, code, &out, &stderr)
		}
		if r, err := checkBuildTreeModules("build", "Debug", moduleCheckOptions{}); err != nil || r.ModuleUnits != 0 {
			t.Fatalf("Debug: %+v %v", r, err)
		}
	}
	write("second/CMakeCache.txt", "CMAKE_GENERATOR:INTERNAL=Ninja\n")
	var out, stderr bytes.Buffer
	if code := Run([]string{"modules", "check", "-c", "Missing"}, &out, &stderr, "test"); code != 2 || strings.Contains(out.String(), "module check clean") {
		t.Fatalf("explicit configuration fell back to src/: %d %s %s", code, &out, &stderr)
	}
}
