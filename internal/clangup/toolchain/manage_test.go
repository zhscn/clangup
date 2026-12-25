package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallStateAndDefaultLinks(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLANGUP_HOME", root)
	const target = "x86_64-unknown-linux-gnu"
	prefix := Destination(root, "clang", "1.0.0-1", target)
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clang", "clang++"} {
		if err := os.WriteFile(filepath.Join(prefix, "bin", name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	record := InstallRecord{Component: "clang", Version: "1.0.0", Release: 1, Target: target, Prefix: prefix, ManifestSHA256: "manifest", ArtifactSHA256: "artifact"}
	if err := RecordInstall(record); err != nil {
		t.Fatal(err)
	}
	installed, err := ListInstalls()
	if err != nil || len(installed) != 1 || installed[0].ID() != "clang@1.0.0-1#"+target {
		t.Fatalf("installs = %#v, %v", installed, err)
	}
	if err := SetDefault(prefix); err != nil {
		t.Fatal(err)
	}
	bin, _ := BinRoot()
	resolved, err := filepath.EvalSymlinks(filepath.Join(bin, "clang"))
	if err != nil || resolved != filepath.Join(prefix, "bin", "clang") {
		t.Fatalf("default clang = %q, %v", resolved, err)
	}
	if err := ClearDefault(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(bin, "clang")); !os.IsNotExist(err) {
		t.Fatalf("default link remains: %v", err)
	}
}

func TestOnlyManagedPrefixesAreListed(t *testing.T) {
	t.Setenv("CLANGUP_HOME", t.TempDir())
	record := InstallRecord{
		Schema: "clangup.install-record/v3", Component: "clang", Version: "23.1.8", Release: 1,
		Target: "x86_64-unknown-linux-gnu", Prefix: t.TempDir(),
	}
	if err := RecordInstall(record); err == nil {
		t.Fatal("registered a custom prefix")
	}
	path, err := installRecordPath(record.Prefix)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, data); err != nil {
		t.Fatal(err)
	}
	if got, err := ListInstalls(); err != nil || len(got) != 0 {
		t.Fatalf("unmanaged prefix visible to uninstall: %v, %v", got, err)
	}
}
