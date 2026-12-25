package toolchain

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestInstallArchive(t *testing.T) {
	archive := makeArchive(t, []archiveEntry{
		{name: "bin/clang", contents: "clang", mode: 0o755},
		{name: "bin/clang++", contents: "clang++", mode: 0o755},
		{name: "bin/cc", link: "clang"},
	})
	destination := filepath.Join(t.TempDir(), "toolchain")
	if err := InstallArchive(archive, destination, false, "clang", ""); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(destination, "bin", "cc")); err != nil || target != "clang" {
		t.Fatalf("symlink = %q, %v", target, err)
	}
}

func TestInstallRuntimeSources(t *testing.T) {
	if !Supports("libcxx@23.1.8-1", "source") || Supports("clang", "source") || Supports("el7", "source") {
		t.Fatal("unexpected source component selection")
	}
	files := []archiveEntry{
		{name: "version", contents: "23.1.8"},
		{name: "build-linux.sh", contents: "build"},
		{name: "llvm/LICENSE.TXT", contents: "license"},
	}
	for _, project := range []string{"runtimes", "libcxx", "libcxxabi", "libunwind", "compiler-rt", "openmp"} {
		files = append(files, archiveEntry{name: "llvm/" + project + "/CMakeLists.txt", contents: "project"})
	}
	dest := filepath.Join(t.TempDir(), "source")
	if err := InstallArchive(makeArchive(t, files[1:]), dest, false, "libcxx", "source"); err == nil {
		t.Fatal("accepted source package missing its version")
	}
	if err := InstallArchive(makeArchive(t, files), dest, false, "libcxx", "source"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRejectsEscapingSymlink(t *testing.T) {
	archive := makeArchive(t, []archiveEntry{
		{name: "bin/clang", contents: "clang", mode: 0o755},
		{name: "bin/clang++", contents: "clang++", mode: 0o755},
		{name: "bin/escape", link: "../../outside"},
	})
	if err := InstallArchive(archive, filepath.Join(t.TempDir(), "toolchain"), false, "clang", ""); err == nil {
		t.Fatal("escaping symlink was accepted")
	}
}

func TestInstallArchiveReplacesManagedDestination(t *testing.T) {
	first := makeArchive(t, []archiveEntry{{name: "bin/clang", contents: "old", mode: 0o755}, {name: "bin/clang++", contents: "old", mode: 0o755}})
	second := makeArchive(t, []archiveEntry{{name: "bin/clang", contents: "new", mode: 0o755}, {name: "bin/clang++", contents: "new", mode: 0o755}})
	destination := filepath.Join(t.TempDir(), "toolchain")
	if err := InstallArchive(first, destination, false, "clang", ""); err != nil {
		t.Fatal(err)
	}
	if err := InstallArchive(second, destination, true, "clang", ""); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(destination, "bin", "clang"))
	if err != nil || string(contents) != "new" {
		t.Fatalf("clang = %q, %v", contents, err)
	}
}

type archiveEntry struct {
	name, contents, link string
	mode                 int64
}

func makeArchive(t *testing.T, entries []archiveEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "artifact.tar.zst")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(file)
	if err != nil {
		t.Fatal(err)
	}
	writer := tar.NewWriter(encoder)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: entry.mode, Size: int64(len(entry.contents)), Typeflag: tar.TypeReg}
		if entry.link != "" {
			header.Typeflag = tar.TypeSymlink
			header.Linkname = entry.link
			header.Size = 0
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if entry.contents != "" {
			if _, err := writer.Write([]byte(entry.contents)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallGCCArchive(t *testing.T) {
	archive := makeArchive(t, []archiveEntry{
		{name: "bin/gcc", contents: "gcc", mode: 0o755},
		{name: "bin/g++", contents: "g++", mode: 0o755},
	})
	root := t.TempDir()
	t.Setenv("CLANGUP_HOME", root)
	prefix := Destination(root, "gcc", "16.2.0-1", "x86_64-unknown-linux-gnu")
	if err := InstallArchive(archive, prefix, false, "gcc", "x86_64-unknown-linux-gnu"); err != nil {
		t.Fatal(err)
	}
	record := InstallRecord{Component: "gcc", Version: "16.2.0", Release: 1, Target: "x86_64-unknown-linux-gnu", Prefix: prefix}
	if err := RecordInstall(record); err != nil {
		t.Fatal(err)
	}
	if got, err := Installed(prefix); err != nil || got == nil || got.Component != "gcc" {
		t.Fatal("GCC installation was not recognized")
	}
}
