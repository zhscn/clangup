// Package bucktools runs the embedded developer tools in a command-scoped Buck2 cell.
package bucktools

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed bxl/*.bxl bxl/*.bzl bxl/BUCK bxl/checks.py
var scripts embed.FS

// Git external cells need a commit even for local sources. A deterministic
// import gives identical tools the same identity across workspaces and builds.
func snapshot() ([]byte, error) {
	files, err := scripts.ReadDir("bxl")
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("commit refs/heads/tools\ncommitter cmk <cmk@localhost> 1000000000 +0000\ndata 3\nbxl\n")
	for _, f := range files {
		data, err := scripts.ReadFile("bxl/" + f.Name())
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "M 100644 inline %s\ndata %d\n", f.Name(), len(data))
		b.Write(data)
		b.WriteByte('\n')
	}
	b.WriteString("\ndone\n")
	return b.Bytes(), nil
}

func makeBundle(dir string, data []byte) (string, error) {
	repo := filepath.Join(dir, "repo")
	git := func(input []byte, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		// A caller running in a Git hook may have a different repository selected.
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GIT_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("creating Buck2 tool bundle: %w: %s", err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err := git(nil, "init", "--bare", "--quiet", "--template=", "--object-format=sha1", repo); err != nil {
		return "", err
	}
	if _, err := git(data, "--git-dir", repo, "fast-import", "--quiet"); err != nil {
		return "", err
	}
	bundle := filepath.Join(dir, "tools.bundle")
	if _, err := git(nil, "--git-dir", repo, "bundle", "create", bundle, "refs/heads/tools"); err != nil {
		return "", err
	}
	return git(nil, "--git-dir", repo, "rev-parse", "refs/heads/tools")
}

func cellConfig(section string) (string, error) {
	data, err := snapshot()
	if err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	parent := filepath.Join(cache, "cmk", "bxl")
	if strings.ContainsAny(parent, "\r\n") {
		return "", fmt.Errorf("invalid cache path %q", parent)
	}
	dir := filepath.Join(parent, fmt.Sprintf("%x", sha256.Sum256(data)))
	config := filepath.Join(dir, section+".ini")
	if _, err := os.Stat(config); err == nil {
		return config, nil
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	commit, err := makeBundle(tmp, data)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(filepath.Join(tmp, "repo")); err != nil {
		return "", err
	}
	for _, name := range []string{"cells", "repositories"} {
		body := fmt.Sprintf("[%s]\ncmk_bxl = .cmk_bxl\n[external_cells]\ncmk_bxl = git\n[external_cell_cmk_bxl]\ngit_origin = %s\ncommit_hash = %s\n", name, filepath.Join(dir, "tools.bundle"), commit)
		if err := os.WriteFile(filepath.Join(tmp, name+".ini"), []byte(body), 0600); err != nil {
			return "", err
		}
	}
	// Publish both files together. A concurrent invocation can win the rename.
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(config); statErr != nil {
			return "", err
		}
	}
	return config, nil
}
