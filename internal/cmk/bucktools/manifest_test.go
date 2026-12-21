package bucktools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhscn/clangup/internal/cmk/cxxmodules"
)

func TestConfiguredVisibility(t *testing.T) {
	root := t.TempDir()
	jsonString := func(path string) string { b, _ := json.Marshal(path); return string(b) }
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
	path := filepath.Join(root, "buck.json")
	write(path, `{"version":1,"target":"app","graph":{"app":{"deps":["core"],"sources":{"main.cc":`+jsonString(main)+`}},"core":{"exports":[],"sources":{"core.cppm":`+jsonString(api)+`}}}}`)
	r, err := checkManifests([]string{path}, root, cxxmodules.Options{})
	if err != nil {
		t.Fatal(err)
	}

	if len(r.Findings) != 1 || r.Findings[0].Code != "hidden-provider" || r.Findings[0].Line != 1 || r.Findings[0].File != "main.cc" {
		t.Fatalf("%+v", r)
	}
}

func TestSharedTargets(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "wrong.cppm")
	if err := os.WriteFile(src, []byte("export module net;"), 0644); err != nil {
		t.Fatal(err)
	}
	lib := node{Module: "net", Sources: map[string]string{"platform/linux/wrong.cppm": src}}
	app := node{Sources: map[string]string{}, Deps: []string{"net"}}
	save := func(target, cfg string, graph map[string]node) string {
		path := filepath.Join(dir, target+cfg)
		data, err := json.Marshal(manifest{Target: target, Version: 1, Configuration: target + " " + cfg, Graph: graph})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := save("app", "debug", map[string]node{"app": app, "net": lib})
	b := save("net", "debug", map[string]node{"net": lib})
	c := save("net", "release", map[string]node{"net": lib})
	for _, tc := range []struct {
		paths []string
		count int
	}{{[]string{a, b}, 1}, {[]string{b, c}, 2}} {
		r, err := checkManifests(tc.paths, dir, cxxmodules.Options{StrictNames: true})
		if err != nil || r.ModuleUnits != tc.count || len(r.Findings) != tc.count || !r.HasErrors() {
			t.Fatalf("%+v %v", r, err)
		}
	}
}
