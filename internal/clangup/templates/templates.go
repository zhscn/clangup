// Package templates installs the platform-independent cmk project starters.
package templates

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/zhscn/clangup/internal/clangup/archive"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/filelock"
)

const baseURL = "https://dl.clangup.dev/templates/v1/"
const defaultTTL = 24 * time.Hour

type index struct {
	SHA256 string `json:"sha256"`
	Commit string `json:"commit"`
}

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Ensure returns a complete template tree. The override points at an editable
// checkout and bypasses both the network and the shared installation.
func Ensure(stderr io.Writer) (string, error) {
	if dir := os.Getenv("CMK_TEMPLATE_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := toolchain.DataRoot()
	if err != nil {
		return "", err
	}
	client := toolchain.NewClient()
	client.HTTP.Timeout = 10 * time.Second
	root, err := ensure(client, baseURL, filepath.Join(home, "templates", "v1"), stderr)
	if err != nil {
		return "", fmt.Errorf("loading project templates: %w", err)
	}
	return root, nil
}

func ensure(client *toolchain.Client, base, dir string, stderr io.Writer) (string, error) {
	ttl := defaultTTL
	if value := os.Getenv("CMK_TEMPLATE_TTL"); value != "" {
		duration, err := time.ParseDuration(value)
		if err != nil || duration < 0 {
			return "", fmt.Errorf("invalid CMK_TEMPLATE_TTL %q, expected a non-negative duration such as 30m, 24h or 0", value)
		}
		ttl = duration
	}
	lock, _, err := filelock.Acquire(filepath.Join(dir, ".lock"), true)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	path := filepath.Join(dir, "latest.json")
	cached, fresh := readIndex(path, ttl)
	if fresh {
		return install(client, base, dir, cached.SHA256)
	}

	fallback := func(cause error) (string, error) {
		if cached.SHA256 != "" {
			previous := filepath.Join(dir, cached.SHA256)
			if check(previous) == nil {
				fmt.Fprintf(stderr, "cmk: warning: could not refresh templates, using cached templates: %v\n", cause)
				return previous, nil
			}
		}
		return "", cause
	}
	var next index
	if err := client.JSON(base+"latest.json", &next); err != nil {
		return fallback(err)
	}
	if !digestPattern.MatchString(next.SHA256) {
		return "", fmt.Errorf("invalid SHA-256 in template index")
	}
	root, err := install(client, base, dir, next.SHA256)
	if err != nil {
		var network net.Error
		if errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, toolchain.ErrUnavailable) {
			return fallback(err)
		}
		return "", err
	}
	// Advance the freshness timestamp only after the referenced tree is usable.
	data, err := json.Marshal(next)
	if err != nil {
		return "", err
	}
	if err := toolchain.WriteFileAtomic(path, append(data, '\n')); err != nil {
		return "", err
	}
	return root, nil
}

func readIndex(path string, ttl time.Duration) (index, bool) {
	data, err := os.ReadFile(path)
	var cached index
	if err != nil || json.Unmarshal(data, &cached) != nil || !digestPattern.MatchString(cached.SHA256) {
		return index{}, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return cached, false
	}
	age := time.Since(info.ModTime())
	return cached, age >= 0 && age < ttl
}

func install(client *toolchain.Client, base, dir, digest string) (string, error) {
	root := filepath.Join(dir, digest)
	if check(root) == nil {
		return root, nil
	}
	tmp, err := os.MkdirTemp(dir, ".install-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "templates.tar.zst")
	if err := client.DownloadSHA256(base+digest+".tar.zst", file, digest); err != nil {
		return "", err
	}
	tree := filepath.Join(tmp, "tree")
	if err := os.Mkdir(tree, 0755); err != nil {
		return "", err
	}
	if err := archive.Extract(file, tree, archive.Templates); err != nil {
		return "", err
	}
	if err := check(tree); err != nil {
		return "", fmt.Errorf("incomplete template archive: %w", err)
	}
	// Move a damaged installation aside only after verifying its replacement.
	if err := os.Rename(root, filepath.Join(tmp, "old")); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(tree, root); err != nil {
		return "", err
	}
	return root, nil
}

func check(root string) error {
	for _, file := range []string{
		"cmake/common/.gitignore", "cmake/default/CMakeLists.txt", "cmake/modules/CMakeLists.txt",
		"buck2/common/buck2", "buck2/clang/buck/toolchains/BUCK", "buck2/gcc/buck/toolchains/BUCK",
	} {
		info, err := os.Lstat(filepath.Join(root, file))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", file)
		}
	}
	return nil
}
