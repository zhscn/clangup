package bucktools

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

type checkReport struct {
	Files   []string `json:"files"`
	Version int      `json:"version"`
	Target  string   `json:"-"`
	Data    struct {
		Status string `json:"status"`
	} `json:"data"`
	Findings []finding `json:"findings"`
}

type finding struct {
	Formatted *string           `json:"formatted"`
	Fixes     string            `json:"fixes"`
	Digests   map[string]string `json:"digests"`
	Source    string            `json:"source"`
	Kind      string            `json:"kind"`
	Message   string            `json:"message"`
	Diff      string            `json:"diff"`
}

func readReport(path string) (checkReport, error) {
	var report checkReport
	raw, err := os.ReadFile(path)
	if err != nil {
		return report, err
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return report, fmt.Errorf("reading %s: %w", path, err)
	}
	status := "success"
	if len(report.Findings) > 0 {
		status = "failure"
	}
	if report.Version != 1 || report.Data.Status != status {
		return report, fmt.Errorf("invalid check report %s", path)
	}
	for _, f := range report.Findings {
		if f.Source == "" || f.Message == "" || (f.Kind != "fmt" && f.Kind != "lint") {
			return report, fmt.Errorf("invalid finding in %s", path)
		}
	}
	return report, nil
}

type diagnostic struct {
	Kind    string   `json:"kind"`
	Message string   `json:"message"`
	Targets []string `json:"targets"`
}

type summary struct {
	Targets     []string     `json:"targets"`
	Diagnostics []diagnostic `json:"diagnostics"`
}

// The same header can trigger a warning in several translation units. Keep
// each primary diagnostic together with its notes, excerpts and suggestions.
var primary = regexp.MustCompile(`(?m)^.+:[0-9]+:[0-9]+: (warning|error|fatal error): `)

func messages(f finding, diff bool) []string {
	if f.Kind == "fmt" {
		if diff {
			return []string{f.Diff}
		}
		return []string{f.Message}
	}
	starts := primary.FindAllStringIndex(f.Message, -1)
	var parts []string
	offset := 0
	for i, start := range starts {
		if i != 0 {
			parts = append(parts, f.Message[offset:start[0]])
			offset = start[0]
		}
	}
	return append(parts, f.Message[offset:])
}

func summarize(reports []checkReport, diff bool) summary {
	byTarget := map[string][]finding{}
	for _, report := range reports {
		byTarget[report.Target] = append(byTarget[report.Target], report.Findings...)
	}
	result := summary{Targets: slices.Sorted(maps.Keys(byTarget)), Diagnostics: []diagnostic{}}
	seen := map[[2]string]int{}
	for _, target := range result.Targets {
		for _, f := range byTarget[target] {
			for _, message := range messages(f, diff) {
				message = strings.TrimRight(message, "\n") + "\n"
				key := [2]string{f.Kind, message}
				index, found := seen[key]
				if !found {
					index = len(result.Diagnostics)
					seen[key] = index
					result.Diagnostics = append(result.Diagnostics, diagnostic{Kind: f.Kind, Message: message})
				}
				d := &result.Diagnostics[index]
				if len(d.Targets) == 0 || d.Targets[len(d.Targets)-1] != target {
					d.Targets = append(d.Targets, target)
				}
			}
		}
	}
	return result
}
