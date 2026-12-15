package cmk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilterCompileCommands(t *testing.T) {
	db := `[
	  {"directory":"/b","file":"/s/main.cc","output":"CMakeFiles/x.dir/Debug/main.cc.o","command":"clang -c /s/main.cc -o CMakeFiles/x.dir/Debug/main.cc.o"},
	  {"directory":"/b","file":"/s/main.cc","output":"CMakeFiles/x.dir/Release/main.cc.o","command":"clang -c /s/main.cc -o CMakeFiles/x.dir/Release/main.cc.o"},
	  {"directory":"/b","file":"/s/main.cc","output":"CMakeFiles/x.dir/Asan/main.cc.o","command":"clang -c /s/main.cc -o CMakeFiles/x.dir/Asan/main.cc.o"},
	  {"directory":"/b","file":"/s/a.cc","output":"CMakeFiles/x.dir/Asan/a.cc.o","command":"clang -c /s/a.cc"}
	]`
	out, err := filterCompileCommands([]byte(db), "Asan")
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 Asan entries, got %d: %s", len(got), out)
	}
	for _, e := range got {
		if o, _ := e["output"].(string); !strings.Contains(o, "/Asan/") {
			t.Errorf("kept a non-Asan entry: %v", e)
		}
	}

	// Older CMake omits "output": fall back to matching the command.
	db2 := `[{"directory":"/b","file":"/s/m.cc","command":"clang -c /s/m.cc -o CMakeFiles/x.dir/Release/m.cc.o"}]`
	out2, err := filterCompileCommands([]byte(db2), "Release")
	if err != nil {
		t.Fatal(err)
	}
	var got2 []map[string]any
	if err := json.Unmarshal(out2, &got2); err != nil {
		t.Fatal(err)
	}
	if len(got2) != 1 {
		t.Fatalf("command fallback should keep the Release entry: %s", out2)
	}

	// Inspect every representation. An unrelated output must not hide a
	// configuration marker in the arguments array.
	dbArgs := `[{"directory":"/b","file":"/s/m.cc","output":"m.cc.o","arguments":["clang","-c","/s/m.cc","-o","CMakeFiles/x.dir/Release/m.cc.o"]}]`
	outArgs, err := filterCompileCommands([]byte(dbArgs), "Release")
	if err != nil {
		t.Fatal(err)
	}
	var gotArgs []map[string]any
	if err := json.Unmarshal(outArgs, &gotArgs); err != nil {
		t.Fatal(err)
	}
	if len(gotArgs) != 1 {
		t.Fatalf("arguments marker should keep the Release entry: %s", outArgs)
	}

	// A configuration nothing was built for yields an empty (but valid) array.
	out3, err := filterCompileCommands([]byte(db), "MinSizeRel")
	if err != nil {
		t.Fatal(err)
	}
	var got3 []map[string]any
	if err := json.Unmarshal(out3, &got3); err != nil {
		t.Fatalf("empty result must still be valid JSON: %v\n%s", err, out3)
	}
	if len(got3) != 0 {
		t.Fatalf("want 0 entries, got %d", len(got3))
	}

	// A project or target named "Release" must not pull Debug entries into
	// the Release compilation database.
	adversarial := `[
	  {
	    "directory": "/work/Release/app/build",
	    "file": "/work/Release/app/src/main.cc",
	    "output": "/work/Release/app/build/CMakeFiles/Release.dir/Debug/main.cc.o",
	    "command": "clang++ -DCMAKE_INTDIR=\"Debug\" -I/work/Release/app/include -c /work/Release/app/src/main.cc -o /work/Release/app/build/CMakeFiles/Release.dir/Debug/main.cc.o"
	  },
	  {
	    "directory": "/work/Release/app/build",
	    "file": "/work/Release/app/src/main.cc",
	    "output": "/work/Release/app/build/CMakeFiles/Release.dir/Release/source dir/main.cc.o",
	    "command": "clang++ -I/work/Release/app/include -c /work/Release/app/src/main.cc -o \"/work/Release/app/build/CMakeFiles/Release.dir/Release/source dir/main.cc.o\""
	  }
	]`
	advOut, err := filterCompileCommands([]byte(adversarial), "Release")
	if err != nil {
		t.Fatal(err)
	}
	var gotAdv []map[string]any
	if err := json.Unmarshal(advOut, &gotAdv); err != nil {
		t.Fatal(err)
	}
	if len(gotAdv) != 1 || !strings.Contains(gotAdv[0]["output"].(string), ".dir/Release/") {
		t.Fatalf("adversarial Release filter = %s", advOut)
	}

	// Synthetic `--precompile` BMI entries (`@synth_*.bmi`) are dropped in
	// both multi-config and single-config modes so a `.cppm` unit does not
	// appear twice alongside its `.cppm.o` compile command.
	moduleDB := `[
	  {"directory":"/b","file":"/s/m.cppm","output":"/b/CMakeFiles/m.dir/Debug/m.cppm.o","command":"clang++ -DCMAKE_INTDIR=\"Debug\" @CMakeFiles/m.dir/Debug/m.cppm.o.modmap -o CMakeFiles/m.dir/Debug/m.cppm.o -c /s/m.cppm"},
	  {"directory":"/b","file":"/s/m.cppm","output":"/b/CMakeFiles/m@synth_1234.dir/Debug/abcd.bmi","command":"clang++ -DCMAKE_INTDIR=\"Debug\" --precompile @CMakeFiles/m@synth_1234.dir/Debug/abcd.bmi.modmap -o CMakeFiles/m@synth_1234.dir/Debug/abcd.bmi -c /s/m.cppm"}
	]`
	for _, cfg := range []string{"Debug", ""} {
		modOut, err := filterCompileCommands([]byte(moduleDB), cfg)
		if err != nil {
			t.Fatal(err)
		}
		var gotMod []map[string]any
		if err := json.Unmarshal(modOut, &gotMod); err != nil {
			t.Fatal(err)
		}
		if len(gotMod) != 1 || !strings.HasSuffix(gotMod[0]["output"].(string), "m.cppm.o") {
			t.Fatalf("filterCompileCommands(cfg=%q) = %s, want only m.cppm.o", cfg, modOut)
		}
	}
}

