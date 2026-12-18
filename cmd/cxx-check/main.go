// Command cxx-check runs Clang tools on prepared compilation databases.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zhscn/clangup/internal/cxxtools"
)

func main() {
	staged := flag.Bool("staged", false, "Select staged files")
	branch := flag.String("branch", "", "Select changes since the merge base with this ref")
	format := flag.Bool("format", false, "Check formatting instead of running clang-tidy")
	flag.Parse()
	if flag.NArg() == 0 || (*staged && *branch != "") {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(flag.Args(), *staged, *branch, *format); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(databases []string, staged bool, branch string, format bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	var selection []string
	if staged || branch != "" {
		selection, err = cxxtools.Changed(root, branch)
		if err != nil {
			return err
		}
	}
	for _, db := range databases {
		files, err := cxxtools.PreparedFiles(root, db, selection)
		if err != nil {
			return err
		}
		for _, f := range files {
			cmd := cxxtools.Tidy(root, "clang-tidy", filepath.Dir(db), f)
			if format {
				cmd = cxxtools.Format(root, "clang-format", f, "--dry-run", "--Werror")
			}
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			fmt.Fprintln(os.Stderr, cmd)
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
	}
	return nil
}
