package cxxmodules

import (
	"strings"
	"testing"
)

func TestConfiguredGraph(t *testing.T) {
	graph := map[string]Target{
		"app":   {Name: "app", Direct: []string{"left", "right"}, Files: []File{{Path: "main.cc", Unit: Parse([]byte("import core;"))}}},
		"left":  {Name: "left", Direct: []string{"base"}, Files: []File{{Path: "left.cc", Unit: Parse([]byte("export module left;\nexport import core;"))}}},
		"right": {Name: "right", Direct: []string{"base"}},
		"base":  {Name: "base", Files: []File{{Path: "base.cc", Unit: Parse([]byte("export module core;"))}}},
	}
	issues := CheckGraph(graph, "app", false)
	if len(issues) != 1 || issues[0].Code != "hidden-provider" || issues[0].Line != 1 || !strings.Contains(issues[0].Message, "app -> left -> base") {
		t.Fatal(issues)
	}
	graph["right"] = Target{Name: "right", Forward: []string{"base"}}
	if issues := CheckGraph(graph, "app", false); len(issues) != 0 {
		t.Fatal(issues)
	}
	graph["right"] = Target{Name: "right", Files: graph["base"].Files}
	if issues := CheckGraph(graph, "app", false); len(issues) == 0 || issues[0].Code != "duplicate-provider" {
		t.Fatal(issues)
	}
	delete(graph, "base")
	delete(graph, "right")
	if issues := CheckGraph(graph, "app", true); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestReviewVisibility(t *testing.T) {
	unit := func(s string) File { return File{Unit: Parse([]byte(s))} }
	graph := map[string]Target{
		"app": {Name: "app", Direct: []string{"lib"}, Files: []File{unit("import lib;")}},
		"lib": {Name: "lib", Forward: []string{"dep"}, Files: []File{unit("export module lib;\nexport import dep;"), unit("export module extra;")}},
		"dep": {Name: "dep", Files: []File{unit("export module dep;")}},
	}
	if got := ReviewVisibility(graph); len(got) != 2 || got[0].Code != "review-public-module" || got[1].Code != "review-forwarded-edge" {
		t.Fatal(got)
	}
	graph["client"] = Target{Direct: []string{"app"}, Files: []File{unit("import dep;\nimport extra;")}}
	graph["app"] = Target{Name: "app", Forward: []string{"lib"}, Files: graph["app"].Files}
	if got := ReviewVisibility(graph); len(got) != 0 {
		t.Fatal(got)
	}
	graph["client"] = Target{Incomplete: true}
	if got := ReviewVisibility(graph); len(got) != 0 {
		t.Fatal(got)
	}
}
