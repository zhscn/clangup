package cmk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup"
)

func TestCleanToolchainPrefixes(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("CMK_STORE_DIR", filepath.Join(root, "store"))
	t.Setenv("CMK_CACHE_DIR", filepath.Join(root, "cache"))
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(present bool, paths ...string) {
		t.Helper()
		for _, path := range paths {
			_, err := os.Lstat(path)
			if (present && err != nil) || (!present && !os.IsNotExist(err)) {
				t.Fatalf("%s: want present=%v, lstat error=%v", path, present, err)
			}
		}
	}
	clean := func(args ...string) {
		t.Helper()
		cmd := newCleanCommand()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	prefix := func(name, compiler string, adapted bool) string {
		t.Helper()
		host := filepath.Join(root, name)
		mkdir(filepath.Join(host, "bin"))
		mkdir(filepath.Join(host, "lib"))
		cc, cxx := filepath.Join(host, "bin", compiler), filepath.Join(host, "bin", "clang++")
		if compiler == "gcc" {
			cxx = filepath.Join(host, "bin", "g++")
		}
		for _, path := range []string{cc, cxx} {
			if err := os.WriteFile(path, []byte("driver"), 0755); err != nil {
				t.Fatal(err)
			}
		}
		v := &clangup.Configuration{
			Compiler: &clangup.ResolveResult{Component: compiler, Install: &clangup.InstallResult{Prefix: host}},
			Target:   hostTarget(), CC: cc, CXX: cxx,
		}
		if adapted {
			v.LinkFlags = []string{"-static-libstdc++"}
			if compiler == "clang" {
				for _, suffix := range []string{"runtime", "sysroot"} {
					mkdir(filepath.Join(host, suffix))
				}
				v.Runtime = &clangup.ResolveResult{Install: &clangup.InstallResult{Prefix: filepath.Join(host, "runtime")}}
				v.Sysroot = &clangup.ResolveResult{Install: &clangup.InstallResult{Prefix: filepath.Join(host, "sysroot")}}
			}
		}
		tc := Toolchain{Root: host, CC: cc, CXX: cxx}
		if err := tc.adapt(v, true); err != nil {
			t.Fatal(err)
		}
		return filepath.Dir(tc.File)
	}

	valid := prefix("other-project", "clang", true)
	native := prefix("native", "clang", false)
	gcc := prefix("static", "gcc", true)
	sysroot := prefix("cross", "clang", true)
	runtime := prefix("host", "clang", true)
	// Older prefixes only have the runtime, lib and sysroot links.
	if err := os.Remove(filepath.Join(sysroot, ".compiler")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"native", "static", "cross/sysroot", "host/runtime"} {
		if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	check(false, storeDir())
	clean()
	check(true, valid, native, gcc, sysroot, runtime)
	clean("--prune")
	check(true, valid)
	check(false, native, gcc, sysroot, runtime)

	partial := prefix("partial", "clang", false)
	if err := os.Remove(filepath.Join(partial, "toolchain.cmake")); err != nil {
		t.Fatal(err)
	}
	unused := entryDir("unused", "0123456789abcdef")
	dev := filepath.Join(storeDir(), "dev", "overlay")
	mkdir(unused)
	mkdir(dev)
	mkdir(downloadsDir())
	clean("--prune")
	check(false, partial, unused)
	check(true, valid, dev, downloadsDir())

	foreign := filepath.Join(adapterDir(), "clang")
	link := filepath.Join(adapterDir(), strings.Repeat("f", 32))
	mkdir(foreign)
	if err := os.Symlink(foreign, link); err != nil {
		t.Fatal(err)
	}
	clean("--all")
	check(false, valid, downloadsDir(), storeDir())
	check(true, foreign, link,
		filepath.Join(root, "other-project/bin/clang"),
		filepath.Join(root, "other-project/runtime"),
		filepath.Join(root, "other-project/sysroot"))
}
