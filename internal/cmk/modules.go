package cmk

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/zhscn/clangup/internal/cmk/cxxmodules"
)

//go:embed cmake/CmkModules.cmake
var cmkModulesCMake []byte

type moduleCheckReport = cxxmodules.Report

func newModulesCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "modules",
		Short: "C++ module layout helpers and static checks",
	}
	command.AddCommand(newModulesCMakeCommand(), newModulesCheckCommand())
	return command
}

func newModulesCMakeCommand() *cobra.Command {
	var output string
	command := &cobra.Command{
		Use:   "cmake",
		Short: "Print or write the standalone CmkModules.cmake helper",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if output == "" {
				_, err := command.OutOrStdout().Write(cmkModulesCMake)
				return err
			}
			if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(output, cmkModulesCMake, 0o644); err != nil {
				return err
			}
			fmt.Fprintln(command.ErrOrStderr(), "cmk: wrote", output)
			return nil
		},
	}
	command.Flags().StringVarP(&output, "output", "o", "", "Write CmkModules.cmake to a file instead of stdout")
	return command
}

func newModulesCheckCommand() *cobra.Command {
	var options moduleCheckOptions
	var asJSON bool
	var buck buckSelection
	command := &cobra.Command{
		Use:   "check [dir... | //pkg:target... | //...]",
		Short: "Check C++ module file sets, visibility, partition imports and exports, and naming",
		Args:  cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			tools, err := buck.workspace(command, args, "modules")
			if err != nil {
				return exitErr(2, err)
			}
			var report *moduleCheckReport
			if tools != nil {
				report, err = tools.CheckModules(args, options.Options)
			} else {
				report, err = checkCMakeModules(args, options)
			}
			if err != nil {
				return exitErr(2, err)
			}
			return writeModuleReport(report, asJSON, command.OutOrStdout(), command.ErrOrStderr())
		},
	}
	flags := command.Flags()
	addTreeFlags(flags, &options.treeOptions)
	registerTreeFlagCompletions(command, &options.treeOptions)
	addBuckModifiers(command, &buck)
	flags.BoolVar(&options.Advisory, "advisory", false, "Review unused module edges and public visibility in configured graphs")
	flags.BoolVar(&options.StrictNames, "strict-names", false, "Also verify module names match directory paths")
	flags.StringVar(&options.ModuleName, "module", "", "Root module name for --strict-names")
	flags.StringArrayVar(&options.InterfaceExts, "interface-ext", nil, "Module interface extension (repeatable, default .cppm)")
	flags.StringArrayVar(&options.SourceExts, "source-ext", nil, "Implementation partition extension (repeatable, default .cc, .cpp, .cxx)")
	flags.StringVar(&options.PrivateDir, "private-dir", "detail", "Directory name for private module providers at any depth")
	flags.StringVar(&options.PlatformDir, "platform-dir", "platform", "Subdirectory for platform-scoped module units")
	flags.BoolVar(&asJSON, "json", false, "Emit machine-readable JSON output")
	return command
}

func writeModuleReport(report *moduleCheckReport, asJSON bool, stdout, stderr io.Writer) error {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return exitErr(2, err)
		}
	} else {
		for _, f := range report.Findings {
			loc := f.File
			if f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			if f.Target != "" {
				fmt.Fprintf(stdout, "%s: [%s] (%s) %s\n", loc, f.Code, f.Target, f.Message)
			} else {
				fmt.Fprintf(stdout, "%s: [%s] %s\n", loc, f.Code, f.Message)
			}
		}
		if len(report.Findings) == 0 {
			fmt.Fprintf(stderr, "cmk: module check clean (%d module units, %d C++ files)\n", report.ModuleUnits, report.SourceFiles)
		} else {
			fmt.Fprintf(stderr, "cmk: %d module layout issue(s) found\n", len(report.Findings))
		}
	}

	if report.HasErrors() {
		return &exitCodeError{code: 1, silent: true}
	}
	return nil
}
