package clangup

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

// Command definitions. Each one parses flags, calls the engine
// (resolve.go, install.go, manage.go), and renders text or JSON; keeping
// the logic out of here is what makes it reachable from tests.

func newUpdateCommand() *cobra.Command {
	var format string
	command := &cobra.Command{Use: "update", Short: "Refresh the clangup component index", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		if err := validateOutputFormat(format); err != nil {
			return invalidRequest(err)
		}
		index, err := toolchain.NewClient().SyncIndex()
		if err != nil {
			return invalidRepository(err)
		}
		if format == "json" {
			return writeJSON(command, map[string]any{"schema": "clangup.update/v1", "components": index.Components})
		}
		fmt.Fprintf(command.OutOrStdout(), "updated: %d components\n", len(index.Components))
		return nil
	}}
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func newComponentCommand(name string) *cobra.Command {
	var target, format string
	var force bool
	cmd := &cobra.Command{
		Use:    name + " <component[@version-release]>",
		Short:  "Resolve a compiler, runtime or sysroot",
		Hidden: name != "install",
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			selector := ""
			if len(args) > 0 {
				selector = args[0]
			}
			mode := installMissing
			if name == "resolve" {
				mode = metadataOnly
			} else if force {
				mode = reinstall
			}
			result, err := resolveComponent(selector, target, mode)
			if err != nil {
				return installFailure(err)
			}
			if name == "install" {
				if format == "json" {
					return writeJSON(cmd, result.Install)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "installed: %s (%s) -> %s\n", result.ExactSelector(), result.Target, result.Install.Prefix)
			} else if format == "json" {
				return writeJSON(cmd, result)
			} else if result.Install != nil {
				fmt.Fprintln(cmd.OutOrStdout(), result.Install.Prefix)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", result.ExactSelector(), result.Target)
			}
			return nil
		},
	}
	if name == "install" {
		cmd.Use = "install [component[@version-release]]"
		cmd.Short = "Install a compiler, runtime or sysroot"
		cmd.Args = cobra.MaximumNArgs(1)
		cmd.Flags().BoolVar(&force, "force", false, "replace an existing installation")
	}
	cmd.Flags().StringVar(&target, "target", "", "target triple or source for libcxx")
	cmd.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return cmd
}

