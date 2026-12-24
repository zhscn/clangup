// Package project assembles projects from the cmk template layers.
package project

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Stage beside the destination so failed copies never leave a partial project.
func create(dest, base, preset string, finish func(string) error) error {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".cmk-new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	work := filepath.Join(tmp, "project")
	for _, layer := range []string{"common", preset} {
		if err := os.CopyFS(work, os.DirFS(filepath.Join(base, layer))); err != nil {
			return fmt.Errorf("copying %s template: %w", layer, err)
		}
	}
	if err := finish(work); err != nil {
		return err
	}
	return os.Rename(work, dest)
}

// A checkout shares module sources across backends. Published v1 archives
// already include them in the backend layers consumed by released clients.
func copyModuleSources(work, root string) error {
	common := filepath.Join(root, "common")
	if _, err := os.Stat(common); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.CopyFS(work, os.DirFS(common))
}

type BuckRules struct {
	Checkout string
	Tag      string
	Commit   string
}

func Buck(dest, root string, source BuckRules, gcc bool) error {
	rules := filepath.Join(source.Checkout, "rules")
	if info, err := os.Lstat(rules); err != nil || !info.IsDir() {
		return fmt.Errorf("expected a rules_cppm rules/ directory (v0.5.0 or newer)")
	}
	preset := "clang"
	if gcc {
		preset = "gcc"
	}
	return create(dest, filepath.Join(root, "buck2"), preset, func(work string) error {
		if err := copyModuleSources(work, root); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(work, "buck2"), 0755); err != nil {
			return err
		}
		cell := filepath.Join(work, "buck/rules_cppm")
		if source.Tag != "" {
			if err := os.MkdirAll(cell, 0755); err != nil {
				return err
			}
			version := source.Tag + "\n" + source.Commit + "\n"
			if err := os.WriteFile(filepath.Join(cell, "VERSION"), []byte(version), 0644); err != nil {
				return err
			}
		}
		return os.CopyFS(cell, os.DirFS(rules))
	})
}

func CMake(dest, root, name, module, config string, helper []byte) error {
	preset := "default"
	if module != "" {
		preset = "modules"
	}
	return create(dest, filepath.Join(root, "cmake"), preset, func(work string) error {
		replace := strings.NewReplacer("{name}", name, "{mod}", module)
		err := filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path == filepath.Join(work, "vendor") {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("invalid template file %s", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rendered := replace.Replace(string(data))
			if rendered == string(data) {
				return nil
			}
			return os.WriteFile(path, []byte(rendered), 0644)
		})
		if err != nil {
			return err
		}
		if module != "" {
			if err := copyModuleSources(work, root); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(work, "cmake"), 0755); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(work, "cmake/CmkModules.cmake"), helper, 0644); err != nil {
				return err
			}
		}
		return os.WriteFile(filepath.Join(work, "cmk.yaml"), []byte(config), 0644)
	})
}
