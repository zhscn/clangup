package bucktools

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data := []byte("hello\n")
	if err := os.WriteFile(name, data, 0640); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestFixPreflight(t *testing.T) {
	t.Chdir(t.TempDir())
	formatted := base64.StdEncoding.EncodeToString([]byte("changed\n"))
	first := finding{Kind: "fmt", Source: "a.cc", Digests: map[string]string{"a.cc": fixture(t, "a.cc")}, Formatted: &formatted}
	fixture(t, "b.cc")
	stale := finding{Kind: "fmt", Source: "b.cc", Digests: map[string]string{"b.cc": "stale"}, Formatted: &formatted}
	report := checkReport{Files: []string{"a.cc", "b.cc"}, Findings: []finding{first, stale}}
	if _, err := applyFixes(".", "fmt", []checkReport{report}); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("stale edit: %v", err)
	}
	if data, err := os.ReadFile("a.cc"); err != nil || string(data) != "hello\n" {
		t.Fatalf("partial update: %s, %v", data, err)
	}

	other := base64.StdEncoding.EncodeToString([]byte("different"))
	second := first
	second.Formatted = &other
	report.Findings = []finding{first, second}
	if _, err := applyFixes(".", "fmt", []checkReport{report}); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("different styles: %v", err)
	}
}

func TestFixBounds(t *testing.T) {
	t.Chdir(t.TempDir())
	digest := fixture(t, "a.cc")
	for _, edits := range [][]replacement{
		{{Offset: 2, Length: 3}, {Offset: 4, Length: 1}},
		{{Offset: 2, Length: 0, Text: "one"}, {Offset: 2, Length: 0, Text: "two"}},
		{{Offset: 1, Length: -1}}, {{Offset: -1, Length: 1}}, {{Offset: 6, Length: 1}},
	} {
		f := sourceEdits{digest: digest, edits: edits}
		if err := f.prepare("a.cc"); err == nil {
			t.Errorf("accepted %+v", edits)
		}
	}
	if err := os.Symlink("a.cc", "alias.cc"); err != nil {
		t.Fatal(err)
	}
	f := sourceEdits{digest: digest}
	if err := f.prepare("alias.cc"); err == nil {
		t.Fatal("followed source symlink")
	}
}

func TestOnlySelectedFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	f := finding{
		Kind: "lint", Source: "a.cc", Digests: map[string]string{"a.cc": fixture(t, "a.cc")},
		Fixes: `Diagnostics:
- Level: Warning
  DiagnosticMessage:
    Replacements:
    - {FilePath: a.cc, Offset: 0, Length: 1, ReplacementText: A}
    - {FilePath: other.h, Offset: 0, Length: 1, ReplacementText: B}
- Level: Warning
  DiagnosticMessage:
    Replacements:
    - {FilePath: buck-out/gen.h, Offset: 0, Length: 1, ReplacementText: C}
- Level: Warning
  DiagnosticMessage:
    Replacements:
    - {FilePath: ../other.h, Offset: 0, Length: 1, ReplacementText: D}
`,
	}
	r := checkReport{Files: []string{"a.cc", "buck-out/gen.h", "../other.h"}, Findings: []finding{f}}
	changed, err := applyFixes(".", "lint", []checkReport{r})
	if err != nil || len(changed) != 0 {
		t.Fatalf("unexpected edits: %v, %v", changed, err)
	}
}
