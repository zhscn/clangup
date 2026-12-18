package toolchain

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zhscn/clangup/internal/clangup/archive"
)

func InstallArchive(filename, destination string, replace bool, channel string) error {
	destinationExists := false
	if entries, err := os.ReadDir(destination); err == nil && len(entries) != 0 && !replace {
		return fmt.Errorf("installation prefix is not empty: %s", destination)
	} else if err == nil {
		destinationExists = true
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(parent, ".clangup-install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	if err := archive.Extract(filename, temporary, archive.Toolchain); err != nil {
		return err
	}
	cc, cxx := CompilerPaths(channel)
	for _, required := range []string{cc, cxx} {
		info, err := os.Stat(filepath.Join(temporary, required))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("artifact is missing %s", required)
		}
	}
	if replace {
		if err := os.RemoveAll(destination); err != nil {
			return err
		}
		destinationExists = false
	}
	if destinationExists {
		if err := os.Remove(destination); err != nil {
			return err
		}
	}
	return os.Rename(temporary, destination)
}
