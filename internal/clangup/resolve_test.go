package clangup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

const (
	oldIndex    = `{"schema":"clangup.index/v2","default_component":"clang","components":{"clang":{"current":"23.1.7-1","releases":[{"version":"23.1.7","release":1,"path":"old/release.json"}]}}}`
	newIndex    = `{"schema":"clangup.index/v2","default_component":"clang","components":{"clang":{"current":"23.1.8-1","releases":[{"version":"23.1.8","release":1,"path":"new/release.json"}],"deleted":["23.1.7-1"]}}}`
	oldSelector = "clang@23.1.7-1"
	testTarget  = "x86_64-unknown-linux-gnu"
)

func testRepository(t *testing.T, cached string, handler http.HandlerFunc) {
	t.Helper()
	t.Setenv("CLANGUP_HOME", t.TempDir())
	t.Setenv("CLANGUP_CONFIG_HOME", t.TempDir())
	t.Setenv("CLANGUP_CACHE_HOME", t.TempDir())
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	previous := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previous })
	t.Setenv("CLANGUP_INDEX_URL", server.URL+"/index.json")
	if cached != "" {
		path, err := toolchain.IndexPath()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(cached), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// Build a tiny but complete release so the tests exercise metadata, manifest
// integrity, archive download and installation through the same client.
func releaseFiles(t *testing.T, dir, version string) map[string][]byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"bin/clang", "bin/clang++"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(version))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(version)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	files := map[string][]byte{}
	add := func(name string, data []byte) toolchain.Object {
		key := dir + "/" + name
		files["/"+key] = data
		return toolchain.Object{Key: key, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	}
	archive := add("component.tar.zst", encoder.EncodeAll(buf.Bytes(), nil))
	m := toolchain.Manifest{Schema: "clangup.artifact/v2", Release: toolchain.ReleaseIdentity{Component: "clang", Version: version, Release: 1}}
	m.SDK = &toolchain.SDKContract{Role: "compiler", Driver: "clang"}
	m.RuntimeRequirements.Triple = testTarget
	m.RuntimeRequirements.OS, m.RuntimeRequirements.Arch = "linux", "x86_64"
	m.Artifact.Name = "component.tar.zst"
	m.Artifact.Size, m.Artifact.SHA256 = archive.Size, archive.SHA256
	m.Artifact.Compression, m.Artifact.PayloadRoot, m.Artifact.Relocatable = "tar.zst", "prefix", true
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	artifact := toolchain.Artifact{Target: testTarget, Manifest: add("manifest.json", data), Artifact: archive}
	data, err = json.Marshal(toolchain.Release{Schema: "clangup.release/v2", Release: m.Release, Artifacts: []toolchain.Artifact{artifact}})
	if err != nil {
		t.Fatal(err)
	}
	add("release.json", data)
	return files
}

