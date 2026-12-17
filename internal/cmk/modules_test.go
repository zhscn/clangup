package cmk

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCXXModuleSource(t *testing.T) {
	cases := []struct {
		name        string
		src         string
		wantKind    moduleUnitKind
		wantFull    string
		wantImports []string
	}{
		{
			name:        "primary with global module fragment and comments",
			src:         "module;\n#include <vector>\n#define FOO \\\n  export module fake;\n// export module commented;\n/* export module block; */\nexport module net.http;\nexport import :client;\nimport std;\nimport <cstdio>;\nimport \"local.h\";\n",
			wantKind:    moduleKindPrimaryInterface,
			wantFull:    "net.http",
			wantImports: []string{"net.http:client", "std"},
		},
		{
			name:        "partition interface with attributes and private fragment",
			src:         "export module net:client [[deprecated]];\nimport :codec;\nexport int run() { int import = 0; return import; }\nmodule :private;\nint helper() { return 1; }\n",
			wantKind:    moduleKindPartitionInterface,
			wantFull:    "net:client",
			wantImports: []string{"net:codec"},
		},
		{
			name:        "internal partition",
			src:         "module net:codec;\nint encode() { return 7; }\n",
			wantKind:    moduleKindInternalPartition,
			wantFull:    "net:codec",
			wantImports: nil,
		},
		{
			name:        "implementation unit with raw string decoy",
			src:         "module;\n#include <string>\nmodule net;\nimport :codec;\nconst char* s = R\"raw(\nexport module decoy;\nimport decoy;\n)raw\";\n",
			wantKind:    moduleKindImplementation,
			wantFull:    "net",
			wantImports: []string{"net:codec"},
		},
		{
			name:        "non-module consumer",
			src:         "#include <print>\nimport net;\nimport std;\nint main() { return 0; }\n",
			wantKind:    moduleKindNone,
			wantFull:    "",
			wantImports: []string{"net", "std"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := parseCXXModuleSource([]byte(tc.src))
			if u.Kind != tc.wantKind {
				t.Fatalf("Kind = %v, want %v", u.Kind, tc.wantKind)
			}
			if got := u.fullName(); got != tc.wantFull {
				t.Fatalf("fullName = %q, want %q", got, tc.wantFull)
			}
			var gotImports []string
			for _, imp := range u.Imports {
				gotImports = append(gotImports, u.resolvedImportName(imp))
			}
			if !eqStrings(gotImports, tc.wantImports) {
				t.Fatalf("imports = %v, want %v", gotImports, tc.wantImports)
			}
		})
	}
}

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
	write("net/mod.cppm", "export module net;\nexport import :addr;\n")
	write("net/addr.cppm", "export module net:addr;\nexport int addr();\n")
	write("net/addr.cc", "module net;\nimport :codec;\nint addr() { return codec(); }\n")
	write("net/http/mod.cppm", "export module net.http;\nexport import net.http.client;\n")
	write("net/http/client.cppm", "export module net.http.client;\nexport int get() { return 200; }\n")
	write("net/private/codec.cppm", "module net:codec;\nint codec() { return 1; }\n")
	write("net/platform/linux/sys.cppm", "export module net:sys;\nexport int os() { return 1; }\n")
	write("net/platform/macos/sys.cppm", "export module net:sys;\nexport int os() { return 2; }\n")
	write("net/main.cc", "import net;\nint main() { return addr() - 1; }\n")

	t.Chdir(root)
	var out, errBuf bytes.Buffer
	if code := Run([]string{"modules", "check", "--strict-names", "net"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("clean directory check exited %d:\nstdout:\n%s\nstderr:\n%s", code, out.String(), errBuf.String())
	}

	// Now inject all 5 categories of issues and verify JSON output & exit code 1.
	write("net/bad_impl.cppm", "module net;\nint nope() { return 0; }\n")
	write("net/bad_iface.cc", "export module net:oops;\nexport int oops() { return 0; }\n")
	write("net/bad_part.cc", "module net:accidental;\nint x() { return 0; }\n")
	write("net/pub_uses_priv.cppm", "export module net:pub_uses_priv;\nimport :codec;\n")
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
	wantCodes := map[string]bool{
		"non-bmi-in-module-set":  false,
		"bmi-outside-module-set": false,
		"public-imports-private": false,
		"duplicate-module":       false,
		"module-name-mismatch":   false,
	}
	for _, f := range report.Findings {
		if _, ok := wantCodes[f.Code]; ok {
			wantCodes[f.Code] = true
		}
	}
	for c, seen := range wantCodes {
		if !seen {
			t.Errorf("missing expected finding code %q in %+v", c, report.Findings)
		}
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

	write(filepath.Join(root, "src/mod.cppm"), "export module demo;\nimport :priv;\n")
	write(filepath.Join(root, "src/private/priv.cppm"), "module demo:priv;\n")
	write(filepath.Join(root, "src/wrong.cppm"), "module demo;\n")
	write(filepath.Join(root, "src/leak.cc"), "export module demo:leak;\n")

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
    {"name": "cmk_private_modules", "type": "CXX_MODULES", "visibility": "PRIVATE", "baseDirectories": ["src/private"]}
  ],
  "compileGroups": [{"language": "CXX"}],
  "sources": [
    {"path": "src/mod.cppm", "compileGroupIndex": 0, "fileSetIndex": 0},
    {"path": "src/wrong.cppm", "compileGroupIndex": 0, "fileSetIndex": 0},
    {"path": "src/private/priv.cppm", "compileGroupIndex": 0, "fileSetIndex": 1},
    {"path": "src/leak.cc", "compileGroupIndex": 0}
  ]
}`)

	report, err := checkBuildTreeModules(buildDir, "Debug", moduleCheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.ModuleUnits != 3 || report.SourceFiles != 4 {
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
	} {
		if _, err := os.Stat(filepath.Join(proj, rel)); err != nil {
			t.Errorf("missing scaffolded file %s: %v", rel, err)
		}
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
			write("private/platform/"+tc.b+"/helper.cppm", "export module helper;")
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
