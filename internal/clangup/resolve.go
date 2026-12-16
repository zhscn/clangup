package clangup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

// Resolving a selector to an exact release: the channel index, the
// release document, and the artifact matching this host. No cobra here —
// the CLI in cli.go is a thin caller.

// DeletedReleaseError is returned only for an explicit deletion in the
// channel index. A missing object can also indicate a publishing problem.
type DeletedReleaseError struct {
	Channel, Exact, Current string
}

func (e *DeletedReleaseError) Error() string {
	return fmt.Sprintf("%s@%s was deleted upstream (current release: %s@%s)", e.Channel, e.Exact, e.Channel, e.Current)
}

type selection struct {
	channel, exact, base string
	artifact             *toolchain.Artifact
	manifest             *toolchain.Manifest
}

// record is the install record this selection installs to prefix: the
// identity every result document and the on-disk record are built from.
// A resolve that installs nothing passes an empty prefix.
func (s *selection) record(prefix string) toolchain.InstallRecord {
	return manifestRecord(s.manifest, prefix, s.artifact.Manifest.SHA256)
}

func manifestRecord(m *toolchain.Manifest, prefix, digest string) toolchain.InstallRecord {
	return toolchain.InstallRecord{
		Channel: m.Release.Channel, Version: m.Release.Version, Release: m.Release.Release,
		Target: m.RuntimeRequirements.Triple, Prefix: prefix,
		ManifestSHA256: digest, ArtifactSHA256: m.Artifact.SHA256,
		CPUISA:             m.RuntimeRequirements.CPUISA,
		DriverRequirements: m.DriverRequirements.ExternalComponents,
		Driver:             m.Driver,
	}
}

// Floating selectors need a fresh index. Exact releases are immutable, so
// their entries and explicit deletions can be served from the cache.
func indexForSelector(client *toolchain.Client, selector string) (*toolchain.Index, error) {
	name, exact, _ := strings.Cut(selector, "@")
	if name == "" || exact == "" {
		return client.SyncIndex()
	}
	if index, err := toolchain.LoadIndex(); err == nil {
		if _, status := index.Channels[name].Lookup(exact); status != toolchain.Unknown {
			return index, nil
		}
	}
	return client.SyncIndex()
}

func resolveRemote(selector, target string, install *installOptions) (*ResolveResult, error) {
	client := toolchain.NewClient()
	index, err := indexForSelector(client, selector)
	if err != nil {
		return nil, err
	}
	result, err := resolveFromIndex(client, index, selector, target, install)
	if !errors.Is(err, toolchain.ErrNotFound) {
		return result, err
	}
	// Deletion can race any fetch, including the archive. Retry the whole
	// selection once so the returned identity always matches the installation.
	index, err = client.SyncIndex()
	if err != nil {
		return nil, err
	}
	return resolveFromIndex(client, index, selector, target, install)
}

