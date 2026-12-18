package cxxtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPreparedSelection(t *testing.T) {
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
	db := filepath.Join(root, "compile_commands.json")
	data, err := json.Marshal([]map[string]string{{"directory": root, "file": file}, {"directory": root, "file": "generated.cc"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, data, 0644); err != nil {
		t.Fatal(err)
	}
	check := func(branch string, want ...string) {
		t.Helper()
		sel, err := Changed(root, branch)
		if err != nil {
			t.Fatal(err)
		}
		files, err := PreparedFiles(root, db, sel)
		if err != nil || !slices.Equal(files, want) {
			t.Fatal(files, err)
		}
	}
	check("", filepath.Join(root, file))
	git("commit", "-qm", "add")
	check("")
	check("HEAD^", filepath.Join(root, file))
	if files, err := PreparedFiles(root, db, nil); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
}
