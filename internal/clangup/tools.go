package clangup

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhscn/clangup/internal/clangup/tools"
	"github.com/zhscn/clangup/internal/platform"
)

func newToolCommand() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:     "tool",
		Short:   "Manage CMake, Ninja, cmk and Buck2 for this host",
		Example: "  clangup tool install cmake@4.5.1-clangup.1\n  clangup tool path ninja@1.13.2",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			return nil
		},
	}
	cmd.PersistentFlags().StringVar(&format, "format", "text", outputFormatHelp)
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List installed tool versions", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			all, err := tools.List()
			if err != nil {
				return installFailure(err)
			}
			if format == "json" {
				return writeJSON(c, map[string]any{"schema": "clangup.tool-list/v1", "platform": platform.Host(), "tools": all})
			}
			for _, t := range all {
				fmt.Fprintf(c.OutOrStdout(), "%s@%s\t%s\n", t.Name, t.Version, t.Path)
			}
			return nil
		},
	})
	for _, action := range []struct{ name, help string }{
		{"resolve", "Fetch the exact release URL and SHA256 without installing"},
		{"install", "Install a verified release and print its executable path"},
		{"path", "Print the path to an installed executable"},
		{"uninstall", "Remove a single installed tool version"},
	} {
		cmd.AddCommand(&cobra.Command{
			Use: action.name + " <name>@<version>", Short: action.help, Args: cobra.ExactArgs(1),
			RunE: func(c *cobra.Command, args []string) error {
				return runTool(c, args[0], format)
			},
		})
	}
	return cmd
}

func runTool(c *cobra.Command, selector, format string) error {
	name, version, ok := strings.Cut(selector, "@")
	if !ok || version == "" {
		return invalidSpec(fmt.Errorf("expected an exact tool version, for example ninja@1.13.2"))
	}
	if err := tools.Validate(name, version); err != nil {
		return invalidSpec(err)
	}
	var installed *tools.Installation
	var err error
	switch c.Name() {
	case "resolve":
		pin, err := tools.Resolve(name, version)
		if err != nil {
			return invalidRepository(err)
		}
		if format == "json" {
			return writeJSON(c, map[string]any{"schema": "clangup.tool-resolve/v1", "platform": platform.Host(), "name": name, "pin": pin})
		}
		fmt.Fprintf(c.OutOrStdout(), "%s  %s\n", pin.SHA256, pin.URL)
		return nil
	case "install":
		installed, err = tools.Ensure(name, version, nil)
	case "path":
		installed, err = tools.Locate(name, version)
	case "uninstall":
		if err := tools.Uninstall(name, version); err != nil {
			return installFailure(err)
		}
		if format == "json" {
			return writeJSON(c, map[string]any{"schema": "clangup.tool-uninstall/v1", "platform": platform.Host(), "name": name, "version": version})
		}
		fmt.Fprintln(c.OutOrStdout(), "uninstalled:", selector)
		return nil
	}
	if err != nil {
		return installFailure(err)
	}
	if installed == nil {
		return installFailure(fmt.Errorf("%s is not installed", selector))
	}
	if format == "json" {
		return writeJSON(c, map[string]any{"schema": "clangup.tool/v1", "platform": platform.Host(), "tool": installed})
	}
	fmt.Fprintln(c.OutOrStdout(), installed.Path)
	return nil
}
