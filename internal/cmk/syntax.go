package cmk

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"

	"github.com/zhscn/clangup/internal/cmk/sourcefiles"
)

// Select from the configured database so directory scopes include only TUs
// owned by the build, including generated inputs that may not exist yet.
func syntaxFiles(db string, paths []string) ([]string, error) {
	files, err := compileDBFiles(db)
	if err != nil {
		return nil, err
	}
	scopes := make([]string, len(paths))
	for i, path := range paths {
		scopes[i], err = filepath.Abs(path)
		if err != nil {
			return nil, err
		}
	}
	matched := make([]bool, len(scopes))
	var selected []string
	for _, file := range files {
		if !sourcefiles.IsCppFile(file) || sourcefiles.IsHeader(file) {
			continue
		}
		include := len(scopes) == 0
		for i, base := range scopes {
			if pathWithinDir(file, base) {
				matched[i], include = true, true
			}
		}
		if include {
			selected = append(selected, file)
		}
	}
	for i, ok := range matched {
		if !ok {
			return nil, fmt.Errorf("no C/C++ compile commands for %s", paths[i])
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no C/C++ translation units in %s", db)
	}
	return selected, nil
}

func (t *buildTree) clangCheck() (string, error) {
	if selector := t.p.toolchainSelector(); selector == "" || selector == "system" {
		// A foreign tree can use a different LLVM release from PATH.
		cache, _ := readCMakeCache(filepath.Join(t.dir, "CMakeCache.txt"))
		if cxx := cache["CMAKE_CXX_COMPILER"]; filepath.IsAbs(cxx) {
			if path, err := exec.LookPath(filepath.Join(filepath.Dir(cxx), "clang-check")); err == nil {
				return path, nil
			}
		}
	}
	return t.p.tool("clang-check")
}

func cmdSyntax(paths []string, options variantOptions, log io.Writer) error {
	if options.Jobs <= 0 {
		return fmt.Errorf("--jobs must be positive")
	}
	tree, err := resolveBuildTree(options, false)
	if err != nil {
		return err
	}
	tool, err := tree.clangCheck()
	if err != nil {
		return err
	}
	db, _, err := tree.ensureToolingDatabase(log)
	if err != nil {
		return err
	}
	files, err := syntaxFiles(db, paths)
	if err != nil {
		return err
	}
	if err := tree.prepareDependencies(db, files, options.Jobs, options.Verbose); err != nil {
		return err
	}
	results, errs := runParallel(files, options.Jobs, func(file string) ([]byte, error) {
		cmd := exec.Command(tool, "-p", db, file)
		cmd.Dir = tree.p.Root
		return cmd.CombinedOutput()
	})
	failed := false
	for i, output := range results {
		if options.Verbose {
			fmt.Fprintln(log, "+", shellQuote([]string{tool, "-p", db, files[i]}))
		}
		if _, err := log.Write(output); err != nil {
			return err
		}
		if err := errs[i]; err != nil {
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 1 || len(output) == 0 {
				return fmt.Errorf("clang-check failed for %s: %w", files[i], err)
			}
			failed = true
		}
	}
	if failed {
		return &exitCodeError{code: 1, silent: true}
	}
	return nil
}
