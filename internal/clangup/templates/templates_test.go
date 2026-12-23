package templates

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

func bundle(t *testing.T, extra *tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	z, err := zstd.NewWriter(&b)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(z)
	root := os.Getenv("CMK_TEMPLATE_DIR")
	if root == "" {
		root = "../../../templates"
	}
	if err := w.AddFS(os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		if err := w.WriteHeader(extra); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestTemplatesCache(t *testing.T) {
	t.Setenv("CMK_TEMPLATE_TTL", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "latest.json")
	data := bundle(t, nil)
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	var indexes, downloads atomic.Int32
	var unavailable, archiveUnavailable atomic.Bool
	var release atomic.Value
	release.Store(index{SHA256: digest, Commit: strings.Repeat("a", 40)})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			indexes.Add(1)
			if unavailable.Load() {
				http.Error(w, "offline", 503)
				return
			}
			json.NewEncoder(w).Encode(release.Load())
			return
		}
		downloads.Add(1)
		if archiveUnavailable.Load() {
			http.Error(w, "offline", 503)
			return
		}
		if r.URL.Path != "/"+release.Load().(index).SHA256+".tar.zst" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(data)
	}))
	defer server.Close()
	load := func(stderr io.Writer) (string, error) {
		return ensure(toolchain.NewClient(), server.URL+"/", dir, stderr)
	}
	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			root, err := load(io.Discard)
			if err != nil || root != filepath.Join(dir, digest) {
				t.Errorf("load = %q, %v", root, err)
			}
		})
	}
	group.Wait()
	checkCounts := func(i, d int32) {
		t.Helper()
		if indexes.Load() != i || downloads.Load() != d {
			t.Fatalf("index/archive requests = %d/%d, want %d/%d", indexes.Load(), downloads.Load(), i, d)
		}
	}
	age := func(duration time.Duration) {
		at := time.Now().Add(-duration)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	var warnings bytes.Buffer
	use := func() {
		t.Helper()
		root, err := load(&warnings)
		if err != nil || root != filepath.Join(dir, digest) {
			t.Fatalf("load = %q, %v", root, err)
		}
	}
	checkCounts(1, 1)
	age(23*time.Hour + 59*time.Minute)
	use()
	checkCounts(1, 1)
	age(24 * time.Hour)
	use()
	use()
	checkCounts(2, 1)

	// A fresh index can restore a missing tree directly.
	if err := os.RemoveAll(filepath.Join(dir, digest)); err != nil {
		t.Fatal(err)
	}
	use()
	checkCounts(2, 2)

	age(25 * time.Hour)
	unavailable.Store(true)
	use()
	if !strings.Contains(warnings.String(), "cached templates") {
		t.Fatal("missing offline warning")
	}
	unavailable.Store(false)
	use()
	checkCounts(4, 2)

	age(24 * time.Hour)
	release.Store(index{SHA256: "../escape"})
	if _, err := load(io.Discard); err == nil {
		t.Fatal("accepted unsafe index")
	}
	checkCounts(5, 2)
	release.Store(index{SHA256: strings.Repeat("0", 64)})
	archiveUnavailable.Store(true)
	use()
	checkCounts(6, 3)
	archiveUnavailable.Store(false)
	if _, err := load(io.Discard); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("bad digest: %v", err)
	}
	checkCounts(7, 4)
	unavailable.Store(true)
	use()
	checkCounts(8, 4)
}

func TestTemplatesRefresh(t *testing.T) {
	t.Setenv("CMK_TEMPLATE_TTL", "48h")
	dir := t.TempDir()
	var current atomic.Value
	original := bundle(t, nil)
	current.Store(original)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := current.Load().([]byte)
		if r.URL.Path == "/latest.json" {
			json.NewEncoder(w).Encode(index{SHA256: fmt.Sprintf("%x", sha256.Sum256(data))})
			return
		}
		w.Write(data)
	}))
	defer server.Close()
	load := func() (string, error) { return ensure(toolchain.NewClient(), server.URL+"/", dir, io.Discard) }
	first, err := load()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "latest.json"), at, at); err != nil {
		t.Fatal(err)
	}
	current.Store(bundle(t, &tar.Header{Name: "cmake/common/bad", Typeflag: tar.TypeSymlink, Linkname: ".gitignore"}))
	if root, err := load(); err != nil || root != first {
		t.Fatalf("48h cache = %q, %v", root, err)
	}
	t.Setenv("CMK_TEMPLATE_TTL", "30m")
	if _, err := load(); err == nil {
		t.Fatal("accepted symlink")
	}
	current.Store(bundle(t, &tar.Header{Name: "cmake/common/extra", Mode: 0644}))
	second, err := load()
	if err != nil || first == second {
		t.Fatalf("refresh = %q, %v", second, err)
	}
	if _, err := os.Stat(filepath.Join(second, "cmake/common/extra")); err != nil {
		t.Fatal(err)
	}
	if err := check(first); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CMK_TEMPLATE_TTL", "0")
	current.Store(original)
	if root, err := load(); err != nil || root != first {
		t.Fatalf("forced refresh = %q, %v", root, err)
	}
}

func TestTemplatesInvalidTTL(t *testing.T) {
	t.Setenv("CMK_TEMPLATE_DIR", "")
	t.Setenv("CLANGUP_HOME", t.TempDir())
	for _, value := range []string{"-1h", "12", "invalid"} {
		t.Setenv("CMK_TEMPLATE_TTL", value)
		if _, err := Ensure(io.Discard); err == nil || !strings.Contains(err.Error(), "CMK_TEMPLATE_TTL") {
			t.Fatalf("CMK_TEMPLATE_TTL=%q: %v", value, err)
		}
	}
}

func TestTemplatesLocalOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CMK_TEMPLATE_TTL", "ignored")
	t.Setenv("CMK_TEMPLATE_DIR", dir)
	t.Setenv("CLANGUP_HOME", dir)
	root, err := Ensure(io.Discard)
	if err != nil || root != dir {
		t.Fatalf("override = %q, %v", root, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatalf("unexpected cache: %v, %v", files, err)
	}
}
