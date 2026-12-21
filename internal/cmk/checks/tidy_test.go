package checks

import (
	"path/filepath"
	"testing"
)

func TestParseAndDeduplicateClangTidyDiagnostics(t *testing.T) {
	root := t.TempDir()
	sharedHeader := filepath.Join(root, "include", "shared.h")
	// Include ANSI escape codes in one copy and a relative path in the other.
	tu1Out := "\x1b[1m" + sharedHeader + ":12:5: \x1b[0;1;35mwarning: \x1b[0m\x1b[1muse auto [modernize-use-auto]\x1b[0m\n" +
		"   12 |     int* p = static_cast<int*>(x);\n" +
		"      |     ^~~~\n" +
		sharedHeader + ":4:9: note: expanded from macro 'MAKE'\n" +
		"    4 | #define MAKE(x) static_cast<int*>(x)\n" +
		"      |         ^\n" +
		filepath.Join(root, "src", "b.cc") + ":3:1: error: undeclared identifier 'foo' [clang-diagnostic-error]\n"
	tu2Out := "include/shared.h:12:5: warning: use auto [modernize-use-auto]\n" +
		"   12 |     int* p = static_cast<int*>(x);\n" +
		"      |     ^~~~\n" +
		"include/shared.h:4:9: note: expanded from macro 'MAKE'\n" +
		"    4 | #define MAKE(x) static_cast<int*>(x)\n" +
		"      |         ^\n" +
		filepath.Join(root, "src", "a.cc") + ":8:2: warning: unused variable 'v' [clang-diagnostic-unused-variable]\n"

	all := append(ParseTidy(root, tu1Out), ParseTidy(root, tu2Out)...)
	deduped := Deduplicate(all)
	if len(deduped) != 3 {
		t.Fatalf("len(deduped) = %d, want 3: %+v", len(deduped), deduped)
	}
	if deduped[0].File != sharedHeader || deduped[0].Line != 12 || deduped[0].Check != "modernize-use-auto" || len(deduped[0].Notes) != 1 {
		t.Fatalf("deduped[0] = %+v", deduped[0])
	}
	if deduped[1].File != filepath.Join(root, "src", "a.cc") || deduped[2].File != filepath.Join(root, "src", "b.cc") {
		t.Fatalf("unexpected sort order: %+v", deduped)
	}
}
