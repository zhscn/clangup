package cxxmodules

import (
	"slices"
	"testing"
)

func TestParseCXXModuleSource(t *testing.T) {
	cases := []struct {
		name        string
		src         string
		wantKind    Kind
		wantFull    string
		wantImports []string
	}{
		{
			name:        "primary with global module fragment and comments",
			src:         "module;\n#include <vector>\n#define FOO \\\n  export module fake;\n// export module commented;\n/* export module block; */\nexport module net.http;\nexport import :client;\nimport std;\nimport <cstdio>;\nimport \"local.h\";\n",
			wantKind:    PrimaryInterface,
			wantFull:    "net.http",
			wantImports: []string{"net.http:client", "std"},
		},
		{
			name:        "partition interface with attributes and private fragment",
			src:         "export module net:client [[deprecated]];\nimport :codec;\nexport int run() { int import = 0; return import; }\nmodule :private;\nint helper() { return 1; }\n",
			wantKind:    PartitionInterface,
			wantFull:    "net:client",
			wantImports: []string{"net:codec"},
		},
		{
			name:        "internal partition",
			src:         "module net:codec;\nint encode() { return 7; }\n",
			wantKind:    InternalPartition,
			wantFull:    "net:codec",
			wantImports: nil,
		},
		{
			name:        "implementation unit with raw string decoy",
			src:         "module;\n#include <string>\nmodule net;\nimport :codec;\nconst char* s = R\"raw(\nexport module decoy;\nimport decoy;\n)raw\";\n",
			wantKind:    Implementation,
			wantFull:    "net",
			wantImports: []string{"net:codec"},
		},
		{
			name:        "non-module consumer",
			src:         "#include <print>\nimport net;\nimport std;\nint main() { return 0; }\n",
			wantKind:    None,
			wantFull:    "",
			wantImports: []string{"net", "std"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := Parse([]byte(tc.src))
			if u.Kind != tc.wantKind {
				t.Fatalf("Kind = %v, want %v", u.Kind, tc.wantKind)
			}
			if got := u.FullName(); got != tc.wantFull {
				t.Fatalf("FullName = %q, want %q", got, tc.wantFull)
			}
			var gotImports []string
			for _, imp := range u.Imports {
				gotImports = append(gotImports, u.ResolvedImportName(imp))
			}
			if !slices.Equal(gotImports, tc.wantImports) {
				t.Fatalf("imports = %v, want %v", gotImports, tc.wantImports)
			}
		})
	}
}
