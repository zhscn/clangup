package cmk

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuckToolSelection(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("BUCK2", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(".buckconfig", "[cells]\nroot = .\n")
	write("cmk.yaml", "invalid: [")
	write("buck2", `#!/bin/sh
set -eu
if [ "$1" = audit ]; then
 echo '{"cells.root":"."}'
 exit 0
fi
test "$1" = bxl && test "$2" = --config-file && test -f "$3" || exit 1
if [ "$4" = cmk_bxl//:check.bxl:dirs ]; then echo "[]"; exit 0; fi
echo "$*" > args
echo '{"root//app:app (debug)":"report.json"}'
`)
	write("report.json", `{"version":1,"data":{"status":"failure"},"findings":[{"source":"app/main.cc","kind":"fmt","message":"needs formatting","diff":"diff here"}]}`)
	run := func(code int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if got := Run(args, &out, &stderr, "test"); got != code {
			t.Fatalf("%v: %d %s %s", args, got, &out, &stderr)
		}
		return out.String()
	}
	if err := os.Mkdir("app", 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("app")
	if got := run(1, "fmt", "--diff", "--deps", "//app:app", "-m", "release", "-m", "asan"); got != "diff here\n" {
		t.Fatal(got)
	}
	data, err := os.ReadFile(filepath.Join(root, "args"))
	if err != nil || !strings.Contains(string(data), "cmk_bxl//:check.bxl:fmt -m release -m asan -- --deps true --target //app:app") {
		t.Fatal(err, string(data))
	}
	for _, args := range [][]string{{"lint", "-b", "build", "//app:app"}, {"fmt", "--staged", "//app:app"}, {"check", "//...", "a.cc"}, {"lint", "--deps"}, {"check", "//app:app[plan]"}} {
		run(2, args...)
	}
	if err := os.Mkdir(filepath.Join(root, ".cmk_bxl"), 0755); err != nil {
		t.Fatal(err)
	}
	run(2, "check", "//...")
}
