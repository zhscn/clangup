package bucktools

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Workspace struct {
	Root, Executable string
	Modifiers        []string
	Out, Err         io.Writer
}

func (o Workspace) run(args ...string) ([]byte, error) {
	cmd := exec.Command(o.Executable, args...)
	cmd.Dir = o.Root
	cmd.Stderr = o.Err
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("buck2 %s: %w", args[0], err)
	}
	return data, nil
}

func (o Workspace) config() (string, error) {
	// Ask Buck2 to resolve includes and aliases before adding our private cell.
	raw, err := o.run("audit", "config", "--json", "cells", "repositories", "cell_aliases")
	if err != nil {
		return "", err
	}
	var cells map[string]string
	if err := json.Unmarshal(raw, &cells); err != nil {
		return "", fmt.Errorf("reading Buck2 cell definitions: %w", err)
	}
	section := "repositories"
	for key, value := range cells {
		if strings.HasPrefix(key, "cells.") {
			section = "cells"
		}
		if strings.HasSuffix(key, ".cmk_bxl") || filepath.Clean(value) == ".cmk_bxl" {
			return "", fmt.Errorf("Buck2 cell cmk_bxl or its path .cmk_bxl is already in use")
		}
	}
	if _, err := os.Lstat(filepath.Join(o.Root, ".cmk_bxl")); !os.IsNotExist(err) {
		return "", fmt.Errorf("cannot overlay existing workspace path .cmk_bxl")
	}
	return cellConfig(section)
}

func (o Workspace) bxl(config, entry string, args []string, dest any) error {
	cmd := []string{"bxl", "--config-file", config, "cmk_bxl//:" + entry}
	for _, m := range o.Modifiers {
		cmd = append(cmd, "-m", m)
	}
	cmd = append(cmd, "--")
	output, err := o.run(append(cmd, args...)...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(output, dest); err != nil {
		return fmt.Errorf("reading BXL results: %w", err)
	}
	return nil
}

func (o Workspace) artifact(path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("expected a workspace-relative artifact, got %q", path)
	}
	return filepath.Join(o.Root, path), nil
}

// CheckOptions controls the requested checks and their output. Source queries
// share the workspace configuration but never apply fixes.
type CheckOptions struct {
	All, Deps, Fix, Diff, JSON bool
}

func checkArgs(targets []string, deps bool) []string {
	var args []string
	if deps {
		args = append(args, "--deps", "true")
	}
	for _, target := range targets {
		args = append(args, "--target", target)
	}
	return args
}

func (o Workspace) reports(config, kind string, targets []string, deps bool, refresh string) ([]checkReport, error) {
	args := checkArgs(targets, deps)
	var dirs []string
	if err := o.bxl(config, "check.bxl:dirs", args, &dirs); err != nil {
		return nil, err
	}
	extra, err := configArgs(kind, dirs)
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)
	if refresh != "" {
		args = append(args, "--refresh", refresh)
	}
	var paths map[string]string
	if err := o.bxl(config, "check.bxl:"+kind, args, &paths); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no matching C++ targets")
	}
	var reports []checkReport
	for _, label := range slices.Sorted(maps.Keys(paths)) {
		path, err := o.artifact(paths[label])
		if err != nil {
			return nil, err
		}
		report, err := readReport(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		report.Target = label
		reports = append(reports, report)
	}
	return reports, nil
}

func (o Workspace) Check(kind string, targets []string, opts CheckOptions) (bool, error) {
	config, err := o.config()
	if err != nil {
		return false, err
	}
	if kind == "syntax" {
		var failures []string
		if err := o.bxl(config, "syntax.bxl:check", checkArgs(targets, opts.Deps), &failures); err != nil {
			return false, err
		}
		if len(failures) > 0 {
			fmt.Fprintln(o.Err, "Syntax checks failed for", strings.Join(failures, ", "))
		}
		return len(failures) != 0, nil
	}
	// A full check gets fresh action keys. Reuse them when verifying fixes.
	var refresh string
	if opts.All {
		refresh = rand.Text()
	}
	reports, err := o.reports(config, kind, targets, opts.Deps, refresh)
	if err != nil {
		return false, err
	}
	if opts.Fix {
		changed, err := applyFixes(o.Root, kind, reports)
		if err != nil {
			return false, err
		}
		if len(changed) > 0 {
			for _, path := range changed {
				fmt.Fprintln(o.Err, "Updated", path)
			}
			reports, err = o.reports(config, kind, targets, opts.Deps, refresh)
			if err != nil {
				return false, err
			}
		}
	}
	result := summarize(o.Root, reports, opts.Diff)
	if opts.JSON {
		err = json.NewEncoder(o.Out).Encode(result)
	} else {
		for _, d := range result.Diagnostics {
			if _, err = fmt.Fprint(o.Out, d.Message); err != nil {
				break
			}
		}
	}
	return len(result.Diagnostics) != 0, err
}

func (o Workspace) idePath(kind string, args []string) (string, error) {
	config, err := o.config()
	if err != nil {
		return "", err
	}
	var result struct{ Path string }
	if err := o.bxl(config, "ide.bxl:"+kind, args, &result); err != nil {
		return "", err
	}
	return o.artifact(result.Path)
}

func (o Workspace) Impact(target string) error {
	path, err := o.idePath("impact", []string{"--target", target})
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = o.Out.Write(data)
	return err
}

// Database returns a materialized artifact for a single source or the selected graph.
func (o Workspace) Database(targets []string, file string, sourceOnly bool) (string, error) {
	var args []string
	for _, target := range targets {
		args = append(args, "--target", target)
	}
	if file != "" {
		return o.idePath("prepare", append(args, "--file", file))
	}
	if sourceOnly {
		args = append(args, "--source-only", "true")
	}
	return o.idePath("compdb", args)
}
