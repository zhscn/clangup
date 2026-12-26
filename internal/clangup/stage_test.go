package clangup

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

// Release jobs test an unpublished package through the normal HTTPS client.
// Only the installation survives for the subsequent cmk checks.
func TestStagedComponent(t *testing.T) {
	stage := os.Getenv("CLANGUP_TEST_STAGE")
	if stage == "" {
		t.Skip("requires a staged component")
	}
	home := os.Getenv("CLANGUP_HOME")
	if !filepath.IsAbs(home) || !filepath.IsAbs(stage) {
		t.Fatal("expected absolute CLANGUP_HOME and CLANGUP_TEST_STAGE paths")
	}
	data, err := os.ReadFile(filepath.Join(stage, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m toolchain.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// The index always includes a host compiler, even for a sysroot-only job.
	var idx toolchain.Index
	if err := json.Unmarshal([]byte(newIndex), &idx); err != nil {
		t.Fatal(err)
	}
	entry := toolchain.IndexRelease{Version: m.Release.Version, Release: m.Release.Release, Path: "release.json"}
	idx.Components[m.Release.Component] = toolchain.IndexComponent{Current: entry.Exact(), Releases: []toolchain.IndexRelease{entry}}
	artifact := toolchain.Artifact{
		Target:   m.RuntimeRequirements.Triple,
		Manifest: toolchain.Object{Key: "manifest.json", Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))},
		Artifact: toolchain.Object{Key: "component.tar.zst", Size: m.Artifact.Size, SHA256: m.Artifact.SHA256},
	}
	release := toolchain.Release{Schema: "clangup.release/v2", Release: m.Release, Artifacts: []toolchain.Artifact{artifact}}
	testRepository(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			json.NewEncoder(w).Encode(idx)
		case "/release.json":
			json.NewEncoder(w).Encode(release)
		case "/manifest.json":
			w.Write(data)
		case "/component.tar.zst":
			http.ServeFile(w, r, filepath.Join(stage, "component.tar.zst"))
		default:
			http.NotFound(w, r)
		}
	})
	t.Setenv("CLANGUP_HOME", home)
	result, err := Ensure(m.Release.Component, artifact.Target)
	if err != nil {
		t.Fatal(err)
	}
	if m.SDK == nil || !reflect.DeepEqual(result.SDK, m.SDK) || !reflect.DeepEqual(result.Install.SDK, m.SDK) {
		t.Fatal("missing or inconsistent installed SDK contract")
	}
	if result.Install.ArtifactSHA256 != m.Artifact.SHA256 {
		t.Fatal("unexpected installed artifact")
	}
}