func TestDeletionDuringDownload(t *testing.T) {
	old := releaseFiles(t, "old", "23.1.7")
	current := releaseFiles(t, "new", "23.1.8")
	for _, missing := range []string{"release.json", "manifest.json", "component.tar.zst"} {
		for _, selector := range []string{"clang", oldSelector} {
			t.Run(missing+"/"+selector, func(t *testing.T) {
				var syncs, misses, newReleases atomic.Int32
				testRepository(t, oldIndex, func(w http.ResponseWriter, r *http.Request) {
					path := r.URL.Path
					switch path {
					case "/index.json":
						syncs.Add(1)
						if misses.Load() == 0 {
							fmt.Fprint(w, oldIndex)
						} else {
							fmt.Fprint(w, newIndex)
						}
					case "/old/" + missing:
						misses.Add(1)
						http.NotFound(w, r)
					default:
						if path == "/new/release.json" {
							newReleases.Add(1)
						}
						if data, ok := old[path]; ok {
							w.Write(data)
						} else if data, ok := current[path]; ok {
							w.Write(data)
						} else {
							t.Errorf("unexpected URL %s", path)
							http.NotFound(w, r)
						}
					}
				})
				got, err := Ensure(selector, testTarget)
				if misses.Load() != 1 {
					t.Fatalf("404 count = %d", misses.Load())
				}
				if selector == oldSelector {
					var deleted *DeletedReleaseError
					if !errors.As(err, &deleted) || deleted.Current != "23.1.8-1" || newReleases.Load() != 0 || syncs.Load() != 1 {
						t.Fatalf("exact selector drifted or failed to detect deletion: %+v, %v", got, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if syncs.Load() != 2 || newReleases.Load() != 1 || got.Version != "23.1.8" || got.Install.Version != got.Version || got.Install.ArtifactSHA256 != got.ArtifactSHA256 {
					t.Fatalf("inconsistent selection: %+v, index=%d releases=%d", got, syncs.Load(), newReleases.Load())
				}
				cached, err := Locate(got.ExactSelector(), testTarget)
				if err != nil || cached == nil || cached.SDK == nil || cached.SDK.Driver != "clang" || cached.Install.SDK == nil || cached.Install.SDK.Role != "compiler" {
					t.Fatalf("SDK contract lost on local lookup: %+v, %v", cached, err)
				}
				if data, err := os.ReadFile(got.Install.CXX); err != nil || string(data) != got.Version {
					t.Fatalf("installed %q: %v", data, err)
				}
			})
		}
	}
}

func TestRefreshOnlyOnMissingObjects(t *testing.T) {
	for _, status := range []int{404, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var syncs, releases atomic.Int32
			testRepository(t, oldIndex, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/index.json" {
					syncs.Add(1)
					fmt.Fprint(w, oldIndex)
					return
				}
				releases.Add(1)
				w.WriteHeader(status)
			})
			_, err := Ensure(oldSelector, testTarget)
			want := int32(0)
			if status == 404 {
				want = 1
			}
			if err == nil || errors.Is(err, toolchain.ErrNotFound) != (status == 404) || syncs.Load() != want || releases.Load() != want+1 {
				t.Fatalf("err=%v, index=%d, releases=%d", err, syncs.Load(), releases.Load())
			}
		})
	}
}

func TestFreshIndexAndCachedDeletion(t *testing.T) {
	var requests atomic.Int32
	testRepository(t, oldIndex, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/index.json" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, newIndex)
	})
	var out bytes.Buffer
	if code := Run([]string{"list", "--remote", "--all"}, &out, &out, "test"); code != 0 || !strings.Contains(out.String(), "23.1.8-1") || strings.Contains(out.String(), oldSelector) {
		t.Fatalf("remote list: %d %s", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"install", oldSelector, "--format=json"}, &out, &out, "test"); code != 5 || !strings.Contains(out.String(), `"release_deleted"`) || !strings.Contains(out.String(), "clang@23.1.8-1") {
		t.Fatalf("missing deletion diagnostic: %d %s", code, out.String())
	}
	if requests.Load() != 1 {
		t.Fatalf("deleted release triggered extra requests: %d", requests.Load())
	}
	_, err := Ensure("clang@23.1.6-1", testTarget)
	if err == nil || !strings.Contains(err.Error(), "release not found") || requests.Load() != 2 {
		t.Fatalf("unknown release: %v requests=%d", err, requests.Load())
	}
}

func TestInstalledDeletionStaysLocal(t *testing.T) {
	testRepository(t, newIndex, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL.Path) })
	prefix := installFixture(t, "clang", "23.1.7", 1, testTarget)
	if err := toolchain.SetDefault(prefix); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"install", "resolve", "ensure", "path"} {
		var out bytes.Buffer
		if code := Run([]string{cmd, oldSelector, "--target", testTarget, "--format=json"}, &out, &out, "test"); code != 0 {
			t.Fatalf("%s: %s", cmd, out.String())
		}
		if (cmd == "resolve" || cmd == "ensure") && !strings.Contains(out.String(), `"remote_status":"deleted"`) {
			t.Fatalf("missing deletion status for %s: %s", cmd, out.String())
		}
	}
	var out bytes.Buffer
	if code := Run([]string{"list", "--format=json"}, &out, &out, "test"); code != 0 || !strings.Contains(out.String(), `"remote_status":"deleted"`) {
		t.Fatalf("local list: %s", out.String())
	}
	if _, err := collectGarbage(); err != nil {
		t.Fatal(err)
	}
	state, err := toolchain.LoadDefault()
	if err != nil || state.Prefix != prefix {
		t.Fatalf("default after gc: %+v %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "clang++")); err != nil {
		t.Fatal(err)
	}
}

