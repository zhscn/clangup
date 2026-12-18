package sourcecache

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifiedDownload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CMK_CACHE_DIR", root)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("payload")))

	check := func(want string) {
		_, _, err := Download("https://invalid.invalid/source", digest, true)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	check("offline cache miss")
	if err := os.WriteFile(filepath.Join(root, "downloads", digest), []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	check("sha256 mismatch")
}
