package cxxtools

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestChangedPaths(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := Command(root, "git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-qm", "base")
	file := "模块 file.cc"
	if err := os.WriteFile(filepath.Join(root, file), nil, 0644); err != nil {
		t.Fatal(err)
	}
	git("add", file)
	check := func(branch string, want ...string) {
		t.Helper()
		files, err := Changed(root, branch)
		if err != nil || !slices.Equal(files, want) {
			t.Fatal(files, err)
		}
	}
	check("", file)
	git("commit", "-qm", "add")
	check("")
	check("HEAD^", file)
}
