package cmk

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/zhscn/clangup/internal/cmk/bucktools"
)

func addBuckModifiers(cmd *cobra.Command, opts *buckSelection) {
	cmd.Flags().StringArrayVarP(&opts.Modifiers, "modifier", "m", nil, "Buck2 configuration modifier (repeatable, in order)")
}

func addBuckChecks(cmd *cobra.Command, opts *buckSelection) {
	addBuckModifiers(cmd, opts)
	cmd.Flags().BoolVar(&opts.Deps, "deps", false, "Include configured Buck2 target dependencies")
}

func buckCheck(workspace *bucktools.Workspace, kind string, targets []string, opts bucktools.CheckOptions) error {
	if len(targets) == 0 {
		if opts.Deps {
			return exitErr(2, fmt.Errorf("--deps requires an explicit Buck2 label"))
		}
		targets = []string{"//..."}
	} else if opts.All {
		return exitErr(2, fmt.Errorf("pass Buck2 labels or --all"))
	}
	found, err := workspace.Check(kind, targets, opts)
	if err != nil {
		return exitErr(2, err)
	}
	if found {
		return &exitCodeError{code: 1, silent: true}
	}
	return nil
}

func newCheckCommand() *cobra.Command {
	var opts buckSelection
	var syntax bool
	var variant variantOptions
	cmd := &cobra.Command{Use: "check [label... | --syntax [path... | label...]]", Short: "Check Buck2 formatting and lint, or run Clang semantic checks with --syntax", RunE: func(cmd *cobra.Command, args []string) error {
		kind := "all"
		if syntax {
			if opts.All || opts.JSON {
				return exitErr(2, fmt.Errorf("--syntax cannot be combined with --all or --json"))
			}
			kind = "syntax"
		}
		workspace, err := opts.workspace(cmd, args, kind)
		if err != nil {
			return exitErr(2, err)
		}
		if workspace == nil {
			return exitErr(2, cmdSyntax(args, variant, cmd.ErrOrStderr()))
		}
		return buckCheck(workspace, kind, args, opts.CheckOptions)
	}}
	addVariantFlags(cmd, &variant)
	addBuckChecks(cmd, &opts)
	cmd.Flags().BoolVar(&syntax, "syntax", false, "Run Clang syntax and semantic checks for the selected configuration")
	cmd.Flags().BoolVarP(&opts.All, "all", "a", false, "Rerun all Buck2 formatting and lint checks")
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "Emit machine-readable JSON output")
	return cmd
}

func newImpactCommand() *cobra.Command {
	var opts buckSelection
	cmd := &cobra.Command{Use: "impact <label>", Short: "Print the configured Buck2 module import graph as JSON", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := opts.workspace(cmd, args, "impact")
		if err != nil {
			return err
		}
		return o.Impact(args[0])
	}}
	addBuckModifiers(cmd, &opts)
	return cmd
}

func newCompDBCommand() *cobra.Command {
	var opts buckSelection
	var output string
	var sourceOnly bool
	cmd := &cobra.Command{
		Use:   "compdb <label...>",
		Short: "Export compile_commands.json for Buck2 targets and their configured dependencies",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := opts.workspace(cmd, args, "compdb")
			if err != nil {
				return err
			}
			path := filepath.Join(o.Root, "compile_commands.json")
			if output != "" {
				path, err = filepath.Abs(output)
				if err != nil {
					return err
				}
			}
			db, err := o.Database(args, "", sourceOnly)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(db)
			if err != nil {
				return err
			}
			if _, err := publishCompileCommands(path, data); err != nil {
				return err
			}
			_, err = fmt.Fprintln(o.Out, path)
			return err
		},
	}
	addBuckModifiers(cmd, &opts)
	cmd.Flags().BoolVar(&sourceOnly, "source-only", false, "Prepare sources and headers, skipping module scans and BMI builds")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Output file (default: compile_commands.json in the Buck2 workspace root)")
	return cmd
}

func buckPrepare(o *bucktools.Workspace, args []string) error {
	var labels []string
	if len(args) > 0 && buckLabel(args[0]) {
		labels = args[:1]
		args = args[1:]
	}
	if len(args) != 1 || buckLabel(args[0]) {
		return fmt.Errorf("expected [//pkg:target] <source> for Buck2 prepare")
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
	db, err := o.Database(labels, path, false)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(o.Out, db)
	return err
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
