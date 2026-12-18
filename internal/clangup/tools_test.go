package clangup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup/tools"
)

func TestToolCommands(t *testing.T) {
	t.Setenv("CLANGUP_TOOLS_DIR", t.TempDir())
	const body = "cmk test binary"
	asset := "cmk-" + runtime.GOOS + "-" + runtime.GOARCH
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.9.0/SHA256SUMS", "/v0.8.0/SHA256SUMS":
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(body)), asset)
		case "/v0.9.0/" + asset, "/v0.8.0/" + asset:
			fmt.Fprint(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("CLANGUP_CMK_DOWNLOAD_BASE", server.URL)
	run := func(want int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(append([]string{"tool"}, args...), &stdout, &stderr, "test")
		if code != want {
			t.Fatalf("tool %v: exit %d, want %d: %s%s", args, code, want, stdout.String(), stderr.String())
		}
		return strings.TrimSpace(stdout.String())
	}
	for _, name := range []string{"cmk", "ninja@", "buck2@latest", "cmake@latest", "cmk@0.9.0/.."} {
		if result := run(2, "install", name, "--format=json"); !strings.Contains(result, "invalid_spec") {
			t.Fatal(result)
		}
	}
	if result := run(0, "resolve", "cmk@0.9.0", "--format=json"); !strings.Contains(result, asset) {
		t.Fatal(result)
	}
	run(5, "path", "cmk@0.9.0")
	var result struct {
		Schema string
		Tool   tools.Installation
	}
	if err := json.Unmarshal([]byte(run(0, "install", "cmk@0.9.0", "--format=json")), &result); err != nil {
		t.Fatal(err)
	}
	if result.Schema != "clangup.tool/v1" || result.Tool.Name != "cmk" || !result.Tool.Matches("0.9.0") {
		t.Fatalf("unexpected result: %+v", result)
	}
	old := run(0, "install", "cmk@0.8.0")
	server.Close()
	if path := run(0, "path", "cmk@0.9.0"); path != result.Tool.Path || path == old {
		t.Fatalf("wrong path %s", path)
	}
	if list := run(0, "list"); !strings.Contains(list, old) || !strings.Contains(list, result.Tool.Path) {
		t.Fatal(list)
	}
	run(0, "uninstall", "cmk@0.8.0")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old installation remains")
	}
	if path := run(0, "install", "cmk@0.9.0"); path != result.Tool.Path {
		t.Fatal(path)
	}
	run(5, "uninstall", "cmk@0.8.0")
}
