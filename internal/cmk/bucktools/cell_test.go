package bucktools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalToolBundle(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("GIT_DIR", filepath.Join(cache, "unrelated.git"))
	config, err := cellConfig("cells")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "[cells]\n") {
		t.Fatal(string(raw))
	}
	dest := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dest
		cmd.Env = []string{"HOME=" + cache, "PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "--object-format=sha1")
	git("fetch", filepath.Join(filepath.Dir(config), "tools.bundle"), "refs/heads/tools")
	if !strings.Contains(string(raw), "commit_hash = "+git("rev-parse", "FETCH_HEAD")) {
		t.Fatal(string(raw))
	}
	for _, file := range []string{"check.bxl", "ide.bxl", "actions.bzl", "tools.bzl", "BUCK", "checks.py"} {
		data, err := scripts.ReadFile("bxl/" + file)
		if err != nil || git("show", "FETCH_HEAD:"+file) != string(data) {
			t.Fatal(file, err)
		}
	}
	t.Setenv("PATH", "")
	legacy, err := cellConfig("repositories")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(legacy); err != nil || !strings.HasPrefix(string(b), "[repositories]\n") {
		t.Fatal(err, string(b))
	}
}
