package cxxmodules

import "testing"

func TestModulePartitionChecks(t *testing.T) {
	unit := func(scope, visibility, file, source string) File {
		return File{PlatformScope: scope, Visibility: visibility, Path: file, Unit: Parse([]byte(source))}
	}
	root := unit("", "PRIVATE", "mod.cppm", "export module net;\nexport import :api;")
	api := unit("", "PRIVATE", "api.cppm", "export module net:api;\nexport import :types;")
	types := unit("", "PRIVATE", "types.cppm", "export module net:types;")
	impl := unit("", "PRIVATE", "impl.cc", "module net:impl;")
	for _, tc := range []struct {
		name       string
		entries    []File
		code, file string
		line       int
	}{
		{"transitive export", []File{types, api, root}, "", "", 0},
		{"plain import",
			[]File{
				root, types,
				unit("", "PRIVATE", "api.cppm", "export module net:api;\nimport :types;"),
			},
			"unexported-interface-partition", "types.cppm", 1,
		},
		{"partial scan without primary", []File{api, types}, "", "", 0},
		{"missing intermediate", []File{root, types}, "", "", 0},
		{"separate modules",
			[]File{
				root, api, types,
				unit("", "PRIVATE", "other.cppm", "export module other;"),
				unit("", "PRIVATE", "other_types.cppm", "export module other:types;"),
			},
			"unexported-interface-partition", "other_types.cppm", 1,
		},
		{"private executable interface",
			[]File{
				impl,
				unit("", "PRIVATE", "mod.cppm", "export module net;\nimport :impl;"),
			},
			"interface-imports-impl-partition", "mod.cppm", 2,
		},
		{"public implementation provider",
			[]File{
				root,
				unit("", "PUBLIC", "api.cppm", "export module net:api;\nimport :impl;"),
				unit("", "PUBLIC", "impl.cppm", "module net:impl;"),
			},
			"interface-imports-impl-partition", "api.cppm", 2,
		},
		{"visibility takes precedence",
			[]File{
				impl,
				unit("", "PUBLIC", "mod.cppm", "export module net;\nimport :impl;"),
			},
			"public-imports-private", "mod.cppm", 2,
		},
		{"implementation imports implementation",
			[]File{
				impl,
				unit("", "PRIVATE", "foo.cc", "module net:foo.impl;\nimport :impl;"),
			},
			"", "", 0,
		},
		{"platform-specific re-export",
			[]File{
				root, types,
				unit("linux", "PRIVATE", "linux.cppm", "export module net:api;\nexport import :types;"),
				unit("macos", "PRIVATE", "mac.cppm", "export module net:api;"),
			},
			"unexported-interface-partition", "types.cppm", 1,
		},
		{"incompatible platforms",
			[]File{
				unit("linux", "PUBLIC", "mod.cppm", "export module net;\nimport :impl;"),
				unit("macos", "PRIVATE", "impl.cc", "module net:impl;"),
				unit("macos", "PUBLIC", "types.cppm", "export module net:types;"),
			},
			"", "", 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Check("app", tc.entries)
			if tc.code == "" && len(got) == 0 {
				return
			}
			if len(got) != 1 || got[0].Code != tc.code || got[0].File != tc.file || got[0].Line != tc.line || got[0].Target != "app" {
				t.Fatalf("want %s at %s:%d, got %+v", tc.code, tc.file, tc.line, got)
			}
		})
	}
}