func newPathCommand() *cobra.Command {
	var target, format string
	command := &cobra.Command{
		Use:    "path <component[@version-release]>",
		Short:  "Print an installed component path",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			result, err := Locate(args[0], target)
			if err != nil {
				return installFailure(err)
			}
			if result == nil {
				return installFailure(fmt.Errorf("installed toolchain not found: %s", args[0]))
			}
			if format == "json" {
				return writeJSON(command, map[string]any{
					"schema":    "clangup.path/v2",
					"prefix":    result.Install.Prefix,
					"component": result.Component,
					"version":   result.Version,
					"release":   result.Release,
					"target":    result.Target,
				})
			}
			fmt.Fprintln(command.OutOrStdout(), result.Install.Prefix)
			return nil
		},
	}
	command.Flags().StringVar(&target, "target", "", "target triple or source for libcxx")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func newListCommand() *cobra.Command {
	var remote, all bool
	var format string
	command := &cobra.Command{
		Use:   "list [component]",
		Short: "List installed or available components",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			if all && !remote {
				return invalidRequest(fmt.Errorf("--all requires --remote"))
			}
			if len(args) == 1 && !remote {
				return invalidRequest(fmt.Errorf("component argument requires --remote"))
			}
			if len(args) == 1 && all {
				return invalidRequest(fmt.Errorf("--all cannot be combined with a component argument"))
			}
			if !remote {
				return writeInstalledToolchains(command, format)
			}
			index, err := toolchain.NewClient().SyncIndex()
			if err != nil {
				return invalidRepository(err)
			}
			if len(args) == 1 {
				component, ok := index.Components[args[0]]
				if !ok {
					return invalidRequest(fmt.Errorf("component not found: %s", args[0]))
				}
				if format == "json" {
					return writeJSON(command, struct {
						Schema    string `json:"schema"`
						Component string `json:"component"`
						toolchain.IndexComponent
					}{"clangup.component-show/v1", args[0], component})
				}
				fmt.Fprintf(command.OutOrStdout(), "%s\tcurrent %s\n", args[0], component.Current)
				for _, release := range component.Releases {
					exact := release.Exact()
					marker := "  "
					if exact == component.Current {
						marker = "* "
					}
					fmt.Fprintln(command.OutOrStdout(), marker+exact)
				}
				return nil
			}
			if !all {
				names := make([]string, 0, len(index.Components))
				for name := range index.Components {
					names = append(names, name)
				}
				sort.Strings(names)
				if format == "json" {
					return writeJSON(command, map[string]any{"schema": "clangup.component-list/v1", "default": index.DefaultComponent, "components": index.Components})
				}
				for _, name := range names {
					marker := "  "
					if name == index.DefaultComponent {
						marker = "* "
					}
					fmt.Fprintf(command.OutOrStdout(), "%s%s\t%s\n", marker, name, index.Components[name].Current)
				}
				return nil
			}
			var lines []string
			for name, component := range index.Components {
				for _, release := range component.Releases {
					marker := "  "
					if release.Exact() == component.Current {
						marker = "* "
					}
					lines = append(lines, fmt.Sprintf("%s%s@%s-%d", marker, name, release.Version, release.Release))
				}
			}
			sort.Strings(lines)
			if format == "json" {
				return writeJSON(command, map[string]any{"schema": "clangup.remote-list/v1", "entries": lines})
			}
			for _, line := range lines {
				fmt.Fprintln(command.OutOrStdout(), line)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&remote, "remote", false, "list components or releases from the component index")
	command.Flags().BoolVar(&all, "all", false, "include all indexed releases across components")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func writeInstalledToolchains(command *cobra.Command, format string) error {
	installed, defaultPrefix, err := installedToolchains()
	if err != nil {
		return installFailure(err)
	}
	records := listWithStatus(installed)
	if format == "json" {
		return writeJSON(command, map[string]any{"schema": "clangup.install-list/v2", "default_prefix": defaultPrefix, "components": records})
	}
	if len(records) == 0 {
		fmt.Fprintln(command.OutOrStdout(), "no components installed")
		return nil
	}
	for _, record := range records {
		marker := "  "
		if record.Prefix == defaultPrefix {
			marker = "* "
		}
		label := string(record.Status)
		if record.Status == toolchain.Deleted {
			label = "deleted upstream"
		}
		fmt.Fprintf(command.OutOrStdout(), "%s%s\t%s\t[%s]\n", marker, record.ID(), record.Prefix, label)
	}
	return nil
}

func newDefaultCommand() *cobra.Command {
	return &cobra.Command{Use: "default <installed-toolchain>", Short: "Select the default toolchain", Args: cobra.ExactArgs(1), RunE: func(command *cobra.Command, args []string) error {
		lock, err := lockInstallState()
		if err != nil {
			return installFailure(err)
		}
		defer lock.Close()
		record, err := findInstalled(args[0])
		if err != nil {
			return invalidRequest(err)
		}
		if toolchain.KindOf(record.Component) != toolchain.Compiler || record.Target != platform.HostTarget() || !record.Intact() {
			return invalidRequest(fmt.Errorf("select an intact compiler for %s", platform.HostTarget()))
		}
		if err := toolchain.SetDefault(record.Prefix); err != nil {
			return installFailure(err)
		}
		fmt.Fprintf(command.OutOrStdout(), "default: %s\n", record.ID())
		return nil
	}}
}

func newUninstallCommand() *cobra.Command {
	return &cobra.Command{Use: "uninstall <installed-component>", Aliases: []string{"remove"}, Short: "Remove an installed component", Args: cobra.ExactArgs(1), RunE: func(command *cobra.Command, args []string) error {
		lock, err := lockInstallState()
		if err != nil {
			return installFailure(err)
		}
		defer lock.Close()
		record, err := findInstalled(args[0])
		if err != nil {
			return invalidRequest(err)
		}
		if err := removeToolchain(record); err != nil {
			return installFailure(err)
		}
		fmt.Fprintf(command.OutOrStdout(), "removed: %s\n", record.ID())
		return nil
	}}
}

func newEnvCommand() *cobra.Command {
	return &cobra.Command{Use: "env", Short: "Print shell environment for the default toolchain", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		bin, err := toolchain.BinRoot()
		if err != nil {
			return installFailure(err)
		}
		fmt.Fprintf(command.OutOrStdout(), "export PATH='%s':\"$PATH\"\n", strings.ReplaceAll(bin, "'", "'\"'\"'"))
		return nil
	}}
}

func newGCCommand() *cobra.Command {
	return &cobra.Command{Use: "gc", Short: "Remove incomplete downloads and installations", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		removed, err := collectGarbage()
		if err != nil {
			return installFailure(err)
		}
		for _, path := range removed {
			fmt.Fprintln(command.OutOrStdout(), "removed:", path)
		}
		if len(removed) == 0 {
			fmt.Fprintln(command.OutOrStdout(), "nothing to clean")
		}
		return nil
	}}
}
