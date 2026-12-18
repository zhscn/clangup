package tools

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestExactVersions(t *testing.T) {
	t.Setenv("CLANGUP_TOOLS_DIR", filepath.Join(t.TempDir(), "uncreated"))
	for _, test := range []struct{ name, version string }{
		{"cmk", "0.9.0"}, {"ninja", "1.13.2"}, {"cmake", "4.5.1"}, {"cmake", "4.5.1-clangup.1"},
	} {
		if err := Validate(test.name, test.version); err != nil {
			t.Fatal(err)
		}
		for _, invalid := range []string{"", "latest", "1.*", "../" + test.version, test.version + "/..", "v" + test.version} {
			if err := Validate(test.name, invalid); err == nil {
				t.Errorf("accepted %s@%s", test.name, invalid)
			}
		}
		if found, err := Locate(test.name, test.version); err != nil || found != nil {
			t.Fatalf("unexpected lookup: %v %v", found, err)
		}
	}
	if Validate("other", "1.0") == nil {
		t.Fatal("invalid selection accepted")
	}
	if _, err := os.Stat(os.Getenv("CLANGUP_TOOLS_DIR")); !os.IsNotExist(err) {
		t.Fatal("read-only operations created the store")
	}
}

func TestConcurrentCmkInstall(t *testing.T) {
	t.Setenv("CLANGUP_TOOLS_DIR", t.TempDir())
	const body = "#!/bin/sh\necho fixture\n"
	asset := "cmk-" + runtime.GOOS + "-" + runtime.GOARCH
	var downloads, lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.9.0/SHA256SUMS":
			lookups.Add(1)
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(body)), asset)
		case "/v0.9.0/" + asset:
			downloads.Add(1)
			fmt.Fprint(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("CLANGUP_CMK_DOWNLOAD_BASE", server.URL)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if _, err := Ensure("cmk", "0.9.0", nil); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	server.Close()
	if downloads.Load() != 1 || lookups.Load() != 1 {
		t.Fatalf("requests: %d releases, %d binaries", lookups.Load(), downloads.Load())
	}
	cached, err := Ensure("cmk", "0.9.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(cached.Path); err != nil || string(data) != body {
		t.Fatalf("bad binary %q: %v", data, err)
	}
	wrong := cached.Pin
	wrong.SHA256 = strings.Repeat("0", 64)
	if _, err := Ensure("cmk", "0.9.0", &wrong); err == nil {
		t.Fatal("wrong locked digest reused cached installation")
	}
	if _, err := Ensure("cmk", "0.9.0", &cached.Pin); err != nil {
		t.Fatal(err)
	}
}

func TestFailedInstallIsNeverPublished(t *testing.T) {
	t.Setenv("CLANGUP_TOOLS_DIR", t.TempDir())
	body := []byte("incomplete archive")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	defer server.Close()
	for _, digest := range []string{strings.Repeat("0", 64), fmt.Sprintf("%x", sha256.Sum256(body))} {
		pin := Pin{Version: "1.13.2", URL: server.URL, SHA256: digest}
		if _, err := Ensure("ninja", pin.Version, &pin); err == nil {
			t.Fatal("bad download accepted")
		}
		loc, err := installationPath("ninja", pin.Version)
		if err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(filepath.Dir(loc.dir())); err != nil || len(entries) > 0 {
			t.Fatalf("partial installation: %v %v", entries, err)
		}
	}
}

func TestUnmanagedDirectories(t *testing.T) {
	t.Setenv("CLANGUP_TOOLS_DIR", t.TempDir())
	pin := Pin{Version: "1.13.2", URL: "https://unused.invalid/ninja", SHA256: strings.Repeat("1", 64)}
	loc, err := installationPath("ninja", pin.Version)
	if err != nil {
		t.Fatal(err)
	}
	dir := loc.dir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin/ninja"), []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall("ninja", pin.Version); err == nil {
		t.Fatal("removed unmanaged directory")
	}
	if _, err := Ensure("ninja", pin.Version, &pin); err == nil || !strings.Contains(err.Error(), "receipt") {
		t.Fatalf("expected a missing receipt error, got %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bin/ninja")); err != nil || string(data) != "fixture" {
		t.Fatal("changed unmanaged directory")
	}
}
