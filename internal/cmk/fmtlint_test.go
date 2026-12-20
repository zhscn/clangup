package cmk

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestResolveExplicitFilesPreservesOrderAndDeduplicates(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first.cc")
	second := filepath.Join(root, "README.md")
	for _, file := range []string{first, second} {
		if err := os.WriteFile(file, []byte("test\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	files, err := resolveExplicitFiles([]string{first, second, first})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{first, second}; !slices.Equal(files, want) {
		t.Fatalf("resolveExplicitFiles = %v, want %v", files, want)
	}
}

func TestSelectFilesDefaultsToTrackedChanges(t *testing.T) {
	root := initGitRepo(t)
	tracked := filepath.Join(root, "tracked.cc")
	header := filepath.Join(root, "tracked.h")
	ignored := filepath.Join(root, "generated", "ignored.cc")
	for path, content := range map[string]string{
		tracked: "int tracked = 1;\n",
		header:  "#pragma once\n",
		ignored: "int ignored = 1;\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "initial")

	if err := os.WriteFile(tracked, []byte("int tracked = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(header, []byte("#pragma once\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignored, []byte("int ignored = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "untracked.cc"), []byte("int x;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := selectFiles(
		&Project{Root: root}, false, false, false,
		[]string{"generated/**"}, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{header, tracked}
	slices.Sort(want)
	if !slices.Equal(files, want) {
		t.Fatalf("selectFiles changed = %v, want %v", files, want)
	}
}

func TestSelectLintScopeFilesCommitAndBranch(t *testing.T) {
	root := initGitRepo(t)
	gitRun(t, root, "branch", "-M", "main")
	tracked := filepath.Join(root, "tracked.cc")
	if err := os.WriteFile(tracked, []byte("int value = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "base")
	gitRun(t, root, "checkout", "-q", "-b", "feature")

	added := filepath.Join(root, "added.cpp")
	ignored := filepath.Join(root, "generated", "ignored.cc")
	if err := os.WriteFile(tracked, []byte("int value = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(added, []byte("int added = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(ignored), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignored, []byte("int ignored = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "feature")

	p := &Project{Root: root, Cfg: &Config{Lint: FileScopeCfg{Ignore: []string{"generated/**"}}}}
	want := []string{added, tracked}
	slices.Sort(want)
	for name, options := range map[string]lintOptions{
		"commit": {scopeOptions: scopeOptions{Commit: "HEAD"}},
		"branch": {scopeOptions: scopeOptions{Branch: "auto"}},
	} {
		t.Run(name, func(t *testing.T) {
			files, err := selectLintScopeFiles(p, options)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(files, want) {
				t.Fatalf("files = %v, want %v", files, want)
			}
		})
	}
}

func TestIsCppFileMatchesRustExtensions(t *testing.T) {
	accepted := []string{
		"a.c", "a.h", "a.cc", "a.cpp", "a.cxx", "a.c++",
		"a.hh", "a.hpp", "a.hxx", "a.h++", "a.ixx", "a.cppm",
		"a.ccm", "a.cxxm", "a.c++m", "a.mxx", "a.mpp",
	}
	for _, path := range accepted {
		if !isCppFile(path) {
			t.Errorf("isCppFile(%q) = false", path)
		}
	}
	for _, path := range []string{"a.C", "a.H", "a.inl", "a.ipp", "README.md"} {
		if isCppFile(path) {
			t.Errorf("isCppFile(%q) = true", path)
		}
	}
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "config", "user.name", "cmk test")
	gitRun(t, root, "config", "user.email", "cmk@example.invalid")
	return root
}

func gitRun(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestResolveExplicitPathsExpandsDirectoriesAndSkipsBuildTrees(t *testing.T) {
	root := t.TempDir()
	filesToCreate := map[string]string{
		"src/a.cc":                "int a = 1;\n",
		"src/sub/b.hpp":           "#pragma once\n",
		"src/sub/notes.txt":       "not cpp\n",
		"src/.hidden/skip.cc":     "int hidden = 1;\n",
		"src/vendor/ignored.cc":   "int v = 1;\n",
		"build/CMakeCache.txt":    "CMAKE_PROJECT_NAME:STATIC=demo\n",
		"build/generated.cc":      "int g = 1;\n",
		"out/build.ninja":         "rule cc\n",
		"out/ninja_gen.cpp":       "int n = 1;\n",
		"explicit_non_cpp.custom": "plain text\n",
	}
	for rel, content := range filesToCreate {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := resolveExplicitPaths(
		root,
		[]string{
			filepath.Join(root, "explicit_non_cpp.custom"),
			root,
			filepath.Join(root, "src", "a.cc"),
		},
		[]string{"src/vendor/**"},
		false,
		io.Discard,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(root, "explicit_non_cpp.custom"),
		filepath.Join(root, "src", "a.cc"),
		filepath.Join(root, "src", "sub", "b.hpp"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("resolveExplicitPaths = %v, want %v", got, want)
	}
}

func TestSelectScopedFilesAllFallsBackOutsideGit(t *testing.T) {
	root := t.TempDir()
	for rel, content := range map[string]string{
		"src/main.cc":          "int main() {}\n",
		"vendor/third.cc":      "int v = 0;\n",
		"build/CMakeCache.txt": "CMAKE_PROJECT_NAME:STATIC=demo\n",
		"build/gen.cc":         "int g = 0;\n",
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := selectScopedFiles(&Project{Root: root}, scopeOptions{All: true}, []string{"vendor/**"}, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "src", "main.cc")}
	if !slices.Equal(got, want) {
		t.Fatalf("selectScopedFiles(--all non-git) = %v, want %v", got, want)
	}
}

func writeFakeClangFormat(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "clang-format")
	body := `#!/bin/sh
set -eu
mode="stdout"
if [ "${1:-}" = "--output-replacements-xml" ]; then
  mode="xml"
  shift
elif [ "${1:-}" = "-i" ]; then
  mode="inplace"
  shift
fi
file="${1#--assume-filename=}"
if grep -q "UNFORMATTED" "$file"; then
  if [ "$mode" = "xml" ]; then
    printf "<?xml version='1.0'?>\n<replacements xml:space='preserve' incomplete_format='false'>\n<replacement offset='0' length='11'>FORMATTED</replacement>\n</replacements>\n"
  elif [ "$mode" = "inplace" ]; then
    sed 's/UNFORMATTED/FORMATTED/g' "$file" > "$file.tmp" && mv "$file.tmp" "$file"
  else
    sed 's/UNFORMATTED/FORMATTED/g' "$file"
  fi
else
  if [ "$mode" = "xml" ]; then
    printf "<?xml version='1.0'?>\n<replacements xml:space='preserve' incomplete_format='false'>\n</replacements>\n"
  elif [ "$mode" = "inplace" ]; then
    :
  else
    cat "$file"
  fi
fi
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestFmtBranchCommitDirAndJobsCLI(t *testing.T) {
	root := initGitRepo(t)
	gitRun(t, root, "branch", "-M", "main")
	fakeFmt := writeFakeClangFormat(t, t.TempDir())
	t.Setenv("PATH", filepath.Dir(fakeFmt)+":"+os.Getenv("PATH"))
	cmkYAML := "version: 1\nformat:\n  ignore:\n    - vendor/**\n"
	for rel, content := range map[string]string{
		"cmk.yaml":          cmkYAML,
		"src/base.cc":       "int ok = 1;\n",
		"vendor/third.cc":   "// UNFORMATTED\n",
		"build/build.ninja": "rule cc\n",
		"build/gen.cc":      "// UNFORMATTED\n",
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, root, "add", "cmk.yaml", "src/base.cc", "vendor/third.cc")
	gitRun(t, root, "commit", "-m", "base")
	gitRun(t, root, "checkout", "-q", "-b", "feature")

	featFile := filepath.Join(root, "src", "feat.cc")
	if err := os.WriteFile(featFile, []byte("// UNFORMATTED\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "src/feat.cc")
	gitRun(t, root, "commit", "-m", "add feat")

	t.Chdir(root)

	// --branch --dry-run detects feat.cc
	var out, errBuf bytes.Buffer
	if code := Run([]string{"fmt", "--branch", "--dry-run", "-j", "2"}, &out, &errBuf, "test"); code == 0 {
		t.Fatalf("expected non-zero exit for unformatted branch file; stdout=%q stderr=%q", out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), featFile) {
		t.Fatalf("stdout = %q, want %q", out.String(), featFile)
	}

	// --commit HEAD formats feat.cc in place
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "--commit", "HEAD", "-j", "1"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("fmt --commit HEAD exited %d: %s", code, errBuf.String())
	}
	data, err := os.ReadFile(featFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "FORMATTED") {
		t.Fatalf("feat.cc = %q, expected FORMATTED", string(data))
	}

	// Passing project directory skips vendor/** and build/ (both still UNFORMATTED)
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", ".", "--dry-run"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("fmt . --dry-run exited %d: stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}

	// Non-positive --jobs rejected with exit code 2
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "-j", "0"}, &out, &errBuf, "test"); code != 2 {
		t.Fatalf("fmt -j 0 exited %d, want 2", code)
	}
}

func TestParseClangFormatReplacementsAndUnifiedDiff(t *testing.T) {
	src := []byte("int a=1;\nint  b=2;\n")
	xmlData := []byte(`<?xml version='1.0'?>
<replacements xml:space='preserve' incomplete_format='false'>
<replacement offset='5' length='1'> = </replacement>
<replacement offset='12' length='2'> </replacement>
</replacements>`)
	repls, err := parseClangFormatReplacements(xmlData, src)
	if err != nil {
		t.Fatal(err)
	}
	want := []fmtJSONReplacement{
		{Line: 1, Column: 6, Length: 1},
		{Line: 2, Column: 4, Length: 2},
	}
	if !slices.Equal(repls, want) {
		t.Fatalf("replacements = %+v, want %+v", repls, want)
	}

	diff := unifiedDiff("src/a.cc", []byte("int a=1;\nint b=2;\n"), []byte("int a = 1;\nint b=2;\n"))
	if !strings.Contains(diff, "--- a/src/a.cc\n+++ b/src/a.cc\n") {
		t.Fatalf("missing diff header:\n%s", diff)
	}
	if !strings.Contains(diff, "-int a=1;\n+int a = 1;\n") {
		t.Fatalf("missing changed lines:\n%s", diff)
	}
}

func TestFmtCheckDiffJSONAndExitCodes(t *testing.T) {
	root := initGitRepo(t)
	fakeFmt := writeFakeClangFormat(t, t.TempDir())
	t.Setenv("PATH", filepath.Dir(fakeFmt)+":"+os.Getenv("PATH"))
	cmkYAML := "version: 1\n"
	okFile := filepath.Join(root, "src", "ok.cc")
	badFile := filepath.Join(root, "src", "bad.cc")
	for path, content := range map[string]string{
		filepath.Join(root, "cmk.yaml"): cmkYAML,
		okFile:                          "int ok = 1;\n",
		badFile:                         "int line1 = 1;\n// UNFORMATTED\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-m", "init")
	t.Chdir(root)

	// --check returns exit code 1 when formatting is needed
	var out, errBuf bytes.Buffer
	if code := Run([]string{"fmt", "--all", "--check"}, &out, &errBuf, "test"); code != 1 {
		t.Fatalf("fmt --check exited %d, want 1; out=%q err=%q", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), badFile) || strings.Contains(out.String(), okFile) {
		t.Fatalf("unexpected --check output: %q", out.String())
	}

	// --diff prints unified diff without modifying the file
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "--all", "--diff"}, &out, &errBuf, "test"); code != 1 {
		t.Fatalf("fmt --diff exited %d, want 1", code)
	}
	if !strings.Contains(out.String(), "--- a/src/bad.cc") || !strings.Contains(out.String(), "-// UNFORMATTED\n+// FORMATTED\n") {
		t.Fatalf("unexpected diff output:\n%s", out.String())
	}
	raw, _ := os.ReadFile(badFile)
	if !strings.Contains(string(raw), "UNFORMATTED") {
		t.Fatal("--diff modified file on disk")
	}

	// --check --json emits clean JSON on stdout, empty stderr, exit code 1
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "--all", "--check", "--json"}, &out, &errBuf, "test"); code != 1 {
		t.Fatalf("fmt --check --json exited %d, want 1; err=%q", code, errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("expected empty stderr in --json mode, got %q", errBuf.String())
	}
	var rep fmtJSONReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if rep.Checked != 2 || rep.Changed != 1 || !rep.DryRun || len(rep.Files) != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	// Missing file returns operational exit code 2
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "does-not-exist.cc"}, &out, &errBuf, "test"); code != 2 {
		t.Fatalf("fmt missing file exited %d, want 2", code)
	}
}

func TestParseAndDeduplicateClangTidyDiagnostics(t *testing.T) {
	root := t.TempDir()
	sharedHeader := filepath.Join(root, "include", "shared.h")
	// Include ANSI escape codes in one copy and a relative path in the other.
	tu1Out := "\x1b[1m" + sharedHeader + ":12:5: \x1b[0;1;35mwarning: \x1b[0m\x1b[1muse auto [modernize-use-auto]\x1b[0m\n" +
		"   12 |     int* p = static_cast<int*>(x);\n" +
		"      |     ^~~~\n" +
		sharedHeader + ":4:9: note: expanded from macro 'MAKE'\n" +
		"    4 | #define MAKE(x) static_cast<int*>(x)\n" +
		"      |         ^\n" +
		filepath.Join(root, "src", "b.cc") + ":3:1: error: undeclared identifier 'foo' [clang-diagnostic-error]\n"
	tu2Out := "include/shared.h:12:5: warning: use auto [modernize-use-auto]\n" +
		"   12 |     int* p = static_cast<int*>(x);\n" +
		"      |     ^~~~\n" +
		"include/shared.h:4:9: note: expanded from macro 'MAKE'\n" +
		"    4 | #define MAKE(x) static_cast<int*>(x)\n" +
		"      |         ^\n" +
		filepath.Join(root, "src", "a.cc") + ":8:2: warning: unused variable 'v' [clang-diagnostic-unused-variable]\n"

	all := append(parseClangTidyOutput(root, tu1Out), parseClangTidyOutput(root, tu2Out)...)
	deduped := deduplicateDiagnostics(all)
	if len(deduped) != 3 {
		t.Fatalf("len(deduped) = %d, want 3: %+v", len(deduped), deduped)
	}
	if deduped[0].File != sharedHeader || deduped[0].Line != 12 || deduped[0].Check != "modernize-use-auto" || len(deduped[0].Notes) != 1 {
		t.Fatalf("deduped[0] = %+v", deduped[0])
	}
	if deduped[1].File != filepath.Join(root, "src", "a.cc") || deduped[2].File != filepath.Join(root, "src", "b.cc") {
		t.Fatalf("unexpected sort order: %+v", deduped)
	}
}

func setupForeignLintProject(t *testing.T) (root, buildDir string) {
	t.Helper()
	root = initGitRepo(t)
	buildDir = filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcA := filepath.Join(root, "src", "a.cc")
	srcB := filepath.Join(root, "src", "b.cc")
	header := filepath.Join(root, "include", "shared.h")
	for path, content := range map[string]string{
		filepath.Join(buildDir, "CMakeCache.txt"): "CMAKE_GENERATOR:INTERNAL=Ninja\n",
		header: "#pragma once\nint h();\n",
		srcA:   "#include \"shared.h\"\nint a() { return h(); }\n",
		srcB:   "#include \"shared.h\"\nint b() { return h(); }\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cdb := []map[string]string{
		{"directory": buildDir, "file": srcA, "command": "clang++ -c " + srcA},
		{"directory": buildDir, "file": srcB, "command": "clang++ -c " + srcB},
	}
	cdbBytes, err := json.Marshal(cdb)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "compile_commands.json"), cdbBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "include/shared.h", "src/a.cc", "src/b.cc")
	gitRun(t, root, "commit", "-m", "init")
	return root, buildDir
}

func TestLintDeduplicatesSharedHeaderJSONJobsAndExitCodes(t *testing.T) {
	toolDir := t.TempDir()
	fakeTidy := filepath.Join(toolDir, "clang-tidy")
	script := `#!/bin/sh
set -eu
werror=0
file=""
for arg in "$@"; do
  case "$arg" in
    -warnings-as-errors=*) werror=1 ;;
    *) file="$arg" ;;
  esac
done
if [ "${FAKE_TIDY_CRASH:-0}" = "1" ]; then
  echo "Error parsing .clang-tidy: invalid YAML" >&2
  exit 1
fi
sev="warning"
chk="modernize-use-auto"
rc=0
if [ "$werror" = "1" ]; then
  sev="error"
  chk="modernize-use-auto,-warnings-as-errors"
  rc=1
fi
printf "include/shared.h:2:1: %s: shared header issue [%s]\n" "$sev" "$chk"
printf "    2 | int h();\n"
printf "      | ^\n"
echo "1 warning generated." >&2
exit "$rc"
`
	if err := os.WriteFile(fakeTidy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, buildDir := setupForeignLintProject(t)
	t.Chdir(root)

	// Text mode deduplicates shared header warning across src/a.cc and src/b.cc
	var out, errBuf bytes.Buffer
	if code := Run([]string{"lint", "-b", buildDir, "-j", "2", "src"}, &out, &errBuf, "test"); code != 0 {
		t.Fatalf("lint exited %d, want 0; out=%q err=%q", code, out.String(), errBuf.String())
	}
	if got := strings.Count(out.String(), "shared header issue"); got != 1 {
		t.Fatalf("expected shared header diagnostic once, got %d:\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "Linted 2 file(s), 1 warning(s).") {
		t.Fatalf("unexpected lint summary:\n%s", out.String())
	}

	// -W --json reports 1 deduplicated error and exits 1 with empty stderr
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"lint", "-b", buildDir, "-W", "--json", "src"}, &out, &errBuf, "test"); code != 1 {
		t.Fatalf("lint -W --json exited %d, want 1; out=%q err=%q", code, out.String(), errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("expected empty stderr in --json mode, got %q", errBuf.String())
	}
	var rep lintJSONReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if rep.Files != 2 || rep.Errors != 1 || rep.Warnings != 0 || len(rep.Diagnostics) != 1 {
		t.Fatalf("unexpected json report: %+v", rep)
	}

	// Tool/config error exits 2
	t.Setenv("FAKE_TIDY_CRASH", "1")
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"lint", "-b", buildDir, "src/a.cc"}, &out, &errBuf, "test"); code != 2 {
		t.Fatalf("lint crash exited %d, want 2; out=%q err=%q", code, out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "invalid YAML") {
		t.Fatalf("expected stderr to include tool error, got %q", errBuf.String())
	}

	// Non-positive --jobs exits 2
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"lint", "-j", "0"}, &out, &errBuf, "test"); code != 2 {
		t.Fatalf("lint -j 0 exited %d, want 2", code)
	}
}

func TestLintParallelFixWithApplyReplacementsAndFallback(t *testing.T) {
	t.Run("parallel_export_fixes", func(t *testing.T) {
		toolDir := t.TempDir()
		applyLog := filepath.Join(t.TempDir(), "apply.log")

		fakeTidy := filepath.Join(toolDir, "clang-tidy")
		tidyScript := `#!/bin/sh
set -eu
export_file=""
saw_fix=0
for arg in "$@"; do
  case "$arg" in
    --export-fixes=*) export_file="${arg#--export-fixes=}" ;;
    --fix) saw_fix=1 ;;
  esac
done
if [ "$saw_fix" = "1" ]; then
  echo "unexpected --fix in parallel mode" >&2
  exit 1
fi
if [ -z "$export_file" ]; then
  echo "missing --export-fixes" >&2
  exit 1
fi
printf "MainSourceFile: test\nDiagnostics: []\n" > "$export_file"
`
		if err := os.WriteFile(fakeTidy, []byte(tidyScript), 0o755); err != nil {
			t.Fatal(err)
		}

		fakeApply := filepath.Join(toolDir, "clang-apply-replacements")
		applyScript := `#!/bin/sh
set -eu
dir=""
for arg in "$@"; do
  dir="$arg"
done
count=$(ls -1 "$dir"/*.yaml 2>/dev/null | wc -l | tr -d ' ')
printf "%s|%s\n" "$*" "$count" > "` + applyLog + `"
`
		if err := os.WriteFile(fakeApply, []byte(applyScript), 0o755); err != nil {
			t.Fatal(err)
		}

		t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		root, buildDir := setupForeignLintProject(t)
		t.Chdir(root)

		var out, errBuf bytes.Buffer
		if code := Run([]string{"lint", "-b", buildDir, "--fix", "-j", "2", "src"}, &out, &errBuf, "test"); code != 0 {
			t.Fatalf("lint --fix exited %d: out=%q err=%q", code, out.String(), errBuf.String())
		}
		logged, err := os.ReadFile(applyLog)
		if err != nil {
			t.Fatalf("expected clang-apply-replacements to run: %v", err)
		}
		if !strings.Contains(string(logged), "--ignore-insert-conflict") || !strings.HasSuffix(strings.TrimSpace(string(logged)), "|2") {
			t.Fatalf("unexpected apply invocation: %q", string(logged))
		}
	})

	t.Run("serial_fallback_without_apply_tool", func(t *testing.T) {
		toolDir := t.TempDir()
		fixCountFile := filepath.Join(t.TempDir(), "fix.log")
		fakeTidy := filepath.Join(toolDir, "clang-tidy")
		tidyScript := `#!/bin/sh
set -eu
saw_fix=0
for arg in "$@"; do
  case "$arg" in
    --fix) saw_fix=1 ;;
    --export-fixes=*) echo "unexpected --export-fixes in fallback mode" >&2; exit 1 ;;
  esac
done
if [ "$saw_fix" != "1" ]; then
  echo "expected --fix in fallback mode" >&2
  exit 1
fi
echo "ok" >> "` + fixCountFile + `"
`
		if err := os.WriteFile(fakeTidy, []byte(tidyScript), 0o755); err != nil {
			t.Fatal(err)
		}

		root, buildDir := setupForeignLintProject(t)
		t.Chdir(root)

		// Restrict PATH to only toolDir (with sh/git symlinks) so clang-apply-replacements is unavailable.
		for _, bin := range []string{"git", "sh"} {
			if p, err := exec.LookPath(bin); err == nil {
				_ = os.Symlink(p, filepath.Join(toolDir, bin))
			}
		}
		t.Setenv("PATH", toolDir)

		var out, errBuf bytes.Buffer
		if code := Run([]string{"lint", "-b", buildDir, "--fix", "-j", "2", "src"}, &out, &errBuf, "test"); code != 0 {
			t.Fatalf("lint --fix fallback exited %d: out=%q err=%q", code, out.String(), errBuf.String())
		}
		data, err := os.ReadFile(fixCountFile)
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 2 {
			t.Fatalf("expected 2 serial --fix runs, got %d (%q)", len(lines), string(data))
		}
	})
}
