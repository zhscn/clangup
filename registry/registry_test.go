package registry

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func TestResolve(t *testing.T) {
	a, files, err := resolve([]byte("dependencies: {fmt: 12.2.1, boost: 1.91.0, abseil: '20260107.0'}"))
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := resolve([]byte("dependencies: {abseil: '20260107.0', boost: 1.91.0, fmt: 12.2.1}"))
	if err != nil || a.Project != b.Project || len(a.Packages) != 3 {
		t.Fatal(b, err)
	}
	for name, pkg := range a.Packages {
		if len(pkg.SHA256) != 64 || !strings.HasPrefix(pkg.URL, "https://") || !bytes.Contains(files["BUCK"], []byte(pkg.SHA256)) || !bytes.Contains(files["CMakeLists.txt"], []byte(pkg.Directory)) {
			t.Fatal(name, pkg)
		}
	}
	if len(files["registry/boost.cmake"]) == 0 || len(files["registry/fmt.cmake"]) == 0 {
		t.Fatal("missing adapter")
	}
	for _, input := range []string{"{}", "dependencies: {fmt: latest}", "dependencies: {foo: 1}", "dependencies: {fmt: 12.2.1, fmt: 12.2.1}", "dependencies: {}\nextra: 1", "dependencies: {}\n---\n{}"} {
		if _, _, err := resolve([]byte(input)); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
func TestLock(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", t.TempDir())
	manifest := filepath.Join(root, "cpp.yaml")
	put(t, manifest, "dependencies: {}")
	if err := Sync(root, true, true); err == nil {
		t.Fatal("accepted missing lock")
	}
	if err := Sync(root, false, true); err != nil {
		t.Fatal(err)
	}
	if err := Sync(root, true, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "cpp.lock")
	before := read(t, path)
	put(t, manifest, "dependencies: {fmt: 12.2.1}")
	for locked, want := range map[bool]string{true: "stale cpp.lock", false: "offline cache miss"} {
		if err := Sync(root, locked, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	if read(t, path) != before || strings.Contains(read(t, filepath.Join(root, "vendor", "CMakeLists.txt")), "fmt-12") {
		t.Fatal("failed sync changed existing project")
	}
}
func TestOfflineArchive(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("CMK_CACHE_DIR", cache)
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("archive")))
	cached := filepath.Join(cache, "downloads", sum)
	dest := filepath.Join(root, "vendor", "registry", sum+".tar")
	put(t, cached, "archive")
	put(t, filepath.Join(root, "vendor", "local.cmake"), "custom")
	sync := func(locked bool) error {
		l, files, err := resolve([]byte("dependencies: {fmt: 12.2.1}"))
		if err != nil {
			t.Fatal(err)
		}
		pkg := l.Packages["fmt"]
		pkg.SHA256 = sum
		l.Packages["fmt"] = pkg
		return publish(root, l, files, locked, true)
	}
	if err := sync(false); err != nil {
		t.Fatal(err)
	}
	put(t, dest, "changed")
	if err := sync(true); err != nil {
		t.Fatal(err)
	}
	if read(t, dest) != "archive" || read(t, filepath.Join(root, "vendor", "local.cmake")) != "custom" {
		t.Fatal("failed to restore inputs")
	}
	put(t, cached, "bad")
	if err := sync(true); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatal(err)
	}
}
func TestKeepUserFiles(t *testing.T) {
	for _, file := range []string{"BUCK", "CMakeLists.txt", "registry/fmt.cmake"} {
		root := t.TempDir()
		put(t, filepath.Join(root, "cpp.yaml"), "dependencies: {fmt: 12.2.1}")
		path := filepath.Join(root, "vendor", file)
		put(t, path, "mine")
		if err := Sync(root, false, true); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") || read(t, path) != "mine" {
			t.Fatal(file, err)
		}
	}
}
