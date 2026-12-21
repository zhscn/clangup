// Package sourcefiles selects C++ inputs from paths or Git changes.
package sourcefiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type Scope struct {
	Commit, Branch        string
	All, Staged, Unstaged bool
}

func (s Scope) HasAny() bool {
	return s.All || s.Staged || s.Unstaged || s.Commit != "" || s.Branch != ""
}

var cppSourceExts = map[string]bool{
	".c":   true,
	".c++": true,
	".cc":  true,
	".cpp": true,
	".cxx": true,
}

var cppModuleExts = map[string]bool{
	".ccm":  true,
	".cppm": true,
	".c++m": true,
	".cxxm": true,
	".ixx":  true,
	".mxx":  true,
	".mpp":  true,
}

var cppHeaderExts = map[string]bool{
	".h":   true,
	".h++": true,
	".hh":  true,
	".hpp": true,
	".hxx": true,
}

func IsHeader(path string) bool { return cppHeaderExts[filepath.Ext(path)] }

func IsCppFile(path string) bool {
	ext := filepath.Ext(path)
	if cppSourceExts[ext] || cppModuleExts[ext] {
		return true
	}
	return cppHeaderExts[ext]
}

// Git diff otherwise reports paths relative to the repository root even
// when the selected workspace is a subdirectory.
func diff(root string, args ...string) ([]string, error) {
	flags := append([]string{"diff", "--relative", "--name-only", "-z"}, args...)
	return gitList(root, append(flags, "--", ".")...)
}

func gitList(root string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// isBuildTreeDir reports whether dir looks like a CMake/Ninja build tree.
func isBuildTreeDir(dir string) bool {
	for _, marker := range []string{"CMakeCache.txt", "build.ninja"} {
		if info, err := os.Stat(filepath.Join(dir, marker)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func isIgnoredRel(rel string, patterns []string, isDir bool) bool {
	if len(patterns) == 0 || rel == "" || rel == "." {
		return false
	}
	slash := filepath.ToSlash(rel)
	if ignored(slash, patterns) {
		return true
	}
	if isDir && ignored(slash+"/", patterns) {
		return true
	}
	return false
}

// walkCppDir recursively finds C/C++ files under dir, skipping hidden
// directories, CMake/Ninja build trees, and configured ignore globs.
func walkCppDir(root, dir string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == dir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if isBuildTreeDir(path) {
				if verbose && out != nil {
					fmt.Fprintln(out, "Skipping (build tree):", path)
				}
				return filepath.SkipDir
			}
			if root != "" {
				if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					if isIgnoredRel(rel, ignore, true) {
						if verbose && out != nil {
							fmt.Fprintln(out, "Skipping (ignored):", filepath.ToSlash(rel))
						}
						return filepath.SkipDir
					}
				}
			}
			return nil
		}
		if !IsCppFile(path) {
			return nil
		}
		if root != "" {
			if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				if isIgnoredRel(rel, ignore, false) {
					if verbose && out != nil {
						fmt.Fprintln(out, "Skipping (ignored):", filepath.ToSlash(rel))
					}
					return nil
				}
			}
		}
		files = append(files, filepath.Clean(path))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// ResolvePaths resolves file and directory arguments into deduplicated
// absolute paths. Explicit files preserve order (regardless of extension);
// directories are walked recursively for C/C++ files while skipping hidden
// directories, CMake/Ninja build trees, and ignore patterns.
func ResolvePaths(root string, paths []string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	seen := map[string]bool{}
	resolved := make([]string, 0, len(paths))
	add := func(abs string) {
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			resolved = append(resolved, abs)
		}
	}
	for _, raw := range paths {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("file not found: %s", abs)
		}
		if info.IsDir() {
			found, err := walkCppDir(root, abs, ignore, verbose, out)
			if err != nil {
				return nil, err
			}
			for _, f := range found {
				add(f)
			}
			continue
		}
		add(abs)
	}
	return resolved, nil
}

func verifyGitRef(root, ref string) bool {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return cmd.Run() == nil
}

func resolveBranchBase(root, requested string) (string, error) {
	if requested != "" && requested != "auto" {
		if !verifyGitRef(root, requested) {
			return "", fmt.Errorf("branch base %q is not a valid git ref", requested)
		}
		return requested, nil
	}
	for _, candidate := range []string{"origin/main", "main"} {
		if verifyGitRef(root, candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("cannot resolve branch base; pass --branch=<ref>")
}

func filterScopedFiles(root string, candidates []string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	seen := map[string]bool{}
	var files []string
	for _, candidate := range candidates {

		if candidate == "" {
			continue
		}
		abs := candidate
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, candidate)
		}
		abs = filepath.Clean(abs)
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if verbose && out != nil {
				fmt.Fprintln(out, "Skipping (outside project):", candidate)
			}
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			continue
		}
		rel = filepath.ToSlash(rel)
		if ignored(rel, ignore) || !IsCppFile(rel) {
			continue
		}
		files = append(files, abs)
	}
	sort.Strings(files)
	return files, nil
}

func Select(root string, scope Scope, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	var candidates []string
	var err error
	switch {
	case scope.Commit != "":
		if !verifyGitRef(root, scope.Commit) {
			return nil, fmt.Errorf("commit %q is not a valid git ref", scope.Commit)
		}
		candidates, err = diff(root, "--diff-filter=AM", scope.Commit+"^!")
	case scope.Branch != "":
		base, baseErr := resolveBranchBase(root, scope.Branch)
		if baseErr != nil {
			return nil, baseErr
		}
		candidates, err = diff(root, "--diff-filter=AM", base+"...HEAD")
	case scope.All:
		candidates, err = gitList(root, "ls-files", "-z", "--", ".")
		if err != nil && exec.Command("git", "-C", root, "rev-parse", "--show-toplevel").Run() != nil {
			return walkCppDir(root, root, ignore, verbose, out)
		}
	case scope.Staged:
		candidates, err = diff(root, "--cached")
	case scope.Unstaged:
		candidates, err = diff(root)
	default:
		candidates, err = diff(root, "HEAD")
		if err != nil && !verifyGitRef(root, "HEAD") {
			candidates, err = diff(root, "--cached")
		}
	}
	if err != nil {
		return nil, err
	}
	if verbose && out != nil {
		fmt.Fprintf(out, "Found %d candidate file(s).\n", len(candidates))
	}
	return filterScopedFiles(root, candidates, ignore, verbose, out)
}
