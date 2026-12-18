package cmk

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestModulesCheckBuck(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.cc", "import net.http;")
	write("plain.cc", "module net.http;")
	write("mod.cc", "export module net.http;\nimport :api;")
	write("generated.cppm", "export module net.http:api;")
	write("excluded.cppm", "export module net.http:other;")
	manifest, err := json.Marshal(map[string]any{
		"version": 1, "target": "root//net:http", "module": "net.http",
		"sources": map[string]string{
			"mod.cc":   filepath.Join(root, "mod.cc"),
			"api.cppm": filepath.Join(root, "generated.cppm"),
			"plain.cc": filepath.Join(root, "plain.cc"),
			"main.cc":  filepath.Join(root, "main.cc"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	write("sources.json", string(manifest))
	check := func(want int, args ...string) moduleCheckReport {
		t.Helper()
		var out, stderr bytes.Buffer
		code := Run(append([]string{"modules", "check", "--buck", "--strict-names", "--json"}, args...), &out, &stderr, "test")
		if code != want {
			t.Fatalf("exit %d, want %d: %s %s", code, want, out.String(), stderr.String())
		}
		var report moduleCheckReport
		if want != 2 {
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
		}
		return report
	}
	r := check(1, "sources.json")
	if r.Mode != "buck" || r.Targets != 1 || r.ModuleUnits != 2 || r.SourceFiles != 4 ||
		len(r.Findings) != 1 || r.Findings[0].Code != "unexported-interface-partition" ||
		r.Findings[0].Target != "root//net:http" || r.Findings[0].File != "generated.cppm" {
		t.Fatalf("unexpected report: %+v", r)
	}
	write("mod.cc", "export module net.http;\nexport import :api;")
	check(0, "sources.json")
	write("invalid.json", "{}")
	check(2, "invalid.json")
	check(2)
	check(2, "-b", "build", "sources.json")
}

func TestConfiguredVisibilityAdapters(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "build")
	reply := filepath.Join(build, ".cmake/api/v1/reply")
	if err := os.MkdirAll(reply, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(root, "main.cc")
	api := filepath.Join(root, "core.cppm")
	write(main, "import core;")
	write(api, "export module core;")
	write(filepath.Join(reply, "index-1.json"), `{"reply":{"codemodel-v2":{"jsonFile":"model.json"}}}`)
	write(filepath.Join(reply, "model.json"), `{"paths":{"source":`+jsonString(root)+`,"build":`+jsonString(build)+`},"configurations":[{"name":"Debug","targets":[{"name":"core","jsonFile":"core.json"},{"name":"app","jsonFile":"app.json"}]}]}`)
	write(filepath.Join(reply, "core.json"), `{"id":"core","name":"core","type":"STATIC_LIBRARY","fileSets":[{"type":"CXX_MODULES","visibility":"PRIVATE"}],"sources":[{"path":"core.cppm","fileSetIndex":0}]}`)
	write(filepath.Join(reply, "app.json"), `{"id":"app","name":"app","compileDependencies":[{"id":"core"}],"compileGroups":[{"language":"CXX"}],"sources":[{"path":"main.cc","compileGroupIndex":0}]}`)
	cm, err := checkBuildTreeModules(build, "Debug", moduleCheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "buck.json")
	write(path, `{"version":1,"target":"app","sources":{},"graph":{"app":{"deps":["core"],"sources":{"main.cc":`+jsonString(main)+`}},"core":{"exports":[],"sources":{"core.cppm":`+jsonString(api)+`}}}}`)
	buck, err := checkBuckModules(path, root, moduleCheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*moduleCheckReport{cm, buck} {
		if len(r.Findings) != 1 || r.Findings[0].Code != "hidden-provider" || r.Findings[0].Line != 1 || r.Findings[0].File != "main.cc" {
			t.Fatalf("%+v", r)
		}
	}
}
