package cxxtools

import (
	"os/exec"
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
