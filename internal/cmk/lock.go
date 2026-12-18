package cmk

import (
	"github.com/zhscn/clangup/internal/platform"
	"github.com/zhscn/clangup/internal/projectfile"
)

const lockFileName = projectfile.LockFilename

type Lock = projectfile.Lock
type LockDep = projectfile.LockDep

func loadLock(root string) (*Lock, error) { return projectfile.LoadLock(root) }

// Dependency builds can take long enough for another process to refresh
// the tools. Merge with the current pins while holding the writer lock.
func saveLock(root string, lk *Lock) error {
	guard, err := projectfile.AcquireWriter(root)
	if err != nil {
		return err
	}
	defer guard.Close()
	current, err := loadLock(root)
	if err != nil {
		return err
	}
	current.Deps = lk.Deps
	return projectfile.SaveLock(root, current)
}

func hostPlatform(goos, goarch string) string {
	return platform.Name(goos, goarch)
}
