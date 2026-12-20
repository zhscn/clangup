package cmk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewBuckProjectGuards(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CMK_CACHE_DIR", t.TempDir())
	if err := os.MkdirAll(downloadsDir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(downloadsDir(), rulesSHA256), []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"--modules", "--toolchain=system", "--configs=none", "--asan=false", "--launcher=none", "-y"} {
		var out bytes.Buffer
		if Run([]string{"new", "demo", "--buck2", arg}, &out, &out, "test") == 0 {
			t.Fatal(arg)
		}
		if strings.Contains(out.String(), "checksum mismatch") != (arg == "-y") {
			t.Fatalf("%s: %s", arg, out.String())
		}
		if _, err := os.Stat("demo"); !os.IsNotExist(err) {
			t.Fatal("unexpected project directory")
		}
	}
}

func TestBuckModuleSelection(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(".buckconfig", "")
	write("buck2", `#!/bin/sh
set -eu
case "$1" in
 uquery) echo root//:demo ;;
 build)
   echo "$*" > args
   echo "$PWD/manifest with spaces.json" ;;
 *) exit 1 ;;
esac
`)
	write("manifest with spaces.json", fmt.Sprintf(`{"version":1,"target":"root//:demo","module":"demo","sources":{"demo.cppm":%q},"graph":{"root//:demo":{"module":"demo","sources":{"demo.cppm":%q}}}}`, filepath.Join(root, "demo.cppm"), filepath.Join(root, "demo.cppm")))
	write("demo.cppm", "export module demo;")
	check := func(code int, args ...string) moduleCheckReport {
		t.Helper()
		var out, stderr bytes.Buffer
		got := Run(append([]string{"modules", "check", "--json"}, args...), &out, &stderr, "test")
		if got != code {
			t.Fatalf("%v got %d: %s %s", args, got, out.String(), stderr.String())
		}
		var r moduleCheckReport
		if got != 2 {
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	if err := os.Mkdir("sub", 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	if r := check(0, "--strict-names"); r.Mode != "buck" || r.ModuleUnits != 1 {
		t.Fatalf("%+v", r)
	}
	t.Chdir(root)
	write("cmk.yaml", "")
	if got, err := moduleBuckRoot(nil, moduleCheckOptions{}); err != nil || got != "" {
		t.Fatalf("mixed workspace: %q %v", got, err)
	}
	write("demo.cppm", "export module demo;\nimport missing;")
	if r := check(1, "//:demo", "-m", "debug", "-m", "asan"); len(r.Findings) != 1 || r.Findings[0].Code != "missing-provider" {
		t.Fatalf("%+v", r)
	}
	args, err := os.ReadFile("args")
	if err != nil || !strings.Contains(string(args), "-m debug -m asan //:demo[module-sources]") {
		t.Fatalf("%s %v", args, err)
	}
	check(2, "//:demo", "-b", "build")
	check(2, "//:demo", "--private-dir", "custom")
	check(2, "//:demo", "sub")
	check(2, "sub", "-m", "release")
	if r := check(0, "sub"); r.Mode != "directory" {
		t.Fatalf("%+v", r)
	}
	write("buck2", "#!/bin/sh\nexit 1\n")
	check(2, "//:demo")
}
