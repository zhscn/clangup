package cmk

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/archive"
	"github.com/zhscn/cxxmodules/buck"
)

const (
	rulesRevision = "cba4b2bc0851d8eaca6f0949c4f0a44e7197bbc6"
	rulesSHA256   = "00affc4b9c6744881f9bbb3f7c18905334ad27f970ba1e9d54ed62defa7d517b"
)

func newBuckProject(dir string, stderr io.Writer) error {
	dest, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	path, _, err := download("https://codeload.github.com/zhscn/rules_cpp/tar.gz/"+rulesRevision, rulesSHA256)
	if err != nil {
		return err
	}
	// download trusts cache hits. Verify cached code before running the generator.
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != rulesSHA256 {
		return fmt.Errorf("rules_cpp checksum mismatch, remove %s and retry", path)
	}
	tmp, err := os.MkdirTemp("", "cmk-rules-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := archive.ExtractReader(bytes.NewReader(data), tmp, archive.TarGzStripRoot); err != nil {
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
