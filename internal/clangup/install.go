package clangup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

type ResolveResult struct {
	Schema             string                  `json:"schema"`
	RemoteStatus       toolchain.ReleaseStatus `json:"remote_status,omitempty"`
	Selector           string                  `json:"selector"`
	Component          string                  `json:"component"`
	Version            string                  `json:"version"`
	Release            int                     `json:"release"`
	Target             string                  `json:"target"`
	ManifestSHA256     string                  `json:"manifest_sha256"`
	ArtifactSHA256     string                  `json:"artifact_sha256"`
	SDK                *toolchain.SDKContract  `json:"sdk,omitempty"`
	DriverRequirements []string                `json:"driver_requirements"`
	Driver             toolchain.Driver        `json:"driver"`
	Install            *InstallResult          `json:"install,omitempty"`
}

type InstallResult struct {
	Schema             string                 `json:"schema"`
	Component          string                 `json:"component"`
	Version            string                 `json:"version"`
	Release            int                    `json:"release"`
	Target             string                 `json:"target"`
	ManifestSHA256     string                 `json:"manifest_sha256"`
	ArtifactSHA256     string                 `json:"artifact_sha256"`
	SDK                *toolchain.SDKContract `json:"sdk,omitempty"`
	DriverRequirements []string               `json:"driver_requirements"`
	Prefix             string                 `json:"prefix"`
	CC                 string                 `json:"cc,omitempty"`
	CXX                string                 `json:"cxx,omitempty"`
	Tools              map[string]string      `json:"tools,omitempty"`
	Driver             toolchain.Driver       `json:"driver"`
}

// Ensure resolves selector and installs it if missing, serving already-installed
// exact selectors directly from local state without network access.
func Ensure(selector, target string) (*ResolveResult, error) {
	return resolveComponent(selector, target, installMissing)
}

// Locate is read-only. Use the cached component head for floating selectors
// and always prefer an intact installation, even after upstream deletion.
// A missing installation returns nil.
func Locate(selector, target string) (*ResolveResult, error) {
	return locate(selector, target, true)
}

func locate(selector, target string, withInstall bool) (*ResolveResult, error) {
	if err := toolchain.ValidateSelector(selector, toolchain.KindOf(selector)); err != nil {
		return nil, err
	}
	name, exact, _ := strings.Cut(selector, "@")
	index, _ := toolchain.LoadIndex()
	var component toolchain.IndexComponent
	if index != nil {
		component = index.Components[name]
		if exact == "" {
			exact = component.Current
		}
	}
	if exact == "" {
		return nil, nil
	}
	target = componentTarget(name, target)
	if !toolchain.Supports(name, target) {
		return nil, fmt.Errorf("unsupported %s target %s", name, target)
	}
	root, err := toolchain.DataRoot()
	if err != nil {
		return nil, err
	}
	record, err := toolchain.Installed(toolchain.Destination(root, name, exact, target))
	if err != nil {
		return nil, err
	}
	if record == nil {
		if _, status := component.Lookup(exact); status == toolchain.Deleted {
			return nil, &DeletedReleaseError{name, exact, component.Current}
		}
		return nil, nil
	}
	if record.Component != name || record.Exact() != exact || record.Target != target {
		return nil, fmt.Errorf("installation identity mismatch for %s on %s", selector, target)
	}
	return resolveResultFor(selector, record, index.Status(*record), withInstall), nil
}

func resolveResultFor(selector string, record *toolchain.InstallRecord, status toolchain.ReleaseStatus, installed bool) *ResolveResult {
	result := &ResolveResult{
		Schema: "clangup.resolve/v2", Selector: selector, RemoteStatus: status,
		Component: record.Component, Version: record.Version, Release: record.Release, Target: record.Target,
		ManifestSHA256: record.ManifestSHA256, ArtifactSHA256: record.ArtifactSHA256,
		SDK: record.SDK, DriverRequirements: record.DriverRequirements, Driver: record.Driver,
	}
	if installed {
		result.Install = installationResult(record)
	}
	return result
}

func reusableInstall(record *toolchain.InstallRecord, force bool) (bool, error) {
	if force {
		return false, nil
	}
	installed, err := toolchain.Installed(record.Prefix)
	if err != nil || installed == nil {
		return false, err
	}
	if installed.ID() != record.ID() || installed.ManifestSHA256 != record.ManifestSHA256 || installed.ArtifactSHA256 != record.ArtifactSHA256 {
		return false, fmt.Errorf("installed %s differs from the published release", record.ID())
	}
	return true, nil
}

func installComponent(client *toolchain.Client, base string, object toolchain.Object, record *toolchain.InstallRecord, force bool) error {
	root, err := toolchain.DataRoot()
	if err != nil {
		return err
	}
	record.Prefix = toolchain.Destination(root, record.Component, record.Exact(), record.Target)
	if ok, err := reusableInstall(record, force); ok || err != nil {
		return err
	}
	archive, err := client.Object(base, object)
	if err != nil {
		return err
	}
	// Another process may have published this release during the download.
	lock, err := lockInstallState()
	if err != nil {
		return err
	}
	defer lock.Close()
	if ok, err := reusableInstall(record, force); ok || err != nil {
		return err
	}
	if err := toolchain.InstallArchive(archive, record.Prefix, force, record.Component, record.Target); err != nil {
		return err
	}
	if err := toolchain.RecordInstall(*record); err != nil {
		_ = os.RemoveAll(record.Prefix)
		return err
	}
	return ensureFirstDefault(record)
}

func installationResult(record *toolchain.InstallRecord) *InstallResult {
	result := &InstallResult{
		Schema: "clangup.install/v2", Component: record.Component, Version: record.Version,
		Release: record.Release, Target: record.Target, ManifestSHA256: record.ManifestSHA256,
		ArtifactSHA256: record.ArtifactSHA256, SDK: record.SDK, DriverRequirements: record.DriverRequirements,
		Prefix: record.Prefix, Driver: record.Driver,
	}
	if toolchain.KindOf(record.Component) != toolchain.Compiler {
		return result
	}
	cc, cxx := toolchain.CompilerPaths(record.Component)
	result.CC, result.CXX = filepath.Join(record.Prefix, cc), filepath.Join(record.Prefix, cxx)
	result.Tools = make(map[string]string)
	for name, executable := range installedTools(record.Component) {
		path := filepath.Join(record.Prefix, "bin", executable)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			result.Tools[name] = path
		}
	}
	return result
}

func installedTools(component string) map[string]string {
	if component == "gcc" {
		return map[string]string{"ar": "gcc-ar", "nm": "gcc-nm", "ranlib": "gcc-ranlib"}
	}
	return map[string]string{
		"ar": "llvm-ar", "nm": "llvm-nm", "ranlib": "llvm-ranlib",
		"clang-format": "clang-format", "clang-tidy": "clang-tidy", "clangd": "clangd",
		"clang-scan-deps": "clang-scan-deps", "llvm-symbolizer": "llvm-symbolizer",
	}
}

func ensureFirstDefault(r *toolchain.InstallRecord) error {
	if toolchain.KindOf(r.Component) != toolchain.Compiler || r.Target != platform.HostTarget() {
		return nil
	}
	prefix := r.Prefix
	state, err := toolchain.LoadDefault()
	if err != nil {
		return err
	}
	if state.Prefix == "" {
		return toolchain.SetDefault(prefix)
	}
	return nil
}
