package cmk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/zhscn/clangup/internal/clangup"
)

func makeTarGz(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func makeTarZst(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestBuildToolsResolveCMakeAndNinja(t *testing.T) {
	toolsRoot := t.TempDir()
	t.Setenv("CLANGUP_TOOLS_DIR", toolsRoot)

	cmakeVer := "4.5.0"
	ninjaVer := "1.13.2"
	platform := hostPlatform(runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "darwin" {
		platform = "macos-universal"
	}
	cmakeAsset := "cmake-" + cmakeVer + "-" + platform + ".tar.gz"
	cmakeTop := strings.TrimSuffix(cmakeAsset, ".tar.gz")
	cmakeBinRel := cmakeTop + "/bin/cmake"
	ctestBinRel := cmakeTop + "/bin/ctest"
	if runtime.GOOS == "darwin" {
		cmakeBinRel = cmakeTop + "/CMake.app/Contents/bin/cmake"
		ctestBinRel = cmakeTop + "/CMake.app/Contents/bin/ctest"
	}
	cmakeTar, cmakeSHA := makeTarGz(t, map[string]string{
		cmakeBinRel: "#!/bin/sh\necho cmake\n",
		ctestBinRel: "#!/bin/sh\necho ctest\n",
	})

	ninjaTar, ninjaSHA := makeTarZst(t, map[string]string{
		"bin/ninja": "#!/bin/sh\necho ninja\n",
	})
	target := hostTarget()
	ninjaKey := fmt.Sprintf("tools/ninja/%s/targets/%s/ninja.tar.zst", ninjaVer, target)

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case fmt.Sprintf("/v%s/cmake-%s-SHA-256.txt", cmakeVer, cmakeVer):
			fmt.Fprintf(w, "%s  %s\n", cmakeSHA, cmakeAsset)
		case fmt.Sprintf("/v%s/%s", cmakeVer, cmakeAsset):
			_, _ = w.Write(cmakeTar)
		case fmt.Sprintf("/tools/ninja/%s/release.json", ninjaVer):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema":  "clangup.tool-release/v1",
				"tool":    "ninja",
				"version": ninjaVer,
				"artifacts": []map[string]any{
					{
						"target": target,
						"artifact": map[string]any{
							"key":    ninjaKey,
							"size":   len(ninjaTar),
							"sha256": ninjaSHA,
						},
					},
				},
			})
		case "/" + ninjaKey:
			_, _ = w.Write(ninjaTar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("CLANGUP_CMAKE_DOWNLOAD_BASE", srv.URL)
	t.Setenv("CLANGUP_TOOLS_BASE_URL", srv.URL)

	host := &clangup.Project{Root: t.TempDir(), Config: clangup.ProjectConfig{Version: 1, Tools: map[string]string{"cmake": cmakeVer, "ninja": ninjaVer, "buck2": "2026-12-15"}}}
	p := &Project{Host: host}
	bt, err := p.buildTools()
	if err != nil {
		t.Fatal(err)
	}
	lk, err := loadLock(host.Root)
	if err != nil || len(lk.Tools) != 2 {
		t.Fatalf("expected CMake and Ninja pins: %v, %v", lk, err)
	}
	if !fileExists(bt.CMakeBin) || !fileExists(bt.CTestBin) || !fileExists(bt.NinjaBin) {
		t.Fatalf("missing extracted tools: %+v", bt)
	}
	hitsBefore := hits
	env, err := host.Sync(clangup.SyncOptions{Locked: true, CMakeOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	bt2 := buildToolsFromEnvironment(host, env)
	if hits != hitsBefore {
		t.Fatalf("expected 0 HTTP requests on cached resolve, got %d", hits-hitsBefore)
	}
	if bt2.CMakeBin != bt.CMakeBin || bt2.NinjaBin != bt.NinjaBin {
		t.Fatalf("resolved paths drifted: %+v vs %+v", bt2, bt)
	}

	// Read-only locateBuildTools should find the installed tools.
	inspected, err := host.Sync(clangup.SyncOptions{Inspect: true, CMakeOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	loc := buildToolsFromEnvironment(host, inspected)
	if loc.CMakeBin != bt.CMakeBin || loc.NinjaBin != bt.NinjaBin {
		t.Fatalf("locateBuildTools = %+v, want %+v", loc, bt)
	}

	// A second project can pin the same tools from local installation records.
	second := &clangup.Project{Root: t.TempDir(), Config: host.Config}
	if _, err := second.Sync(clangup.SyncOptions{Offline: true, CMakeOnly: true}); err != nil || hits != hitsBefore {
		t.Fatalf("cache reuse: hits=%d, err=%v", hits, err)
	}
	other, err := loadLock(second.Root)
	if err != nil {
		t.Fatal(err)
	}
	key := hostPlatform(runtime.GOOS, runtime.GOARCH)
	for _, name := range []string{"cmake", "ninja"} {
		if *other.Tools[name][key] != *lk.Tools[name][key] {
			t.Fatalf("cached %s changed its pin", name)
		}
	}

	// --locked rejects version drift against cmk.lock.
	host.Config.Tools["cmake"] = "4.6.0"
	if _, err := host.Sync(clangup.SyncOptions{Locked: true, CMakeOnly: true}); err == nil || hits != hitsBefore {
		t.Fatal("expected version drift to fail before download")
	}
}

func TestManagedPresetsAndPostHocCacheDetection(t *testing.T) {
	root := t.TempDir()
	toolsRoot := t.TempDir()
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}

	managedCMake := filepath.Join(toolsRoot, "cmake", "bin", "cmake")
	managedNinja := filepath.Join(toolsRoot, "ninja", "bin", "ninja")
	for _, p := range []string{managedCMake, managedNinja} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &Config{
		Version: 1,
		Configure: ConfigureCfg{
			Generator: "Ninja",
			Presets: map[string]*PresetCfg{
				"default": {Name: "default", BuildDir: "build", Generator: "Ninja"},
			},
		},
	}
	p := &Project{
		Root:    root,
		Managed: true,
		Cfg:     cfg,
		Lock:    &Lock{Version: 1},
		tools: &BuildTools{
			CMakeVersion: "4.5.0",
			CMakeBin:     managedCMake,
			CMakeBinDir:  filepath.Dir(managedCMake),
			NinjaVersion: "1.13.2",
			NinjaBin:     managedNinja,
			NinjaBinDir:  filepath.Dir(managedNinja),
		},
	}
	tc := &Toolchain{ID: "system:test", CC: "/usr/bin/cc", CXX: "/usr/bin/c++"}

	if err := writeUserPresets(p, tc); err != nil {
		t.Fatalf("writeUserPresets: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "CMakeUserPresets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pf presetsFile
	if err := json.Unmarshal(data, &pf); err != nil {
		t.Fatal(err)
	}
	if len(pf.ConfigurePresets) != 1 {
		t.Fatalf("expected 1 preset, got %d", len(pf.ConfigurePresets))
	}
	if pf.ConfigurePresets[0].CMakeExecutable != managedCMake {
		t.Fatalf("cmakeExecutable = %q, want %q", pf.ConfigurePresets[0].CMakeExecutable, managedCMake)
	}
	if pf.ConfigurePresets[0].CacheVariables["CMAKE_MAKE_PROGRAM"] != managedNinja {
		t.Fatalf("CMAKE_MAKE_PROGRAM = %q, want %q", pf.ConfigurePresets[0].CacheVariables["CMAKE_MAKE_PROGRAM"], managedNinja)
	}

	// Simulate CMakeCache.txt configured by an external cmake binary.
	cachePath := filepath.Join(buildDir, "CMakeCache.txt")
	cacheContent := "CMAKE_COMMAND:INTERNAL=/usr/bin/cmake\nCMAKE_MAKE_PROGRAM:FILEPATH=" + managedNinja + "\n"
	if err := os.WriteFile(cachePath, []byte(cacheContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := cacheToolMismatch(buildDir, p.tools, "Ninja"); !strings.Contains(msg, "/usr/bin/cmake") {
		t.Fatalf("expected cmake mismatch, got %q", msg)
	}

	// When CMAKE_COMMAND matches but CMAKE_MAKE_PROGRAM differs, detect ninja mismatch.
	cacheContent = "CMAKE_COMMAND:INTERNAL=" + managedCMake + "\nCMAKE_MAKE_PROGRAM:FILEPATH=/usr/bin/ninja\n"
	if err := os.WriteFile(cachePath, []byte(cacheContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := cacheToolMismatch(buildDir, p.tools, "Ninja"); !strings.Contains(msg, "/usr/bin/ninja") {
		t.Fatalf("expected ninja mismatch, got %q", msg)
	}

	// When both match, no mismatch.
	cacheContent = "CMAKE_COMMAND:INTERNAL=" + managedCMake + "\nCMAKE_MAKE_PROGRAM:FILEPATH=" + managedNinja + "\n"
	if err := os.WriteFile(cachePath, []byte(cacheContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := cacheToolMismatch(buildDir, p.tools, "Ninja"); msg != "" {
		t.Fatalf("unexpected mismatch: %q", msg)
	}

	// External modification after stamp is detected by cacheModifiedOutsideCMK.
	_, stampArgs, err := computeInjection(p, tc, cfg.Configure.Presets["default"], nil)
	if err != nil {
		t.Fatal(err)
	}
	writeInjectionStamp(buildDir, stampArgs, nil, "default")
	future := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(cachePath, future, future); err != nil {
		t.Fatal(err)
	}
	if !cacheModifiedOutsideCMK(buildDir) {
		t.Fatal("expected cacheModifiedOutsideCMK to be true")
	}
}

func TestConfigToolVersionValidation(t *testing.T) {
	for _, v := range []string{"v4.5.0", "4.5.1-clangup", "4.5-clangup.1", "4.5.1-clangup.0", "4.5.1-clangup.1/..", "latest"} {
		if _, err := clangup.ParseProjectConfig([]byte("version: 1\ntools:\n  cmake: " + v)); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	if _, err := clangup.ParseProjectConfig([]byte("version: 1\ntools:\n  ninja: 1.13.2-rc1")); err == nil {
		t.Error("accepted Ninja release candidate")
	}
	if _, err := clangup.ParseProjectConfig([]byte("version: 1\ntools:\n  cmake: 4.5.1-clangup.1\n  ninja: 1.13.2")); err != nil {
		t.Fatal(err)
	}
}

func TestClangupCMakePackage(t *testing.T) {
	const version = "4.5.1-clangup.1"
	t.Setenv("CLANGUP_TOOLS_DIR", "")
	t.Setenv("CLANGUP_CMAKE_DOWNLOAD_BASE", "")
	t.Setenv("CLANGUP_TOOLS_BASE_URL", "")
	t.Setenv("CMK_TOOLS_DIR", t.TempDir())
	t.Setenv("CMK_CMAKE_DOWNLOAD_BASE", "invalid://kitware")
	archive, sha := makeTarZst(t, map[string]string{
		"bin/cmake": "#!/bin/sh\necho cmake version 4.5.1\n",
		"bin/ctest": "#!/bin/sh\necho ctest version 4.5.1\n",
	})
	base := "tools/cmake/" + version
	key := base + "/targets/" + hostTarget() + "/cmake.tar.zst"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + base + "/release.json":
			fmt.Fprintf(w, `{"schema":"clangup.tool-release/v1","tool":"cmake","version":%q,"artifacts":[{"target":%q,"artifact":{"key":%q,"sha256":%q}}]}`, version, hostTarget(), key, sha)
		case "/" + key:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("CMK_TOOLS_BASE_URL", srv.URL)
	host := &clangup.Project{Root: t.TempDir(), Config: clangup.ProjectConfig{Version: 1, Tools: map[string]string{"cmake": version}}}
	p := &Project{Host: host}
	bt, err := p.buildTools()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := loadLock(host.Root)
	if err != nil {
		t.Fatal(err)
	}
	pin := lock.Tools["cmake"][hostPlatform(runtime.GOOS, runtime.GOARCH)]
	if pin == nil || pin.Version != version || pin.URL != srv.URL+"/"+key || pin.SHA256 != sha {
		t.Fatalf("unexpected CMake pin: %+v", pin)
	}
	if !fileExists(bt.CMakeBin) || !fileExists(bt.CTestBin) || !strings.Contains(bt.CMakeBin, version) {
		t.Fatalf("wrong package: %+v", bt)
	}
	host.Config.Tools["cmake"] = "4.5.1"
	if _, err := host.Sync(clangup.SyncOptions{Locked: true}); err == nil {
		t.Fatal("private package satisfied an upstream lock request")
	}
}

func TestDependencyIdentityIncludesToolsWithoutHostPaths(t *testing.T) {
	first := BuildTools{CMakeVersion: "4.5.1", CMakeSHA256: "digest", CMakeBin: "/a/bin/cmake"}
	other := first
	other.CMakeBin = "/b/bin/cmake"
	if first.dependencyID("tc") != other.dependencyID("tc") {
		t.Fatal("installation path changed dependency identity")
	}
	other.CMakeSHA256 = "another"
	if first.dependencyID("tc") == other.dependencyID("tc") {
		t.Fatal("package digest missing from dependency identity")
	}
}
