package release

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultReleasePlan(t *testing.T) {
	loaded, err := Load(filepath.Join("..", "..", "channels", "default", "23.1.0", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Lock(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Release.Channel != "default" || len(plan.Targets) != 3 || len(plan.Source.Patches) != 2 {
		t.Fatalf("unexpected default plan: %#v", plan)
	}
	if plan.Targets[0].Triple != "aarch64-unknown-linux-gnu" || plan.Targets[1].Driver.RTLib != "compiler-rt" {
		t.Fatalf("target policy was not resolved: %#v", plan.Targets)
	}
}

func TestLibcxxReleasePlan(t *testing.T) {
	loaded, err := Load(filepath.Join("..", "..", "channels", "libcxx", "23.1.0", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Lock(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Release.Channel != "libcxx" || len(plan.Targets) != 2 || len(plan.Source.Patches) != 2 {
		t.Fatalf("unexpected libcxx plan: %#v", plan)
	}
	for _, target := range plan.Targets {
		if target.OS != "linux" || target.Driver.CXXStdlib != "libc++" ||
			target.Driver.CXXStdlibLinkage != "static" || target.Driver.Linker != "lld" ||
			target.Driver.RTLib != "compiler-rt" || target.Driver.UnwindLib != "libgcc" {
			t.Fatalf("unexpected libcxx target contract: %#v", target)
		}
	}
}

func TestLibcxxPGOReleasePlan(t *testing.T) {
	loaded, err := Load(filepath.Join("..", "..", "channels", "libcxx-pgo", "23.1.0", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Lock(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Release.Channel != "libcxx-pgo" || len(plan.Targets) != 3 || len(plan.Source.Patches) != 2 {
		t.Fatalf("unexpected libcxx-pgo plan: %#v", plan)
	}
	for _, target := range plan.Targets {
		if !target.Optimization.PGO || target.Optimization.BOLT != (target.OS == "linux" && target.Arch == "x86_64") {
			t.Fatalf("unexpected libcxx-pgo target contract: %#v", target)
		}
		if target.OS == "macos" && (target.Driver.Linker != "system" ||
			target.Driver.CXXStdlib != "system" || target.Driver.UnwindLib != "system") {
			t.Fatalf("unexpected libcxx-pgo macOS driver contract: %#v", target)
		}
	}
}

func TestLibcxxPGO2317ReleasePlan(t *testing.T) {
	loaded, err := Load(filepath.Join("..", "..", "channels", "libcxx-pgo", "23.1.7", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Lock(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Release.Channel != "libcxx-pgo" || plan.Release.Version != "23.1.7" ||
		len(plan.Targets) != 3 || len(plan.Source.Patches) != 0 {
		t.Fatalf("unexpected libcxx-pgo 23.1.7 plan: %#v", plan)
	}
	for _, target := range plan.Targets {
		if target.OS == "linux" {
			if target.Source == nil || len(target.Source.Patches) != 1 ||
				target.Source.Patches[0].Path != "patches/0001-clang-linux-libcxx-manifest.patch" {
				t.Fatalf("unexpected Linux target source for %s: %#v", target.Triple, target.Source)
			}
		} else if target.Source != nil {
			t.Fatalf("target %s unexpectedly overrides the shared source: %#v", target.Triple, target.Source)
		}
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release.yaml")
	writeTestRelease(t, path, "mystery: true\n")
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "field mystery not found") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadVerifiesPatchSeries(t *testing.T) {
	directory := t.TempDir()
	patchDirectory := filepath.Join(directory, "patches")
	if err := os.MkdirAll(patchDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	patch := []byte("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-old\n+new\n")
	patchPath := filepath.Join(patchDirectory, "0001.patch")
	if err := os.WriteFile(patchPath, patch, 0o644); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(patch)
	series := fmt.Sprintf("schema: %q\nstrip: 1\npatches:\n  - path: %q\n    sha256: %q\n", "clangup.patch-series/v1", "patches/0001.patch", fmt.Sprintf("%x", digest))
	if err := os.WriteFile(filepath.Join(patchDirectory, "series.yaml"), []byte(series), 0o644); err != nil {
		t.Fatal(err)
	}
	releasePath := filepath.Join(directory, "release.yaml")
	writeTestRelease(t, releasePath, "  patch_series: patches/series.yaml\n")
	if _, err := Load(releasePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(patchPath, append(patch, 'x'), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(releasePath); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("Load() error = %v", err)
	}
}

func writeTestRelease(t *testing.T, path, sourceExtra string) {
	t.Helper()
	topLevel, source := "", sourceExtra
	if strings.HasPrefix(sourceExtra, "mystery") {
		topLevel, source = sourceExtra, ""
	}
	contents := fmt.Sprintf(`schema: clangup.channel/v1
channel: test
version: 1.0.0
release: 1
%ssource:
  url: https://example.com/source.tar.xz
  sha256: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
%sdistribution:
  projects: [clang]
  runtimes: [libcxx]
runtime_delivery:
  libcxx: {linkage: static}
driver:
  libc: system
  cxx_stdlib: system
  cxx_stdlib_linkage: system
  linker: system
  rtlib: system
  unwindlib: system
targets:
  - os: linux
    arch: x86_64
    triple: x86_64-unknown-linux-gnu
    libc: glibc
    libc_version: "2.17"
    required: true
changelog:
  - {release: 1, date: "2026-07-11", summary: initial}
`, topLevel, source)
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGCCDarwinPatchIsTargetSpecific(t *testing.T) {
	loaded, err := Load(filepath.Join("..", "..", "channels", "gcc", "16.2.0", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Lock(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 3 || len(plan.Source.Patches) != 0 {
		t.Fatalf("unexpected GCC target or source configuration: %#v", plan)
	}
	for _, target := range plan.Targets {
		if target.OS == "macos" {
			if target.Source == nil || target.Source.SHA256 != plan.Source.SHA256 ||
				len(target.Source.Patches) != 1 || target.Source.PatchsetSHA256 == plan.Source.PatchsetSHA256 {
				t.Fatalf("unexpected Darwin source: %#v", target.Source)
			}
		} else if target.Source != nil {
			t.Fatalf("target %s overrides the shared source", target.Triple)
		}
	}
}
