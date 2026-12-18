package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineSources(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", root)
	upstream := filepath.Join(root, "upstream")
	if err := os.MkdirAll(upstream, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(upstream, "value"), "one\n")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = upstream
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", "value")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "initial")
	commit := git("rev-parse", "HEAD")
	if err := prepare(filepath.Join(root, "warm"), upstream, commit, "", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(upstream, upstream+"-removed"); err != nil {
		t.Fatal(err)
	}
	for _, val := range []string{"two", "three"} {
		file := filepath.Join(root, val+".diff")
		write(file, "--- a/value\n+++ b/value\n@@ -1 +1 @@\n-one\n+"+val+"\n")
		t.Run(val, func(t *testing.T) {
			t.Parallel()
			dest := filepath.Join(root, val)
			if err := prepare(dest, upstream, commit, "", true, []string{file}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dest, "value"))
			if err != nil || string(data) != val+"\n" {
				t.Fatal(err, string(data))
			}
		})
	}
}
func TestVerifiedDownload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", root)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("payload")))
	dest := filepath.Join(root, "out")
	check := func(want string) {
		err := prepare(dest, "https://invalid.invalid/source", "", digest, true, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	check("offline cache miss")
	if err := os.WriteFile(filepath.Join(root, "downloads", digest), []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	check("sha256 mismatch")
}
