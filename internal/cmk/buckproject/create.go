// Package buckproject installs cmk's Buck2 starter and a separate rules_cppm cell.
package buckproject

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed template template/.buckconfig template/.gitignore template/.clang-format template/.clang-tidy gcc
var files embed.FS

// Create publishes a complete workspace only after all inputs have been copied.
func Create(dest, checkout string, gcc bool) error {
	rules := filepath.Join(checkout, "rules")
	if info, err := os.Lstat(rules); err != nil || !info.IsDir() {
		return fmt.Errorf("expected a rules_cppm rules/ directory (v0.4.0 or newer)")
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".cmk-buck-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	work := filepath.Join(tmp, "project")
	starter, err := fs.Sub(files, "template")
	if err != nil {
		return err
	}
	if err := os.CopyFS(work, starter); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(work, "buck2"), 0755); err != nil {
		return err
	}
	if gcc {
		overlay, err := fs.Sub(files, "gcc")
		if err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(work, "buck/toolchains/BUCK")); err != nil {
			return err
		}
		if err := os.CopyFS(work, overlay); err != nil {
			return err
		}
	}
	if err := os.CopyFS(filepath.Join(work, "buck/rules_cppm"), os.DirFS(rules)); err != nil {
		return err
	}
	return os.Rename(work, dest)
}
