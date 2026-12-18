// Command source prepares verified source inputs before Buck2 analysis.
package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/sourcecache"
)

func main() {
	url := flag.String("url", "", "Source archive or Git repository")
	commit := flag.String("commit", "", "Exact Git commit")
	digest := flag.String("sha256", "", "Archive SHA-256")
	out := flag.String("out", "", "New destination directory")
	offline := flag.Bool("offline", false, "Use verified cache entries only")
	flag.Parse()
	if *out == "" || *url == "" || (*commit == "") == (*digest == "") {
		flag.Usage()
		os.Exit(2)
	}
	if err := prepare(*out, *url, *commit, *digest, *offline, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func prepare(out, url, commit, digest string, offline bool, patches []string) error {
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		return fmt.Errorf("expected a new destination: %s", out)
	}
	parent := filepath.Dir(out)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".prepare-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	id := sha256.New()
	fmt.Fprintf(id, "git=%s\narchive=%s\n", commit, digest)
	if commit != "" {
		if err := sourcecache.Checkout(tmp, url, "", commit, offline); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(tmp, ".git")); err != nil {
			return err
		}
	} else {
		archive, _, err := sourcecache.Download(url, digest, offline)
		if err != nil {
			return err
		}
		cmd := exec.Command("tar", "--strip-components=1", "-C", tmp, "-xf", archive)
		if msg, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("extracting source: %w: %s", err, msg)
		}
	}
	for _, patch := range patches {
		data, err := os.ReadFile(patch)
		if err != nil {
			return err
		}
		fmt.Fprintf(id, "patch=%x\n", sha256.Sum256(data))
		cmd := exec.Command("patch", "--batch", "-p1")
		cmd.Dir = tmp
		cmd.Stdin = strings.NewReader(string(data))
		if msg, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("patching %s: %w: %s", patch, err, msg)
		}
	}
	marker, err := os.OpenFile(filepath.Join(tmp, "source.sha256"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(marker, "%x\n", id.Sum(nil))
	closeErr := marker.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, out)
}
