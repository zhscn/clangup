package clangup

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
)

// Installing a resolved selector, and the result documents both the JSON
// consumer interface and the text output are rendered from.

type ResolveResult struct {
	Schema             string                  `json:"schema"`
	RemoteStatus       toolchain.ReleaseStatus `json:"remote_status,omitempty"`
	Selector           string                  `json:"selector"`
	Channel            string                  `json:"channel"`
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
	BuildInputs        *BuildInputs      `json:"build_inputs,omitempty"`
	Schema             string            `json:"schema"`
	Channel            string            `json:"channel"`
	Version            string            `json:"version"`
	Release            int               `json:"release"`
	Target             string            `json:"target"`
	ManifestSHA256     string            `json:"manifest_sha256"`
	ArtifactSHA256     string            `json:"artifact_sha256"`
	DriverRequirements []string          `json:"driver_requirements"`
	Prefix             string            `json:"prefix"`
	CC                 string            `json:"cc"`
	CXX                string            `json:"cxx"`
	ToolchainFile      string            `json:"toolchain_file,omitempty"`
	StdlibModulesJSON  string            `json:"stdlib_modules_json,omitempty"`
	Tools              map[string]string `json:"tools,omitempty"`
	Driver             toolchain.Driver  `json:"driver"`
}

// Ensure resolves selector and installs it if missing, serving already-installed
// exact selectors directly from local state without network access.
func Ensure(selector, target string) (*ResolveResult, error) {
	return consumerResult(selector, "", target, true)
}

// Locate is read-only. Use the cached channel head for floating selectors
// and always prefer an intact installation, even after upstream deletion.
// A missing installation returns nil.
func Locate(selector, target string) (*ResolveResult, error) {
	name, exact, _ := strings.Cut(selector, "@")
	index, _ := toolchain.LoadIndex()
	var channel toolchain.IndexChannel
	if index != nil {
		if name == "" {
			name = index.DefaultChannel
		}
		channel = index.Channels[name]
	}
	if exact == "" {
		exact = channel.Current
	}
	record, err := installedExact(name+"@"+exact, target)
	if err != nil {
		return nil, err
	}
	if record == nil {
		if _, status := channel.Lookup(exact); status == toolchain.Deleted {
			return nil, &DeletedReleaseError{name, exact, channel.Current}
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
		Schema: "clangup.resolve/v1", Selector: selector,
		Channel: record.Channel, Version: record.Version, Release: record.Release, Target: record.Target,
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
			if err := ensureFirstDefault(record.Prefix); err != nil {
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
		prefix = filepath.Join(root, "toolchains", selected.channel, selected.exact, selected.artifact.Target)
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
		if err := ensureFirstDefault(prefix); err != nil {
			return nil, err
		}
		return installationResult(&record), nil
	}
	archive, err := client.Object(selected.base, selected.artifact.Artifact)
	if err != nil {
		return nil, err
	}
	if err := toolchain.InstallArchive(archive, prefix, force, record.Channel); err != nil {
		return nil, err
	}
	if err := toolchain.RecordInstall(record); err != nil {
		_ = os.RemoveAll(prefix)
		return nil, err
	}
	if err := ensureFirstDefault(prefix); err != nil {
		return nil, err
	}
	return installationResult(&record), nil
}

// installationResult renders the install document for a record: its
// identity plus what is actually present under the prefix — the
// compilers, whichever tools the artifact shipped, and the toolchain
// file if it has one.
func installationResult(record *toolchain.InstallRecord) *InstallResult {
	cc, cxx := toolchain.CompilerPaths(record.Channel)
	result := &InstallResult{
		Schema: "clangup.install/v1", Channel: record.Channel, Version: record.Version,
		Release: record.Release, Target: record.Target, ManifestSHA256: record.ManifestSHA256,
		ArtifactSHA256: record.ArtifactSHA256, DriverRequirements: record.DriverRequirements,
		Prefix: record.Prefix, CC: filepath.Join(record.Prefix, cc),
		CXX: filepath.Join(record.Prefix, cxx), Driver: record.Driver,
		Tools: map[string]string{},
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
	if path := filepath.Join(record.Prefix, "toolchain.cmake"); fileExists(path) {
		result.ToolchainFile = path
	}
	if cc != "bin/gcc" {
		inputs := buildInputs(record.Prefix, record.Target, record.Version, record.ArtifactSHA256)
		result.BuildInputs = &inputs
	}
	if record.Driver.CXXStdlib.Name == "libc++" {
		if path := filepath.Join(record.Prefix, "lib", "libc++.modules.json"); fileExists(path) {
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

func ensureFirstDefault(prefix string) error {
	state, err := toolchain.LoadDefault()
	if err != nil {
		return err
	}
	if state.Prefix == "" {
		return toolchain.SetDefault(prefix)
	}
	return nil
}
