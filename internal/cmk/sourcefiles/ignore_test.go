package sourcefiles

import "testing"

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"third_party/**", "third_party/x/y.cc", true},
		{"third_party/**", "src/a.cc", false},
		{"*.pb.h", "gen/deep/foo.pb.h", true},
		{"*.pb.h", "gen/foo.pb.cc", false},
		{"src/*.cc", "src/a.cc", true},
		{"src/*.cc", "src/sub/a.cc", false},
		{"**/test_*.cc", "a/b/test_x.cc", true},
		{"**/test_*.cc", "test_x.cc", true},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.path); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestIgnored(t *testing.T) {
	patterns := []string{"third_party/**", "*.pb.h", "src/gen/*.cc"}
	cases := map[string]bool{
		"third_party/fmt/format.cc": true,
		"proto/api.pb.h":            true,
		"src/gen/lexer.cc":          true,
		"src/gen/sub/lexer.cc":      false,
		"src/main.cc":               false,
	}
	for path, want := range cases {
		if got := ignored(path, patterns); got != want {
			t.Errorf("ignored(%q) = %v, want %v", path, got, want)
		}
	}
	if ignored("src/main.cc", nil) {
		t.Error("nil patterns must ignore nothing")
	}
}