func TestMissingExactRefreshesAndMirrorsAreIndependent(t *testing.T) {
	files := releaseFiles(t, "new", "23.1.8")
	var requests atomic.Int32
	testRepository(t, oldIndex, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			requests.Add(1)
			fmt.Fprint(w, newIndex)
			return
		}
		if data, ok := files[r.URL.Path]; ok {
			w.Write(data)
			return
		}
		t.Errorf("unexpected request %s", r.URL.Path)
		http.NotFound(w, r)
	})
	got, err := resolveComponent("clang@23.1.8-1", testTarget, metadataOnly)
	if err != nil || got.Version != "23.1.8" || requests.Load() != 1 {
		t.Fatalf("refresh: %+v, %v", got, err)
	}
	t.Setenv("CLANGUP_INDEX_URL", toolchain.OfficialIndexURL)
	if _, err := toolchain.LoadIndex(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mirror metadata leaked into official index: %v", err)
	}
}

func TestRemoteFailurePreservesCache(t *testing.T) {
	testRepository(t, newIndex, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, strings.Replace(newIndex, "23.1.7-1", "23.1.8-1", 1))
	})
	var out bytes.Buffer
	if code := Run([]string{"list", "--remote"}, &out, &out, "test"); code != 3 {
		t.Fatalf("accepted conflicting index: %s", out.String())
	}
	index, err := toolchain.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	if _, status := index.Components["clang"].Lookup("23.1.7-1"); status != toolchain.Deleted {
		t.Errorf("previous index lost: %+v", index)
	}
}

func TestManagedComponentInstall(t *testing.T) {
	files := releaseFiles(t, "new", "23.1.8")
	testRepository(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			fmt.Fprint(w, newIndex)
		} else if data, ok := files[r.URL.Path]; ok {
			w.Write(data)
		} else {
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	install := func(args ...string) InstallResult {
		t.Helper()
		var out bytes.Buffer
		cmd := append([]string{"install", "--target", testTarget, "--format=json"}, args...)
		if code := Run(cmd, &out, &out, "test"); code != 0 {
			t.Fatalf("install: %s", out.String())
		}
		var result InstallResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := install()
	want := filepath.Join(os.Getenv("CLANGUP_HOME"), "toolchains", "clang", "23.1.8-1", testTarget)
	if first.Schema != "clangup.install/v2" || first.Prefix != want {
		t.Fatalf("install = %+v", first)
	}
	if err := os.WriteFile(first.CXX, []byte("changed"), 0755); err != nil {
		t.Fatal(err)
	}
	const exact = "clang@23.1.8-1"
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{exact}, "changed"}, {[]string{exact, "--force"}, first.Version},
	} {
		got := install(test.args...)
		if data, err := os.ReadFile(got.CXX); got.Prefix != first.Prefix || err != nil || string(data) != test.want {
			t.Fatalf("install %v: prefix=%q contents=%q err=%v", test.args, got.Prefix, data, err)
		}
	}
}

func TestConcurrentComponentInstall(t *testing.T) {
	files := releaseFiles(t, "new", "23.1.8")
	var archives, manifests atomic.Int32
	testRepository(t, newIndex, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/new/manifest.json":
			manifests.Add(1)
		case "/new/component.tar.zst":
			archives.Add(1)
		}
		w.Write(files[r.URL.Path])
	})
	const jobs = 8
	done := make(chan error, jobs)
	for range jobs {
		go func() {
			_, err := Ensure("clang@23.1.8-1", testTarget)
			done <- err
		}()
	}
	for range jobs {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if manifests.Load() != 1 || archives.Load() != 1 {
		t.Fatalf("downloads: %d manifests, %d archives", manifests.Load(), archives.Load())
	}
}
