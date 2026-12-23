package cmk

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLauncherPlatforms(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(os.Getenv("CMK_TEMPLATE_DIR"), "buck2/common/buck2"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := bytes.Cut(data, []byte("\n"))
	var launcher struct {
		Platforms map[string]struct {
			Path      string
			Providers []struct{ URL string }
		}
	}
	if err := json.Unmarshal(body, &launcher); err != nil {
		t.Fatal(err)
	}
	// The bundled Prelude must match across hosts sharing the workspace.
	var release string
	for host, target := range map[string]string{
		"linux-x86_64":  "x86_64-unknown-linux-gnu",
		"linux-aarch64": "aarch64-unknown-linux-gnu",
		"macos-aarch64": "aarch64-apple-darwin",
	} {
		entry := launcher.Platforms[host]
		if entry.Path != "buck2-"+target || len(entry.Providers) == 0 {
			t.Errorf("missing or incorrect Buck2 binary for %s", host)
			continue
		}
		base, ok := strings.CutSuffix(entry.Providers[0].URL, "/"+entry.Path+".zst")
		if !ok || (release != "" && base != release) {
			t.Errorf("inconsistent Buck2 release for %s: %s", host, entry.Providers[0].URL)
		}
		release = base
	}
}
