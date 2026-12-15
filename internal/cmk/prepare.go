package cmk

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func cmdPrepare(paths []string, options variantOptions) error {
	if options.Jobs <= 0 {
		return fmt.Errorf("--jobs must be positive")
	}
	tree, err := resolveBuildTree(options, false)
	if err != nil {
		return err
	}
	if !fileExists(filepath.Join(tree.dir, "build.ninja")) {
		return fmt.Errorf("prepare requires a Ninja or Ninja Multi-Config build tree")
	}
	if !fileExists(filepath.Join(tree.dir, "compile_commands.json")) {
		return fmt.Errorf("prepare requires compile_commands.json in %s (configure with CMAKE_EXPORT_COMPILE_COMMANDS=ON)", tree.dir)
	}
	db, _, err := tree.toolingDatabase()
	if err != nil {
		return err
	}
	var selected []string
	if len(paths) != 0 {
		files, err := compileDBFiles(db)
		if err != nil {
			return err
		}
		for _, path := range paths {
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			if _, ok := slices.BinarySearch(files, abs); !ok {
				return fmt.Errorf("no compile command for %s in %s", path, db)
			}
			selected = append(selected, abs)
		}
	}
	if options.Verbose {
		fmt.Fprintln(os.Stderr, "Compilation database:", filepath.Join(db, "compile_commands.json"))
	}
	return tree.prepareDependencies(db, selected, options.Jobs, options.Verbose)
}

func (t *buildTree) prepareDependencies(db string, files []string, jobs int, verbose bool) error {
	if err := t.prepareRustDeps(jobs, verbose); err != nil {
		return err
	}
	return t.prepareModuleDeps(db, files, jobs, verbose)
}

// prepareRustDeps refreshes generated Rust headers before tools read the compilation database.
func (t *buildTree) prepareRustDeps(jobs int, verbose bool) error {
	if t.foreign {
		return nil
	}
	rustTargets := map[string]bool{}
	for name, crate := range t.p.Cfg.Rust {
		if crate.CxxBridge || len(crate.Headers) != 0 {
			rustTargets[rustCargoTargetName(rustCMakeName(name, crate))] = true
		}
	}
	if len(rustTargets) == 0 {
		return nil
	}
	targets, err := t.collectTargets()
	if err != nil {
		return err
	}
	var generators []string
	for _, target := range targets {
		if target.Type == "UTILITY" && rustTargets[target.Name] {
			generators = append(generators, target.Name)
		}
	}
	if len(generators) == 0 {
		return nil
	}
	return t.build(jobs, generators, false, verbose, nil)
}
