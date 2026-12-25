package platform

import "testing"

func TestNameSpellsGoNamesTheWayClangupDoes(t *testing.T) {
	for _, test := range []struct {
		goos, goarch, want string
	}{
		{"linux", "amd64", "linux-x86_64"},
		{"linux", "arm64", "linux-aarch64"},
		{"darwin", "arm64", "macos-aarch64"},
		{"darwin", "amd64", "macos-x86_64"},
		// An unknown pair passes through rather than guessing.
		{"freebsd", "riscv64", "freebsd-riscv64"},
	} {
		if got := Name(test.goos, test.goarch); got != test.want {
			t.Errorf("Name(%q, %q) = %q, want %q", test.goos, test.goarch, got, test.want)
		}
	}
}

func TestHostTarget(t *testing.T) {
	for key, want := range map[string]string{
		"linux-x86_64":  "x86_64-unknown-linux-gnu",
		"linux-aarch64": "aarch64-unknown-linux-gnu",
		"macos-aarch64": "arm64-apple-darwin",
		"linux-riscv64": "",
	} {
		if got := hostTarget(key); got != want {
			t.Errorf("hostTarget(%q) = %q, want %q", key, got, want)
		}
	}
}
