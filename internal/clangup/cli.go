package clangup

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

// Command definitions. Each one parses flags, calls the engine
// (resolve.go, install.go, manage.go), and renders text or JSON; keeping
// the logic out of here is what makes it reachable from tests.

func newUpdateCommand() *cobra.Command {
	var format string
	var project bool
	command := &cobra.Command{Use: "update [--project [tool...]]", Short: "Refresh the channel index or project pins", RunE: func(command *cobra.Command, args []string) error {
		if project {
			return runProject(command, format, SyncOptions{Update: true, Names: args})
		}
		if err := cobra.NoArgs(command, args); err != nil {
			return invalidRequest(err)
		}
		if err := validateOutputFormat(format); err != nil {
			return invalidRequest(err)
		}
		index, err := toolchain.NewClient().SyncIndex()
		if err != nil {
			return invalidRepository(err)
		}
		if format == "json" {
			return writeJSON(command, map[string]any{"schema": "clangup.update/v1", "channels": index.Channels})
		}
		fmt.Fprintf(command.OutOrStdout(), "updated: %d channels\n", len(index.Channels))
		return nil
	}}
	command.Flags().BoolVar(&project, "project", false, "Refresh project pins. Name toolchain to advance an exact selector")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func newInstallCommand() *cobra.Command {
	var prefix, target, format, file, location string
	var force bool
	command := &cobra.Command{Use: "install [channel[@version-release]]", Short: "Install a toolchain", Args: cobra.MaximumNArgs(1), RunE: func(command *cobra.Command, args []string) error {
		if err := validateOutputFormat(format); err != nil {
			return invalidRequest(err)
		}
		if file != "" && location != "" {
			return invalidRequest(fmt.Errorf("--file and --url are mutually exclusive"))
		}
		if (file != "" || location != "") && len(args) != 0 {
			return invalidRequest(fmt.Errorf("local or URL installation does not accept a channel selector"))
		}
		if file != "" || location != "" {
			result, err := installDirect(file, location, prefix, target, force)
			if err != nil {
				return installFailure(err)
			}
			return writeInstallResult(command, result, format)
		}
		selector := ""
		if len(args) == 1 {
			selector = args[0]
		}
		result, err := installSelector(selector, prefix, target, force)
		if err != nil {
			return installFailure(err)
		}
		return writeInstallResult(command, result, format)
	}}
	command.Flags().StringVar(&prefix, "prefix", "", "installation prefix")
	command.Flags().StringVar(&target, "target", "", "target triple")
	command.Flags().BoolVar(&force, "force", false, "replace an existing installation")
	command.Flags().StringVar(&file, "file", "", "local tar.zst artifact")
	command.Flags().StringVar(&location, "url", "", "tar.zst artifact URL")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func writeInstallResult(command *cobra.Command, result *InstallResult, format string) error {
	if format == "json" {
		return writeJSON(command, result)
	}
	fmt.Fprintf(command.OutOrStdout(), "installed: %s@%s-%d (%s) -> %s\n", result.Channel, result.Version, result.Release, result.Target, result.Prefix)
	return nil
}

func newResolveCommand() *cobra.Command { return newConsumerCommand("resolve", false) }

func newEnsureCommand() *cobra.Command { return newConsumerCommand("ensure", true) }

// newConsumerCommand builds `resolve` and `ensure`, the interface build
// systems call: resolve reports the exact release a selector names,
// ensure additionally installs it. An exact selector that is already
// installed is answered from the install record, without the index.
func newConsumerCommand(name string, ensure bool) *cobra.Command {
	var prefix, target, format string
	var project bool
	command := &cobra.Command{
		Use:    name + " <channel[@version-release]>",
		Short:  "Resolve a toolchain or inspect installed project tools",
		Hidden: ensure,
		Args:   cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			if project {
				if len(args) != 0 || target != "" || prefix != "" {
					return invalidRequest(fmt.Errorf("--project uses the host and selectors in clangup.yaml"))
				}
				return runProject(command, format, SyncOptions{Inspect: true})
			}
			if err := cobra.ExactArgs(1)(command, args); err != nil {
				return invalidRequest(err)
			}
			result, err := consumerResult(args[0], prefix, target, ensure)
			if err != nil {
				return installFailure(err)
			}
			if format == "json" {
				return writeJSON(command, result)
			}
			if result.Install != nil {
				fmt.Fprintln(command.OutOrStdout(), result.Install.Prefix)
				return nil
			}
			fmt.Fprintf(command.OutOrStdout(), "%s@%s-%d\t%s\n", result.Channel, result.Version, result.Release, result.Target)
			return nil
		},
	}
	if !ensure {
		command.Use = "resolve [<channel[@version-release]> | --project]"
		command.Flags().BoolVar(&project, "project", false, "Show locally installed project tools without changing them")
	}
	command.Flags().StringVar(&prefix, "prefix", "", "installation prefix")
	command.Flags().StringVar(&target, "target", "", "target triple")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

// consumerResult answers resolve/ensure. An already-installed exact
// selector is served from its install record — no channel index, so no
// network — unless an explicit --prefix asks for a fresh installation
// somewhere else.
func consumerResult(selector, prefix, target string, ensure bool) (*ResolveResult, error) {
	if prefix == "" {
		record, err := installedExact(selector, target)
		if err != nil {
			return nil, err
		}
		if record != nil {
			result := resolveResultFor(selector, record)
			if ensure {
				result.Install = installationResult(record)
			}
			return result, nil
		}
	}
	if ensure {
		return resolveRemote(selector, target, &installOptions{prefix: prefix})
	}
	return resolveRemote(selector, target, nil)
}

func newPathCommand() *cobra.Command {
	var target, format string
	command := &cobra.Command{
		Use:    "path <channel[@version-release]>",
		Short:  "Print an installed toolchain path",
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
					"schema":  "clangup.path/v1",
					"prefix":  result.Install.Prefix,
					"channel": result.Channel,
					"version": result.Version,
					"release": result.Release,
					"target":  result.Target,
				})
			}
			fmt.Fprintln(command.OutOrStdout(), result.Install.Prefix)
			return nil
		},
	}
	command.Flags().StringVar(&target, "target", "", "target triple")
	command.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return command
}

