package clangup

import (
	"bytes"
	"strings"
	"testing"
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

func TestInvalidRequests(t *testing.T) {
	for name, args := range map[string][]string{
		"local archive":               {"install", "--file", "component.tar.zst", "--format=json"},
		"archive URL":                 {"install", "--url", "https://example.org/component.tar.zst", "--format=json"},
		"install prefix":              {"install", "--prefix", "/tmp/custom", "--format=json"},
		"resolve prefix":              {"resolve", "clang", "--prefix", "/tmp/custom", "--format=json"},
		"ensure prefix":               {"ensure", "clang", "--prefix", "/tmp/custom", "--format=json"},
		"unknown command":             {"unknown", "--format=json"},
		"output format":               {"install", "--format=bogus"},
		"all without remote":          {"list", "--all"},
		"component without remote":    {"list", "clang"},
		"component combined with all": {"list", "--remote", "--all", "clang"},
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
	for _, hidden := range []string{"\n  resolve ", "\n  ensure ", "\n  path ", "\n  component ", "\n  toolchain "} {
		if strings.Contains(help, hidden) {
			t.Errorf("help still exposes %q:\n%s", strings.TrimSpace(hidden), help)
		}
	}
	for _, visible := range []string{"update", "install", "uninstall", "list", "default", "env", "doctor", "gc"} {
		if !strings.Contains(help, visible) {
			t.Errorf("help missing %q:\n%s", visible, help)
		}
	}
}
