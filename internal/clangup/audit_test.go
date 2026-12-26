package clangup

import (
	"bytes"
	"encoding/json"
	"os"
	"runtime"
	"testing"

	"github.com/zhscn/clangup/internal/abi"
)

func TestAuditCLI(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("ELF64")
	}
	file, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other := "aarch64-unknown-linux-gnu"
	if runtime.GOARCH == "arm64" {
		other = "x86_64-unknown-linux-gnu"
	}
	for _, tt := range []struct {
		args   []string
		status int
	}{{[]string{"--diff", file}, 0}, {[]string{"--target", other}, 1}} {
		var out, stderr bytes.Buffer
		args := append([]string{"audit", "--format=json", file}, tt.args...)
		rc := Run(args, &out, &stderr, "test")
		var r abi.Report
		if rc != tt.status || json.Unmarshal(out.Bytes(), &r) != nil || r.Schema != "clangup.audit/v1" || r.OK != (rc == 0) || len(r.Images) != 1 {
			t.Fatalf("code=%d, stdout=%s stderr=%s", rc, out.String(), stderr.String())
		}
	}
}
