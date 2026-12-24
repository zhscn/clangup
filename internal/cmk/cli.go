package cmk

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zhscn/clangup/internal/cmk/sourcefiles"
)

// exitCodeError carries an explicit process exit code for commands that
// distinguish findings (1) from operational or usage failures (2).
type exitCodeError struct {
	code   int
	err    error
	silent bool
}

func (e *exitCodeError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *exitCodeError) Unwrap() error { return e.err }

func exitErr(code int, err error) error {
	if err == nil {
		return nil
	}
	var existing *exitCodeError
	if errors.As(err, &existing) {
		return err
	}
	return &exitCodeError{code: code, err: err}
}

// treeOptions selects which build tree a command acts on: a managed
// preset, an explicit directory, and the configuration within it.
type treeOptions struct {
	BuildDir, Preset, Config string
}

// variantOptions is treeOptions plus the knobs every build-time command
// shares. Commands embed it and register its flags with addVariantFlags,
// so `-b/-p/-c/-j/-v/--locked/--no-config` mean the same thing everywhere.
type variantOptions struct {
	progress io.Writer
	treeOptions
	Jobs             int
	Verbose          bool
	Locked, NoConfig bool
}

type buildOptions struct {
	variantOptions
	TargetFlags             []string
	CleanFirst, Interactive bool
}

type runOptions struct {
	variantOptions
	Target      string
	NoBuild     bool
	ProgramArgs []string
}

type testOptions struct {
	variantOptions
	BuildTargets, Labels []string
	NoBuild              bool
	CTestArgs            []string
}

type installOptions struct {
	variantOptions
	Prefix, Component string
	NoBuild, Strip    bool
}

type fmtOptions struct {
	sourcefiles.Scope
	Jobs                      int
	DryRun, Check, Diff, JSON bool
	Verbose                   bool
}

type lintOptions struct {
	treeOptions
	sourcefiles.Scope
	Jobs                   int
	Interactive, Fix       bool
	WarningsAsErrors, JSON bool
	Verbose                bool
}

func addTreeFlags(flags *pflag.FlagSet, options *treeOptions) {
	flags.StringVarP(&options.BuildDir, "build", "b", "", "Build directory")
	flags.StringVarP(&options.Preset, "preset", "p", "", "Configure preset")
	flags.StringVarP(&options.Config, "config", "c", "", "Build configuration")
}

func addVariantFlags(command *cobra.Command, options *variantOptions) {
	options.Jobs = defaultJobs()
	flags := command.Flags()
	addTreeFlags(flags, &options.treeOptions)
	registerTreeFlagCompletions(command, &options.treeOptions)
	flags.IntVarP(&options.Jobs, "jobs", "j", options.Jobs, "Parallel jobs")
	flags.BoolVarP(&options.Verbose, "verbose", "v", false, "Show verbose build commands")
	flags.BoolVar(&options.Locked, "locked", false, "Fail when configuration is stale")
	flags.BoolVar(&options.NoConfig, "no-config", false, "Skip configuration staleness checks")
	command.MarkFlagsMutuallyExclusive("locked", "no-config")
}

type configOptions struct {
	BuildDir, Preset string
	Fresh, IfStale   bool
}

type addOptions struct {
	URL, SHA256, Git, Ref string
	CMakeName, Needs      string
	Script                string
}

func splitPassthrough(command *cobra.Command, args []string) ([]string, []string) {
	at := command.ArgsLenAtDash()
	if at < 0 {
		return args, nil
	}
	return args[:at], args[at:]
}

func newRootCommand(version string, rawArgs ...string) *cobra.Command {
	var showVersion bool
	root := &cobra.Command{
		Use:           "cmk",
		Short:         "CMake project manager",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if showVersion {
				fmt.Fprintln(command.OutOrStdout(), "cmk", version)
				return nil
			}
			return command.Help()
		},
	}
	root.Flags().BoolVarP(&showVersion, "version", "V", false, "Print the cmk version")
	root.AddCommand(
		newNewCommand(), newInitCommand(), newSyncCommand(), newUpdateCommand(),
		newAddCommand(), newDevCommand(), newConfigCommand(), newBuildCommand(rawArgs...),
		newEnsureConfiguredCommand(),
		newRunCommand(rawArgs...), newTestCommand(), newInstallCommand(), newTUCommand(), newPrepareCommand(), newCompDBCommand(),
		newFmtCommand(), newLintCommand(), newCheckCommand(), newImpactCommand(), newModulesCommand(), newEnvCommand(),
		newShellCommand(), newCleanCommand(), newDoctorCommand(), newSchemaCommand(), newVersionCommand(version),
	)
	return root
}

