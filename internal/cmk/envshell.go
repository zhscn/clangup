package cmk

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// envEntry is one variable of the developer environment: either set
// outright or prepended (colon-separated) to the inherited value.
type envEntry struct {
	Key     string
	Val     string
	Prepend bool
}

// composeEnv builds the nix-develop-style project environment: the
// toolchain on PATH, CC/CXX, every dep prefix on CMAKE_PREFIX_PATH and
// PKG_CONFIG_PATH (plus their bin dirs on PATH), and the expanded [env]
// section from cmk.yaml.
func composeEnv(p *Project, tc *Toolchain) []envEntry {
	var entries []envEntry

	var pathDirs []string
	names := sortedDepNames(p.Cfg.Deps)
	var prefixes []string
	for _, n := range names {
		pfx, err := p.depPrefix(n)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cmk: note: %v\n", err)
			continue
		}
		prefixes = append(prefixes, pfx)
		if st, err := os.Stat(filepath.Join(pfx, "bin")); err == nil && st.IsDir() {
			pathDirs = append(pathDirs, filepath.Join(pfx, "bin"))
		}
	}

	env := p.projectEnv(tc, p.vars(), "")
	maps.Copy(env, p.toolchainEnv(tc, "", pathDirs...))
	if sym := tc.symbolizer(); sym != "" {
		if _, overridden := p.Cfg.Env["LLVM_SYMBOLIZER_PATH"]; !overridden {
			entries = append(entries, envEntry{"LLVM_SYMBOLIZER_PATH", sym, false})
		}
	}
	// Same ccache reuse settings cmk build uses, so a manual ninja inside
	// `cmk shell` / under `cmk env` shares cache across worktrees too.
	cc := p.ccacheEnv()
	for _, k := range []string{"CCACHE_BASEDIR", "CCACHE_NOHASHDIR"} {
		if v, ok := cc[k]; ok {
			entries = append(entries, envEntry{k, v, false})
		}
	}
	if len(prefixes) > 0 {
		entries = append(entries, envEntry{"CMAKE_PREFIX_PATH", strings.Join(prefixes, ":"), true})
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		_, explicit := p.Cfg.Env[k]
		entries = append(entries, envEntry{k, env[k], (k == "PKG_CONFIG_PATH" && !tc.hasSysroot() || k == "PATH") && !explicit})
	}
	return entries
}

// projectToolchain opens the project and resolves its toolchain.
func projectToolchain() (*Project, *Toolchain, error) {
	p, err := openProject()
	if err != nil {
		return nil, nil, err
	}
	if p.Managed {
		if _, err := p.buildTools(); err != nil {
			return nil, nil, err
		}
	}
	tc, err := p.toolchain()
	if err != nil {
		return nil, nil, err
	}
	return p, tc, nil
}

// cmdEnv prints POSIX exports for the project environment, for
// `eval "$(cmk env)"` or direnv.
func cmdEnv(out io.Writer) error {
	p, tc, err := projectToolchain()
	if err != nil {
		return err
	}
	for _, e := range composeEnv(p, tc) {
		if e.Prepend {
			// merge with the caller's value at eval time
			fmt.Fprintf(out, "export %s=\"%s${%s:+:$%s}\"\n", e.Key, e.Val, e.Key, e.Key)
		} else {
			fmt.Fprintf(out, "export %s=\"%s\"\n", e.Key, e.Val)
		}
	}
	return nil
}

// cmdShell runs an interactive shell (or, after --, a command) inside
// the project environment.
func cmdShell(command []string, out, errOut io.Writer) error {
	if os.Getenv("CMK_SHELL") != "" {
		return errors.New("already inside a cmk shell")
	}
	p, tc, err := projectToolchain()
	if err != nil {
		return err
	}

	env := os.Environ()
	for _, e := range composeEnv(p, tc) {
		val := e.Val
		if e.Prepend {
			if old := os.Getenv(e.Key); old != "" {
				val += ":" + old
			}
		}
		env = append(env, e.Key+"="+val)
	}
	env = append(env, "CMK_SHELL=1")

	var cmd *exec.Cmd
	if len(command) > 0 {
		// exec.Command resolves a bare name before cmd.Env takes effect.
		cmd = exec.Command("env", append([]string{"--"}, command...)...)
	} else {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		fmt.Fprintf(errOut, "cmk: entering project shell (exit to leave)\n")
		cmd = exec.Command(shell)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = errOut
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return &exitCodeError{code: ee.ExitCode(), silent: true, err: ee}
		}
		return err
	}
	return nil
}
