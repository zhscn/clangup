package toolchain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ReleaseStatus describes distribution in one index snapshot, independently
// of whether the release is installed on this machine.
type ReleaseStatus string

const (
	Current   ReleaseStatus = "current"
	Available ReleaseStatus = "available"
	Deleted   ReleaseStatus = "deleted"
	Unknown   ReleaseStatus = "unknown"
)

func (r IndexRelease) Exact() string {
	return fmt.Sprintf("%s-%d", r.Version, r.Release)
}

func (ch IndexComponent) Lookup(exact string) (IndexRelease, ReleaseStatus) {
	for _, r := range ch.Releases {
		if r.Exact() == exact {
			if exact == ch.Current {
				return r, Current
			}
			return r, Available
		}
	}
	if slices.Contains(ch.Deleted, exact) {
		return IndexRelease{}, Deleted
	}
	return IndexRelease{}, Unknown
}

// A missing cache or a locally imported release is not evidence of deletion.
func (idx *Index) Status(record InstallRecord) ReleaseStatus {
	if idx == nil {
		return Unknown
	}
	_, status := idx.Components[record.Component].Lookup(record.Exact())
	return status
}

var deletedReleasePattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-[1-9][0-9]*$`)

func ValidateIndex(index *Index) error {
	if index.Schema != "clangup.index/v2" || index.DefaultComponent == "" || len(index.Components) == 0 {
		return fmt.Errorf("invalid clangup index")
	}
	if _, ok := index.Components[index.DefaultComponent]; !ok || KindOf(index.DefaultComponent) != Compiler {
		return fmt.Errorf("default component is absent from index")
	}
	for name, ch := range index.Components {
		if KindOf(name) == "" || strings.Contains(name, "@") {
			return fmt.Errorf("unknown component %q", name)
		}
		seen := make(map[string]bool)
		for _, r := range ch.Releases {
			id := r.Exact()
			if !deletedReleasePattern.MatchString(id) || r.Version == "" || r.Release < 1 || r.Path == "" || seen[id] {
				return fmt.Errorf("invalid or duplicate release %s@%s", name, id)
			}
			seen[id] = true
		}
		if !seen[ch.Current] {
			return fmt.Errorf("current release %s@%s is missing from the index", name, ch.Current)
		}
		for _, id := range ch.Deleted {
			if !deletedReleasePattern.MatchString(id) || seen[id] {
				return fmt.Errorf("invalid or conflicting deletion %s@%s", name, id)
			}
			seen[id] = true
		}
	}
	return nil
}