func newNewCommand() *cobra.Command {
	var options newOptions
	command := &cobra.Command{
		Use:     "new <name>",
		Aliases: []string{"n"},
		Short:   "Create a CMake or Buck2 project",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if flags.Changed("gcc") && !flags.Changed("buck2") {
				return fmt.Errorf("--gcc requires --buck2")
			}
			if flags.Changed("buck2") && options.RulesVersion == "" {
				return fmt.Errorf("use --buck2 or --buck2=%s", rulesVersionExample)
			}
			options.ToolchainSet = flags.Changed("toolchain")
			options.LauncherSet = flags.Changed("launcher")
			options.AsanSet = flags.Changed("asan")
			options.ConfigsSet = flags.Changed("configs")
			return cmdNew(args[0], options, command.InOrStdin(), command.ErrOrStderr())
		},
	}
	flags := command.Flags()
	flags.BoolVarP(&options.Yes, "yes", "y", false, "Accept detected defaults without prompting")
	flags.StringVar(&options.Toolchain, "toolchain", "", "Toolchain selector (or 'system')")
	flags.StringVar(&options.Launcher, "launcher", "", "Compiler launcher (ccache, sccache, or 'none')")
	flags.BoolVar(&options.Asan, "asan", true, "Include an Asan build configuration")
	flags.StringSliceVar(&options.Configs, "configs", nil, "Extra build configurations (asan,ubsan,tsan,fuzz,hardening, or none)")
	flags.StringVar(&options.RulesVersion, "buck2", "", "Create a Buck2 project with the latest stable rules_cppm tag or a specific `version` (e.g. --buck2="+rulesVersionExample+")")
	flags.BoolVar(&options.BuckGCC, "gcc", false, "Select the GCC toolchain for a Buck2 project")
	flags.Lookup("buck2").NoOptDefVal = "latest"
	flags.BoolVar(&options.Modules, "modules", false, "Scaffold a C++23 module library, application, inline unit tests and an API test")
	for _, flag := range []string{"modules", "asan", "configs", "toolchain", "launcher"} {
		command.MarkFlagsMutuallyExclusive("buck2", flag)
	}
	command.MarkFlagsMutuallyExclusive("asan", "configs")
	registerNewFlagCompletions(command)
	return command
}

func newInitCommand() *cobra.Command {
	var options initOptions
	command := &cobra.Command{
		Use:   "init",
		Short: "Scaffold cmk.yaml in the current project",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			flags := command.Flags()
			options.ToolchainSet = flags.Changed("toolchain")
			options.LauncherSet = flags.Changed("launcher")
			options.AsanSet = flags.Changed("asan")
			options.GitignoreSet = flags.Changed("gitignore")
			return cmdInit(options, command.InOrStdin(), command.ErrOrStderr())
		},
	}
	flags := command.Flags()
	flags.BoolVarP(&options.Force, "force", "f", false, "Overwrite an existing cmk.yaml")
	flags.BoolVarP(&options.Yes, "yes", "y", false, "Accept detected defaults without prompting")
	flags.StringVar(&options.Toolchain, "toolchain", "", "Toolchain selector (or 'system')")
	flags.StringVar(&options.Launcher, "launcher", "", "Compiler launcher (ccache, sccache, or 'none')")
	flags.BoolVar(&options.Asan, "asan", false, "Include an Asan build configuration")
	flags.BoolVar(&options.Gitignore, "gitignore", false, "Add cmk local files to .gitignore")
	registerInitFlagCompletions(command)
	return command
}

func newSyncCommand() *cobra.Command {
	var force bool
	command := &cobra.Command{
		Use:               "sync [dependency...]",
		Aliases:           []string{"s"},
		Short:             "Build external dependencies",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeDepNames(false),
		RunE: func(_ *cobra.Command, args []string) error {
			return cmdSync(args, force)
		},
	}
	command.Flags().BoolVarP(&force, "force", "f", false, "Rebuild selected dependencies")
	return command
}

func newUpdateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "update [dependency|toolchain|cmake|ninja...]",
		Short: "Refresh locked versions or upgrade the project toolchain",
		Long: `Run cmk update to refresh cmk.lock while keeping exact versions in cmk.yaml.

Run cmk update toolchain to install the current release of the host's channel.
If cmk.yaml pins an exact release, cmk also updates the matching selector.
A floating channel stays floating. Only the host's toolchain pin changes in cmk.lock.`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeDepNames(true),
		RunE: func(_ *cobra.Command, args []string) error {
			return cmdUpdate(args)
		},
	}
}

func newAddCommand() *cobra.Command {
	var options addOptions
	command := &cobra.Command{Use: "add <name>", Aliases: []string{"a"}, Short: "Add an external dependency recipe", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		return cmdAdd(args[0], options)
	}}
	flags := command.Flags()
	flags.StringVar(&options.URL, "url", "", "Source archive URL")
	flags.StringVar(&options.SHA256, "sha256", "", "Source archive SHA-256")
	flags.StringVar(&options.Git, "git", "", "Git repository URL")
	flags.StringVar(&options.Ref, "ref", "", "Git branch, tag, or commit")
	flags.StringVar(&options.CMakeName, "cmake-name", "", "find_package name")
	flags.StringVar(&options.Needs, "needs", "", "Comma-separated dependency names")
	flags.StringVar(&options.Script, "script", "", "Dependency recipe path")
	command.MarkFlagsMutuallyExclusive("url", "git")
	_ = command.RegisterFlagCompletionFunc("needs", completeNeedsFlag)
	return command
}

func newConfigCommand() *cobra.Command {
	var options configOptions
	command := &cobra.Command{
		Use:     "config [-- cmake-args...]",
		Aliases: []string{"c"},
		Short:   "Configure the CMake project",
		RunE: func(command *cobra.Command, args []string) error {
			positional, passthrough := splitPassthrough(command, args)
			if len(positional) > 0 {
				return fmt.Errorf("unexpected argument %q (use -p/--preset or -b/--build)", positional[0])
			}
			if options.IfStale && len(passthrough) > 0 {
				return fmt.Errorf("--if-stale does not accept extra CMake arguments")
			}
			return cmdConfig(options, passthrough)
		},
	}
	flags := command.Flags()
	flags.StringVarP(&options.Preset, "preset", "p", "", "Configure preset")
	flags.StringVarP(&options.BuildDir, "build", "b", "", "CMake build directory")
	flags.BoolVar(&options.Fresh, "fresh", false, "Discard cached CMake variables and reconfigure from scratch")
	flags.BoolVar(&options.IfStale, "if-stale", false, "Configure only when missing or stale")
	command.MarkFlagsMutuallyExclusive("preset", "build")
	command.MarkFlagsMutuallyExclusive("fresh", "if-stale")
	registerPresetAndBuildCompletions(command)
	return command
}

func newEnsureConfiguredCommand() *cobra.Command {
	var preset, buildDir string
	command := &cobra.Command{
		Use:    "ensure-configured",
		Short:  "Configure a managed build tree only when stale",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return cmdConfig(configOptions{Preset: preset, BuildDir: buildDir, IfStale: true}, nil)
		},
	}
	command.Flags().StringVarP(&preset, "preset", "p", "", "Configure preset")
	command.Flags().StringVarP(&buildDir, "build", "b", "", "CMake build directory")
	command.MarkFlagsMutuallyExclusive("preset", "build")
	registerPresetAndBuildCompletions(command)
	return command
}

