package clangup

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/tools"
	"github.com/zhscn/clangup/internal/platform"
	"github.com/zhscn/clangup/internal/projectfile"
)

const (
	ProjectFile     = "clangup.yaml"
	ProjectLockFile = projectfile.LockFilename
)

type ProjectConfig struct {
	Version   int                `yaml:"version"`
	Toolchain ToolchainSelectors `yaml:"toolchain,omitempty"`
	Tools     map[string]string  `yaml:"tools,omitempty"`
}

type ToolchainSelectors map[string]string

func (s ToolchainSelectors) keyFor(goos, goarch string) string {
	for _, key := range []string{platform.Name(goos, goarch), platform.OS(goos)} {
		if s[key] != "" {
			return key
		}
	}
	return "default"
}

func (s ToolchainSelectors) SelectorFor(goos, goarch string) string {
	return s[s.keyFor(goos, goarch)]
}

type Project struct {
	Root   string
	Config ProjectConfig
}

func (p *Project) Selector() string {
	if p == nil {
		return ""
	}
	return p.Config.Toolchain.SelectorFor(runtime.GOOS, runtime.GOARCH)
}

type ProjectEnvironment struct {
	Schema    string                         `json:"schema"`
	Root      string                         `json:"root"`
	Platform  string                         `json:"platform"`
	Toolchain *ResolveResult                 `json:"toolchain,omitempty"`
	Tools     map[string]*tools.Installation `json:"tools"`
}

