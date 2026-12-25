package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncIndexCachesMetadata(t *testing.T) {
	t.Setenv("CLANGUP_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	index := Index{Schema: "clangup.index/v2", DefaultComponent: "clang", Components: map[string]IndexComponent{"clang": {Current: "1.0.0-1", Releases: []IndexRelease{{Version: "1.0.0", Release: 1, Path: "releases/clang/1.0.0-1/release.json"}}}}}
	indexContents, _ := json.Marshal(index)
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = response.Write(indexContents)
	}))
	defer server.Close()
	t.Setenv("CLANGUP_INDEX_URL", server.URL+"/index.json")
	client := &Client{HTTP: server.Client()}
	if _, err := client.SyncIndex(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Components["clang"].Current != "1.0.0-1" {
		t.Fatal("cached index differs")
	}
}

func TestDownloadResumesPartialObject(t *testing.T) {
	contents := []byte("complete artifact contents")
	object := testObject("objects/artifact", contents)
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Range") != "bytes=8-" {
			t.Errorf("range = %q", request.Header.Get("Range"))
		}
		response.WriteHeader(http.StatusPartialContent)
		_, _ = response.Write(contents[8:])
	}))
	defer server.Close()
	destination := filepath.Join(t.TempDir(), "partial")
	if err := os.WriteFile(destination, contents[:8], 0o600); err != nil {
		t.Fatal(err)
	}
	client := &Client{HTTP: server.Client()}
	if err := client.Download(server.URL, object, destination); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(actual) != string(contents) {
		t.Fatalf("downloaded %q", actual)
	}
}

func testObject(key string, contents []byte) Object {
	digest := sha256.Sum256(contents)
	return Object{Key: key, Size: int64(len(contents)), SHA256: hex.EncodeToString(digest[:])}
}

func TestIndexStatusAndConflicts(t *testing.T) {
	component := IndexComponent{
		Current: "23.1.8-1",
		Releases: []IndexRelease{
			{Version: "23.1.8", Release: 1, Path: "current.json"},
			{Version: "22.1.8", Release: 1, Path: "previous.json"},
		},
		Deleted: []string{"23.1.7-1"},
	}
	index := &Index{Schema: "clangup.index/v2", DefaultComponent: "clang", Components: map[string]IndexComponent{"clang": component}}
	if err := ValidateIndex(index); err != nil {
		t.Fatal(err)
	}
	for exact, want := range map[string]ReleaseStatus{"23.1.8-1": Current, "22.1.8-1": Available, "23.1.7-1": Deleted, "23.1.7-2": Unknown} {
		if _, got := component.Lookup(exact); got != want {
			t.Errorf("status(%s) = %v, want %v", exact, got, want)
		}
	}
	for _, id := range []string{"23.1.8-1", "22.1.8-1", "23.1.7-1", "invalid"} {
		bad := component
		bad.Deleted = append(bad.Deleted, id)
		index.Components["clang"] = bad
		if err := ValidateIndex(index); err == nil {
			t.Errorf("accepted invalid deletion %s", id)
		}
	}
}

func TestToolDownloadRetriesInterruptedTransfers(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case 2:
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("truncated"))
		default:
			w.Write([]byte("complete"))
		}
	}))
	defer server.Close()
	digest := sha256.Sum256([]byte("complete"))
	dest := filepath.Join(t.TempDir(), "download")
	client := NewClient()
	if err := client.downloadTool(server.URL, dest, hex.EncodeToString(digest[:]), time.Second); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "complete" || requests.Load() != 3 {
		t.Fatalf("download = %q, err = %v, requests = %d", data, err, requests.Load())
	}
	if err := client.DownloadSHA256(server.URL, dest, "wrong"); err == nil || requests.Load() != 4 {
		t.Fatal("checksum failure should stop immediately")
	}
}
