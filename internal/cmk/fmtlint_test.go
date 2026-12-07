package cmk

import (
	"bytes"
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

	p := &Project{Root: root, Cfg: &Config{Lint: LintCfg{Ignore: []string{"generated/**"}}}}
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
	script := filepath.Join(dir, "fake-clang-format")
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
file="$1"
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
	cmkYAML := "version: 1\nformat:\n  command: " + fakeFmt + "\n  ignore:\n    - vendor/**\n"
	for rel, content := range map[string]string{
		"cmk.yaml":         cmkYAML,
		"src/base.cc":      "int ok = 1;\n",
		"vendor/third.cc":  "// UNFORMATTED\n",
		"build/build.ninja": "rule cc\n",
		"build/gen.cc":     "// UNFORMATTED\n",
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

	// Non-positive --jobs rejected
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fmt", "-j", "0"}, &out, &errBuf, "test"); code == 0 {
		t.Fatal("expected fmt -j 0 to fail")
	}
}