var (
	projectDigest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hostPattern     = regexp.MustCompile(`^(linux|macos)(-(x86_64|aarch64))?$`)
	selectorPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*(@[0-9]+(\.[0-9]+)*-[1-9][0-9]*)?$`)
	projectEnsure   = Ensure
	projectLocate   = Locate
)

func ParseProjectConfig(data []byte) (ProjectConfig, error) {
	var cfg ProjectConfig
	if err := projectfile.Decode(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Version != 1 {
		return cfg, fmt.Errorf("version must be 1")
	}
	for key, sel := range cfg.Toolchain {
		if key != "default" && !hostPattern.MatchString(key) {
			return cfg, fmt.Errorf("toolchain.%s: unsupported platform", key)
		}
		if !selectorPattern.MatchString(sel) || sel == "latest" {
			return cfg, fmt.Errorf("toolchain.%s: invalid selector %q", key, sel)
		}
	}
	for name, version := range cfg.Tools {
		if err := tools.Validate(name, version); err != nil {
			return cfg, fmt.Errorf("tools.%s: %w", name, err)
		}
	}
	return cfg, nil
}

// LoadProject reads the manifest next to cmk.lock. A missing manifest
// lets cmk use the system compiler and tools.
func LoadProject(root string) (*Project, error) {
	path := filepath.Join(root, ProjectFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cfg, err := ParseProjectConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &Project{Root: root, Config: cfg}, nil
}

func currentProject() (*Project, error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	for {
		p, err := LoadProject(root)
		if err != nil || p != nil {
			return p, err
		}
		if _, err := os.Stat(filepath.Join(root, "cmk.yaml")); err == nil || root == filepath.Dir(root) {
			return nil, fmt.Errorf("no %s found for this project", ProjectFile)
		}
		root = filepath.Dir(root)
	}
}

type SyncOptions struct {
	Locked  bool
	Offline bool
	// Inspect is read-only and tolerates missing installations for diagnostics.
	Inspect bool
	// CMakeOnly limits a direct cmk invocation to the compiler, CMake and Ninja.
	CMakeOnly bool
	Update    bool
	Names     []string
}

func (o SyncOptions) selects(name string) bool {
	if o.CMakeOnly && name != "toolchain" && name != "cmake" && name != "ninja" {
		return false
	}
	return len(o.Names) == 0 || slices.Contains(o.Names, name)
}

func stalePin(name string) error {
	return fmt.Errorf("--locked: %s does not match %s in %s for %s, run clangup sync", ProjectLockFile, name, ProjectFile, platform.Host())
}

func matchesSelector(selector string, pin *projectfile.ToolchainPin) bool {
	return pin != nil && selector != "" && pin.Target == platform.HostTarget() &&
		(selector == pin.Selector || strings.HasPrefix(pin.Selector, selector+"@")) &&
		strings.Contains(pin.Selector, "@") && selectorPattern.MatchString(pin.Selector)
}

func (p *Project) checkLocked(lk *projectfile.Lock, o SyncOptions) error {
	host := platform.Host()
	if o.selects("toolchain") {
		sel, pin := p.Selector(), lk.Toolchains[host]
		if (sel != "" || pin != nil) && (!matchesSelector(sel, pin) || !projectDigest.MatchString(pin.ArtifactSHA256) || !projectDigest.MatchString(pin.ManifestSHA256)) {
			return stalePin("toolchain")
		}
	}
	for name, version := range p.Config.Tools {
		pin := lk.Tools[name][host]
		if o.selects(name) && (pin == nil || !pin.Matches(version)) {
			return stalePin(name)
		}
	}
	for name, byHost := range lk.Tools {
		if o.selects(name) && byHost[host] != nil && p.Config.Tools[name] == "" {
			return stalePin(name)
		}
	}
	return nil
}

// Sync resolves one host under a project lock. The lockfile is published only
// after every selected installation and all identity checks have succeeded.
func (p *Project) Sync(o SyncOptions) (*ProjectEnvironment, error) {
	for _, name := range o.Names {
		if name == "toolchain" && p.Selector() != "" {
			continue
		}
		if p.Config.Tools[name] == "" {
			return nil, fmt.Errorf("%s is not declared in %s", name, ProjectFile)
		}
	}
	if o.Update && (o.Offline || o.Locked || o.Inspect) {
		return nil, fmt.Errorf("updating requires writable online resolution")
	}
	writeLocal := !o.CMakeOnly && len(o.Names) == 0
	if !o.Inspect && (!o.Locked || writeLocal) {
		guard, err := projectfile.AcquireWriter(p.Root)
		if err != nil {
			return nil, err
		}
		defer guard.Close()
	}
	lk, err := projectfile.LoadLock(p.Root)
	if err != nil {
		return nil, err
	}
	if o.Locked {
		if err := p.checkLocked(lk, o); err != nil {
			return nil, err
		}
	}
	host := platform.Host()
	env := &ProjectEnvironment{Schema: "clangup.environment/v1", Root: p.Root, Platform: host, Tools: map[string]*tools.Installation{}}
	upgrade := ""
	if o.selects("toolchain") {
		upgrade, err = p.syncToolchain(lk, env, o)
		if err != nil {
			return nil, err
		}
	}
	for name, byHost := range lk.Tools {
		if o.selects(name) && p.Config.Tools[name] == "" {
			delete(byHost, host)
			if len(byHost) == 0 {
				delete(lk.Tools, name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Config.Tools)) {
		if !o.selects(name) {
			continue
		}
		version := p.Config.Tools[name]
		if lk.Tools[name] == nil {
			lk.Tools[name] = map[string]*tools.Pin{}
		}
		installed, err := syncTool(name, version, lk.Tools[name][host], o)
		if err != nil {
			return nil, err
		}
		if installed == nil {
			continue
		}
		lk.Tools[name][host] = &installed.Pin
		env.Tools[name] = installed
	}
	if o.Inspect {
		return env, nil
	}
	if upgrade != "" {
		if err := saveToolchainUpgrade(p, lk, upgrade); err != nil {
			return nil, err
		}
		p.Config.Toolchain[p.Config.Toolchain.keyFor(runtime.GOOS, runtime.GOARCH)] = upgrade
	} else if !o.Locked {
		if err := projectfile.SaveLock(p.Root, lk); err != nil {
			return nil, err
		}
	}
	if writeLocal {
		if err := env.writeLocal(); err != nil {
			return nil, err
		}
	}
	return env, nil
}

func (p *Project) syncToolchain(lk *projectfile.Lock, env *ProjectEnvironment, o SyncOptions) (string, error) {
	host := env.Platform
	sel := p.Selector()
	if sel == "" {
		delete(lk.Toolchains, host)
		return "", nil
	}
	request := sel
	pin := lk.Toolchains[host]
	pinned := matchesSelector(sel, pin) && !o.Update
	if pinned {
		request = pin.Selector
	}
	if o.Update && slices.Contains(o.Names, "toolchain") {
		request, _, _ = strings.Cut(sel, "@")
	}
	lookup := projectEnsure
	if o.Inspect || o.Offline {
		lookup = projectLocate
	}
	tc, err := lookup(request, platform.HostTarget())
	if err != nil {
		var deleted *DeletedReleaseError
		if errors.As(err, &deleted) {
			return "", fmt.Errorf("%w. Run `clangup update --project toolchain` to upgrade", err)
		}
		return "", err
	}

	if tc == nil || tc.Install == nil {
		if o.Inspect && !o.Offline {
			return "", nil
		}
		return "", fmt.Errorf("toolchain %s is not installed", request)
	}
	next := projectfile.ToolchainPin{
		Selector:       fmt.Sprintf("%s@%s-%d", tc.Channel, tc.Version, tc.Release),
		Target:         tc.Target,
		ManifestSHA256: tc.ManifestSHA256,
		ArtifactSHA256: tc.ArtifactSHA256,
	}
	if !projectDigest.MatchString(next.ArtifactSHA256) || !projectDigest.MatchString(next.ManifestSHA256) {
		return "", fmt.Errorf("missing or invalid digests for %s", request)
	}
	if !matchesSelector(request, &next) {
		return "", fmt.Errorf("unexpected toolchain %s for %s", next.Selector, request)
	}
	if pinned && *pin != next {
		return "", fmt.Errorf("toolchain %s identity differs from %s", request, ProjectLockFile)
	}
	env.Toolchain = tc
	lk.Toolchains[host] = &next
	if request != sel && o.Update && next.Selector != sel {
		return next.Selector, nil
	}
	return "", nil
}

func syncTool(name, version string, pin *tools.Pin, o SyncOptions) (*tools.Installation, error) {
	var err error
	if pin != nil && pin.Version == version && !pin.Matches(version) && !o.Update {
		return nil, fmt.Errorf("invalid %s pin in %s", name, ProjectLockFile)
	}
	if pin != nil && pin.Version != version {
		pin = nil
	}
	if o.Update {
		fresh, err := tools.Resolve(name, version)
		if err != nil {
			return nil, err
		}
		pin = &fresh
	}
	var installed *tools.Installation
	if o.Inspect || o.Offline {
		installed, err = tools.Locate(name, version)
	} else {
		installed, err = tools.Ensure(name, version, pin)
	}
	if err != nil {
		return nil, err
	}
	if installed == nil {
		if o.Inspect && !o.Offline {
			return nil, nil
		}
		return nil, fmt.Errorf("%s@%s is not installed", name, version)
	}
	if pin != nil {
		if installed.SHA256 != pin.SHA256 {
			return nil, fmt.Errorf("%s@%s differs from %s", name, version, ProjectLockFile)
		}
		installed.Pin = *pin
	}
	if !o.Inspect && !installed.Matches(version) {
		return nil, fmt.Errorf("%s@%s needs publisher metadata, run clangup sync online", name, version)
	}

	return installed, nil
}
