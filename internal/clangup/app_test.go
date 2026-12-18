package clangup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

func TestCompareNumericVersion(t *testing.T) {
	for _, test := range []struct {
		left, right string
		want        int
	}{
		{left: "2.28", right: "2.17", want: 1},
		{left: "2.17", right: "2.17.0", want: 0},
		{left: "11.0", right: "12.0", want: -1},
	} {
		if got := compareNumericVersion(test.left, test.right); got != test.want {
			t.Fatalf("compareNumericVersion(%q, %q) = %d, want %d", test.left, test.right, got, test.want)
		}
	}
}

func TestInstalledExactResolvesImportedChannel(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLANGUP_HOME", root)
	prefix := filepath.Join(root, "toolchains", "libcxx", "23.1.0-1", "x86_64-unknown-linux-gnu")
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clang", "clang++"} {
		if err := os.WriteFile(filepath.Join(prefix, "bin", name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	record := toolchain.InstallRecord{
		Channel: "libcxx", Version: "23.1.0", Release: 1,
		Target: "x86_64-unknown-linux-gnu", Prefix: prefix,
		ManifestSHA256: "manifest", ArtifactSHA256: "artifact",
		Driver: toolchain.Driver{CXXStdlib: toolchain.CXXStdlib{Name: "libc++"}},
	}
	if err := toolchain.RecordInstall(record); err != nil {
		t.Fatal(err)
	}
	installed, err := installedExact("libcxx@23.1.0-1", "")
	if err != nil || installed == nil || installed.Channel != "libcxx" {
		t.Fatalf("installed = %#v, %v", installed, err)
	}
	result := resolveResultFor("libcxx@23.1.0-1", installed)
	if result.Channel != "libcxx" || result.Driver.CXXStdlib.Name != "libc++" {
		t.Fatalf("result = %#v", result)
	}
}

func TestInvalidRequests(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown command":           {"unknown", "--format=json"},
		"output format":             {"install", "--format=bogus"},
		"all without remote":        {"list", "--all"},
		"channel without remote":    {"list", "libcxx"},
		"channel combined with all": {"list", "--remote", "--all", "libcxx"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exitCode := Run(args, &stdout, &stderr, "test")
			if exitCode != 2 {
				t.Fatalf("exit code = %d, want 2; stderr = %s", exitCode, stderr.String())
			}
			output := stdout.String() + stderr.String()
			if !strings.Contains(output, "invalid_request") && !strings.Contains(output, "unsupported format") && !strings.Contains(output, "requires --remote") && !strings.Contains(output, "cannot be combined") {
				t.Fatalf("unexpected error: %s", output)
			}
		})
	}
}

func TestHelpHidesConsumerCommands(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exitCode := Run([]string{"--help"}, &stdout, &stderr, "test"); exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr.String())
	}
	help := stdout.String()
	for _, hidden := range []string{"\n  ensure ", "\n  path ", "\n  channel ", "\n  toolchain "} {
		if strings.Contains(help, hidden) {
			t.Errorf("help still exposes %q:\n%s", strings.TrimSpace(hidden), help)
		}
	}
	for _, visible := range []string{"sync", "exec", "resolve", "schema", "update", "install", "uninstall", "list", "default", "env", "doctor", "gc"} {
		if !strings.Contains(help, visible) {
			t.Errorf("help missing %q:\n%s", visible, help)
		}
	}
}
