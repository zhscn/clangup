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
	for _, part := range []string{"CMAKE_SYSTEM_PROCESSOR aarch64", "CMAKE_SYSROOT", "CMAKE_FIND_ROOT_PATH_MODE_PROGRAM NEVER", "PKG_CONFIG_USE_CMAKE_PREFIX_PATH FALSE", "ENV{PKG_CONFIG_LIBDIR}", "ENV{PKG_CONFIG_SYSROOT_DIR}", "CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", target + "-clang++"} {
		if !strings.Contains(string(data), part) {
			t.Fatalf("missing %s in %s", part, data)
		}
	}
}

func TestSysrootPackageSearch(t *testing.T) {
	root := t.TempDir()
	tc := &Toolchain{Config: &clangup.Configuration{Sysroot: &clangup.ResolveResult{Install: &clangup.InstallResult{Prefix: root}}}}
	p := devTestProject(t, map[string]*DepCfg{"lib": {Script: "lib.sh"}}, map[string]string{"lib.sh": ":"})
	p.tc = tc
	t.Setenv("PKG_CONFIG_PATH", "/host/pc")
	env := p.projectEnv(tc, p.vars(), "/host/pc")
	if env["PKG_CONFIG_PATH"] != "" || env["PKG_CONFIG_SYSROOT_DIR"] != root || env["PKG_CONFIG_LIBDIR"] != sysrootPkgDirs(root) {
		t.Fatal(env)
	}
	for _, e := range composeEnv(p, tc) {
		if e.Key == "PKG_CONFIG_PATH" && e.Prepend {
			t.Fatal("shell would inherit host search path")
		}
	}
	recipe, err := recipeEnv(p, "lib", p.Cfg.Deps["lib"], tc, "prefix", "work", "src")
	if err != nil || !strings.Contains(strings.Join(recipe, "\n"), "PKG_CONFIG_SYSROOT_DIR="+root) {
		t.Fatal(recipe, err)
	}
	pkg, err := exec.LookPath("pkg-config")
	if err != nil {
		t.Skip("requires pkg-config")
	}
	request := func(dir, prefix, pkgPath string) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		text := "prefix=" + prefix + "\nName: probe\nDescription: test\nVersion: 1\nCflags: -I${prefix}/include/probe\n"
		if err := os.WriteFile(filepath.Join(dir, "probe.pc"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		env["PKG_CONFIG_PATH"] = pkgPath
		tc.configurePkg(env)
		cmd := exec.Command(pkg, "--cflags", "probe")
		cmd.Env = os.Environ()
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		expect := prefix
		if pkgPath == "" {
			expect = root + prefix
		}
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "-I"+expect+"/include/probe" {
			t.Fatalf("pkg-config: %q %v", out, err)
		}
	}
	request(root+"/usr/lib/pkgconfig", "/usr", "")
	dep := t.TempDir()
	request(dep+"/lib/pkgconfig", dep, dep+"/lib/pkgconfig")
}
