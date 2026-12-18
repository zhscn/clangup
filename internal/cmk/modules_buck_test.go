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
