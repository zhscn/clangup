// Package cxxtools selects sources and runs Clang tools in a workspace.
package cxxtools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func Command(root, exe string, args ...string) *exec.Cmd {
	cmd := exec.Command(exe, args...)
	cmd.Dir = root
	return cmd
}
func GitList(root string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	var files []string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

func VerifyGitRef(root, ref string) bool {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return cmd.Run() == nil
}

func ResolveBranchBase(root, requested string) (string, error) {
	if requested != "" && requested != "auto" {
		if !VerifyGitRef(root, requested) {
			return "", fmt.Errorf("branch base %q is not a valid git ref", requested)
		}
		return requested, nil
	}
	for _, candidate := range []string{"origin/main", "main"} {
		if VerifyGitRef(root, candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("cannot resolve branch base; pass --branch=<ref>")
}

// DatabaseFiles returns unique absolute paths for the selected commands.
func DatabaseFiles(data []byte) ([]string, error) {
	var entries []struct {
		Directory string `json:"directory"`
		File      string `json:"file"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []string
	for _, e := range entries {
		f := e.File
		if !filepath.IsAbs(f) {
			f = filepath.Join(e.Directory, f)
		}
		f = filepath.Clean(f)
		if !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}
