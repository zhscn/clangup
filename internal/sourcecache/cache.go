// Package sourcecache shares verified upstream inputs across build systems.
// Each consumer prepares a separate working directory before applying patches.
package sourcecache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/zhscn/clangup/internal/filelock"
)

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")

func Root() string {
	if d := os.Getenv("CMK_CACHE_DIR"); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return d
	}
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "cmk")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".cmk-cache"
	}
	return filepath.Join(home, ".cache", "cmk")
}

func Download(url, want string, offline bool) (path, sha string, err error) {
	dir := filepath.Join(Root(), "downloads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	if want != "" {
		if !digestPattern.MatchString(want) {
			return "", "", fmt.Errorf("invalid archive digest %q", want)
		}
		dest := filepath.Join(dir, want)
		if f, err := os.Open(dest); err == nil {
			hash := sha256.New()
			_, err = io.Copy(hash, f)
			f.Close()
			if err != nil {
				return "", "", err
			}
			if hex.EncodeToString(hash.Sum(nil)) != want {
				return "", "", fmt.Errorf("sha256 mismatch in cached %s", dest)
			}
			return dest, want, nil
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
	}
	if offline {
		return "", "", fmt.Errorf("offline cache miss for %s", want)
	}
	fmt.Fprintf(os.Stderr, "source: downloading %s\n", url)
	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(dir, ".partial-*")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(tmp.Name())
	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, digest), resp.Body); err != nil {
		tmp.Close()
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	sha = hex.EncodeToString(digest.Sum(nil))
	if want != "" && sha != want {
		return "", "", fmt.Errorf("sha256 mismatch for %s\n  expected %s\n  got      %s", url, want, sha)
	}
	dest := filepath.Join(dir, sha)
	return dest, sha, os.Rename(tmp.Name(), dest)
}

// fetchCommit produces a shallow checkout of exactly commit. It first
// tries fetching the commit directly (works on GitHub), falling back to
// a shallow branch/tag clone verified against the pinned commit.
func fetchCommit(dir, url, ref, commit string) error {
	fmt.Fprintf(os.Stderr, "source: cloning %s@%s (%s)\n", url, ref, commit[:12])
	run := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	if run("init", "-q", dir) == nil &&
		run("-C", dir, "fetch", "-q", "--depth", "1", url, commit) == nil &&
		run("-C", dir, "checkout", "-q", "--detach", "FETCH_HEAD") == nil {
		return verifyCommit(dir, commit)
	}
	// fallback: shallow clone of the ref, then verify
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := run("clone", "-q", "--depth", "1", "--branch", ref, url, dir); err != nil {
		return fmt.Errorf("git clone %s@%s failed", url, ref)
	}
	return verifyCommit(dir, commit)
}

func verifyCommit(dir, commit string) error {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) != commit {
		return fmt.Errorf("Git checkout differs from pinned commit %s", commit)
	}
	return nil
}

func Checkout(dest, url, ref, commit string, offline bool) error {
	if !commitPattern.MatchString(commit) {
		return fmt.Errorf("expected full Git commit, got %q", commit)
	}
	root := filepath.Join(Root(), "git")
	path := filepath.Join(root, commit)
	lock, _, err := filelock.Acquire(path+".lock", true)
	if err != nil {
		return err
	}
	defer lock.Close()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if offline {
			return fmt.Errorf("offline cache miss for %s", commit)
		}
		tmp, err := os.MkdirTemp(root, ".partial-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if err := fetchCommit(tmp, url, ref, commit); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	if err := verifyCommit(path, commit); err != nil {
		return err
	}
	// Use the local Git transport to avoid hard links to mutable working trees.
	cmd := exec.Command("git", "clone", "-q", "--no-local", "--", path, dest)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("materializing %s: %w: %s", commit, err, out)
	}
	return verifyCommit(dest, commit)
}
