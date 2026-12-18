package clangup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildInputs(t *testing.T) {
	makeInput := func(content string) BuildInputs {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "bin"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "bin/clang"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		return buildInputs(root, "x86_64-unknown-linux-gnu", "23.1.8", "archive")
	}
	a, b, c := makeInput("1"), makeInput("1"), makeInput("2")
	if a.identity() != b.identity() || a.identity() == c.identity() || len(a.HostInputs) == 0 {
		t.Fatal(a, b, c)
	}
}
