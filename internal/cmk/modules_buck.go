package cmk

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/zhscn/clangup/internal/cxxmodules"
)

// Buck resolves selects, package boundaries and generated sources. Keep the
// package-relative name for naming checks even when the file lives in buck-out.
func checkBuckModules(path, cwd string, opts moduleCheckOptions) (*moduleCheckReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var manifest struct {
		Version int               `json:"version"`
		Target  string            `json:"target"`
		Module  string            `json:"module"`
		Sources map[string]string `json:"sources"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("reading Buck module sources %s: %w", path, err)
	}
	if manifest.Version != 1 || manifest.Target == "" || manifest.Sources == nil {
		return nil, fmt.Errorf("%s: expected a rules_cpp [module-sources] manifest (version 1)", path)
	}

	opts.applyLayoutDefaults()
	report := &moduleCheckReport{Mode: "buck", Targets: 1, StrictNames: opts.StrictNames}
	var providers []cxxmodules.File
	for _, short := range slices.Sorted(maps.Keys(manifest.Sources)) {
		source := manifest.Sources[short]
		if !filepath.IsAbs(source) || !filepath.IsLocal(short) {
			return nil, fmt.Errorf("%s: invalid source path for %q", path, short)
		}
		unit, err := cxxmodules.ParseFile(source)
		if err != nil {
			return nil, fmt.Errorf("reading source for %s: %w", manifest.Target, err)
		}
		report.SourceFiles++
		if !unit.Kind.IsProvider() {
			continue
		}
		report.ModuleUnits++
		display := source
		if rel, err := filepath.Rel(cwd, source); err == nil && filepath.IsLocal(rel) {
			display = filepath.ToSlash(rel)
		}
		providers = append(providers, cxxmodules.File{Path: display, Unit: unit})
		root := manifest.Module
		if opts.ModuleName != "" {
			root = opts.ModuleName
		}
		if opts.StrictNames && root != "" {
			if msg := checkModulePathName(root, ".", short, opts, unit); msg != "" {
				report.Findings = append(report.Findings, cxxmodules.Finding{
					Code: "module-name-mismatch", Target: manifest.Target, File: display,
					Line: unit.DeclLine, Message: msg,
				})
			}
		}
	}
	report.Findings = append(report.Findings, cxxmodules.Check(manifest.Target, providers)...)
	return report, nil
}
