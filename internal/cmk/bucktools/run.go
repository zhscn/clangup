package bucktools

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
)

type Options struct {
	Root, Executable      string
	Modifiers             []string
	Deps, Fix, Diff, JSON bool
	Out, Err              io.Writer
}

func (o Options) run(args ...string) ([]byte, error) {
	cmd := exec.Command(o.Executable, args...)
	cmd.Dir = o.Root
	cmd.Stderr = o.Err
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("buck2 %s: %w", args[0], err)
	}
	return data, nil
}

func (o Options) config() (string, error) {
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

func (o Options) bxl(config, entry string, args []string, dest any) error {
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

func (o Options) artifact(path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("expected a workspace-relative artifact, got %q", path)
	}
	return filepath.Join(o.Root, path), nil
}

func (o Options) reports(config, kind string, targets []string) ([]checkReport, error) {
	var args []string
	if o.Deps {
		args = append(args, "--deps", "true")
	}
	for _, target := range targets {
		args = append(args, "--target", target)
	}
	var dirs []string
	if err := o.bxl(config, "check.bxl:dirs", args, &dirs); err != nil {
		return nil, err
	}
	extra, err := configArgs(kind, dirs)
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)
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

func (o Options) Check(kind string, targets []string) (bool, error) {
	config, err := o.config()
	if err != nil {
		return false, err
	}
	reports, err := o.reports(config, kind, targets)
	if err != nil {
		return false, err
	}
	if o.Fix {
		changed, err := applyFixes(o.Root, kind, reports)
		if err != nil {
			return false, err
		}
		if len(changed) > 0 {
			for _, path := range changed {
				fmt.Fprintln(o.Err, "Updated", path)
			}
			reports, err = o.reports(config, kind, targets)
			if err != nil {
				return false, err
			}
		}
	}
	result := summarize(reports, o.Diff)
	if o.JSON {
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

func (o Options) Query(kind string, args []string) error {
	config, err := o.config()
	if err != nil {
		return err
	}
	var result struct{ Path string }
	if err := o.bxl(config, "ide.bxl:"+kind, args, &result); err != nil {
		return err
	}
	path, err := o.artifact(result.Path)
	if err != nil {
		return err
	}
	if kind == "prepare" {
		_, err = fmt.Fprintln(o.Out, path)
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = o.Out.Write(data)
	return err
}

// ModuleSources requests only the selected source artifacts, including generated units.
func (o Options) ModuleSources(targets []string) ([]string, error) {
	config, err := o.config()
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		// In the external BXL cell //... would select the tools themselves.
		out, err := o.run("uquery", `kind("^module_(library|binary)$", //...)`)
		if err != nil {
			return nil, err
		}
		targets = strings.Fields(string(out))
		if len(targets) == 0 {
			return nil, fmt.Errorf("no rules_cppm module targets found in //...")
		}
	}
	var args, paths []string
	for _, target := range targets {
		args = append(args, "--target", target)
	}
	if err := o.bxl(config, "ide.bxl:sources", args, &paths); err != nil {
		return nil, err
	}

	for i, path := range paths {
		paths[i], err = o.artifact(path)
		if err != nil {
			return nil, err
		}
	}
	return paths, nil
}
