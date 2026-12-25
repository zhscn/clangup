package clangup

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/filelock"
)

// installFixture records a fake installed toolchain under CLANGUP_HOME and
// returns its prefix.
func installFixture(t *testing.T, component, version string, release int, target string) string {
	t.Helper()
	root, err := toolchain.DataRoot()
	if err != nil {
		t.Fatal(err)
	}
	exact := fmt.Sprintf("%s-%d", version, release)
	prefix := toolchain.Destination(root, component, exact, target)
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clang", "clang++"} {
		if err := os.WriteFile(filepath.Join(prefix, "bin", name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	record := toolchain.InstallRecord{
		Component: component, Version: version, Release: release, Target: target, Prefix: prefix,
		ManifestSHA256: "manifest", ArtifactSHA256: "artifact",
	}
	if err := toolchain.RecordInstall(record); err != nil {
		t.Fatal(err)
	}
	return prefix
}

func TestFindInstalledMatchesAndReportsAmbiguity(t *testing.T) {
	t.Setenv("CLANGUP_HOME", t.TempDir())
	x86 := installFixture(t, "clang", "23.1.0", 1, "x86_64-unknown-linux-gnu")
	installFixture(t, "clang", "23.1.0", 1, "aarch64-unknown-linux-gnu")
	installFixture(t, "clang", "21.1.0", 2, "x86_64-unknown-linux-gnu")

	// An ID or a prefix names exactly one install.
	for _, selector := range []string{"clang@23.1.0-1#x86_64-unknown-linux-gnu", x86} {
		record, err := findInstalled(selector)
		if err != nil || record.Prefix != x86 {
			t.Fatalf("findInstalled(%q) = %#v, %v", selector, record, err)
		}
	}
	// A component installed for two targets is ambiguous, and the message
	// has to list what the user can pick from.
	_, err := findInstalled("clang")
	if err == nil {
		t.Fatal("ambiguous selector resolved")
	}
	for _, want := range []string{"ambiguous", "x86_64-unknown-linux-gnu", "aarch64-unknown-linux-gnu"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
	if _, err := findInstalled("nope"); err == nil {
		t.Fatal("unknown selector resolved")
	}
}

func TestRemoveToolchainClearsTheDefault(t *testing.T) {
	t.Setenv("CLANGUP_HOME", t.TempDir())
	prefix := installFixture(t, "clang", "23.1.0", 1, "x86_64-unknown-linux-gnu")
	keep := installFixture(t, "clang", "21.1.0", 2, "x86_64-unknown-linux-gnu")
	if err := toolchain.SetDefault(prefix); err != nil {
		t.Fatal(err)
	}

	record, err := findInstalled(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeToolchain(record); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(prefix); !os.IsNotExist(err) {
		t.Errorf("prefix survived removal: %v", err)
	}
	records, defaultPrefix, err := installedToolchains()
	if err != nil {
		t.Fatal(err)
	}
	if defaultPrefix != "" {
		t.Errorf("default still points at the removed toolchain: %s", defaultPrefix)
	}
	if len(records) != 1 || records[0].Prefix != keep {
		t.Errorf("remaining installs = %#v, want only %s", records, keep)
	}
}

func TestCollectGarbageRemovesPartialsAndStaleRecords(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLANGUP_HOME", home)
	t.Setenv("CLANGUP_CACHE_HOME", filepath.Join(home, "cache"))
	prefix := installFixture(t, "clang", "23.1.0", 1, "x86_64-unknown-linux-gnu")

	partial := filepath.Join(home, "cache", "objects", "sha256", "abc.partial")
	staging := filepath.Join(filepath.Dir(prefix), ".clangup-install-1234")
	runtime := filepath.Join(home, "runtimes", "libcxx", "23.1.0-1", ".clangup-install-5678")
	sysroot := filepath.Join(home, "sysroots", "el7", "2.17.0-1", ".clangup-install-9012")
	keep := filepath.Join(installFixture(t, "clang", "23.1.1", 1, testTarget), "bin", "payload.partial")
	if err := os.WriteFile(keep, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(partial), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partial, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{staging, runtime, sysroot} {
		if err := os.MkdirAll(filepath.Join(path, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	active := filepath.Join(filepath.Dir(partial), "active")
	lock, _, err := filelock.Acquire(active+".lock", true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.WriteFile(active+".partial", []byte("working"), 0644); err != nil {
		t.Fatal(err)
	}
	// A toolchain whose tree was deleted by hand leaves a dangling record.
	if err := os.RemoveAll(prefix); err != nil {
		t.Fatal(err)
	}

	removed, err := collectGarbage()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{partial, staging, runtime, sysroot} {
		if !slices.Contains(removed, path) {
			t.Fatalf("gc missed %s", path)
		}
	}
	if _, err := os.Stat(active + ".partial"); err != nil {
		t.Fatalf("gc removed an active download: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
	records, _, err := installedToolchains()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Prefix == prefix {
		t.Errorf("unexpected records after gc: %#v", records)
	}
}

// An exact selector that is already installed is answered from the
// install record: no component index, so no network. resolve and ensure
// agree on the identity; only ensure carries the install block.
func TestInstalledExactWithoutIndex(t *testing.T) {
	t.Setenv("CLANGUP_HOME", t.TempDir())
	t.Setenv("CLANGUP_INDEX_URL", "https://index.invalid/index.json")
	t.Setenv("CLANGUP_CONFIG_HOME", t.TempDir())
	prefix := installFixture(t, "clang", "23.1.0", 1, "x86_64-unknown-linux-gnu")

	resolved, err := resolveComponent("clang@23.1.0-1", testTarget, metadataOnly)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Component != "clang" || resolved.Version != "23.1.0" || resolved.Release != 1 {
		t.Fatalf("resolve result = %#v", resolved)
	}
	if resolved.Install != nil {
		t.Errorf("resolve carried an install block: %#v", resolved.Install)
	}

	ensured, err := Ensure("clang@23.1.0-1", testTarget)
	if err != nil {
		t.Fatal(err)
	}
	if ensured.Install == nil || ensured.Install.Prefix != prefix {
		t.Fatalf("ensure result = %#v", ensured.Install)
	}
	if ensured.Install.CC != filepath.Join(prefix, "bin", "clang") {
		t.Errorf("cc = %q", ensured.Install.CC)
	}
	if ensured.Component != resolved.Component || ensured.Target != resolved.Target {
		t.Errorf("resolve and ensure disagree: %#v vs %#v", resolved, ensured)
	}

	// Nothing is installed for this selector, so it has to reach the
	// index — which is unreachable here, and that is the error we expect
	// rather than a silent empty result.
	if _, err := resolveComponent("clang@21.0.0-1", testTarget, metadataOnly); err == nil {
		t.Fatal("an uninstalled selector resolved without the index")
	}
}

func TestListHostToolchainsOrdersDefaultFirst(t *testing.T) {
	t.Setenv("CLANGUP_HOME", t.TempDir())
	t.Setenv("CLANGUP_CACHE_HOME", t.TempDir())
	t.Setenv("CLANGUP_CONFIG_HOME", t.TempDir())
	installFixture(t, "clang", "23.1.2", 1, "x86_64-unknown-linux-gnu")
	preferred := installFixture(t, "clang", "23.1.5", 1, "x86_64-unknown-linux-gnu")
	installFixture(t, "clang", "23.1.0", 1, "x86_64-unknown-linux-gnu")
	installFixture(t, "clang", "23.1.0", 1, "aarch64-unknown-linux-gnu")
	if err := toolchain.SetDefault(preferred); err != nil {
		t.Fatal(err)
	}

	got, err := ListHostToolchains("x86_64-unknown-linux-gnu")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3: %#v", len(got), got)
	}
	if !got[0].IsDefault || got[0].ExactSelector() != "clang@23.1.5-1" || got[0].PreferredSelector() != "clang@23.1.5-1" {
		t.Fatalf("got[0] = %#v", got[0])
	}
	if got[1].ExactSelector() != "clang@23.1.2-1" || got[2].ExactSelector() != "clang@23.1.0-1" {
		t.Fatalf("unexpected ordering: %#v", got)
	}
}
