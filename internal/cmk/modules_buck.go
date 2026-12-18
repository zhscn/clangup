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

type buckNode struct {
	Module                           string
	Sources                          map[string]string
	Exports, Deps, Forward, External []string
}

// Buck resolves selects, package boundaries and generated sources. Keep the
// package-relative name for naming checks even when the file lives in buck-out.
func checkBuckModules(path, cwd string, opts moduleCheckOptions) (*moduleCheckReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var manifest struct {
		Graph   map[string]buckNode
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
	legacy := manifest.Graph == nil
	if legacy {
		manifest.Graph = map[string]buckNode{manifest.Target: {Module: manifest.Module, Sources: manifest.Sources}}
	}
	if _, ok := manifest.Graph[manifest.Target]; !ok {
		return nil, fmt.Errorf("missing graph root %s", manifest.Target)
	}
	report.Targets = len(manifest.Graph)
	graph := map[string]cxxmodules.Target{}
	for name, node := range manifest.Graph {
		t := cxxmodules.Target{Name: name, Direct: node.Deps, Forward: node.Forward, Incomplete: legacy || len(node.External) > 0}
		var providers []cxxmodules.File
		for _, short := range slices.Sorted(maps.Keys(node.Sources)) {
			source := node.Sources[short]
			if !filepath.IsAbs(source) || !filepath.IsLocal(short) {
				return nil, fmt.Errorf("%s: invalid source path for %q", path, short)
			}
			unit, err := cxxmodules.ParseFile(source)
			if err != nil {
				return nil, fmt.Errorf("reading source for %s: %w", name, err)
			}
			report.SourceFiles++

			display := source
			if rel, err := filepath.Rel(cwd, source); err == nil && filepath.IsLocal(rel) {
				display = filepath.ToSlash(rel)
			}
			f := cxxmodules.File{Path: display, Unit: unit}
			if node.Exports != nil && !slices.Contains(node.Exports, unit.Primary) {
				f.Visibility = "PRIVATE"
			}
			t.Files = append(t.Files, f)
			if !unit.Kind.IsProvider() {
				continue
			}
			report.ModuleUnits++
			providers = append(providers, cxxmodules.File{Path: display, Unit: unit})
			root := node.Module
			if opts.ModuleName != "" {
				root = opts.ModuleName
			}
			if opts.StrictNames && root != "" {
				if msg := checkModulePathName(root, ".", short, opts, unit); msg != "" {
					report.Findings = append(report.Findings, cxxmodules.Finding{
						Code: "module-name-mismatch", Target: name, File: display,
						Line: unit.DeclLine, Message: msg,
					})
				}
			}
		}
		report.Findings = append(report.Findings, cxxmodules.Check(name, providers)...)

		graph[name] = t
	}
	for name := range graph {
		report.Findings = append(report.Findings, cxxmodules.CheckGraph(graph, name, opts.Advisory)...)
	}
	if opts.Advisory {
		report.Findings = append(report.Findings, cxxmodules.ReviewVisibility(graph)...)
	}

	return report, nil
}
