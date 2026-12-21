package bucktools

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSummarize(t *testing.T) {
	repeated := "include/a.h:8:3: warning: use nullptr [modernize-use-nullptr]\n  note\na.h:4:5: note: original\n"
	first := finding{Kind: "lint", Message: repeated + "one.cc:2:5: warning: unused\n"}
	second := finding{Kind: "lint", Message: repeated}
	result := summarize("", []checkReport{
		{Target: "//one", Findings: []finding{first, second}},
		{Target: "//two", Findings: []finding{second}},
	}, false)
	if len(result.Diagnostics) != 2 || result.Diagnostics[0].Message != repeated ||
		!slices.Equal(result.Diagnostics[0].Targets, []string{"//one", "//two"}) {
		t.Fatal(result)
	}
}

func TestInvalidReports(t *testing.T) {
	report := filepath.Join(t.TempDir(), "result.json")
	for _, data := range []string{
		`{}`, `{"version":1,"data":{"status":"failure"}}`,
		`{"version":2,"data":{"status":"success"}}`,
		`{"version":1,"data":{"status":"failure"},"findings":[{}]}`,
	} {
		if err := os.WriteFile(report, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readReport(report); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}

func TestSummarizeNormalizesTidyPaths(t *testing.T) {
	first := finding{Kind: "lint", Message: "shared.h:2:4: warning: use auto [modernize-use-auto]\n"}
	second := finding{Kind: "lint", Message: "/project/" + first.Message + "error: invalid option\n"}
	result := summarize("/project", []checkReport{
		{Target: "//one", Findings: []finding{first}},
		{Target: "//two", Findings: []finding{second}},
	}, false)
	if len(result.Diagnostics) != 2 || len(result.Diagnostics[0].Targets) != 2 || result.Diagnostics[1].Message != "error: invalid option\n" {
		t.Fatal(result)
	}
}
