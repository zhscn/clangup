package cxxmodules

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Report summarizes the inspected sources and their diagnostics.
type Report struct {
	Mode          string    `json:"mode"`
	Targets       int       `json:"targets,omitempty"`
	ModuleUnits   int       `json:"module_units"`
	SourceFiles   int       `json:"source_files"`
	Findings      []Finding `json:"findings"`
	StrictNames   bool      `json:"strict_names,omitempty"`
	InspectedPath string    `json:"inspected_path,omitempty"`
}

// HasErrors distinguishes required fixes from optional review suggestions.
func (r Report) HasErrors() bool {
	for _, f := range r.Findings {
		if !strings.HasPrefix(f.Code, "review-") {
			return true
		}
	}
	return false
}

// CheckPath returns a diagnostic if a provider name disagrees with its relative path.
// Callers choose whether the declaration or the file extension marks an implementation.
func CheckPath(rootName, rel, platformDir string, implementation bool, u Unit) string {
	rel = filepath.ToSlash(rel)
	parts := strings.Split(strings.TrimSuffix(rel, filepath.Ext(rel)), "/")
	if len(parts) > 2 && parts[0] == platformDir {
		parts = parts[2:]
	}

	expected := expectedModuleNames(rootName, parts, implementation)
	got := u.FullName()
	if slices.Contains(expected, got) {
		return ""
	}
	return fmt.Sprintf("module `%s` does not match path `%s` (expected %s)", got, filepath.ToSlash(rel), strings.Join(expected, " or "))
}

func expectedModuleNames(rootName string, parts []string, implementation bool) []string {
	// mod.cppm names the containing directory. The root can also use M.cppm.
	if parts[len(parts)-1] == "mod" || (len(parts) == 1 && parts[0] == rootName) {
		parts = parts[:len(parts)-1]
	}
	if implementation {
		return []string{rootName + ":" + strings.Join(append(parts, "impl"), ".")}
	}
	if len(parts) == 0 {
		return []string{rootName}
	}
	dotted := strings.Join(parts, ".")
	return []string{rootName + ":" + dotted, rootName + "." + dotted}
}

// SortFindings stabilizes diagnostics from unordered target graphs.
func SortFindings(findings []Finding) {
	slices.SortFunc(findings, func(a, b Finding) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		if c := strings.Compare(a.Message, b.Message); c != 0 {
			return c
		}
		return strings.Compare(a.Target, b.Target)
	})
}

// Options applies to each configured module graph, regardless of its source.
type Options struct {
	Advisory, StrictNames bool
	ModuleName            string
}

// CheckTargets checks one configuration at a time. Joining configurations
// before resolving imports could expose a provider from another variant.
func (r *Report) CheckTargets(graph map[string]Target, advisory bool) {
	for key := range graph {
		r.Findings = append(r.Findings, CheckGraph(graph, key, advisory)...)
	}
	if advisory {
		r.Findings = append(r.Findings, ReviewVisibility(graph)...)
	}
}
