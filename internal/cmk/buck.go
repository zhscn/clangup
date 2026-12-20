package cmk

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zhscn/cxxmodules/buck"
)

const rulesRepo = "https://github.com/zhscn/rules_cpp.git"

var rulesTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func resolveRulesTag(version string) (string, string, error) {
	pattern := "refs/tags/v*"
	if version != "latest" {
		version = "v" + strings.TrimPrefix(version, "v")
		if !rulesTag.MatchString(version) {
			return "", "", fmt.Errorf("expected a rules_cpp version like v0.1.0")
		}
		pattern = "refs/tags/" + version
	}
	// Ask Git for numeric version order and include peeled annotated tags.
	out, err := exec.Command("git", "ls-remote", "--tags", "--sort=-v:refname", rulesRepo, pattern, pattern+"^{}").Output()
	if err != nil {
		return "", "", fmt.Errorf("listing rules_cpp tags: %w", err)
	}
	var tag, commit string
	for line := range strings.Lines(string(out)) {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\trefs/tags/")
		name, peeled := strings.CutSuffix(ref, "^{}")
		if !ok || !fullShaRe.MatchString(sha) || !rulesTag.MatchString(name) {
			continue
		}
		if tag == "" || (name == tag && peeled) {
			tag, commit = name, sha
		}
	}
	if tag == "" {
		if version != "latest" {
			return "", "", fmt.Errorf("rules_cpp tag %s not found", version)
		}
		return "", "", fmt.Errorf("no stable rules_cpp tags found")
	}
	return tag, commit, nil
}

func newBuckProject(dir, version string, stderr io.Writer) error {
	dest, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	tag, commit, err := resolveRulesTag(version)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "cmk-rules-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := gitCheckout(tmp, rulesRepo, tag, commit); err != nil {
		return err
	}
	cmd := exec.Command("python3", "-I", filepath.Join(tmp, "new.py"), dest)
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("creating rules_cpp project: %w", err)
	}
	if err := exec.Command("git", "init", "-q", dest).Run(); err != nil {
		fmt.Fprintln(stderr, "cmk: warning: git init failed:", err)
	}
	fmt.Fprintf(stderr, "cmk: created %s\n  cd %q && ./buck2 run toolchains//:doctor\n  cmk modules check //app:app\n  ./buck2 run //app:app -m release\n", dir, dir)
	return nil
}

// Explicit paths and build-tree options keep their existing meaning in mixed workspaces.
func moduleBuckRoot(args []string, opts moduleCheckOptions) (string, error) {
	labels := 0
	for _, arg := range args {
		if cell, _, ok := strings.Cut(arg, "//"); ok && !strings.Contains(cell, "/") {
			if strings.ContainsAny(arg, "[]\r\n") || strings.HasPrefix(arg, "-") {
				return "", fmt.Errorf("expected a Buck2 target label, got %q", arg)
			}
			labels++
		}
	}
	explicit := labels > 0 || len(opts.Modifiers) > 0
	if labels != len(args) || opts.BuildDir != "" || opts.Config != "" || opts.Preset != "" {
		if explicit {
			return "", fmt.Errorf("cannot combine Buck2 targets or modifiers with source directories or CMake tree flags")
		}
		return "", nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if !explicit && (fileExists(filepath.Join(dir, configFileName)) || fileExists(filepath.Join(dir, "CMakeCache.txt"))) {
			return "", nil
		}
		if fileExists(filepath.Join(dir, ".buckconfig")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if dir == parent {
			break
		}
		dir = parent
	}
	if explicit {
		return "", fmt.Errorf("no Buck2 workspace (.buckconfig) found")
	}
	return "", nil
}

func checkBuckTargets(root string, targets []string, opts moduleCheckOptions, stderr io.Writer) (*moduleCheckReport, error) {
	exe := filepath.Join(root, "buck2")
	if !fileExists(exe) {
		exe = "buck2"
	}
	run := func(args ...string) ([]string, error) {
		cmd := exec.Command(exe, args...)
		cmd.Dir = root
		cmd.Stderr = stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("buck2 %s: %w", args[0], err)
		}
		lines := strings.TrimRight(string(out), "\r\n")
		if lines == "" {
			return nil, nil
		}
		return strings.Split(lines, "\n"), nil
	}
	if len(targets) == 0 {
		var err error
		targets, err = run("uquery", `kind("^module_(library|binary)$", //...)`)
		if err != nil {
			return nil, err
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("no rules_cpp module targets found in //...")
		}
	}
	args := []string{"build", "--show-full-simple-output"}
	for _, m := range opts.Modifiers {
		args = append(args, "-m", m)
	}
	for _, t := range targets {
		args = append(args, t+"[module-sources]")
	}
	paths, err := run(args...)
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return buck.Check(paths, cwd, buck.Options{Advisory: opts.Advisory, StrictNames: opts.StrictNames, ModuleName: opts.ModuleName})
}
