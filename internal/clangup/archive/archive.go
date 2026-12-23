// Package archive extracts published archives into a staging directory.
package archive

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

type Format int

const (
	Toolchain      Format = iota // tar.zst with the full compiler installation
	Tool                         // tar.zst with a bin directory
	Templates                    // tar.zst with plain project files
	TarGzStripRoot               // tar.gz with an extra top-level directory
)

func Extract(filename, destination string, format Format) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	return ExtractReader(file, destination, format)
}

// ExtractReader lets callers extract verified bytes without reopening a cached file.
func ExtractReader(file io.Reader, destination string, format Format) error {
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer root.Close()

	var stream io.Reader
	switch format {
	case Toolchain, Tool, Templates:
		decoder, err := zstd.NewReader(file)
		if err != nil {
			return err
		}
		defer decoder.Close()
		stream = decoder
	case TarGzStripRoot:
		decoder, err := gzip.NewReader(file)
		if err != nil {
			return err
		}
		defer decoder.Close()
		stream = decoder
	default:
		return fmt.Errorf("unknown archive format %d", format)
	}

	entries, remaining := 100_000, int64(2<<30)
	if format == Toolchain {
		entries, remaining = 1_000_000, 20<<30
	} else if format == Templates {
		entries, remaining = 4096, 16<<20
	}
	tr := tar.NewReader(stream)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		entries--
		if entries < 0 || header.Size > remaining {
			return fmt.Errorf("artifact exceeds extraction limits")
		}
		remaining -= header.Size
		if header.Typeflag == tar.TypeXHeader || header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := entryName(header.Name, format)
		if err != nil {
			return err
		}
		if format == Templates && header.Typeflag != tar.TypeDir && header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return fmt.Errorf("unsupported template entry %q", name)
		}
		if header.Typeflag == tar.TypeDir {
			if name != "." {
				if err := root.MkdirAll(name, 0o755); err != nil {
					return err
				}
			}
			continue
		}
		if name == "." {
			return fmt.Errorf("missing archive entry name: %q", header.Name)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
			mode := os.FileMode(0o644)
			if header.Mode&0o111 != 0 {
				mode = 0o755
			}
			output, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(output, tr)
			closeErr := output.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			link := header.Linkname
			if link == "" || filepath.IsAbs(link) || !filepath.IsLocal(filepath.Join(filepath.Dir(name), link)) {
				return fmt.Errorf("unsafe symlink %s -> %s", name, link)
			}
			if err := root.Symlink(link, name); err != nil {
				return err
			}
		case tar.TypeLink:
			target, err := entryName(header.Linkname, format)
			if err != nil {
				return err
			}
			info, err := root.Lstat(target)
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("hardlink target is not an existing regular file: %s", header.Linkname)
			}
			if err := root.Link(target, name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported archive entry type %d for %s", header.Typeflag, header.Name)
		}
	}
}

func entryName(name string, format Format) (string, error) {
	if !filepath.IsLocal(name) || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	if format == TarGzStripRoot {
		_, name, _ = strings.Cut(strings.TrimPrefix(name, "./"), "/")
		if name == "" {
			return ".", nil
		}
		if !filepath.IsLocal(name) {
			return "", fmt.Errorf("unsafe archive path %q", name)
		}
	}
	return filepath.Clean(name), nil
}