func newBuildCommand(rawArgs ...string) *cobra.Command {
	var options buildOptions
	command := &cobra.Command{
		Use:               "build [target...] [-- build-tool-args...]",
		Aliases:           []string{"b"},
		Short:             "Build the project",
		ValidArgsFunction: completeBuildTargets(&options.treeOptions, rawArgs),
		RunE: func(command *cobra.Command, args []string) error {
			targets, passthrough := splitPassthrough(command, args)
			return cmdBuild(targets, passthrough, options)
		},
	}
	addVariantFlags(command, &options.variantOptions)
	flags := command.Flags()
	flags.StringArrayVarP(&options.TargetFlags, "target", "t", nil, "Build target (repeatable)")
	flags.BoolVar(&options.CleanFirst, "clean-first", false, "Clean targets before building")
	flags.BoolVarP(&options.Interactive, "interactive", "i", false, "Select a target interactively")
	_ = command.RegisterFlagCompletionFunc("target", completeTargetFlag(&options.treeOptions, false))
	return command
}

func newRunCommand(rawArgs ...string) *cobra.Command {
	var options runOptions
	command := &cobra.Command{
		Use:               "run [target] [-- program-args...]",
		Aliases:           []string{"r"},
		Short:             "Build and run an executable",
		ValidArgsFunction: completeRunTargets(&options.treeOptions, rawArgs),
		RunE: func(command *cobra.Command, args []string) error {
			positional, passthrough := splitPassthrough(command, args)
			if len(positional) > 1 {
				return fmt.Errorf("accepts at most 1 target, received %d", len(positional))
			}
			target := ""
			if len(positional) == 1 {
				target = positional[0]
			}
			if options.Target != "" {
				if target != "" {
					return fmt.Errorf("pass either a positional target or --target, not both")
				}
				target = options.Target
			}
			options.ProgramArgs = passthrough
			return cmdRun(target, options, command.OutOrStdout(), command.ErrOrStderr())
		},
	}
	addVariantFlags(command, &options.variantOptions)
	flags := command.Flags()
	flags.StringVarP(&options.Target, "target", "t", "", "Executable target")
	flags.BoolVar(&options.NoBuild, "no-build", false, "Run without building")
	_ = command.RegisterFlagCompletionFunc("target", completeTargetFlag(&options.treeOptions, true))
	return command
}

func newTestCommand() *cobra.Command {
	var options testOptions
	command := &cobra.Command{Use: "test [pattern...] [-- ctest-args...]", Aliases: []string{"t"}, Short: "Build and run tests", RunE: func(command *cobra.Command, args []string) error {
		patterns, passthrough := splitPassthrough(command, args)
		options.CTestArgs = passthrough
		return cmdTest(patterns, options)
	}}
	addVariantFlags(command, &options.variantOptions)
	flags := command.Flags()
	flags.Lookup("verbose").Usage = "Enable verbose CTest output"
	flags.StringArrayVarP(&options.BuildTargets, "target", "t", nil, "Build target (repeatable)")
	flags.StringArrayVarP(&options.Labels, "label", "L", nil, "CTest label (repeatable)")
	flags.BoolVar(&options.NoBuild, "no-build", false, "Run tests without building")
	_ = command.RegisterFlagCompletionFunc("target", completeTargetFlag(&options.treeOptions, false))
	return command
}

func newInstallCommand() *cobra.Command {
	var options installOptions
	command := &cobra.Command{Use: "install", Short: "Build and install the project", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		return cmdInstall(options)
	}}
	addVariantFlags(command, &options.variantOptions)
	flags := command.Flags()
	flags.StringVar(&options.Prefix, "prefix", "", "Installation prefix")
	flags.StringVar(&options.Component, "component", "", "Installation component")
	flags.BoolVar(&options.NoBuild, "no-build", false, "Install without building")
	flags.BoolVar(&options.Strip, "strip", false, "Strip installed binaries")
	return command
}

func newPrepareCommand() *cobra.Command {
	var options variantOptions
	var buck buckSelection

	command := &cobra.Command{
		Use:   "prepare [source...] | prepare [//pkg:target] <source>",
		Short: "Prepare tooling inputs with Ninja or a Buck2 target",
		Args:  cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			workspace, err := buck.workspace(command, args, "prepare")
			if err != nil {
				return exitErr(2, err)
			}
			if workspace != nil {
				return buckPrepare(workspace, args)
			}
			return cmdPrepare(args, options)
		},
	}
	addVariantFlags(command, &options)
	addBuckModifiers(command, &buck)
	command.Flags().BoolVar(&buck.Force, "buck2", false, "Find the Buck2 owner of one source file")
	return command
}