func resolveFromIndex(client *toolchain.Client, index *toolchain.Index, selector, target string, install *installOptions) (*ResolveResult, error) {
	channelName, exact, _ := strings.Cut(selector, "@")
	if channelName == "" {
		channelName = index.DefaultChannel
	}
	channel, ok := index.Channels[channelName]
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelName)
	}
	if exact == "" {
		exact = channel.Current
	}
	selected, status := channel.Lookup(exact)
	switch status {
	case toolchain.Deleted:
		return nil, &DeletedReleaseError{channelName, exact, channel.Current}
	case toolchain.Unknown:
		return nil, fmt.Errorf("release not found: %s@%s", channelName, exact)
	}
	base, err := toolchain.BaseURL(toolchain.IndexURL())
	if err != nil {
		return nil, err
	}
	location, err := toolchain.Resolve(base, selected.Path)
	if err != nil {
		return nil, err
	}
	var release toolchain.Release
	if err := client.JSON(location, &release); err != nil {
		return nil, err
	}
	if release.Schema != "clangup.release/v1" || release.Release.Channel != channelName || release.Release.Version != selected.Version || release.Release.Release != selected.Release {
		return nil, fmt.Errorf("release identity mismatch")
	}
	artifact, manifest, err := selectArtifact(client, base, &release, target)
	if err != nil {
		return nil, err
	}
	sel := selection{channel: channelName, exact: exact, artifact: artifact, manifest: manifest, base: base}
	record := sel.record("")
	result := resolveResultFor(selector, &record)
	result.RemoteStatus = status
	if install != nil {
		result.Install, err = sel.install(client, *install)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func selectArtifact(client *toolchain.Client, base string, release *toolchain.Release, explicit string) (*toolchain.Artifact, *toolchain.Manifest, error) {
	for index := range release.Artifacts {
		artifact := &release.Artifacts[index]
		if explicit != "" && artifact.Target != explicit {
			continue
		}
		path, err := client.Object(base, artifact.Manifest)
		if err != nil {
			return nil, nil, err
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		var manifest toolchain.Manifest
		if err := json.Unmarshal(contents, &manifest); err != nil {
			return nil, nil, err
		}
		if err := toolchain.ValidateManifest(release, artifact, &manifest); err != nil {
			return nil, nil, err
		}
		if explicit != "" || hostMatches(&manifest) {
			return artifact, &manifest, nil
		}
	}
	return nil, nil, fmt.Errorf("no compatible artifact for %s/%s", runtime.GOOS, runtime.GOARCH)
}

func hostMatches(manifest *toolchain.Manifest) bool {
	expectedOS := platform.OS(runtime.GOOS)
	expectedArch := platform.Arch(runtime.GOARCH)
	if manifest.RuntimeRequirements.OS != expectedOS || manifest.RuntimeRequirements.Arch != expectedArch {
		return false
	}
	if expectedOS == "linux" && manifest.RuntimeRequirements.Libc != nil {
		output, err := exec.Command("getconf", "GNU_LIBC_VERSION").Output()
		fields := strings.Fields(string(output))
		if err != nil || len(fields) != 2 || fields[0] != "glibc" || compareNumericVersion(fields[1], manifest.RuntimeRequirements.Libc.MinVersion) < 0 {
			return false
		}
	}
	if expectedOS == "macos" && manifest.RuntimeRequirements.MinMacOSVersion != "" {
		output, err := exec.Command("sw_vers", "-productVersion").Output()
		if err != nil || compareNumericVersion(strings.TrimSpace(string(output)), manifest.RuntimeRequirements.MinMacOSVersion) < 0 {
			return false
		}
	}
	return true
}

func compareNumericVersion(left, right string) int {
	leftParts, rightParts := strings.Split(left, "."), strings.Split(right, ".")
	length := max(len(leftParts), len(rightParts))
	for index := range length {
		leftValue, leftErr := strconv.Atoi(partAt(leftParts, index))
		rightValue, rightErr := strconv.Atoi(partAt(rightParts, index))
		if leftErr != nil || rightErr != nil {
			return -1
		}
		if leftValue < rightValue {
			return -1
		}
		if leftValue > rightValue {
			return 1
		}
	}
	return 0
}

func partAt(parts []string, index int) string {
	if index < len(parts) {
		return parts[index]
	}
	return "0"
}

func installedExact(selector, target string) (*toolchain.InstallRecord, error) {
	channel, exact, found := strings.Cut(selector, "@")
	if !found || channel == "" || exact == "" {
		return nil, nil
	}
	records, err := toolchain.ListInstalls()
	if err != nil {
		return nil, err
	}
	var match *toolchain.InstallRecord
	for index := range records {
		record := &records[index]
		if record.Channel != channel || record.Exact() != exact || (target != "" && record.Target != target) {
			continue
		}
		if !toolchain.IsInstalled(record.Prefix, record.ManifestSHA256, record.ArtifactSHA256) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("multiple installed targets match %s; specify --target", selector)
		}
		match = record
	}
	return match, nil
}
