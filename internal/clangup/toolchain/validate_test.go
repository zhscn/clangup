package toolchain

import "testing"

func TestSDKContract(t *testing.T) {
	const target = "x86_64-unknown-linux-gnu"
	binary := SDKContract{
		Role: "runtime", Compiler: "clang", CompilerVersion: "23.1.8",
		Sysroot: "el7", SysrootVersion: "2.17.0", Linkages: []string{"static", "shared"},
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
