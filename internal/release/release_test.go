package release

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClang2317ReleasePlans(t *testing.T) {
	for _, channel := range []string{"default", "libcxx"} {
		t.Run(channel, func(t *testing.T) {
			loaded, err := Load(filepath.Join("..", "..", "channels", channel, "23.1.7", "release.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			plan, err := Lock(loaded)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Release != (ReleaseIdentity{Channel: channel, Version: "23.1.7", Release: 1}) ||
				len(plan.Targets) != 3 || len(plan.Source.Patches) != 0 {
				t.Fatalf("unexpected release plan: %#v", plan)
			}
			for _, target := range plan.Targets {
				checkClang2317Target(t, channel, target)
			}
		})
	}
}

func checkClang2317Target(t *testing.T, channel string, target LockedTarget) {
	t.Helper()
	pgo := channel == "libcxx"
	if target.Optimization.PGO != pgo || target.Optimization.BOLT != (pgo && target.Triple == "x86_64-unknown-linux-gnu") {
		t.Fatalf("unexpected optimization for %s: %#v", target.Triple, target.Optimization)
	}
	if target.OS == "macos" {
		if target.Source != nil || target.Driver.CXXStdlib != "system" || target.Driver.Linker != "system" {
			t.Fatalf("unexpected macOS target: %#v", target)
		}
		return
	}
	if target.Source == nil || len(target.Source.Patches) != 1 ||
		target.Source.Patches[0].Path != "patches/0001-clang-linux-libcxx-manifest.patch" {
		t.Fatalf("unexpected Linux source for %s: %#v", target.Triple, target.Source)
	}
	if target.RuntimeDelivery["libcxx"].Linkage != "static" || target.RuntimeDelivery["libcxxabi"].Linkage != "static" {
		t.Fatalf("missing static libc++ runtime for %s", target.Triple)
	}
	driver := Driver{Libc: "system", CXXStdlib: "system", CXXStdlibLinkage: "system",
		Linker: "system", RTLib: "system", UnwindLib: "system"}
	x86ISA := "x86-64"
	if pgo {
		driver = Driver{Libc: "system", CXXStdlib: "libc++", CXXStdlibLinkage: "static",
			Linker: "lld", RTLib: "compiler-rt", UnwindLib: "libgcc"}
		x86ISA = "x86-64-v3"
	}
	if target.Driver != driver || (target.Arch == "x86_64" && target.CPUISA != x86ISA) {
		t.Fatalf("unexpected driver or CPU for %s: %#v, %s", target.Triple, target.Driver, target.CPUISA)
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
