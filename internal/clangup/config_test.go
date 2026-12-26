package clangup

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zhscn/clangup/internal/abi"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

func TestConfigConstraints(t *testing.T) {
	const host = "x86_64-unknown-linux-gnu"
	const arm = "aarch64-unknown-linux-gnu"
	const mac = "arm64-apple-darwin"
	for _, c := range []Config{
		{Compiler: "libcxx"}, {Compiler: "clang@23"}, {Compiler: "gcc", Runtime: "libcxx"},
		{Compiler: "clang", Runtime: "el8"}, {Compiler: "clang", Sysroot: "el7"},
		{Compiler: "clang", Target: arm, Runtime: "libcxx"},
		{Compiler: "clang", Target: arm, Runtime: "libcxx", Sysroot: "el7"},
		{Compiler: "clang", Runtime: "libcxx", Linkage: "dynamic"},
		{Compiler: "clang", Target: mac, Runtime: "libcxx"},
		{Compiler: "clang", Target: "source", Runtime: "libcxx"},
	} {
		if _, err := c.Normalize(host); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if _, err := (Config{Compiler: "clang", Runtime: "libcxx", Linkage: "shared"}).Normalize(mac); err == nil {
		t.Fatal("shared Darwin runtime")
	}
	if _, err := (Config{Compiler: "clang", Runtime: "libcxx"}).Normalize(mac); err != nil {
		t.Fatal(err)
	}
}

func TestConfigResolvesCrossFlagsWithoutAdapters(t *testing.T) {
	if platform.HostTarget() != "x86_64-unknown-linux-gnu" {
		t.Skip("Linux x86 to ARM")
	}
	const target = "aarch64-unknown-linux-musl"
	root := t.TempDir()
	t.Setenv("CLANGUP_HOME", root)
	version := "23.1.8"
	resolve := func(name, triple string) (*ResolveResult, error) {
		expected, ver := target, version
		if name == "clang" {
			expected, ver = platform.HostTarget(), "23.1.8"
		}
		if triple != expected {
			t.Fatalf("%s requested for %s", name, triple)
		}
		prefix := filepath.Join(root, name)
		inst := &InstallResult{Prefix: prefix, CC: filepath.Join(prefix, "bin/clang"), CXX: filepath.Join(prefix, "bin/clang++")}
		return &ResolveResult{Component: name, Version: ver, Release: 1, Target: triple, Install: inst}, nil
	}
	c := Config{Compiler: "clang", Runtime: "libcxx", Sysroot: "musl", Target: target}
	static, err := Configure(c, resolve)
	if err != nil {
		t.Fatal(err)
	}
	c.Linkage = "shared"
	shared, err := Configure(c, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if shared.ID == static.ID || shared.CXX != static.CXX || shared.CXX != filepath.Join(root, "clang/bin/clang++") {
		t.Fatal("linkage should change configuration identity only")
	}
	for _, v := range []*Configuration{static, shared} {
		lib := filepath.Join(root, "libcxx/lib", target)
		if v.StdlibModulesJSON != filepath.Join(lib, "libc++.modules.json") || !slices.Contains(v.LinkFlags, "-L"+lib) {
			t.Fatal(v.StdlibModulesJSON, v.LinkFlags)
		}
		headers := "-isystem" + filepath.Join(root, "libcxx/include", target, "c++/v1")
		i := slices.Index(v.CompileFlags, headers)
		if i < 0 || i >= slices.Index(v.CompileFlags, "-isystem"+filepath.Join(root, "libcxx/include/c++/v1")) || slices.Contains(v.CCompileFlags, headers) {
			t.Fatal(v.CompileFlags, v.CCompileFlags)
		}
		for _, flags := range [][]string{v.CompileFlags, v.LinkFlags, v.CCompileFlags, v.CLinkFlags} {
			if !slices.Contains(flags, "-B"+lib) || !slices.Contains(flags, "-resource-dir="+filepath.Join(root, "libcxx/resource")) || !slices.Contains(flags, "--target="+target) || !slices.Contains(flags, "--sysroot="+filepath.Join(root, "musl")) {
				t.Fatal(flags)
			}
		}
		if slices.Contains(v.LinkFlags, "-static") != (v == static) || slices.Contains(v.CompileFlags, "-static") || slices.Contains(v.CLinkFlags, "-stdlib=libc++") {
			t.Fatalf("phase flags: %+v", v)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) > 0 {
		t.Fatalf("configuration created files: %v, %v", files, err)
	}
	version = "22.1.8"
	if _, err := Configure(c, resolve); err == nil {
		t.Fatal("mixed LLVM versions")
	}
}

func TestGCCLinkage(t *testing.T) {
	host := platform.HostTarget()
	if host == "" {
		t.Skip("unsupported host")
	}
	resolve := func(name, triple string) (*ResolveResult, error) {
		return &ResolveResult{Component: name, Target: triple, Version: "16.2.0", Release: 1, Install: &InstallResult{Prefix: "/gcc", CC: "/gcc/bin/gcc", CXX: "/gcc/bin/g++"}}, nil
	}
	var sharedID string
	for _, linkage := range []string{"", "shared", "static"} {
		v, err := Configure(Config{Compiler: "gcc", Linkage: linkage}, resolve)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.CompileFlags)+len(v.CCompileFlags) != 0 {
			t.Fatal("unexpected compile flags")
		}
		if linkage == "static" {
			if v.ID == sharedID || !slices.Equal(v.LinkFlags, []string{"-static-libstdc++", "-static-libgcc"}) || !slices.Equal(v.CLinkFlags, []string{"-static-libgcc"}) {
				t.Fatalf("unexpected static linkage: %+v", v)
			}
		} else {
			if v.Linkage != "shared" || (sharedID != "" && sharedID != v.ID) || len(v.LinkFlags)+len(v.CLinkFlags) != 0 {
				t.Fatalf("unexpected shared linkage: %+v", v)
			}
			sharedID = v.ID
		}
	}
	for _, c := range []Config{{Compiler: "gcc", Runtime: "libcxx"}, {Compiler: "gcc", Sysroot: "el8"}, {Compiler: "gcc", Linkage: "auto"}, {Compiler: "gcc", Target: "aarch64-unknown-linux-musl"}} {
		if _, err := c.Normalize(host); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
}

func TestRuntimeContract(t *testing.T) {
	if platform.HostTarget() != "x86_64-unknown-linux-gnu" {
		t.Skip("Linux x86 host")
	}
	b := abi.Baseline{Libc: "glibc", LibcVersion: "2.17", CPU: "x86-64", LinuxUAPI: "3.10.0-1160.el7", Interpreter: "/lib64/ld-linux-x86-64.so.2"}
	el8 := b
	el8.LibcVersion, el8.LinuxUAPI = "2.28", "4.18.0-348.el8"
	sdk := toolchain.SDKContract{ABI: &b, Role: "runtime", Compiler: "clang", CompilerVersion: "23.1.8", Sysroot: "el7", SysrootVersion: "2026.12.1", Linkages: []string{"shared"}}
	resolve := func(name, triple string) (*ResolveResult, error) {
		r := &ResolveResult{Component: name, Target: triple, Version: "23.1.8", Release: 2, Install: &InstallResult{Prefix: "/sdk/" + name}}
		switch name {
		case "libcxx":
			r.SDK = &sdk
			r.Version = "1.0.0"
		case "el8":
			r.SDK = &toolchain.SDKContract{Role: "sysroot", ABI: &el8}
			r.Version = "2026.12.1"
		case "el7":
			r.SDK = &toolchain.SDKContract{Role: "sysroot", ABI: &b}
			r.Version = "2026.12.1"
		}
		return r, nil
	}
	cfg := Config{Compiler: "clang", Runtime: "libcxx", Sysroot: "el7", Linkage: "shared"}
	v, err := Configure(cfg, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v.CompileFlags, "-march=x86-64") {
		t.Fatal(v.CompileFlags)
	}
	for _, change := range []func(){
		func() { other := b; other.LinuxUAPI = "6.12.1"; sdk.ABI = &other },
		func() { sdk.CompilerVersion = "22.1.8" },
		func() { sdk.SysrootVersion = "2.18.0" },
		func() { sdk.Linkages = []string{"static"} },
	} {
		before := sdk
		change()
		if _, err := Configure(cfg, resolve); err == nil {
			t.Fatalf("accepted incompatible contract %+v", sdk)
		}
		sdk = before
	}

	cfg.Sysroot = "el8"
	if _, err := Configure(cfg, resolve); err == nil {
		t.Fatal("accepted undeclared EL8 compatibility")
	}
	expected := el8
	sdk.CompatibleSysroots = map[string]toolchain.SysrootRequirement{
		"el8": {Version: "2026.12.1", ABI: &expected},
	}
	alt, err := Configure(cfg, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID == alt.ID || !slices.Contains(alt.CompileFlags, "--sysroot=/sdk/el8") || !slices.Contains(alt.LinkFlags, "--sysroot=/sdk/el8") {
		t.Fatalf("EL8 used the wrong toolchain configuration: %+v", alt)
	}
	el8.LinuxUAPI = b.LinuxUAPI
	if _, err := Configure(cfg, resolve); err == nil {
		t.Fatal("accepted the wrong EL8 ABI")
	}
	el8 = expected
	sdk.CompatibleSysroots["el8"] = toolchain.SysrootRequirement{Version: "2030.1.1", ABI: &expected}
	if _, err := Configure(cfg, resolve); err == nil {
		t.Fatal("accepted the wrong EL8 snapshot")
	}
}
