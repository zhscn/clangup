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

// DeletedReleaseError is returned only for an explicit deletion in the
// component index. A missing object can also indicate a publishing problem.
type DeletedReleaseError struct {
	Component, Exact, Current string
}

func (e *DeletedReleaseError) Error() string {
	return fmt.Sprintf("%s@%s was deleted upstream (current release: %s@%s)", e.Component, e.Exact, e.Component, e.Current)
}

type resolveMode int

const (
	metadataOnly resolveMode = iota
	installMissing
	reinstall
)

func componentTarget(component, target string) string {
	if target != "" {
		return target
	}
	host := platform.HostTarget()
	if component == "musl" {
		return strings.Replace(host, "-linux-gnu", "-linux-musl", 1)
	}
	return host
}

// Floating selectors need a fresh index. Exact releases are immutable, so
// their entries and explicit deletions can be served from the cache.
func indexForSelector(client *toolchain.Client, selector string) (*toolchain.Index, error) {
	name, exact, _ := strings.Cut(selector, "@")
	if name == "" || exact == "" {
		return client.SyncIndex()
	}
	if index, err := toolchain.LoadIndex(); err == nil {
		if _, status := index.Components[name].Lookup(exact); status != toolchain.Unknown {
			return index, nil
		}
	}
	return client.SyncIndex()
}

func resolveComponent(selector, target string, mode resolveMode) (*ResolveResult, error) {
	if mode != reinstall && strings.Contains(selector, "@") {
		result, err := locate(selector, target, mode != metadataOnly)
		if err != nil || result != nil {
			return result, err
		}
	} else if selector != "" {
		if err := toolchain.ValidateSelector(selector, toolchain.KindOf(selector)); err != nil {
			return nil, err
		}
	}
	client := toolchain.NewClient()
	index, err := indexForSelector(client, selector)
	if err != nil {
		return nil, err
	}
	result, err := resolveFromIndex(client, index, selector, target, mode)
	if !errors.Is(err, toolchain.ErrNotFound) {
		return result, err
	}
	// Deletion can race any fetch, including the archive. Retry the whole
	// selection once so the returned identity always matches the installation.
	index, err = client.SyncIndex()
	if err != nil {
		return nil, err
	}
	return resolveFromIndex(client, index, selector, target, mode)
}

func resolveFromIndex(client *toolchain.Client, index *toolchain.Index, selector, target string, mode resolveMode) (*ResolveResult, error) {
	componentName, exact, _ := strings.Cut(selector, "@")
	if componentName == "" {
		componentName = index.DefaultComponent
	}
	component, ok := index.Components[componentName]
	if !ok {
		return nil, fmt.Errorf("component not found: %s", componentName)
	}
	if exact == "" {
		exact = component.Current
	}
	selected, status := component.Lookup(exact)
	switch status {
	case toolchain.Deleted:
		return nil, &DeletedReleaseError{componentName, exact, component.Current}
	case toolchain.Unknown:
		return nil, fmt.Errorf("release not found: %s@%s", componentName, exact)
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
	if release.Schema != "clangup.release/v2" || release.Release.Component != componentName || release.Release.Version != selected.Version || release.Release.Release != selected.Release {
		return nil, fmt.Errorf("release identity mismatch")
	}
	target = componentTarget(componentName, target)
	if !toolchain.Supports(componentName, target) {
		return nil, fmt.Errorf("unsupported %s target %s", componentName, target)
	}
	artifact, m, err := selectArtifact(client, base, &release, target)
	if err != nil {
		return nil, err
	}
	if target == platform.HostTarget() && toolchain.KindOf(componentName) == toolchain.Compiler && !hostMatches(m) {
		return nil, fmt.Errorf("%s@%s is incompatible with this host", componentName, exact)
	}
	record := toolchain.InstallRecord{
		Component: componentName, Version: selected.Version, Release: selected.Release, Target: target,
		ManifestSHA256: artifact.Manifest.SHA256, ArtifactSHA256: artifact.Artifact.SHA256,
		SDK: m.SDK, CPUISA: m.RuntimeRequirements.CPUISA, DriverRequirements: m.DriverRequirements.ExternalComponents, Driver: m.Driver,
	}
	if mode != metadataOnly {
		if err := installComponent(client, base, artifact.Artifact, &record, mode == reinstall); err != nil {
			return nil, err
		}
	}
	return resolveResultFor(selector, &record, status, mode != metadataOnly), nil
}

func selectArtifact(client *toolchain.Client, base string, release *toolchain.Release, target string) (*toolchain.Artifact, *toolchain.Manifest, error) {
	for _, artifact := range release.Artifacts {
		if artifact.Target != target {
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
		if err := toolchain.ValidateManifest(release, &artifact, &manifest); err != nil {
			return nil, nil, err
		}
		return &artifact, &manifest, nil
	}
	return nil, nil, fmt.Errorf("no %s artifact for %s", release.Release.Component, target)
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