func newTUCommand() *cobra.Command {
	var options variantOptions
	command := &cobra.Command{
		Use:               "build-tu [source-or-target...]",
		Aliases:           []string{"tu"},
		Short:             "Build translation units by source path or object target",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeTUArgs(&options.treeOptions),
		RunE: func(_ *cobra.Command, args []string) error {
			return cmdTU(args, options)
		},
	}
	addVariantFlags(command, &options)
	return command
}

func newFmtCommand() *cobra.Command {
	var options fmtOptions
	var buck buckSelection
	options.Jobs = defaultJobs()
	command := &cobra.Command{Use: "fmt [path... | label...]", Aliases: []string{"f"}, Short: "Format source files with clang-format (Buck2 defaults to configured workspace sources)", Args: cobra.ArbitraryArgs, RunE: func(command *cobra.Command, args []string) error {
		workspace, err := buck.workspace(command, args, "fmt")
		if err != nil {
			return exitErr(2, err)
		}
		if workspace != nil {
			buck.JSON = options.JSON
			buck.Diff = options.Diff
			buck.All = options.All
			if len(args) == 0 && !command.Flags().Changed("fix") {
				buck.Fix = !options.Check && !options.DryRun && !options.Diff
			}
			return buckCheck(workspace, "fmt", args, buck.CheckOptions)
		}
		if len(args) > 0 && options.HasAny() {
			return exitErr(2, fmt.Errorf("pass path(s), or one format scope"))
		}
		if options.Jobs <= 0 {
			return exitErr(2, fmt.Errorf("--jobs must be positive"))
		}
		return cmdFmt(args, options, command.OutOrStdout(), command.ErrOrStderr())
	}}
	flags := command.Flags()
	flags.BoolVarP(&options.All, "all", "a", false, "Recheck every configured Buck2 source, or format all tracked files outside Buck2")
	flags.BoolVarP(&options.Staged, "staged", "s", false, "Format only staged files")
	flags.BoolVarP(&options.Unstaged, "unstaged", "u", false, "Format only unstaged files")
	flags.StringVar(&options.Commit, "commit", "", "Format files changed by one commit")
	flags.StringVar(&options.Branch, "branch", "", "Format files changed from a merge base (default: origin/main or main)")
	flags.Lookup("branch").NoOptDefVal = "auto"
	flags.IntVarP(&options.Jobs, "jobs", "j", options.Jobs, "Parallel jobs")
	flags.BoolVarP(&options.DryRun, "dry-run", "d", false, "Check formatting without modifying files")
	flags.BoolVar(&options.Check, "check", false, "Check formatting without modifying files (alias for --dry-run)")
	flags.BoolVar(&options.Diff, "diff", false, "Show unified diff of formatting changes without modifying files")
	flags.BoolVar(&options.JSON, "json", false, "Emit machine-readable JSON output")
	flags.BoolVarP(&options.Verbose, "verbose", "v", false, "Print verbose output")
	command.MarkFlagsMutuallyExclusive("all", "staged", "unstaged", "commit", "branch")
	addBuckChecks(command, &buck)
	command.Flags().BoolVar(&buck.Fix, "fix", false, "Apply Buck2 formatting changes (labels are read-only by default)")
	for _, flag := range []string{"check", "dry-run", "diff"} {
		command.MarkFlagsMutuallyExclusive("fix", flag)
	}
	return command
}

