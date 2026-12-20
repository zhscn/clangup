package archive

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestTarGzStripRootPaths(t *testing.T) {
	for _, test := range []struct {
		name, link string
		valid      bool
	}{
		{"package/bin/ctest", "package/bin/cmake", true},
		{"package/../escape", "", false},
		{"/package/bin/ctest", "", false},
		{"package/bin/ctest", "package/../escape", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, "archive.tar.gz")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			gz := gzip.NewWriter(file)
			tw := tar.NewWriter(gz)
			for _, hdr := range []*tar.Header{
				{Name: "package/", Typeflag: tar.TypeDir},
				{Name: "package/bin/cmake", Typeflag: tar.TypeReg, Mode: 0o755},
				{Name: test.name, Typeflag: tar.TypeLink, Linkname: test.link},
			} {
				if err := tw.WriteHeader(hdr); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			dest := t.TempDir()
			err = Extract(path, dest, TarGzStripRoot)
			if (err == nil) != test.valid {
				t.Fatalf("Extract(%s -> %s) = %v", test.name, test.link, err)
			}
			if test.valid {
				if _, err := os.Stat(filepath.Join(dest, "bin/ctest")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
