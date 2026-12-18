package cxxtools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Changed returns workspace-relative paths for a staged or branch diff.
func Changed(root, branch string) ([]string, error) {
	if branch == "" {
		return GitList(root, "diff", "--name-only", "--diff-filter=ACMRT", "--cached")
	}

	base, err := ResolveBranchBase(root, branch)
	if err != nil {
		return nil, err
	}
	rev := base + "...HEAD"
	return GitList(root, "diff", "--name-only", "--diff-filter=AM", rev)
}

func Format(root, exe, file string, options ...string) *exec.Cmd {
	return Command(root, exe, append(options, file)...)
}
func Tidy(root, exe, dir, file string, options ...string) *exec.Cmd {
	args := append([]string{"-p", dir}, options...)
	return Command(root, exe, append(args, file)...)
}

// PreparedFiles intersects Git selection with a materialized compilation
// database. A nil selection includes generated files. An empty diff selects none.
func PreparedFiles(root, database string, selected []string) ([]string, error) {
	if filepath.Base(database) != "compile_commands.json" {
		return nil, fmt.Errorf("expected compile_commands.json, got %s", database)
	}
	data, err := os.ReadFile(database)
	if err != nil {
		return nil, err
	}
	files, err := DatabaseFiles(data)
	if err != nil || selected == nil {
		return files, err
	}
	wanted := map[string]bool{}
	for _, f := range selected {
		wanted[filepath.Join(root, f)] = true
	}
	result := files[:0]
	for _, f := range files {
		if wanted[f] {
			result = append(result, f)
		}
	}
	return result, nil
}
