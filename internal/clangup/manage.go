package clangup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/filelock"
)

// Publishing a component, selecting a default and cleaning up share the
// same local state. Downloads use independent locks in the object cache.
func lockInstallState() (*os.File, error) {
	root, err := toolchain.DataRoot()
	if err != nil {
		return nil, err
	}
	lock, _, err := filelock.Acquire(filepath.Join(root, "state", "install.lock"), true)
	return lock, err
}

func findInstalled(selector string) (*toolchain.InstallRecord, error) {
	records, err := toolchain.ListInstalls()
	if err != nil {
		return nil, err
	}
	var matches []toolchain.InstallRecord
	base, exact, _ := strings.Cut(selector, "@")
	for _, record := range records {
		if selector == record.ID() || selector == record.Prefix {
			return &record, nil
		}
		matched := record.Component == base || record.Version == base || record.Exact() == base
		if matched && (exact == "" || exact == record.Exact()) {
			matches = append(matches, record)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("installed toolchain not found: %s", selector)
	}
	if len(matches) > 1 {
		ids := make([]string, len(matches))
		for index := range matches {
			ids[index] = matches[index].ID()
		}
		return nil, fmt.Errorf("installed component is ambiguous: %s (%s)", selector, strings.Join(ids, ", "))
	}
	return &matches[0], nil
}

func removeMissingInstallRecords() error {
	records, err := toolchain.ListInstalls()
	if err != nil {
		return err
	}
	for _, record := range records {
		if _, err := os.Stat(record.Prefix); errors.Is(err, fs.ErrNotExist) {
			if err := toolchain.RemoveInstallRecord(record.Prefix); err != nil {
				return err
			}
		}
	}
	return nil
}

// InstalledToolchain summarizes a validated local toolchain installation for
// consumer discovery (such as `cmk init`).
type InstalledToolchain struct {
	Component string
	Version   string
	Release   int
	Target    string
	IsDefault bool
	Status    toolchain.ReleaseStatus
}

func (t InstalledToolchain) ExactSelector() string {
	return fmt.Sprintf("%s@%s-%d", t.Component, t.Version, t.Release)
}

func (t InstalledToolchain) PreferredSelector() string {
	if t.Status == toolchain.Current {
		return t.Component
	}
	return t.ExactSelector()
}

// ListHostToolchains returns validated installed toolchains matching target
// (or all targets when empty), ordered with the active default first and
// newer releases ahead of older ones. It never performs network I/O.
func ListHostToolchains(target string) ([]InstalledToolchain, error) {
	records, defaultPrefix, err := installedToolchains()
	if err != nil {
		return nil, err
	}
	var out []InstalledToolchain
	for _, record := range listWithStatus(records) {
		if toolchain.KindOf(record.Component) != toolchain.Compiler || target != "" && record.Target != target {
			continue
		}
		if !record.Intact() {
			continue
		}
		out = append(out, InstalledToolchain{
			Component: record.Component,
			Version:   record.Version,
			Release:   record.Release,
			Target:    record.Target,
			IsDefault: defaultPrefix != "" && record.Prefix == defaultPrefix,
			Status:    record.Status,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		if out[i].Component != out[j].Component {
			return out[i].Component < out[j].Component
		}
		if cmp := compareNumericVersion(out[i].Version, out[j].Version); cmp != 0 {
			return cmp > 0
		}
		return out[i].Release > out[j].Release
	})
	return out, nil
}

// Installed releases remain usable after deletion. Availability is a
// snapshot from the cached index and never changes the install record.
type listedInstall struct {
	toolchain.InstallRecord
	Status toolchain.ReleaseStatus `json:"remote_status"`
}

func listWithStatus(records []toolchain.InstallRecord) []listedInstall {
	index, _ := toolchain.LoadIndex()
	out := make([]listedInstall, 0, len(records))
	for _, record := range records {
		out = append(out, listedInstall{record, index.Status(record)})
	}
	return out
}

// installedToolchains lists every install record together with the prefix
// currently marked default.
func installedToolchains() (records []toolchain.InstallRecord, defaultPrefix string, err error) {
	records, err = toolchain.ListInstalls()
	if err != nil {
		return nil, "", err
	}
	current, err := toolchain.LoadDefault()
	if err != nil {
		return nil, "", err
	}
	return records, current.Prefix, nil
}

// removeToolchain deletes an installed toolchain's tree and its install
// record, unpinning the default first when it pointed there.
func removeToolchain(record *toolchain.InstallRecord) error {
	current, err := toolchain.LoadDefault()
	if err != nil {
		return err
	}
	if current.Prefix == record.Prefix {
		if err := toolchain.ClearDefault(); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(record.Prefix); err != nil {
		return err
	}
	return toolchain.RemoveInstallRecord(record.Prefix)
}

// Match only download objects and staging directories beside target prefixes.
// SDK payloads can contain their own files ending in .partial.
func collectGarbage() ([]string, error) {
	cache, err := toolchain.CacheRoot()
	if err != nil {
		return nil, err
	}
	data, err := toolchain.DataRoot()
	if err != nil {
		return nil, err
	}
	lock, err := lockInstallState()
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	var removed []string
	for _, job := range []struct{ dir, pattern string }{
		{cache, "objects/sha256/*.partial"},
		{data, "toolchains/*/*/.clangup-install-*"},
		{data, "runtimes/*/*/.clangup-install-*"},
		{data, "sysroots/*/*/.clangup-install-*"},
	} {
		root, err := os.OpenRoot(job.dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return removed, err
		}
		defer root.Close()
		paths, err := fs.Glob(root.FS(), job.pattern)
		if err != nil {
			return removed, err
		}
		for _, path := range paths {
			if strings.HasPrefix(path, "objects/") {
				lock, ok, err := filelock.Acquire(filepath.Join(job.dir, strings.TrimSuffix(path, ".partial")+".lock"), false)
				if err != nil {
					return removed, err
				}
				if !ok {
					continue
				}
				err = root.Remove(path)
				lock.Close()
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					return removed, err
				}
			} else if err := root.RemoveAll(path); err != nil {
				return removed, err
			}
			removed = append(removed, filepath.Join(job.dir, path))
		}
	}
	return removed, removeMissingInstallRecords()
}