func TestBMITargetsFromModmap(t *testing.T) {
	dir := t.TempDir()
	modmap := filepath.Join(dir, "CMakeFiles", "app.dir", "Debug", "main.cc.o.modmap")
	if err := os.MkdirAll(filepath.Dir(modmap), 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		"-x c++-module",
		`-fmodule-output="CMakeFiles/app.dir/Debug/own.pcm"`,
		`-fmodule-file="m=CMakeFiles/m@synth_1234.dir/Debug/abcd.bmi"`,
		`-fmodule-file=std=` + filepath.ToSlash(filepath.Join(dir, "CMakeFiles/__cmake_cxx23.dir/Debug/std.pcm")),
		`-fmodule-file=/outside/prebuilt.pcm`,
	}, "\n") + "\n"
	if err := os.WriteFile(modmap, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got := bmiTargetsFromModmap(dir, dir, modmap)
	want := []string{
		"CMakeFiles/m@synth_1234.dir/Debug/abcd.bmi",
		"CMakeFiles/__cmake_cxx23.dir/Debug/std.pcm",
	}
	if !eqStrings(got, want) {
		t.Fatalf("bmiTargetsFromModmap = %v, want %v", got, want)
	}
}

func TestCxxDyndepOutputs(t *testing.T) {
	dir := t.TempDir()
	content := `ninja_dyndep_version = 1.0
build some$ dir/src/module$$.cppm.o | some$ dir/module$:part.pcm some$ dir/extra.pcm: dyndep | another.pcm
  restat = 1
build standalone.bmi: dyndep
`
	if err := os.WriteFile(filepath.Join(dir, "CXX.dd"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	outputs, err := cxxDyndepOutputs(dir, ".")
	if err != nil {
		t.Fatal(err)
	}
	const producer = "some dir/src/module$.cppm.o"
	if len(outputs) != 2 || outputs["some dir/module:part.pcm"] != producer || outputs["some dir/extra.pcm"] != producer {
		t.Fatalf("unexpected implicit outputs: %v", outputs)
	}
}

func TestLintCompilationDatabaseSelectsOneConfiguration(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, configFileName), []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db := `[
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Debug/main.cc.o","command":"clang -c /s/main.cc"},
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Release/main.cc.o","command":"clang -O3 -c /s/main.cc"}
	]`
	if err := os.WriteFile(filepath.Join(buildDir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	preset := &PresetCfg{Generator: "Ninja Multi-Config"}
	p := &Project{Root: root, Managed: true, Cfg: &Config{Configure: ConfigureCfg{
		Generator:            "Ninja Multi-Config",
		DefaultConfiguration: "Debug",
		Configurations:       []*ConfigurationCfg{{Name: "Debug"}, {Name: "Release"}},
	}}}

	dir, config, err := p.treeFor(preset, "Release").toolingDatabase()
	if err != nil {
		t.Fatal(err)
	}
	if dir == buildDir || config != "Release" {
		t.Fatalf("lint database = (%q, %q), want filtered Release database", dir, config)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compile_commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0]["output"].(string), "/Release/") {
		t.Fatalf("filtered database = %s", data)
	}

	old := time.Now().Add(-time.Hour)
	destination := filepath.Join(dir, "compile_commands.json")
	if err := os.Chtimes(destination, old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.treeFor(preset, "Release").toolingDatabase(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(destination); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("unchanged lint database was rewritten: info=%v err=%v", info, err)
	}
}

// In a foreign tree the configuration is resolved once, from the cache
// (see foreignConfig); lint filters the database to whatever came back and
// treats a single-config tree — which resolves to "" — as unfiltered.
func TestLintCompilationDatabaseFiltersForeignConfiguration(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db := `[
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Debug/main.cc.o"},
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Release/main.cc.o"}
	]`
	if err := os.WriteFile(filepath.Join(buildDir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &Project{Root: root, Cfg: &Config{}}

	dir, config, err := p.treeAt(buildDir, "Release").toolingDatabase()
	if err != nil {
		t.Fatal(err)
	}
	if config != "Release" {
		t.Fatalf("selected configuration = %q, want Release", config)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compile_commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "/Release/") || strings.Contains(string(data), "/Debug/") {
		t.Fatalf("lint database is not narrowed to Release: %s", data)
	}

	dir, config, err = p.treeAt(buildDir, "").toolingDatabase()
	if err != nil || dir != buildDir || config != "" {
		t.Fatalf("single-config tree = (%q, %q, %v), want the build dir unfiltered", dir, config, err)
	}
}

func TestSyncRootCompileCommands(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db := `[
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Debug/main.cc.o","command":"clang -c /s/main.cc"},
	  {"file":"/s/main.cc","output":"CMakeFiles/x.dir/Asan/main.cc.o","command":"clang -c /s/main.cc"}
	]`
	buildDB := filepath.Join(buildDir, "compile_commands.json")
	if err := os.WriteFile(buildDB, []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &Project{Root: root, Managed: true, Cfg: &Config{Configure: ConfigureCfg{
		Generator:            "Ninja Multi-Config",
		Configurations:       []*ConfigurationCfg{{Name: "Debug"}, {Name: "Asan"}},
		DefaultConfiguration: "Asan",
		CompileCommands:      "default",
	}}}
	rootDB := filepath.Join(root, "compile_commands.json")

	// First sync narrows the root copy to the default (Asan) configuration.
	if err := p.treeAt(buildDir, "").syncRootCompileCommands(); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	data, _ := os.ReadFile(rootDB)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("root DB not valid JSON: %v", err)
	}
	if len(got) != 1 || !strings.Contains(got[0]["output"].(string), "/Asan/") {
		t.Fatalf("root DB should hold the single Asan entry, got: %s", data)
	}

	// A second sync with no change must NOT rewrite the file — clangd keys
	// off mtime, so a no-op reconfigure should leave it untouched.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(rootDB, old, old); err != nil {
		t.Fatal(err)
	}
	if err := p.treeAt(buildDir, "").syncRootCompileCommands(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(rootDB); !fi.ModTime().Equal(old) {
		t.Errorf("unchanged DB was rewritten (mtime moved from %v to %v)", old, fi.ModTime())
	}

	// When the build DB actually changes, the root copy is rewritten.
	db2 := `[{"file":"/s/main.cc","output":"CMakeFiles/x.dir/Asan/main.cc.o","command":"clang -O2 -c /s/main.cc"}]`
	if err := os.WriteFile(buildDB, []byte(db2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.treeAt(buildDir, "").syncRootCompileCommands(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(rootDB); fi.ModTime().Equal(old) {
		t.Error("changed DB was not rewritten")
	}
}

func TestEditorKeepsModuleProviders(t *testing.T) {
	db := []byte(`[
	  {"file":"/p/own.cppm","output":"CMakeFiles/own.dir/Debug/own.bmi"},
	  {"file":"/p/own.cppm","output":"CMakeFiles/own.dir/Debug/own.o"},
	  {"file":"/sdk/std.cppm","output":"CMakeFiles/std.dir/Debug/std.bmi"},
	  {"file":"/sdk/std.cppm","output":"CMakeFiles/std.dir/Debug/threads.bmi"},
	  {"file":"/sdk/std.cppm","output":"CMakeFiles/std.dir/Release/std.bmi"},
	  {"file":"/pkg/lib.cppm","output":"CMakeFiles/lib.dir/Debug/lib.bmi"}
	]`)
	editor, err := editorCompileCommands(db, "Debug")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(editor), "own.bmi") || strings.Contains(string(editor), "Release") ||
		!strings.Contains(string(editor), "own.o") || strings.Count(string(editor), "std.cppm") != 2 ||
		!strings.Contains(string(editor), "lib.cppm") {
		t.Fatalf("unexpected editor database: %s", editor)
	}
	lint, err := filterCompileCommands(db, "Debug")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(lint), ".bmi") || !strings.Contains(string(lint), "own.o") {
		t.Fatalf("unexpected lint database: %s", lint)
	}
}
