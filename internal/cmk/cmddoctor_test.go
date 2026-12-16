package cmk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorConfiguredModules(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	report := func(want ...string) string {
		t.Helper()
		var out strings.Builder
		c := &doctorChecker{out: &out}
		doctorModuleTree(c, dir)
		if c.failed {
			t.Fatalf("module detection failed doctor: %s", out.String())
		}
		for _, detail := range want {
			if !strings.Contains(out.String(), detail) {
				t.Errorf("missing %q in %s", detail, out.String())
			}
		}
		return out.String()
	}
	write("CMakeCache.txt", `CMAKE_CACHE_MAJOR_VERSION:INTERNAL=4
CMAKE_CACHE_MINOR_VERSION:INTERNAL=5
CMAKE_CACHE_PATCH_VERSION:INTERNAL=20261117
CMAKE_GENERATOR:INTERNAL=Ninja Multi-Config
CMAKE_CXX_COMPILER:FILEPATH=/bin/c++
CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS:FILEPATH=scan-NOTFOUND
`)
	const rules = "CMakeFiles/rules.ninja"
	write(rules, "rule CXX_COMPILER__app_Debug\n")
	const current = "CMakeFiles/4.5.20261117-gabc/CMakeCXXCompiler.cmake"
	write(current, `set(CMAKE_CXX_COMPILER "/bin/clang++")
set(CMAKE_CXX_COMPILER_ID "Clang")
set(CMAKE_CXX_COMPILER_VERSION "23.1")
set(CMAKE_CXX_IMPLICIT_LINK_LIBRARIES "c++;m;c")
set(CMAKE_CXX_COMPILER_IMPORT_STD_ERROR_MESSAGE  "manifest unavailable")
`)
	report("Clang 23.1", "libc++", "no Ninja scan rules", "clang-scan-deps not found", "import std unavailable: manifest unavailable")

	write("CMakeFiles/4.5.20261117-gxyz/CMakeCXXCompiler.cmake", "stale")
	report("description unavailable")
	write(".cmake/api/v1/reply/index-1.json", `{"cmake":{"version":{"string":"4.5.20261117-gxyz"}}}`)
	write(".cmake/api/v1/reply/index-2.json", `{"cmake":{"version":{"string":"4.5.20261117-gabc"}}}`)
	write(rules, `rule CXX_SCAN__app_Debug
  depfile = $DEP_FILE
  command = "/missing scan" -format=p1689 -- clang++ $FLAGS
`)
	report("Clang 23.1", "scanner unavailable: /missing scan")

	write("std.cppm", "")
	write("custom.json", `{"modules":[{"logical-name":"std","source-path":"std.cppm"}]}`)
	write(current, `set(CMAKE_CXX_COMPILER "/bin/g++")
set(CMAKE_CXX_COMPILER_ID "GNU")
set(CMAKE_CXX_COMPILER_VERSION "16")
set(CMAKE_CXX_IMPLICIT_LINK_LIBRARIES "stdc++;m;c")
set(CMAKE_CXX_STDLIB_MODULES_JSON "`+filepath.Join(dir, "custom.json")+`")
`)
	write(rules, "rule CXX_SCAN__app_Debug\n  command = g++ -fdeps-format=p1689r5\n")
	if got := report("GNU 16", "libstdc++", "integrated compiler scan", "found sources for std", "custom.json"); strings.Contains(got, "clang-scan-deps") {
		t.Errorf("reported stale scanner: %s", got)
	}
}

func TestDoctorIgnoresCOnlyTree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CMakeCache.txt"), []byte("CMAKE_C_COMPILER:FILEPATH=/bin/cc\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	doctorModuleTree(&doctorChecker{out: &out}, dir)
	if out.Len() != 0 {
		t.Errorf("unexpected C++ diagnostics: %s", out.String())
	}
}
