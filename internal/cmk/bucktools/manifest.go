package bucktools

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/zhscn/clangup/internal/cmk/cxxmodules"
)

type node struct {
	Module                           string
	Sources                          map[string]string
	Exports, Deps, Forward, External []string
}

type manifest struct {
	Graph                 map[string]node
	Version               int
	Target, Configuration string
}

// checkManifests reads local module source manifests and displays paths relative to cwd.
// A consumer and its dependencies can all be selected as roots. Check shared
// nodes once while keeping distinct configured graphs separate.
func checkManifests(paths []string, cwd string, opts cxxmodules.Options) (*cxxmodules.Report, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("expected at least one module source manifest")
	}
	groups := map[string]map[string]node{}
	report := &cxxmodules.Report{Mode: "buck", StrictNames: opts.StrictNames, Findings: []cxxmodules.Finding{}}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var m manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("reading Buck module sources %s: %w", path, err)
		}
		if m.Version != 1 || m.Target == "" || m.Graph == nil {
			return nil, fmt.Errorf("%s: expected a Buck2 module source manifest (version 1)", path)
		}
		if _, ok := m.Graph[m.Target]; !ok {
			return nil, fmt.Errorf("%s: missing graph root %s", path, m.Target)
		}
		// cmk serializes the configured label as "cell//pkg:name (configuration)".
		key := strings.TrimPrefix(m.Configuration, m.Target+" ")
		if key == "" {
			key = path
		}
		if groups[key] == nil {
			groups[key] = m.Graph
			continue
		}
		for label, n := range m.Graph {
			if prev, ok := groups[key][label]; ok && !reflect.DeepEqual(prev, n) {
				return nil, fmt.Errorf("%s: conflicting manifests for %s in %s", path, label, key)
			}
			groups[key][label] = n
		}
	}
	for _, nodes := range groups {
		if err := checkGraph(nodes, cwd, opts, report); err != nil {
			return nil, err
		}
	}
	cxxmodules.SortFindings(report.Findings)
	return report, nil
}

func checkGraph(nodes map[string]node, cwd string, opts cxxmodules.Options, report *cxxmodules.Report) error {
	report.Targets += len(nodes)
	graph := map[string]cxxmodules.Target{}
	for name, node := range nodes {
		if node.Sources == nil {
			return fmt.Errorf("%s: missing module sources", name)
		}
		t := cxxmodules.Target{Name: name, Direct: node.Deps, Forward: node.Forward, Incomplete: len(node.External) > 0}
		var providers []cxxmodules.File
		for _, short := range slices.Sorted(maps.Keys(node.Sources)) {
			source := node.Sources[short]
			if !filepath.IsAbs(source) || !filepath.IsLocal(short) {
				return fmt.Errorf("%s: invalid source path for %q", name, short)
			}
			unit, err := cxxmodules.ParseFile(source)
			if err != nil {
				return fmt.Errorf("reading source for %s: %w", name, err)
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
				if msg := cxxmodules.CheckPath(root, short, "platform", unit.Kind == cxxmodules.InternalPartition, unit); msg != "" {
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
	report.CheckTargets(graph, opts.Advisory)
	return nil
}

// CheckModules materializes source artifacts, including generated units,
// before handing one configured graph at a time to the module checker.
func (o Workspace) CheckModules(targets []string, opts cxxmodules.Options) (*cxxmodules.Report, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	config, err := o.config()
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		targets = []string{"//..."}
	}
	var args, paths []string
	for _, target := range targets {
		key := "--target"
		if strings.HasSuffix(target, ":") || strings.HasSuffix(target, "/...") {
			key = "--pattern"
		}
		args = append(args, key, target)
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
	return checkManifests(paths, cwd, opts)
}
