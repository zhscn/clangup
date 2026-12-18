package cxxmodules

import (
	"fmt"
	"slices"
	"strings"
)

// Target describes one configured compilation. Incomplete indicates that
// some dependencies or generated providers are unavailable to this reader.
type Target struct {
	Name            string
	Files           []File
	Direct, Forward []string
	Incomplete      bool
}

// CheckGraph follows all edges for ownership, and only forwarded edges after
// the first hop for visibility. A language re-export grants access to
// declarations, independently of permission to import the provider by name.
func CheckGraph(graph map[string]Target, root string, advisory bool) []Finding {
	type provider struct {
		owner, path string
		private     bool
	}
	paths := map[string]string{root: graph[root].Name}
	visible := map[string]bool{root: true}
	walk := func(public bool) {
		queue := []string{root}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			t := graph[id]
			edges := slices.Clone(t.Forward)
			if id == root || !public {
				edges = append(edges, t.Direct...)
			}
			for _, next := range edges {
				child, ok := graph[next]
				if !ok {
					continue
				}
				if public {
					if visible[next] {
						continue
					}
					visible[next] = true
				} else {
					if _, ok := paths[next]; ok {
						continue
					}
					paths[next] = paths[id] + " -> " + child.Name
				}
				queue = append(queue, next)
			}
		}
	}
	walk(false)
	walk(true)
	providers := map[string]provider{}
	var findings []Finding
	complete := true
	var keys []string
	for key := range paths {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, id := range keys {
		t := graph[id]
		complete = complete && !t.Incomplete
		for _, dep := range append(slices.Clone(t.Direct), t.Forward...) {
			if _, ok := graph[dep]; !ok {
				complete = false
			}
		}
		for _, file := range t.Files {
			if file.Unit.Kind != PrimaryInterface {
				continue
			}
			name := file.Unit.Primary
			if old, ok := providers[name]; ok {
				findings = append(findings, Finding{Code: "duplicate-provider", Target: graph[root].Name, File: file.Path, Line: file.Unit.DeclLine, Message: fmt.Sprintf("%s is provided by %s (%s) and %s", name, paths[old.owner], old.path, paths[id])})
			}
			providers[name] = provider{id, file.Path, file.Visibility == "PRIVATE"}
		}
	}
	used := map[string]bool{}
	t := graph[root]
	for _, file := range t.Files {
		for _, imp := range file.Unit.Imports {
			if imp.IsPartition || imp.Name == "std" || imp.Name == "std.compat" {
				continue
			}
			p, ok := providers[imp.Name]
			f := Finding{Target: t.Name, File: file.Path, Line: imp.Line}
			switch {
			case !ok && complete:
				f.Code = "missing-provider"
				f.Message = "no provider for " + imp.Name + " in the selected dependencies of " + t.Name
			case ok && p.owner != root && (!visible[p.owner] || p.private):
				f.Code = "hidden-provider"
				f.Message = imp.Name + " is hidden along " + paths[p.owner]
			default:
				if ok {
					used[p.owner] = true
				}
				continue
			}
			findings = append(findings, f)
		}
	}
	if advisory && complete {
		for _, id := range append(slices.Clone(t.Direct), t.Forward...) {
			if used[id] || len(graph[id].Forward) > 0 {
				continue
			}
			var names []string
			for name, p := range providers {
				if p.owner == id && !p.private {
					names = append(names, name)
				}
			}
			if len(names) == 0 {
				continue
			}
			slices.Sort(names)
			edge := "dependency"
			if slices.Contains(t.Forward, id) {
				edge = "export"
			}
			findings = append(findings, Finding{Target: t.Name, Code: "review-module-edge", Message: fmt.Sprintf("no direct import from %s %s (%s). Check headers, link requirements and downstream imports before narrowing visibility", edge, graph[id].Name, strings.Join(names, ", "))})
		}
	}
	return findings
}