func newListCommand() *cobra.Command {
	var remote, all bool
	var format string
	command := &cobra.Command{
		Use:   "list [channel]",
		Short: "List installed or available toolchains",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			if all && !remote {
				return invalidRequest(fmt.Errorf("--all requires --remote"))
			}
			if len(args) == 1 && !remote {
				return invalidRequest(fmt.Errorf("channel argument requires --remote"))
			}
			if len(args) == 1 && all {
				return invalidRequest(fmt.Errorf("--all cannot be combined with a channel argument"))
			}
			if !remote {
				return writeInstalledToolchains(command, format)
			}
			index, err := toolchain.NewClient().SyncIndex()
			if err != nil {
				return invalidRepository(err)
			}
			if len(args) == 1 {
				channel, ok := index.Channels[args[0]]
				if !ok {
					return invalidRequest(fmt.Errorf("channel not found: %s", args[0]))
				}
				if format == "json" {
					return writeJSON(command, struct {
						Schema  string `json:"schema"`
						Channel string `json:"channel"`
						toolchain.IndexChannel
					}{"clangup.channel-show/v1", args[0], channel})
				}
				fmt.Fprintf(command.OutOrStdout(), "%s\tcurrent %s\n", args[0], channel.Current)
				for _, release := range channel.Releases {
					exact := release.Exact()
					marker := "  "
					if exact == channel.Current {
						marker = "* "
					}
					fmt.Fprintln(command.OutOrStdout(), marker+exact)
				}
				return nil
			}
			if !all {
				names := make([]string, 0, len(index.Channels))
				for name := range index.Channels {
					names = append(names, name)
				}
				sort.Strings(names)
				if format == "json" {
					return writeJSON(command, map[string]any{"schema": "clangup.channel-list/v1", "default": index.DefaultChannel, "channels": index.Channels})
				}
				for _, name := range names {
					marker := "  "
					if name == index.DefaultChannel {
						marker = "* "
					}
					fmt.Fprintf(command.OutOrStdout(), "%s%s\t%s\n", marker, name, index.Channels[name].Current)
				}
				return nil
			}
			var lines []string
			for name, channel := range index.Channels {
				for _, release := range channel.Releases {
					marker := "  "
					if release.Exact() == channel.Current {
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
	command.Flags().BoolVar(&remote, "remote", false, "list channels or releases from the channel index")
	command.Flags().BoolVar(&all, "all", false, "include all indexed releases across channels")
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
		return writeJSON(command, map[string]any{"schema": "clangup.toolchain-list/v1", "default_prefix": defaultPrefix, "toolchains": records})
	}
	if len(records) == 0 {
		fmt.Fprintln(command.OutOrStdout(), "no toolchains installed")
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
		record, err := findInstalled(args[0])
		if err != nil {
			return invalidRequest(err)
		}
		if err := toolchain.SetDefault(record.Prefix); err != nil {
			return installFailure(err)
		}
		fmt.Fprintf(command.OutOrStdout(), "default: %s\n", record.ID())
		return nil
	}}
}

func newUninstallCommand() *cobra.Command {
	return &cobra.Command{Use: "uninstall <installed-toolchain>", Aliases: []string{"remove"}, Short: "Remove an installed toolchain", Args: cobra.ExactArgs(1), RunE: func(command *cobra.Command, args []string) error {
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
	var project bool
	command := &cobra.Command{Use: "env", Short: "Print shell exports for the default toolchain or the project", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		if project {
			env, err := resolveProject(SyncOptions{Offline: true, Inspect: true})
			if err != nil {
				return err
			}
			return env.printShell(command.OutOrStdout())
		}
		bin, err := toolchain.BinRoot()
		if err != nil {
			return installFailure(err)
		}
		fmt.Fprintf(command.OutOrStdout(), "export PATH='%s':\"$PATH\"\n", strings.ReplaceAll(bin, "'", "'\"'\"'"))
		return nil
	}}
	command.Flags().BoolVar(&project, "project", false, "Use installed tools from clangup.yaml")
	return command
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
