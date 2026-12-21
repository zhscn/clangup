package cmk

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zhscn/clangup/internal/cmk/bucktools"
)

func buckLabel(arg string) bool {
	cell, target, ok := strings.Cut(arg, "//")
	if !ok || strings.Contains(cell, "/") || cell == "." || cell == ".." {
		return false
	}
	// A repeated separator in an existing relative path is legal on Unix.
	if cell != "" && !strings.Contains(target, ":") && !strings.HasSuffix(target, "...") {
		if _, err := os.Stat(arg); err == nil {
			return false
		}
	}
	return true
}

// Explicit labels can address the enclosing Buck2 workspace even from a
// nested CMake project. Implicit discovery stops at the first project.
func findBuckRoot(explicit bool) (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if !explicit && (fileExists(filepath.Join(dir, configFileName)) || fileExists(filepath.Join(dir, "CMakeCache.txt"))) {
			return "", nil
		}
		if fileExists(filepath.Join(dir, ".buckconfig")) {
			return filepath.EvalSymlinks(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if explicit {
		return "", fmt.Errorf("no Buck2 workspace (.buckconfig) found")
	}
	return "", nil
}

type buckSelection struct {
	Modifiers []string
	Force     bool
	bucktools.CheckOptions
}

// workspace resolves only the input scope. A nil workspace keeps the
// command on its file, directory or CMake path. No build state is changed.
func (b buckSelection) workspace(cmd *cobra.Command, args []string, tool string) (*bucktools.Workspace, error) {
	flags := cmd.Flags()
	explicit := b.Force || b.Deps || len(b.Modifiers) > 0 || slices.ContainsFunc(args, buckLabel) || tool == "all" || tool == "impact"
	if flags.Changed("build") || flags.Changed("preset") || flags.Changed("config") {
		if explicit {
			return nil, fmt.Errorf("cannot combine Buck2 targets or modifiers with CMake tree flags")
		}
		return nil, nil
	}
	if !explicit {
		switch tool {
		case "fmt":
			if b.Fix {
				return nil, fmt.Errorf("--fix requires a Buck2 label; paths are formatted in place")
			}
			return nil, nil
		case "modules":
			if len(args) > 0 {
				return nil, nil
			}
		}
	}
	root, err := findBuckRoot(explicit)
	if err != nil || root == "" {
		return nil, err
	}
	if !explicit && tool == "lint" {
		return nil, fmt.Errorf("Buck2 lint requires a target label, e.g. cmk lint //app:app or cmk lint //...")
	}

	var allowed []string
	switch tool {
	case "fmt":
		allowed = []string{"deps", "json", "fix", "diff", "check", "dry-run"}
	case "lint", "all":
		allowed = []string{"deps", "json", "fix"}
	case "modules":
		allowed = []string{"advisory", "strict-names", "module", "json"}
	case "prepare":
		allowed = []string{"buck2"}
	}
	flags.Visit(func(f *pflag.Flag) {
		if f.Name != "modifier" && !slices.Contains(allowed, f.Name) {
			err = fmt.Errorf("--%s is not available for Buck2 targets", f.Name)
		}
	})
	if err != nil {
		return nil, err
	}
	labels := args
	if tool == "prepare" && len(args) > 0 {
		labels = args[:len(args)-1]
	}
	for _, label := range labels {
		if !buckLabel(label) || strings.HasPrefix(label, "-") || strings.ContainsAny(label, "[]\r\n") {
			return nil, fmt.Errorf("expected a Buck2 target label, got %q", label)
		}
	}
	return &bucktools.Workspace{
		Root: root, Executable: buckExecutable(root), Modifiers: b.Modifiers,
		Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr(),
	}, nil
}
