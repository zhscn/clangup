package clangup

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

// Installing a resolved selector, and the result documents both the JSON
// consumer interface and the text output are rendered from.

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
	DriverRequirements []string                `json:"driver_requirements"`
	Driver             toolchain.Driver        `json:"driver"`
	Install            *InstallResult          `json:"install,omitempty"`
}

func (r *ResolveResult) CXXStdlib() string {
	return r.Driver.CXXStdlib.Name
}

type InstallResult struct {
	Schema             string            `json:"schema"`
	Component          string            `json:"component"`
	Version            string            `json:"version"`
	Release            int               `json:"release"`
	Target             string            `json:"target"`
	ManifestSHA256     string            `json:"manifest_sha256"`
	ArtifactSHA256     string            `json:"artifact_sha256"`
	DriverRequirements []string          `json:"driver_requirements"`
	Prefix             string            `json:"prefix"`
	CC                 string            `json:"cc,omitempty"`
	CXX                string            `json:"cxx,omitempty"`
	StdlibModulesJSON  string            `json:"stdlib_modules_json,omitempty"`
	Tools              map[string]string `json:"tools,omitempty"`
	Driver             toolchain.Driver  `json:"driver"`
}

// Ensure resolves selector and installs it if missing, serving already-installed
// exact selectors directly from local state without network access.
func Ensure(selector, target string) (*ResolveResult, error) {
	return consumerResult(selector, "", target, true)
}

// Locate is read-only. Use the cached component head for floating selectors
// and always prefer an intact installation, even after upstream deletion.
// A missing installation returns nil.
func Locate(selector, target string) (*ResolveResult, error) {
	name, exact, _ := strings.Cut(selector, "@")
	index, _ := toolchain.LoadIndex()
	var component toolchain.IndexComponent
	if index != nil {
		if name == "" {
			name = index.DefaultComponent
		}
		component = index.Components[name]
	}
	if exact == "" {
		exact = component.Current
	}
	record, err := installedExact(name+"@"+exact, target)
	if err != nil {
		return nil, err
	}
	if record == nil {
		if _, status := component.Lookup(exact); status == toolchain.Deleted {
			return nil, &DeletedReleaseError{name, exact, component.Current}
		}
		return nil, nil
	}
	result := resolveResultFor(selector, record)
	result.RemoteStatus = index.Status(*record)
	result.Install = installationResult(record)
	return result, nil
}

// resolveResultFor renders the resolve document for an install record.
// A selector that was only resolved and one that is already installed
// describe the same toolchain, so both go through here and cannot
// disagree about what a resolve result contains.
func resolveResultFor(selector string, record *toolchain.InstallRecord) *ResolveResult {
	return &ResolveResult{
		Schema: "clangup.resolve/v2", Selector: selector,
		Component: record.Component, Version: record.Version, Release: record.Release, Target: record.Target,
		ManifestSHA256: record.ManifestSHA256, ArtifactSHA256: record.ArtifactSHA256,
		DriverRequirements: record.DriverRequirements, Driver: record.Driver,
	}
}

type installOptions struct {
	prefix string
	force  bool
}

func installSelector(selector, prefix, target string, force bool) (*InstallResult, error) {
	if prefix == "" && !force {
		record, err := installedExact(selector, target)
		if err != nil {
			return nil, err
		}
		if record != nil {
			if err := ensureFirstDefault(record); err != nil {
				return nil, err
			}
			return installationResult(record), nil
		}
	}
	result, err := resolveRemote(selector, target, &installOptions{prefix, force})
	if err != nil {
		return nil, err
	}
	return result.Install, nil
}

func (selected *selection) install(client *toolchain.Client, opts installOptions) (*InstallResult, error) {
	prefix, force := opts.prefix, opts.force
	if prefix == "" {
		root, err := toolchain.DataRoot()
		if err != nil {
			return nil, err
		}
		prefix = selected.record("").Destination(root)
	}
	prefix, err := filepath.Abs(prefix)
	if err != nil {
		return nil, err
	}
	record := selected.record(prefix)
	if !force && toolchain.IsInstalled(prefix, record.ManifestSHA256, record.ArtifactSHA256) {
		if err := toolchain.RecordInstall(record); err != nil {
			return nil, err
		}
		if err := ensureFirstDefault(&record); err != nil {
			return nil, err
		}
		return installationResult(&record), nil
	}
	archive, err := client.Object(selected.base, selected.artifact.Artifact)
	if err != nil {
		return nil, err
	}
	if err := toolchain.InstallArchive(archive, prefix, force, record.Component, record.Target); err != nil {
		return nil, err
	}
	if err := toolchain.RecordInstall(record); err != nil {
		_ = os.RemoveAll(prefix)
		return nil, err
	}
	if err := ensureFirstDefault(&record); err != nil {
		return nil, err
	}
	return installationResult(&record), nil
}

// installationResult renders the install document for a record: its
// identity plus what is actually present under the prefix — the
// compilers, whichever tools the artifact shipped, and the toolchain
// file if it has one.
func installationResult(record *toolchain.InstallRecord) *InstallResult {
	cc, cxx := toolchain.CompilerPaths(record.Component)
	result := &InstallResult{
		Schema: "clangup.install/v2", Component: record.Component, Version: record.Version,
		Release: record.Release, Target: record.Target, ManifestSHA256: record.ManifestSHA256,
		ArtifactSHA256: record.ArtifactSHA256, DriverRequirements: record.DriverRequirements,
		Prefix: record.Prefix, CC: filepath.Join(record.Prefix, cc),
		CXX: filepath.Join(record.Prefix, cxx), Driver: record.Driver,
		Tools: map[string]string{},
	}
	if toolchain.KindOf(record.Component) != toolchain.Compiler {
		result.CC = ""
		result.CXX = ""
		return result
	}
	tools := installedTools()
	if cc == "bin/gcc" {
		tools = map[string]string{"ar": "gcc-ar", "nm": "gcc-nm", "ranlib": "gcc-ranlib"}
	}
	for name, executable := range tools {
		if path := filepath.Join(record.Prefix, "bin", executable); fileExists(path) {
			result.Tools[name] = path
		}
	}
	if record.Driver.CXXStdlib.Name == "libc++" {
		if path := filepath.Join(toolchain.RuntimeLibDir(record.Prefix, record.Target), "libc++.modules.json"); fileExists(path) {
			result.StdlibModulesJSON = path
		}
	}
	return result
}

func installedTools() map[string]string {
	return map[string]string{
		"ar": "llvm-ar", "nm": "llvm-nm", "ranlib": "llvm-ranlib",
		"clang-format": "clang-format", "clang-tidy": "clang-tidy", "clangd": "clangd",
		"clang-scan-deps": "clang-scan-deps", "llvm-symbolizer": "llvm-symbolizer",
	}
}

// fileExists reports whether path is an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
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
