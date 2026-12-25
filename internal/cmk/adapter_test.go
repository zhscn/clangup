package cmk

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup"
)

func TestGCCRecipeDrivers(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", filepath.Join(root, "cache"))
	prefix := filepath.Join(root, "compiler's dir")
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	cc, cxx := filepath.Join(prefix, "bin/gcc"), filepath.Join(prefix, "bin/g++")
	for _, path := range []string{cc, cxx} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	prev := clangupEnsure
	t.Cleanup(func() { clangupEnsure = prev })
	clangupEnsure = func(_, target string) (*clangup.ResolveResult, error) {
		return &clangup.ResolveResult{Component: "gcc", Version: "16.2.0", Release: 1, Target: target, Install: &clangup.InstallResult{Prefix: prefix, CC: cc, CXX: cxx}}, nil
	}
	lock := &Lock{}
	spec := compilerSpec{Compiler: "gcc", Linkage: "static"}
	tc, dirty, err := resolveToolchain(spec, lock)
	if err != nil || !dirty {
		t.Fatalf("initial config: %v, dirty=%v", err, dirty)
	}
	for driver, expected := range map[string]string{tc.CC: "-static-libgcc\n", tc.CXX: "-static-libstdc++\n-static-libgcc\n"} {
		out, err := exec.Command(driver, "file with spaces.cc", "$literal").CombinedOutput()
		if err != nil || string(out) != expected+"file with spaces.cc\n$literal\n" {
			t.Fatalf("driver %s: %s, %v", driver, out, err)
		}
	}
	shared, dirtied, err := resolveToolchain(compilerSpec{Compiler: "gcc", Linkage: "shared"}, lock)
	if err != nil || !dirtied || shared.CXX != cxx || shared.ID == tc.ID || tc.File == shared.File {
		t.Fatalf("shared: %+v, %v", shared, err)
	}
	again, _, err := resolveToolchain(spec, lock)
	if err != nil || again.File != tc.File || again.ID != tc.ID {
		t.Fatalf("static reuse: %+v, %v", again, err)
	}
}

func TestClangAdapterAndScanner(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", filepath.Join(root, "cache"))
	host := filepath.Join(root, "compiler")
	if err := os.MkdirAll(filepath.Join(host, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	cc := filepath.Join(host, "bin/clang")
	if err := os.WriteFile(cc, []byte("clang"), 0755); err != nil {
		t.Fatal(err)
	}
	target := "aarch64-unknown-linux-musl"
	v := &clangup.Configuration{
		Compiler: &clangup.ResolveResult{Component: "clang", Install: &clangup.InstallResult{Prefix: host}},
		Runtime:  &clangup.ResolveResult{Install: &clangup.InstallResult{Prefix: filepath.Join(root, "runtime")}},
		Sysroot:  &clangup.ResolveResult{Install: &clangup.InstallResult{Prefix: filepath.Join(root, "sysroot")}},
		Target:   target, CC: cc, CXX: cc + "++",
		CompileFlags: []string{"--target=" + target, "-isystem/path with spaces"},
		LinkFlags:    []string{"--target=" + target, "-static"},
	}
	tc := Toolchain{Root: host, Tools: map[string]string{"clang-scan-deps": "clang-scan-deps"}}
	lookup := tc
	if err := lookup.adapt(v, false); err != nil || fileExists(lookup.File) {
		t.Fatalf("lookup created files: %v", err)
	}
	if err := tc.adapt(v, true); err != nil {
		t.Fatal(err)
	}
	if tc.File != lookup.File || tc.CXX != lookup.CXX {
		t.Fatal("inconsistent read-only paths")
	}
	orig, err := os.Stat(cc)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := os.Stat(tc.CXX)
	if err != nil || !os.SameFile(orig, driver) {
		t.Fatalf("driver should be a hard link: %v", err)
	}
	cfg, err := os.ReadFile(filepath.Join(tc.Root, "bin/clang++.cfg"))
	if err != nil || strings.Count(string(cfg), "--target=") != 1 || !strings.Contains(string(cfg), "'-isystem/path with spaces'") || !strings.Contains(string(cfg), "\n-static\n") {
		t.Fatalf("driver config: %s, %v", cfg, err)
	}
	data, err := os.ReadFile(tc.File)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"CMAKE_SYSTEM_PROCESSOR aarch64", "CMAKE_SYSROOT", "CMAKE_FIND_ROOT_PATH_MODE_PROGRAM NEVER", "CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", target + "-clang++"} {
		if !strings.Contains(string(data), part) {
			t.Fatalf("missing %s in %s", part, data)
		}
	}
}
