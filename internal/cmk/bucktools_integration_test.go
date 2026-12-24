//go:build integration

package cmk

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/cmk/project"
)

// Exercise the same external cell a standalone consumer loads. The checkout
// supplies the rules. The template supplies the workspace.
func TestBuckToolsIntegration(t *testing.T) {
	rules := os.Getenv("CMK_RULES_CPPM")
	if rules == "" {
		t.Skip("set CMK_RULES_CPPM to a rules_cppm checkout")
	}
	work := t.TempDir()
	root := filepath.Join(work, "demo")
	if err := project.Buck(root, os.Getenv("CMK_TEMPLATE_DIR"), project.BuckRules{Checkout: rules}, false); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("BUCK2", "")
	t.Cleanup(func() {
		cmd := exec.Command(filepath.Join(root, "buck2"), "kill")
		cmd.Dir = root
		_ = cmd.Run()
	})
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if got := Run(args, &out, &stderr, "test"); got != want {
			t.Fatalf("%v: got %d, want %d\n%s\n%s", args, got, want, &out, &stderr)
		}
		return strings.TrimSpace(out.String())
	}
	whatRan := func() string {
		out, err := exec.Command("./buck2", "log", "what-ran").Output()
		if err != nil {
			t.Fatal(err)
		}
		// Buck2 also reports dep_file hits, which reuse the previous result.
		var actions strings.Builder
		for line := range strings.Lines(string(out)) {
			fields := strings.SplitN(line, "\t", 4)
			if len(fields) >= 3 && fields[2] == "local" {
				actions.WriteString(fields[1] + "\n")
			}
		}
		return actions.String()
	}
	if prefix := os.Getenv("LLVM_PREFIX"); prefix != "" {
		write(".buckconfig.local", "[rules_cppm]\nllvm_prefix = "+prefix)
	}
	// Exercise a workspace-selected interpreter for every embedded BXL action.
	write("bootstrap", `#!/bin/sh
echo "$*" >> "$0.log"
exec python3 "$@"`)
	if err := os.Chmod("bootstrap", 0755); err != nil {
		t.Fatal(err)
	}
	common := "buck/toolchains/common.bzl"
	write(common, strings.Replace(read(common), "system_python_bootstrap_toolchain(", "system_python_bootstrap_toolchain(interpreter = "+strconv.Quote(filepath.Join(root, "bootstrap"))+", ", 1))
	original := read(".buckconfig")
	// Older pinned module releases lack [check]. Diagnose them explicitly.
	out, err := exec.Command("./buck2", "audit", "subtargets", "//app:app").CombinedOutput()
	if err != nil {
		t.Fatalf("audit subtargets: %s", out)
	}
	hasSyntax := strings.Contains(string(out), "[check]")
	if !hasSyntax {
		var log bytes.Buffer
		if code := Run([]string{"check", "--syntax"}, &log, &log, "test"); code != 2 || !strings.Contains(log.String(), "no [check]") {
			t.Fatalf("missing [check]: %d %s", code, &log)
		}
	} else {
		run(0, "check", "--syntax")
		if log := whatRan(); !strings.Contains(log, "check root//app:app main.cc") || !strings.Contains(log, "check root//math:math math.cppm") ||
			strings.Contains(log, "cpp_compile root//app:app") || strings.Contains(log, "cxx_link") || strings.Contains(log, "cpp_tidy") || strings.Contains(log, "cpp_fmt") {
			t.Fatal(log)
		}
		run(0, "check", "--syntax")
		if log := whatRan(); log != "" {
			t.Fatal(log)
		}
		write("math/helper.cc", "module math;\nint f() { return \"oops\"; }")
		run(0, "check", "--syntax", "//app:app")
		run(1, "check", "--syntax", "//app:app", "--deps")
		if err := os.Remove("math/helper.cc"); err != nil {
			t.Fatal(err)
		}
	}
	// Ownership and Git state deliberately disagree in both directions.
	gitRun(t, root, "init", "-q")
	write("outside.cc", "int    *outside = 0;")
	gitRun(t, root, "add", "outside.cc")
	write("app/new.cc", "int    *owned = 0;")
	write("app/new.h", "int    owned_header();")
	style := read(".clang-tidy")
	write(".clang-tidy", "Checks: '-*,modernize-use-nullptr'")
	diff := run(1, "fmt", "--diff")
	if !strings.Contains(diff, "app/new.cc") || !strings.Contains(diff, "app/new.h") || strings.Contains(diff, "outside.cc") {
		t.Fatal(diff)
	}
	run(0, "fmt")
	if read("app/new.cc") != "int *owned = 0;\n" || read("app/new.h") != "int owned_header();\n" {
		t.Fatal("workspace formatting missed untracked Buck2 inputs")
	}
	// Insert before existing glob results. Their own action keys must stay stable.
	write("app/aaa.cc", "int added();")
	run(0, "fmt", "--check")
	if log := whatRan(); strings.Count(log, "cpp_fmt ") != 1 || !strings.Contains(log, "aaa.cc") {
		t.Fatal(log)
	}
	if msg := run(1, "lint"); !strings.Contains(msg, "app/new.cc") || strings.Contains(msg, "outside.cc") {
		t.Fatal(msg)
	}
	run(1, "check")
	run(1, "check")
	if log := whatRan(); log != "" {
		t.Fatalf("unexpected incremental checks: %s", log)
	}
	run(1, "check", "--all")
	if log := whatRan(); !strings.Contains(log, "cpp_fmt ") || !strings.Contains(log, "cpp_tidy ") || strings.Contains(log, "outside.cc") {
		t.Fatal(log)
	}
	run(0, "lint", "--fix")
	run(0, "fmt", "--all")
	if read("app/new.cc") != "int *owned = nullptr;\n" || read("outside.cc") != "int    *outside = 0;\n" {
		t.Fatal("workspace fixes must only change Buck2 inputs")
	}
	write(".clang-tidy", strings.TrimSpace(style))
	for _, name := range []string{"app/aaa.cc", "app/new.cc", "app/new.h"} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	write("index/BUCK", `load("@rules_cppm//:defs.bzl", "cxx_module_binary")
genrule(name="header", out="value.h", cmd="echo '#define VALUE 4' > $OUT")
genrule(name="source", out="main.cc", srcs=["main.in"], cmd="cp $SRCS $OUT")
cxx_library(name="native", srcs=["lib.cc"], exported_headers={"value.h":":header"})
cxx_module_binary(name="app", srcs=[":source"], deps=[":native", "//math:math"])`)
	write("index/lib.cc", "int helper() { return 42; }")
	write("index/main.in", "#include <index/value.h>\nimport math;\nint main() { return square(VALUE); }")
	oldInterface := read("math/math.cppm")
	write("math/math.cppm", "#error unfinished interface")
	dbPath := run(0, "compdb", "//index:app", "--source-only", "-m", "release")
	if log := whatRan(); strings.Contains(log, "cpp_scan") || strings.Contains(log, "cpp_compile") || strings.Contains(log, "cpp_std") || strings.Contains(log, "cxx_link") {
		t.Fatal("source-only export required compilation", log)
	}
	rows := func(path string) map[string][]string {
		t.Helper()
		var db []compileCommandEntry
		if err := json.Unmarshal([]byte(read(path)), &db); err != nil {
			t.Fatal(err)
		}
		commands := map[string][]string{}
		for _, e := range db {
			name := filepath.Base(e.File)
			if _, ok := commands[name]; ok || !fileExists(e.File) || e.Directory != root {
				t.Fatalf("unexpected entry: %+v", e)
			}
			commands[name] = e.Arguments
		}
		return commands
	}
	source := rows(dbPath)
	for _, name := range []string{"main.cc", "lib.cc", "math.cppm"} {
		if !slices.Contains(source[name], "-DNDEBUG") {
			t.Fatalf("missing release command for %s: %v", name, source)
		}
	}
	if strings.Contains(read(dbPath), "-fmodule-file=") {
		t.Fatal("source-only command depends on a BMI")
	}
	write("math/math.cppm", strings.TrimSpace(oldInterface))
	full := rows(run(0, "compdb", "//index:app", "-m", "release", "-o", "full/compile_commands.json"))
	if !strings.Contains(strings.Join(full["main.cc"], " "), "-fmodule-file=math=") {
		t.Fatal(full)
	}
	args := slices.DeleteFunc(full["main.cc"], func(arg string) bool { return arg == "-c" })
	if out, err := exec.Command(args[0], append(args[1:], "-fsyntax-only")...).CombinedOutput(); err != nil {
		t.Fatalf("graph command failed: %v\n%s", err, out)
	}
	if _, ok := source["std.cppm"]; ok {
		write("index/main.in", "import std.compat;\nint main() { return 0; }")
		std := rows(run(0, "compdb", "//index:app", "-m", "release"))
		if !strings.Contains(strings.Join(std["std.compat.cppm"], " "), "-fmodule-file=std=") {
			t.Fatal(std)
		}
	}
	run(0, "modules", "check")
	run(0, "modules", "check", "//...")
	if read(run(0, "prepare", "app/main.cc")) != read(run(0, "prepare", "--buck2", "app/main.cc")) {
		t.Fatal("implicit workspace selection changed the compile command")
	}
	write("generated/BUCK", `load("@rules_cppm//:defs.bzl", "cxx_module")
genrule(name="part", srcs=["part.in"], out="part.cppm", cmd='cp "$SRCS" "$OUT"')
cxx_module(name="api", srcs=["api.cppm", ":part"], preprocessor_flags=["-DSELECTED"])`)
	write("generated/api.cppm", "export module api;\nexport import :part;")
	write("generated/part.in", "export module api:part;")
	write("generated/unused.cc", "export module api:unused;")
	run(0, "modules", "check", "//generated:api", "//app:app", "-m", "release")
	if log := whatRan(); strings.Contains(log, "cpp_scan") || strings.Contains(log, "cpp_compile") {
		t.Fatal("source check required compilation", log)
	}
	write("generated/part.in", "export module api:part;\nimport missing;")
	if !strings.Contains(run(1, "modules", "check", "--json", "//generated:api"), "missing-provider") {
		t.Fatal("missing generated source diagnostic")
	}
	write("generated/api.cppm", "export module api;\nimport :part;")
	write("generated/part.in", "module api:part;")
	if !strings.Contains(run(1, "modules", "check", "--json", "//generated:api"), "interface-imports-impl-partition") {
		t.Fatal("missing implementation partition diagnostic")
	}
	write("generated/api.cppm", "export module api;\nexport import :part;")
	write("generated/part.in", "export module api:part;")
	checkCommand := func(db, flag string) {
		t.Helper()
		var entries []struct {
			Directory string
			Arguments []string
		}
		if err := json.Unmarshal([]byte(read(db)), &entries); err != nil || len(entries) != 1 {
			t.Fatalf("expected a single command: %s", read(db))
		}
		entry := entries[0]
		if !slices.Contains(entry.Arguments, flag) {
			t.Fatalf("missing %s in %v", flag, entry.Arguments)
		}
		args := slices.DeleteFunc(entry.Arguments, func(arg string) bool { return arg == "-c" })
		cmd := exec.Command(args[0], append(args[1:], "-fsyntax-only")...)
		cmd.Dir = entry.Directory
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepared command failed: %v\n%s", err, out)
		}
	}
	checkCommand(run(0, "prepare", "//generated:api", "part.cppm"), "-DSELECTED")
	checkCommand(run(0, "prepare", "//generated:api", "api.cppm"), "-DSELECTED")
	if log := whatRan(); strings.Contains(log, "cpp_compile root//generated:api api.cppm") || strings.Contains(log, "cxx_link") {
		t.Fatal("prepare built the requested TU or linked", log)
	}
	run(0, "check", "--deps", "//app:app")
	run(0, "check", "--deps", "//app:app")
	if log := whatRan(); log != "" {
		t.Fatalf("unexpected repeat actions: %s", log)
	}
	// Neither the project root nor the intermediate directory owns a package.
	write("group/lib/BUCK", `cxx_library(name="lib", srcs=["src/a.cc"])`)
	write("group/lib/src/a.cc", "int   *ptr = 0;")
	run(0, "modules", "check", "//...")
	run(2, "modules", "check", "//app:app", "//group/lib:lib")
	run(0, "modules", "check", "//generated:")
	run(1, "fmt", "//group/lib:lib")
	write("group/_clang-format", "DisableFormat: true")
	run(0, "fmt", "//group/lib:lib")
	write("group/_clang-format", "DisableFormat: false")
	run(1, "fmt", "//group/lib:lib")
	write("group/lib/src/.clang-format-ignore", "a.cc")
	run(0, "fmt", "--fix", "//group/lib:lib")
	if read("group/lib/src/a.cc") != "int   *ptr = 0;\n" {
		t.Fatal("ignored file changed")
	}
	if err := os.Remove("group/lib/src/.clang-format-ignore"); err != nil {
		t.Fatal(err)
	}
	run(1, "fmt", "//group/lib:lib")
	run(0, "lint", "//group/lib:lib")
	write("group/lib/src/.clang-tidy", "InheritParentConfig: true\nChecks: '-performance-*'")
	write("group/.clang-tidy", "Checks: '-*,modernize-use-nullptr'")
	run(1, "lint", "//group/lib:lib")
	write("group/.clang-tidy", "Checks: '-*,modernize-use-auto'")
	run(0, "lint", "//group/lib:lib")
	write("group/.clang-tidy", "Checks: '-*,modernize-use-nullptr'")
	run(1, "lint", "//group/lib:lib")
	if err := os.Remove("group/.clang-tidy"); err != nil {
		t.Fatal(err)
	}
	run(0, "lint", "//group/lib:lib")
	run(0, "modules", "check", "//app:app")
	if !strings.Contains(run(0, "impact", "//app:app"), `"importers"`) {
		t.Fatal("missing importers")
	}
	db := run(0, "prepare", "--buck2", "app/main.cc", "-m", "release")
	if !strings.Contains(read(db), "-DNDEBUG") || read(db) != read(run(0, "prepare", "//app:app", "main.cc", "-m", "release")) {
		t.Fatal("incorrect configured command")
	}
	write("math/other.h", "int    other();")
	run(0, "fmt", "//app:app")
	if !strings.Contains(run(1, "fmt", "--deps", "--diff", "//app:app"), "+int other();") {
		t.Fatal("missing format diff")
	}
	if read("math/other.h") != "int    other();\n" {
		t.Fatal("check changed a source")
	}
	run(0, "fmt", "--deps", "--fix", "//app:app")
	if read("math/other.h") != "int other();\n" {
		t.Fatal("format fix not applied")
	}
	write(".clang-tidy", "Checks: '-*,modernize-use-nullptr'")
	write("app/main.cc", "import math;\nint *ptr = 0;\nint main() { return square(4) != 16; }")
	if !strings.Contains(run(1, "lint", "--json", "//app:app"), "modernize-use-nullptr") {
		t.Fatal("missing lint warning")
	}
	t.Chdir("app")
	run(0, "lint", "--fix", "//app:app")
	t.Chdir(root)
	if !strings.Contains(read("app/main.cc"), "nullptr") {
		t.Fatal("lint fix not applied")
	}
	write("math/math.cppm", "export module math;\nexport constexpr int square(int n) { return n * n; }")
	write("app/main.cc", "import math;\nstatic_assert(square(3) == 9);\nint main() {}")
	run(0, "lint", "//app:app")
	if hasSyntax {
		run(0, "check", "--syntax", "//app:app")
	}
	write("math/math.cppm", "export module math;\nexport constexpr int square(int n) { return n + n; }")
	if hasSyntax {
		run(1, "check", "--syntax", "//app:app")
	}
	if !strings.Contains(run(1, "lint", "//app:app"), "static assertion failed") {
		t.Fatal("changed BMI not checked")
	}
	write("native/BUCK", `cxx_library(name="lib", srcs=["lib.cc"], headers=["lib.h"], preprocessor_flags=["-DVALUE=42"])`)
	write("native/lib.cc", "#include \"lib.h\"\nint f() { return VALUE; }")
	write("native/lib.h", "int     f();")
	run(0, "check", "--syntax", "//native:lib")
	checkCommand(run(0, "prepare", "//native:lib", "lib.cc"), "-DVALUE=42")
	raw := run(1, "check", "--json", "//native:lib")
	if !json.Valid([]byte(raw)) || !strings.Contains(raw, "native/lib.h") {
		t.Fatal(raw)
	}
	write("dep/BUCK", `genrule(name="header", srcs=["macro.in"], out="macro.h", cmd="cp $SRCS $OUT")
cxx_library(name="dep", exported_headers={"macro.h":":header"}, visibility=["PUBLIC"])`)
	write("dep/macro.in", "#define VALUE 42")
	write("use/BUCK", `load("@rules_cppm//:defs.bzl", "cxx_module_binary")
cxx_module_binary(name="app", srcs=["main.cc"], deps=["//dep:dep"])`)
	write("use/main.cc", "#include <dep/macro.h>\nstatic_assert(VALUE == 42);\nint main() {}")
	run(0, "lint", "//use:app")
	write("dep/macro.in", "#define VALUE 43")
	if !strings.Contains(run(1, "lint", "//use:app"), "static assertion failed") {
		t.Fatal("generated header change missed")
	}
	if strings.Contains(whatRan(), "cpp_compile root//use:app") {
		t.Fatal("lint compiled the application")
	}
	write("mini/BUCK", `load("@rules_cppm//:defs.bzl","cxx_module_binary")
cxx_module_binary(name="app", srcs=glob(["*.cc"]), headers=glob(["*.h"]))`)
	write("mini/a.cc", "#ifdef __clang_analyzer__\n#include \"analyzer.h\"\n#endif\nint a() {return 0;}")
	write("mini/analyzer.h", "int value;")
	write("mini/b.cc", "int main() {}")
	write("mini/unused.h", "int unused;")
	run(0, "lint", "//mini:app")
	write("mini/unused.h", "int changed;")
	run(0, "lint", "//mini:app")
	if log := whatRan(); strings.Contains(log, "cpp_tidy") {
		t.Fatal("unused header invalidated lint", log)
	}
	write("mini/analyzer.h", "int updated;")
	run(0, "lint", "//mini:app")
	if log := whatRan(); !strings.Contains(log, "cpp_tidy root//mini:app a.cc") || strings.Contains(log, "cpp_tidy root//mini:app b.cc") {
		t.Fatal(log)
	}
	log := read("bootstrap.log")
	for _, action := range []string{"fmt", "lint", "merge", "combine", "impact", "compdb"} {
		if !strings.Contains(log, "checks.py "+action+" ") {
			t.Fatalf("bootstrap interpreter missed %s: %s", action, log)
		}
	}
	if read(".buckconfig") != original {
		t.Fatal("modified .buckconfig")
	}
	for _, path := range []string{".cmk_bxl", "buck/cxx_tools"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected workspace entry %s", path)
		}
	}
}
