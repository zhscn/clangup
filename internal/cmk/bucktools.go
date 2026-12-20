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
	cell, _, ok := strings.Cut(arg, "//")
	return ok && !strings.Contains(cell, "/")
}

func addBuckModifiers(cmd *cobra.Command, opts *bucktools.Options) {
	cmd.Flags().StringArrayVarP(&opts.Modifiers, "modifier", "m", nil, "Buck2 configuration modifier (repeatable, in order)")
}

func addBuckChecks(cmd *cobra.Command, opts *bucktools.Options) {
	addBuckModifiers(cmd, opts)
	cmd.Flags().BoolVar(&opts.Deps, "deps", false, "Include configured Buck2 target dependencies")
}

func buckToolOptions(cmd *cobra.Command, labels []string, opts bucktools.Options, flags ...string) (bucktools.Options, error) {
	var invalid string
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if f.Name != "modifier" && !slices.Contains(flags, f.Name) {
			invalid = f.Name
		}
	})
	if invalid != "" {
		return opts, fmt.Errorf("--%s is not available for Buck2 targets", invalid)
	}
	for _, label := range labels {
		if !buckLabel(label) || strings.HasPrefix(label, "-") || strings.ContainsAny(label, "[]\r\n") {
			return opts, fmt.Errorf("expected a Buck2 target label, got %q", label)
		}
	}
	root, err := findBuckRoot(true)
	if err != nil {
		return opts, err
	}
	opts.Root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return opts, err
	}
	opts.Executable = buckExecutable(opts.Root)
	opts.Out = cmd.OutOrStdout()
	opts.Err = cmd.ErrOrStderr()
	return opts, nil
}

func buckCheck(cmd *cobra.Command, kind string, targets []string, opts bucktools.Options) error {
	if len(targets) == 0 {
		return exitErr(2, fmt.Errorf("provide a Buck2 label or //..."))
	}
	flags := []string{"deps", "json", "fix"}
	if kind == "fmt" {
		flags = append(flags, "diff", "check", "dry-run")
	}
	opts, err := buckToolOptions(cmd, targets, opts, flags...)
	if err != nil {
		return exitErr(2, err)
	}
	found, err := opts.Check(kind, targets)
	if err != nil {
		return exitErr(2, err)
	}
	if found {
		return &exitCodeError{code: 1, silent: true}
	}
	return nil
}

func newBuckCheckCommand() *cobra.Command {
	var opts bucktools.Options
	cmd := &cobra.Command{Use: "check <label...>", Short: "Check formatting and lint for Buck2 targets", RunE: func(cmd *cobra.Command, args []string) error {
		return buckCheck(cmd, "all", args, opts)
	}}
	addBuckChecks(cmd, &opts)
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "Emit machine-readable JSON output")
	return cmd
}

func newImpactCommand() *cobra.Command {
	var opts bucktools.Options
	cmd := &cobra.Command{Use: "impact <label>", Short: "Print the configured Buck2 module import graph as JSON", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := buckToolOptions(cmd, args, opts)
		if err != nil {
			return err
		}
		return o.Query("impact", []string{"--target", args[0]})
	}}
	addBuckModifiers(cmd, &opts)
	return cmd
}

func buckPrepare(cmd *cobra.Command, args []string, opts bucktools.Options) error {
	var labels, query []string
	if len(args) > 0 && buckLabel(args[0]) {
		labels = args[:1]
		args = args[1:]
		query = []string{"--target", labels[0]}
	}
	if len(args) != 1 || buckLabel(args[0]) {
		return fmt.Errorf("expected [//pkg:target] <source> for Buck2 prepare")
	}
	o, err := buckToolOptions(cmd, labels, opts, "buck2")
	if err != nil {
		return err
	}
	path := args[0]
	if len(labels) == 0 {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		path, err = filepath.Rel(o.Root, abs)
		if err != nil {
			return err
		}
	}
	path = filepath.Clean(path)
	if !filepath.IsLocal(path) || path == "." {
		return fmt.Errorf("expected a source inside the project or selected package")
	}
	return o.Query("prepare", append(query, "--file", path))
}

func buckExecutable(root string) string {
	if exe := os.Getenv("BUCK2"); exe != "" {
		return exe
	}
	if exe := filepath.Join(root, "buck2"); fileExists(exe) {
		return exe
	}
	return "buck2"
}
