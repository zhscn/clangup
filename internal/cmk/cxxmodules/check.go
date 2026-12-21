package cxxmodules

import (
	"fmt"
	"slices"
)

type File struct {
	Path          string
	Unit          Unit
	Visibility    string // PUBLIC or PRIVATE when enforced by the build system
	PlatformScope string // empty for sources shared by all platforms
}

type Finding struct {
	Code    string `json:"code"`
	Target  string `json:"target,omitempty"`
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// Directory checks cover all target platforms. A common file participates in
// every build, and CMake can enable several platform directories together.
func platformScopesOverlap(a, b string) bool {
	return platformIncludes(a, b) || platformIncludes(b, a)
}

func platformIncludes(platform, scope string) bool {
	if scope == "" || scope == platform {
		return true
	}
	switch platform {
	case "linux", "freebsd":
		return scope == "unix"
	case "macos", "darwin":
		return scope == "unix" || scope == "macos" || scope == "darwin"
	}
	return false
}

// Check inspects one target at a time. Its implementation units and ordinary
// sources may consume modules but cannot provide importable names.
func Check(targetName string, entries []File) []Finding {
	var findings []Finding
	providers := make(map[string][]File)
	for _, e := range entries {
		u := e.Unit
		if !u.Kind.IsProvider() {
			continue
		}
		full := u.FullName()
		for _, prev := range providers[full] {
			if !platformScopesOverlap(e.PlatformScope, prev.PlatformScope) {
				continue
			}
			findings = append(findings, Finding{
				Code:    "duplicate-module",
				Target:  targetName,
				File:    e.Path,
				Line:    u.DeclLine,
				Message: fmt.Sprintf("module `%s` already provided by %s", full, prev.Path),
			})
			break
		}
		providers[full] = append(providers[full], e)
	}
	interfaces := make(map[string][]File)
	for _, e := range entries {
		u := e.Unit
		if !u.Kind.IsProvider() {
			continue
		}
		isInterface := u.Kind == PrimaryInterface || u.Kind == PartitionInterface
		if isInterface {
			interfaces[u.Primary] = append(interfaces[u.Primary], e)
		}
		for _, imp := range u.Imports {
			if imp.Conditional {
				continue
			}
			dep := u.ResolvedImportName(imp)
			f := Finding{Target: targetName, File: e.Path, Line: imp.Line}
			for _, provider := range providers[dep] {
				if !platformScopesOverlap(e.PlatformScope, provider.PlatformScope) {
					continue
				}
				switch {
				case e.Visibility == "PUBLIC" && provider.Visibility == "PRIVATE":
					f.Code = "public-imports-private"
					f.Message = fmt.Sprintf("PUBLIC module `%s` imports `%s`, which is provided by PRIVATE module %s "+
						"(move the import to an implementation file or make the required declarations part of a public interface)",
						u.FullName(), dep, provider.Path)
				case isInterface && provider.Unit.Kind == InternalPartition:
					f.Code = "interface-imports-impl-partition"
					f.Message = fmt.Sprintf("interface `%s` imports implementation partition `%s` from %s. Its declarations may be unreachable to consumers. Move the import to an implementation unit or share declarations through an interface partition",
						u.FullName(), dep, provider.Path)
				}
				if f.Code == "public-imports-private" {
					break
				}
			}
			if f.Code != "" {
				findings = append(findings, f)
			}
		}
	}
	for _, units := range interfaces {
		findings = append(findings, checkPartitionExports(targetName, units)...)
	}
	return findings
}

// A platform-specific interface can re-export different partitions on each
// platform. Follow each platform's export chain separately so a Linux export
// cannot satisfy an unrelated macOS build.
func checkPartitionExports(target string, units []File) []Finding {
	scopes := []string{}
	for _, e := range units {
		if e.PlatformScope != "" && !slices.Contains(scopes, e.PlatformScope) {
			scopes = append(scopes, e.PlatformScope)
		}
	}
	if len(scopes) == 0 {
		scopes = append(scopes, "")
	}
	var findings []Finding
	reported := make(map[string]bool)
	for _, scope := range scopes {
		active := make(map[string]File)
		for _, e := range units {
			if !platformIncludes(scope, e.PlatformScope) {
				continue
			}
			active[e.Unit.Partition] = e
		}
		exported, complete := exportedPartitions(active)
		if !complete {
			continue
		}
		for _, e := range active {
			u := e.Unit
			if u.Kind != PartitionInterface || exported[u.Partition] || reported[e.Path] {
				continue
			}
			reported[e.Path] = true
			msg := fmt.Sprintf("primary interface `%s` does not re-export `%s`", u.Primary, u.FullName())
			if scope != "" {
				msg += " on " + scope
			}
			findings = append(findings, Finding{
				Code:    "unexported-interface-partition",
				Target:  target,
				File:    e.Path,
				Line:    u.DeclLine,
				Message: msg + ". Add `export import :" + u.Partition + ";` to the primary interface or a re-exported interface partition",
			})
		}
	}
	return findings
}

// Missing interfaces can be generated or outside the inspected directory.
// An incomplete export chain cannot establish that a partition is unreachable.
func exportedPartitions(units map[string]File) (map[string]bool, bool) {
	seen := map[string]bool{"": true}
	queue := []string{""}
	for len(queue) > 0 {
		unit, ok := units[queue[0]]
		if !ok {
			return nil, false
		}
		queue = queue[1:]
		for _, imp := range unit.Unit.Imports {
			if imp.Exported && imp.IsPartition && !seen[imp.Name] {
				seen[imp.Name] = true
				queue = append(queue, imp.Name)
			}
		}
	}
	return seen, true
}
