package cmk

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zhscn/clangup/internal/cmk/buckproject"
	"github.com/zhscn/clangup/internal/cmk/bucktools"
	"github.com/zhscn/cxxmodules/buck"
)

const rulesRepo = "https://github.com/zhscn/rules_cppm.git"

var rulesTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var preCxxModuleTag = regexp.MustCompile(`^v0\.[0-4]\.`)

func resolveRulesTag(version string) (string, string, error) {
	pattern := "refs/tags/v*"
	if version != "latest" {
		version = "v" + strings.TrimPrefix(version, "v")
		if !rulesTag.MatchString(version) {
			return "", "", fmt.Errorf("expected a rules_cppm version like v0.5.0")
		}
		pattern = "refs/tags/" + version
	}
	// Ask Git for numeric version order and include peeled annotated tags.
	out, err := exec.Command("git", "ls-remote", "--tags", "--sort=-v:refname", rulesRepo, pattern, pattern+"^{}").Output()
	if err != nil {
		return "", "", fmt.Errorf("listing rules_cppm tags: %w", err)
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
			return "", "", fmt.Errorf("rules_cppm tag %s not found", version)
		}
		return "", "", fmt.Errorf("no stable rules_cppm tags found")
	}
	if preCxxModuleTag.MatchString(tag) {
		return "", "", fmt.Errorf("rules_cppm %s lacks cxx_module: the Buck2 template requires v0.5.0 or newer", tag)
	}
	return tag, commit, nil
}

func newBuckProject(dir, version string, gcc bool, stderr io.Writer) error {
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
	if err := buckproject.Create(dest, tmp, gcc); err != nil {
		return fmt.Errorf("creating Buck2 project with rules_cppm %s: %w", tag, err)
	}
	if err := exec.Command("git", "init", "-q", dest).Run(); err != nil {
		fmt.Fprintln(stderr, "cmk: warning: git init failed:", err)
	}
	fmt.Fprintf(stderr, "cmk: created %s\n  cd %q && ./buck2 run toolchains//:doctor\n  ./buck2 test //math:math\n  ./buck2 run //app:app -m release\n", dir, dir)
	return nil
}

// Explicit paths and build-tree options keep their existing meaning in mixed workspaces.
func moduleBuckRoot(args []string, opts moduleCheckOptions) (string, error) {
	labels := 0
	for _, arg := range args {
		if buckLabel(arg) {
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
	return findBuckRoot(explicit)
}

func findBuckRoot(explicit bool) (string, error) {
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
	tools := bucktools.Options{Root: root, Executable: buckExecutable(root), Modifiers: opts.Modifiers, Err: stderr}
	paths, err := tools.ModuleSources(targets)
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return buck.Check(paths, cwd, buck.Options{Advisory: opts.Advisory, StrictNames: opts.StrictNames, ModuleName: opts.ModuleName})
}
