package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/zhscn/clangup/internal/clangup/archive"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/filelock"
	"github.com/zhscn/clangup/internal/platform"
)

const receipt = ".clangup-tool.json"

type Installation struct {
	Name string `json:"name"`
	Pin
	Path string `json:"path"`
}

func Root() (string, error) {
	if dir := setting("CLANGUP_TOOLS_DIR", "CMK_TOOLS_DIR", ""); dir != "" {
		return filepath.Abs(dir)
	}
	root, err := toolchain.DataRoot()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(root, "tools"))
}

type location struct {
	root, relative, lock string
}

func installationPath(name, version string) (location, error) {
	if err := Validate(name, version); err != nil {
		return location{}, err
	}
	root, err := Root()
	if err != nil {
		return location{}, err
	}
	return location{
		root:     root,
		relative: filepath.Join(name, version, platform.Host()),
		lock:     filepath.Join(root, ".locks", name+"-"+version+"-"+platform.Host()+".lock"),
	}, nil
}

func (loc location) dir() string { return filepath.Join(loc.root, loc.relative) }

func executable(dir, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	valid := func(rel string) bool {
		info, err := root.Stat(rel)
		return err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Mode()&0o111 != 0
	}
	bin := "bin"
	if name == "cmake" {
		if !valid("bin/cmake") {
			bin = "CMake.app/Contents/bin"
		}
		if !valid(bin + "/ctest") {
			return "", fmt.Errorf("%s is missing executable %s/ctest", dir, bin)
		}
	}
	if !valid(bin + "/" + name) {
		return "", fmt.Errorf("%s is missing executable %s/%s", dir, bin, name)
	}
	return filepath.Join(dir, bin, name), nil
}

func readPin(dir, version string) (*Pin, error) {
	data, err := os.ReadFile(filepath.Join(dir, receipt))
	if os.IsNotExist(err) {
		// Earlier cmk installations recorded the verified digest only.
		data, err = os.ReadFile(filepath.Join(dir, ".cmk-ready"))
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		digest := strings.TrimSpace(string(data))
		if !digestPattern.MatchString(digest) {
			return nil, fmt.Errorf("invalid tool checksum in %s", dir)
		}
		return &Pin{Version: version, SHA256: digest}, nil
	}
	if err != nil {
		return nil, err
	}
	var pin Pin
	if json.Unmarshal(data, &pin) != nil || !pin.Matches(version) {
		return nil, fmt.Errorf("invalid tool receipt in %s", dir)
	}
	return &pin, nil
}

// Locate only inspects local state. A missing installation returns (nil, nil).
func Locate(name, version string) (*Installation, error) {
	loc, err := installationPath(name, version)
	if err != nil {
		return nil, err
	}
	return loc.locate(name, version)
}

func (loc location) locate(name, version string) (*Installation, error) {
	pin, err := readPin(loc.dir(), version)
	if err != nil || pin == nil {
		return nil, err
	}
	path, err := executable(loc.dir(), name)
	if err != nil {
		return nil, err
	}
	return &Installation{Name: name, Pin: *pin, Path: path}, nil
}

// Ensure installs a verified release or reuses the matching installation.
// A supplied lock pin is authoritative, including when the tool is cached.
func Ensure(name, version string, locked *Pin) (*Installation, error) {
	if locked != nil && !locked.Matches(version) {
		return nil, fmt.Errorf("invalid pin for %s@%s", name, version)
	}
	loc, err := installationPath(name, version)
	if err != nil {
		return nil, err
	}
	lock, _, err := filelock.Acquire(loc.lock, true)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	installed, err := loc.locate(name, version)
	if err != nil {
		return nil, err
	}
	if installed != nil && locked == nil && installed.URL != "" {
		return installed, nil
	}
	if locked == nil {
		resolved, err := Resolve(name, version)
		if err != nil {
			return nil, err
		}
		locked = &resolved
	}
	if installed != nil {
		if installed.SHA256 != locked.SHA256 {
			return nil, fmt.Errorf("installed %s@%s has SHA256 %s, expected %s", name, version, installed.SHA256, locked.SHA256)
		}
		installed.Pin = *locked
		return installed, nil
	}
	if err := stage(name, *locked, loc.dir()); err != nil {
		return nil, fmt.Errorf("installing %s@%s: %w", name, version, err)
	}
	return loc.locate(name, version)
}

func stage(name string, pin Pin, dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	file := filepath.Join(work, "download")
	if err := toolchain.NewClient().DownloadSHA256(pin.URL, file, pin.SHA256); err != nil {
		return err
	}
	prefix := filepath.Join(work, "prefix")
	if err := os.Mkdir(prefix, 0o755); err != nil {
		return err
	}
	switch name {
	case "cmk", "buck2":
		err = installBinary(file, prefix, name)
	case "cmake", "ninja":
		format := archive.Tool
		if name == "cmake" && !privateCMake.MatchString(pin.Version) {
			format = archive.Kitware
		}
		err = archive.Extract(file, prefix, format)
	}
	if err != nil {
		return err
	}
	if _, err := executable(prefix, name); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(prefix, receipt), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(pin); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(prefix, dir)
}

func installBinary(file, prefix, name string) error {
	bin := filepath.Join(prefix, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return err
	}
	out := filepath.Join(bin, name)
	if name == "cmk" {
		if err := os.Chmod(file, 0o755); err != nil {
			return err
		}
		return os.Rename(file, out)
	}
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	z, err := zstd.NewReader(in)
	if err != nil {
		return err
	}
	defer z.Close()
	dst, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	const limit = 2 << 30
	n, err := io.Copy(dst, io.LimitReader(z, limit+1))
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	if n == 0 || n > limit {
		return fmt.Errorf("invalid buck2 executable size %d", n)
	}
	return closeErr
}

// List enumerates only managed versions installed for this host.
func List() ([]Installation, error) {
	root, err := Root()
	if err != nil {
		return nil, err
	}
	result := []Installation{}
	for _, name := range []string{"buck2", "cmake", "cmk", "ninja"} {
		versions, err := os.ReadDir(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if !v.IsDir() || Validate(name, v.Name()) != nil {
				continue
			}
			installed, err := Locate(name, v.Name())
			if err != nil {
				return nil, err
			}
			if installed != nil {
				result = append(result, *installed)
			}
		}
	}
	return result, nil
}

// Uninstall removes just one managed host installation, even when a binary is missing.
func Uninstall(name, version string) error {
	loc, err := installationPath(name, version)
	if err != nil {
		return err
	}
	lock, _, err := filelock.Acquire(loc.lock, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	pin, err := readPin(loc.dir(), version)
	if err != nil {
		return err
	}
	if pin == nil {
		return fmt.Errorf("%s@%s is not installed", name, version)
	}
	root, err := os.OpenRoot(loc.root)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(loc.relative)
}
