package toolchain

import (
	"encoding/json"
	"testing"
)

func TestSDKContract(t *testing.T) {
	const target = "x86_64-unknown-linux-gnu"
	binary := SDKContract{
		Role: "runtime", Compiler: "clang", CompilerVersion: "23.1.8",
		Sysroot: "el7", SysrootVersion: "2026.12.1", Linkages: []string{"static", "shared"},
	}
	source := SDKContract{Role: "runtime_source", Compiler: "clang", CompilerVersion: "23.1.8"}
	for _, tc := range []struct {
		component, target string
		sdk               SDKContract
		valid             bool
	}{
		{"clang", target, SDKContract{Role: "compiler", Driver: "clang"}, true},
		{"clang", target, SDKContract{Role: "compiler", Driver: "gcc"}, false},
		{"el7", target, SDKContract{Role: "sysroot"}, true},
		{"el7", target, binary, false},
		{"libcxx", target, binary, true},
		{"libcxx", "source", source, true},
		{"libcxx", "source", binary, false},
		{"libcxx", target, source, false},
	} {
		if err := tc.sdk.validate(tc.component, tc.target); (err == nil) != tc.valid {
			t.Errorf("%s on %s with %+v: %v", tc.component, tc.target, tc.sdk, err)
		}
	}
	for _, edit := range []func(*SDKContract){
		func(s *SDKContract) { s.CompilerVersion = "" },
		func(s *SDKContract) { s.SysrootVersion = "" },
		func(s *SDKContract) { s.Linkages = nil },
		func(s *SDKContract) { s.Linkages = []string{"system"} },
	} {
		bad := binary
		edit(&bad)
		if err := bad.validate("libcxx", target); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestValidateLinuxABI(t *testing.T) {
	var m Manifest
	err := json.Unmarshal([]byte(`{
        "schema":"clangup.artifact/v2",
        "release":{"component":"el7","version":"2026.12.1","release":1},
        "artifact":{"name":"component.tar.zst","compression":"tar.zst","payload_root":"prefix","relocatable":true},
        "runtime_requirements":{"triple":"x86_64-unknown-linux-gnu","libc":{"name":"glibc","min_version":"2.17"},"cpu_isa":"x86-64"},
        "sdk":{"role":"sysroot","abi":{"libc":"glibc","libc_version":"2.17","cpu_isa":"x86-64","interpreter":"/lib64/ld-linux-x86-64.so.2","linux_uapi":"6.12.1"}}
    }`), &m)
	if err != nil {
		t.Fatal(err)
	}
	release := Release{Release: m.Release}
	artifact := Artifact{Target: m.RuntimeRequirements.Triple, Artifact: Object{Key: m.Artifact.Name}}
	if err := ValidateManifest(&release, &artifact, &m); err != nil {
		t.Fatal(err)
	}
	original := *m.SDK.ABI
	for _, change := range []func(){
		func() { m.SDK.ABI.LibcVersion = m.Release.Version },
		func() { m.SDK.ABI.CPU = "armv8-a" },
		func() { m.SDK.ABI.LinuxUAPI = "" },
		func() { m.SDK.ABI.Interpreter = "ld.so" },
	} {
		*m.SDK.ABI = original
		change()
		if ValidateManifest(&release, &artifact, &m) == nil {
			t.Fatal("accepted invalid ABI metadata", m.SDK.ABI)
		}
	}
}
