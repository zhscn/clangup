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
if [ "$4" = cmk_bxl//:syntax.bxl:check ]; then
 echo '[]'
 exit 0
fi
if [ "$4" = cmk_bxl//:ide.bxl:compdb ]; then
 echo '{"path":"commands.json"}'
 exit 0
fi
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
	for _, args := range [][]string{{"lint", "-b", "build", "//app:app"}, {"fmt", "--staged", "//app:app"}, {"check", "//...", "a.cc"}, {"lint", "--deps"}, {"fmt", "--all", "//..."}, {"check", "//app:app[plan]"}} {
		run(2, args...)
	}
	// A modifier explicitly selects Buck2 even beside cmk.yaml.
	run(1, "lint", "-m", "release")
	data, err = os.ReadFile("../args")
	if err != nil || !strings.Contains(string(data), "check.bxl:lint -m release -- --target //...") {
		t.Fatal(err, string(data))
	}
	run(0, "check", "--syntax", "-m", "release", "--deps", "//app:app")
	data, err = os.ReadFile("../args")
	if err != nil || !strings.Contains(string(data), "syntax.bxl:check -m release -- --deps true --target //app:app") {
		t.Fatal(err, string(data))
	}
	for _, args := range [][]string{{"--syntax", "--json"}, {"--syntax", "--all"}, {"--syntax", "--deps"}, {"--syntax", "-b", "build", "//app:app"}, {"--syntax", "-m", "debug", "file.cc"}, {"-b", "build"}} {
		run(2, append([]string{"check"}, args...)...)
	}
	write("../commands.json", "[]")
	db := filepath.Join(root, "compile_commands.json")
	if got := run(0, "compdb", "//app:app", "//lib/...", "-m", "debug", "-m", "asan", "--source-only"); got != db+"\n" {
		t.Fatal(got)
	}
	data, err = os.ReadFile("../args")
	if err != nil || !strings.Contains(string(data), "ide.bxl:compdb -m debug -m asan -- --target //app:app --target //lib/... --source-only true") {
		t.Fatal(err, string(data))
	}
	if got := run(0, "compdb", "//app:app", "-o", "ide/compile_commands.json"); got != filepath.Join(root, "app", "ide", "compile_commands.json")+"\n" {
		t.Fatal(got)
	}
	run(1, "compdb", "not-a-label")
	run(1, "compdb")
	run(1, "compdb", "//app:app[plan]")
	if err := os.Mkdir(filepath.Join(root, ".cmk_bxl"), 0755); err != nil {
		t.Fatal(err)
	}
	run(2, "check", "//...")
}

func TestDeveloperToolScope(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("app", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".buckconfig", "app/main.cc"} {
		if err := os.WriteFile(name, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if buckLabel("app//main.cc") || !buckLabel("other//app:main") {
		t.Fatal("ambiguous file and label selection")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"lint", "app/main.cc"}, "Buck2 lint requires a target label"},
		{[]string{"prepare", "--buck2", "-b", "build", "app/main.cc"}, "CMake tree flags"},
		{[]string{"fmt", "--fix", "app/main.cc"}, "--fix requires a Buck2 label"},
	} {
		var out bytes.Buffer
		if got := Run(tc.args, &out, &out, "test"); got != 2 || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v: %d %s", tc.args, got, &out)
		}
	}
}
