package clangup

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/zhscn/clangup/internal/projectfile"
)

func resolveProject(o SyncOptions) (*ProjectEnvironment, error) {
	p, err := currentProject()
	if err != nil {
		return nil, invalidRequest(err)
	}
	env, err := p.Sync(o)
	if err != nil {
		return nil, installFailure(err)
	}
	return env, nil
}

func runProject(cmd *cobra.Command, format string, o SyncOptions) error {
	if err := validateOutputFormat(format); err != nil {
		return invalidRequest(err)
	}
	env, err := resolveProject(o)
	if err != nil {
		return err
	}
	if format == "json" {
		return writeJSON(cmd, env)
	}
	paths := env.paths()
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", name, paths[name])
	}
	return nil
}

func syncFlags(cmd *cobra.Command, o *SyncOptions) {
	cmd.Flags().BoolVar(&o.Locked, "locked", false, "Require matching host pins in cmk.lock and keep it unchanged")
	cmd.Flags().BoolVar(&o.Offline, "offline", false, "Use installed tools only")
}

func newSyncCommand() *cobra.Command {
	var o SyncOptions
	var format string
	cmd := &cobra.Command{Use: "sync", Short: "Install the tools in clangup.yaml and record host pins in cmk.lock", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runProject(cmd, format, o) }}
	syncFlags(cmd, &o)
	cmd.Flags().StringVar(&format, "format", "text", outputFormatHelp)
	return cmd
}

func newExecCommand() *cobra.Command {
	var o SyncOptions
	cmd := &cobra.Command{Use: "exec [flags] -- <command> [args...]", Short: "Sync the project and run a command with its tools", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := resolveProject(o)
			if err != nil {
				return err
			}
			// Replacing the process preserves the command's signals and exit status.
			for key, value := range env.variables() {
				if err := os.Setenv(key, value); err != nil {
					return err
				}
			}
			path, err := exec.LookPath(args[0])
			if err != nil {
				return err
			}
			return syscall.Exec(path, args, os.Environ())
		}}
	syncFlags(cmd, &o)
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func (env *ProjectEnvironment) paths() map[string]string {
	paths := map[string]string{}
	if env.Toolchain != nil {
		paths["prefix"] = env.Toolchain.Install.Prefix
	}
	for name, t := range env.Tools {
		paths[name] = t.Path
	}
	return paths
}

func (env *ProjectEnvironment) variables() map[string]string {
	vars := map[string]string{}
	var dirs []string
	for _, name := range slices.Sorted(maps.Keys(env.Tools)) {
		dirs = append(dirs, filepath.Dir(env.Tools[name].Path))
	}
	if env.Toolchain != nil {
		inst := env.Toolchain.Install
		dirs = append(dirs, filepath.Join(inst.Prefix, "bin"))
		vars["CC"] = inst.CC
		vars["CXX"] = inst.CXX
	}
	if len(dirs) > 0 {
		if path := os.Getenv("PATH"); path != "" {
			dirs = append(dirs, path)
		}
		vars["PATH"] = strings.Join(dirs, string(os.PathListSeparator))
	}
	return vars
}

func (env *ProjectEnvironment) printShell(w io.Writer) error {
	vars := env.variables()
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		if _, err := fmt.Fprintf(w, "export %s='%s'\n", key, strings.ReplaceAll(vars[key], "'", "'\"'\"'")); err != nil {
			return err
		}
	}
	return nil
}

// Buck2 reads these paths before analysis. Absolute paths stay in the
// checkout's ignored directory so the same lock works on other machines.
func (env *ProjectEnvironment) writeLocal() error {
	dir := filepath.Join(env.Root, ".clangup")
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	var config strings.Builder
	config.WriteString("[clangup]\n")
	paths := env.paths()
	if env.Toolchain != nil && env.Toolchain.Install != nil && env.Toolchain.Install.BuildInputs != nil {
		fmt.Fprintf(&config, "identity = %s\n", env.Toolchain.Install.BuildInputs.identity())
	}
	for _, key := range slices.Sorted(maps.Keys(paths)) {
		if strings.ContainsAny(paths[key], "\r\n") {
			return fmt.Errorf("invalid path for %s", key)
		}
		fmt.Fprintf(&config, "%s = %s\n", key, paths[key])
	}
	if err := projectfile.WriteChanged(filepath.Join(dir, "environment.json"), append(data, '\n')); err != nil {
		return err
	}
	return projectfile.WriteChanged(filepath.Join(dir, "tools.buckconfig"), []byte(config.String()))
}