func newLintCommand() *cobra.Command {
	var options lintOptions
	var buck buckSelection
	options.Jobs = defaultJobs()
	command := &cobra.Command{Use: "lint [path... | label...]", Aliases: []string{"l"}, Short: "Lint source files with clang-tidy (Buck2 defaults to configured workspace targets)", Args: cobra.ArbitraryArgs, RunE: func(command *cobra.Command, args []string) error {
		workspace, err := buck.workspace(command, args, "lint")
		if err != nil {
			return exitErr(2, err)
		}
		if workspace != nil {
			buck.JSON = options.JSON
			buck.Fix = options.Fix
			buck.All = options.All
			return buckCheck(workspace, "lint", args, buck.CheckOptions)
		}
		if len(args) > 0 && (options.Interactive || options.HasAny()) {
			return exitErr(2, fmt.Errorf("pass path(s), or one lint scope"))
		}
		if options.Jobs <= 0 {
			return exitErr(2, fmt.Errorf("--jobs must be positive"))
		}
		return cmdLint(args, options, command.OutOrStdout(), command.ErrOrStderr())
	}}
	flags := command.Flags()
	addTreeFlags(flags, &options.treeOptions)
	registerTreeFlagCompletions(command, &options.treeOptions)
	flags.BoolVarP(&options.Interactive, "interactive", "i", false, "Select a file from compile_commands.json")
	flags.BoolVarP(&options.All, "all", "a", false, "Recheck every configured Buck2 translation unit, or lint all tracked files with CMake")
	flags.BoolVarP(&options.Staged, "staged", "s", false, "Lint only staged files")
	flags.BoolVarP(&options.Unstaged, "unstaged", "u", false, "Lint only unstaged files")
	flags.StringVar(&options.Commit, "commit", "", "Lint files changed by one commit")
	flags.StringVar(&options.Branch, "branch", "", "Lint files changed from a merge base (default: origin/main or main)")
	flags.Lookup("branch").NoOptDefVal = "auto"
	flags.IntVarP(&options.Jobs, "jobs", "j", options.Jobs, "Parallel jobs")
	flags.BoolVar(&options.Fix, "fix", false, "Apply suggested fixes")
	flags.BoolVarP(&options.WarningsAsErrors, "warnings-as-errors", "W", false, "Treat warnings as errors")
	flags.BoolVar(&options.JSON, "json", false, "Emit machine-readable JSON output")
	flags.BoolVarP(&options.Verbose, "verbose", "v", false, "Print verbose output")
	command.MarkFlagsMutuallyExclusive("interactive", "all", "staged", "unstaged", "commit", "branch")
	addBuckChecks(command, &buck)
	return command
}

func newEnvCommand() *cobra.Command {
	return &cobra.Command{Use: "env", Short: "Print the project environment", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmdEnv(cmd.OutOrStdout()) }}
}

func newShellCommand() *cobra.Command {
	return &cobra.Command{Use: "shell [-- command...]", Short: "Enter the project environment", RunE: func(command *cobra.Command, args []string) error {
		positional, passthrough := splitPassthrough(command, args)
		if len(positional) > 0 {
			return fmt.Errorf("unexpected argument %q (use `cmk shell -- <cmd>` to run a command)", positional[0])
		}
		return cmdShell(passthrough, command.OutOrStdout(), command.ErrOrStderr())
	}}
}

func newCleanCommand() *cobra.Command {
	var all, prune bool
	command := &cobra.Command{Use: "clean", Short: "Inspect or clean the dependency store", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		return cmdClean(all, prune)
	}}
	command.Flags().BoolVar(&all, "all", false, "Remove the entire dependency store")
	command.Flags().BoolVar(&prune, "prune", false, "Remove unreferenced store entries")
	command.MarkFlagsMutuallyExclusive("all", "prune")
	return command
}

func newDoctorCommand() *cobra.Command {
	return &cobra.Command{Use: "doctor", Short: "Report the resolved project setup", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmdDoctor(cmd.OutOrStdout()) }}
}

func newVersionCommand(version string) *cobra.Command {
	return &cobra.Command{Use: "version", Short: "Print the cmk version", Args: cobra.NoArgs, Run: func(command *cobra.Command, _ []string) {
		fmt.Fprintln(command.OutOrStdout(), "cmk", version)
	}}
}

func Run(args []string, stdout, stderr io.Writer, version string) int {
	command := newRootCommand(version, args...)
	command.SetArgs(args)
	command.SetOut(stdout)
	command.SetErr(stderr)
	if err := command.Execute(); err != nil {
		if code, ok := commandSignalExitCode(err); ok {
			return code
		}
		var codeErr *exitCodeError
		if errors.As(err, &codeErr) {
			if !codeErr.silent && codeErr.err != nil {
				fmt.Fprintln(stderr, "cmk:", codeErr.err)
			}
			return codeErr.code
		}
		fmt.Fprintln(stderr, "cmk:", err)
		return 1
	}
	return 0
}
