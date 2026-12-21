package bucktools

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/zhscn/clangup/internal/cmk/checks"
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

// Keep the original text for formats that clang-tidy doesn't recognize.
type message struct{ key, text string }

func messages(root string, f finding, diff bool) []message {
	if f.Kind == "lint" {
		var parts []message
		for _, d := range checks.ParseTidy(root, f.Message) {
			parts = append(parts, message{d.Key(), d.Text()})
		}
		if len(parts) > 0 {
			return parts
		}
	}
	text := f.Message
	if f.Kind == "fmt" && diff {
		text = f.Diff
	}
	text = strings.TrimRight(text, "\n") + "\n"
	return []message{{text, text}}
}

func summarize(root string, reports []checkReport, diff bool) summary {
	byTarget := map[string][]finding{}
	for _, report := range reports {
		byTarget[report.Target] = append(byTarget[report.Target], report.Findings...)
	}
	result := summary{Targets: slices.Sorted(maps.Keys(byTarget)), Diagnostics: []diagnostic{}}
	seen := map[[2]string]int{}
	for _, target := range result.Targets {
		for _, f := range byTarget[target] {
			for _, message := range messages(root, f, diff) {
				key := [2]string{f.Kind, message.key}
				index, found := seen[key]
				if !found {
					index = len(result.Diagnostics)
					seen[key] = index
					result.Diagnostics = append(result.Diagnostics, diagnostic{Kind: f.Kind, Message: message.text})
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
