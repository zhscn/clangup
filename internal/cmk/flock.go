package cmk

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/zhscn/clangup/internal/filelock"
)

func unlockFile(lock *os.File) {
	syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	lock.Close()
}

// lockBuildDir serializes configures of one build dir. The lock lives in
// the build tree's .cmk metadata directory, created on first configure.
func lockBuildDir(dir string) (*os.File, error) {
	lock, _, err := filelock.Acquire(filepath.Join(dir, ".cmk", "lock"), true)
	return lock, err
}

// Serialize prefix creation and cleanup so a stale check cannot remove
// a replacement published at the same path.
func lockAdapters() (*os.File, error) {
	lock, _, err := filelock.Acquire(adapterDir()+".lock", true)
	return lock, err
}

// storeEntryLock is the lock path for one store entry. It lives outside
// the entry so wiping a half-built entry can't drop the lock.
func storeEntryLock(name, stamp string) string {
	if len(stamp) > 16 {
		stamp = stamp[:16]
	}
	return filepath.Join(storeDir(), ".locks", name+"-"+stamp+".lock")
}

func lockStoreEntry(name, stamp string) (*os.File, error) {
	lock, _, err := filelock.Acquire(storeEntryLock(name, stamp), true)
	return lock, err
}

// tryLockStoreEntry is the non-blocking form: ok is false (with no error)
// when another process holds the lock.
func tryLockStoreEntry(name, stamp string) (lock *os.File, ok bool, err error) {
	return filelock.Acquire(storeEntryLock(name, stamp), false)
}
