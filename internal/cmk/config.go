package cmk

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/clangup/tools"
	"github.com/zhscn/clangup/internal/platform"
)

const configFileName = "cmk.yaml"
const userConfigFileName = "cmk.user.yaml"

// Config is the cmk.yaml schema. CMake presets identify configure/build
// trees; configurations identify build-time configurations within a
// multi-config tree.
type Config struct {
	Version   int                          `yaml:"version"`
	Toolchain ToolchainCfg                 `yaml:"toolchain"`
	Deps      map[string]*DepCfg           `yaml:"dependencies"`
	Rust      map[string]*RustCrateCfg     `yaml:"rust"`
	Configure ConfigureCfg                 `yaml:"cmake"`
	Install   InstallCfg                   `yaml:"install"`
	Env       map[string]string            `yaml:"env"`
	TargetEnv map[string]map[string]string `yaml:"target-env"`
	Lint      LintCfg                      `yaml:"lint"`
}

// ToolchainCfg maps platform names to clangup selectors. Exact
// OS-architecture keys override OS keys, then default is used.
type ToolchainCfg map[string]compilerSpec
type compilerSpec clangup.Config

func (s *compilerSpec) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		return node.Decode(&s.Compiler)
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expected compiler selector or toolchain configuration")
	}
	for i := 0; i < len(node.Content); i += 2 {
		switch node.Content[i].Value {
		case "compiler", "target", "runtime", "sysroot", "linkage":
		default:
			return fmt.Errorf("unknown toolchain field %q", node.Content[i].Value)
		}
	}
	return node.Decode((*clangup.Config)(s))
}

func (cfg ToolchainCfg) selectorFor(goos, goarch string) string {
	return cfg[cfg.keyFor(goos, goarch)].Compiler
}

func (cfg ToolchainCfg) keyFor(goos, goarch string) string {
	if key := hostPlatform(goos, goarch); cfg[key].Compiler != "" {
		return key
	}
	if key := platform.OS(goos); cfg[key].Compiler != "" {
		return key
	}
	return "default"
}

type SourceCfg struct {
	URL    string `yaml:"url,omitempty"`
	SHA256 string `yaml:"sha256,omitempty"`
	Git    string `yaml:"git,omitempty"`
	Ref    string `yaml:"ref,omitempty"`
}

type DepCfg struct {
	Script      string            `yaml:"script"`
	Needs       []string          `yaml:"needs,omitempty"`
	CMakeName   string            `yaml:"cmake-name,omitempty"`
	Source      *SourceCfg        `yaml:"source,omitempty"`
	Env         map[string]string `yaml:"env,omitempty"`
	Patches     []string          `yaml:"patches,omitempty"`
	ExtraInputs []string          `yaml:"extra-inputs,omitempty"`
}

type PresetCfg struct {
	Name      string         `yaml:"-"`
	BuildDir  string         `yaml:"build-dir"`
	Inherits  string         `yaml:"inherits"`
	Variables map[string]any `yaml:"variables"`
}

type ConfigureCfg struct {
	Version              string                `yaml:"version"`
	Ninja                string                `yaml:"ninja"`
	Generator            string                `yaml:"generator"`
	DefaultPreset        string                `yaml:"default-preset"`
	DefaultConfiguration string                `yaml:"default-configuration"`
	CompileCommands      string                `yaml:"compile-commands"`
	UserPresets          *bool                 `yaml:"user-presets"`
	CompilerLauncher     string                `yaml:"launcher"`
	Variables            map[string]any        `yaml:"variables"`
	Presets              map[string]*PresetCfg `yaml:"presets"`
	Configurations       []*ConfigurationCfg   `yaml:"configurations"`
	configurationByName  map[string]*ConfigurationCfg
}

func (c ConfigureCfg) emitUserPresets() bool {
	return c.UserPresets == nil || *c.UserPresets
}

// ConfigurationCfg sets the compile and link flags for one multi-config
// configuration. The flags are injected as CMAKE_<LANG>_FLAGS_<CONFIG> /
// CMAKE_<KIND>_LINKER_FLAGS_<CONFIG> cache variables at configure time. On a
// custom configuration (Asan) these define the whole flag set; on a standard
// configuration (Debug/Release/…) they replace CMake's initialized defaults.
type ConfigurationCfg struct {
	Name    string   `yaml:"name"`
	Compile []string `yaml:"compile"`
	C       []string `yaml:"c"`
	CXX     []string `yaml:"cxx"`
	Link    []string `yaml:"link"`
}

type InstallCfg struct {
	Prefix    string `yaml:"prefix"`
	Component string `yaml:"component"`
	Strip     bool   `yaml:"strip"`
}

type LintCfg struct {
	Ignore []string `yaml:"ignore"`
}

var depNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var presetNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
var cmakeCacheNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var toolchainPlatformRe = regexp.MustCompile(`^(linux|macos)-(x86_64|aarch64)$`)
var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping != nil && mapping.Kind == yaml.MappingNode {
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				return mapping.Content[i+1]
			}
		}
	}
	return nil
}

func loadConfig(root string) (*Config, bool, error) {
	cfg := &Config{
		Toolchain: ToolchainCfg{},
		Deps:      map[string]*DepCfg{},
		Rust:      map[string]*RustCrateCfg{},
		Env:       map[string]string{},
		TargetEnv: map[string]map[string]string{},
	}
	path := filepath.Join(root, configFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, false, nil
		}
		return nil, false, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.Version != 1 {
		return nil, false, fmt.Errorf("%s: version must be 1", path)
	}
	if err := normalizeConfig(cfg); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	if err := validateConfig(cfg, root); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	if err := loadUserEnv(filepath.Join(root, userConfigFileName), cfg.Env); err != nil {
		return nil, false, fmt.Errorf("%s: %w", userConfigFileName, err)
	}
	return cfg, true, nil
}

func loadUserEnv(path string, env map[string]string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var user struct {
		Env map[string]string `yaml:"env"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&user); err != nil && err != io.EOF {
		return err
	}
	maps.Copy(env, user.Env)
	return nil
}

func normalizeConfig(cfg *Config) error {
	if cfg.Toolchain == nil {
		cfg.Toolchain = ToolchainCfg{}
	}
	if cfg.Deps == nil {
		cfg.Deps = map[string]*DepCfg{}
	}
	if cfg.Rust == nil {
		cfg.Rust = map[string]*RustCrateCfg{}
	}
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	if cfg.TargetEnv == nil {
		cfg.TargetEnv = map[string]map[string]string{}
	}

	if cfg.Configure.Presets == nil {
		cfg.Configure.Presets = map[string]*PresetCfg{}
	}
	if len(cfg.Configure.Presets) == 0 {
		cfg.Configure.Presets["default"] = &PresetCfg{BuildDir: "build"}
	}
	for name, preset := range cfg.Configure.Presets {
		if preset == nil {
			preset = &PresetCfg{}
			cfg.Configure.Presets[name] = preset
		}
		preset.Name = name
	}
	if err := resolvePresetInheritance(cfg); err != nil {
		return err
	}
	if cfg.Configure.Generator == "" {
		cfg.Configure.Generator = defaultGenerator
	}
	if cfg.Configure.DefaultPreset == "" {
		if cfg.Configure.Presets["default"] != nil {
			cfg.Configure.DefaultPreset = "default"
		} else if len(cfg.Configure.Presets) == 1 {
			for name := range cfg.Configure.Presets {
				cfg.Configure.DefaultPreset = name
			}
		}
	}
	if isMultiConfig(cfg) && len(cfg.Configure.Configurations) == 0 {
		for _, name := range defaultConfigurations {
			cfg.Configure.Configurations = append(cfg.Configure.Configurations, &ConfigurationCfg{Name: name})
		}
	}
	cfg.Configure.configurationByName = map[string]*ConfigurationCfg{}
	for _, configuration := range cfg.Configure.Configurations {
		if configuration != nil {
			cfg.Configure.configurationByName[configuration.Name] = configuration
		}
	}
	if isMultiConfig(cfg) && cfg.Configure.DefaultConfiguration == "" && len(cfg.Configure.Configurations) > 0 {
		cfg.Configure.DefaultConfiguration = cfg.Configure.Configurations[0].Name
	}
	return nil
}

func resolvePresetInheritance(cfg *Config) error {
	raw := cfg.Configure.Presets
	resolved := make(map[string]*PresetCfg, len(raw))
	visiting := map[string]bool{}
	var resolve func(string) (*PresetCfg, error)
	resolve = func(name string) (*PresetCfg, error) {
		if preset := resolved[name]; preset != nil {
			return preset, nil
		}
		preset := raw[name]
		if preset == nil {
			return nil, fmt.Errorf("cmake preset %q does not exist", name)
		}
		if visiting[name] {
			return nil, fmt.Errorf("cmake preset inheritance contains a cycle at %q", name)
		}
		visiting[name] = true
		merged := *preset
		if preset.Inherits != "" {
			if raw[preset.Inherits] == nil {
				return nil, fmt.Errorf("cmake preset %q inherits unknown preset %q", name, preset.Inherits)
			}
			parent, err := resolve(preset.Inherits)
			if err != nil {
				return nil, err
			}
			merged.Variables = make(map[string]any, len(parent.Variables)+len(preset.Variables))
			maps.Copy(merged.Variables, parent.Variables)
			maps.Copy(merged.Variables, preset.Variables)
		}
		if merged.BuildDir == "" {
			merged.BuildDir = filepath.Join("build", name)
		}
		delete(visiting, name)
		resolved[name] = &merged
		return &merged, nil
	}
	for name := range raw {
		if _, err := resolve(name); err != nil {
			return err
		}
	}
	cfg.Configure.Presets = resolved
	return nil
}

func validateConfig(cfg *Config, root string) error {
	for platform, selector := range cfg.Toolchain {
		if platform != "default" && platform != "linux" && platform != "macos" && !toolchainPlatformRe.MatchString(platform) {
			return fmt.Errorf("toolchain.%s: unsupported platform", platform)
		}
		if err := toolchain.ValidateSelector(selector.Compiler, toolchain.Compiler); err != nil {
			return fmt.Errorf("toolchain.%s: %w", platform, err)
		}
	}
	if key := cfg.Toolchain.keyFor(runtime.GOOS, runtime.GOARCH); cfg.Toolchain[key].Compiler != "" {
		if _, err := clangup.Config(cfg.Toolchain[key]).Normalize(hostTarget()); err != nil {
			return fmt.Errorf("toolchain.%s: %w", key, err)
		}
	}
	if cfg.Configure.Version != "" && tools.Validate("cmake", cfg.Configure.Version) != nil {
		return fmt.Errorf("cmake.version: invalid version %q (expected a version like 4.5.2 or 4.5.2-clangup.1)", cfg.Configure.Version)
	}
	if cfg.Configure.Ninja != "" && tools.Validate("ninja", cfg.Configure.Ninja) != nil {
		return fmt.Errorf("cmake.ninja: invalid version %q (expected dotted numbers like 1.13.2)", cfg.Configure.Ninja)
	}
	if err := validateDeps(cfg); err != nil {
		return err
	}
	if err := validateRust(cfg); err != nil {
		return err
	}
	if err := cfg.validateVariables("cmake.variables", cfg.Configure.Variables); err != nil {
		return err
	}
	seenBuilds := map[string]string{}
	for name, preset := range cfg.Configure.Presets {
		if !presetNameRe.MatchString(name) {
			return fmt.Errorf("cmake.presets.%s: invalid preset name", name)
		}
		if err := cfg.validateVariables("cmake.presets."+name+".variables", preset.Variables); err != nil {
			return err
		}
		build := expandVars(preset.BuildDir, map[string]string{"PROJECT_ROOT": root})
		if !filepath.IsAbs(build) {
			build = filepath.Join(root, build)
		}
		build = filepath.Clean(build)
		if previous := seenBuilds[build]; previous != "" {
			return fmt.Errorf("cmake presets %q and %q use the same build directory %q", previous, name, build)
		}
		seenBuilds[build] = name
	}
	if cfg.Configure.DefaultPreset == "" {
		return fmt.Errorf("cmake.default-preset is required when multiple presets are defined")
	}
	if cfg.Configure.Presets[cfg.Configure.DefaultPreset] == nil {
		return fmt.Errorf("cmake.default-preset %q does not name a preset", cfg.Configure.DefaultPreset)
	}
	if isMultiConfig(cfg) {
		if err := validateConfigurations(cfg); err != nil {
			return err
		}
	} else {
		if len(cfg.Configure.Configurations) > 0 || cfg.Configure.DefaultConfiguration != "" {
			return fmt.Errorf("cmake configurations and default-configuration require a multi-config generator")
		}
		if selection := cfg.Configure.CompileCommands; selection != "" && selection != "none" && selection != "default" {
			return fmt.Errorf("cmake.compile-commands must be default or none with a single-config generator")
		}
	}
	return nil
}

func validateDeps(cfg *Config) error {
	for name, dep := range cfg.Deps {
		if !depNameRe.MatchString(name) {
			return fmt.Errorf("dependencies.%s: invalid dependency name", name)
		}
		if dep == nil || dep.Script == "" {
			return fmt.Errorf("dependencies.%s: missing script", name)
		}
		if dep.Source != nil {
			urlSet, gitSet := dep.Source.URL != "", dep.Source.Git != ""
			if urlSet == gitSet {
				return fmt.Errorf("dependencies.%s.source: set exactly one of url or git", name)
			}
			if urlSet && dep.Source.SHA256 != "" && !sha256Re.MatchString(dep.Source.SHA256) {
				return fmt.Errorf("dependencies.%s.source: sha256 must be a 64-hex digest", name)
			}
			if gitSet && dep.Source.Ref == "" {
				return fmt.Errorf("dependencies.%s.source: git requires ref", name)
			}
		}
		if len(dep.Patches) > 0 && dep.Source == nil {
			return fmt.Errorf("dependencies.%s: patches require a source", name)
		}
		for _, need := range dep.Needs {
			if cfg.Deps[need] == nil {
				return fmt.Errorf("dependencies.%s: needs unknown dependency %q", name, need)
			}
		}
	}
	return nil
}

func validateConfigurations(cfg *Config) error {
	known := map[string]bool{}
	folded := map[string]string{}
	for i, configuration := range cfg.Configure.Configurations {
		if configuration == nil || !configNameRe.MatchString(configuration.Name) {
			return fmt.Errorf("cmake.configurations[%d]: invalid configuration name", i)
		}
		key := strings.ToLower(configuration.Name)
		if previous := folded[key]; previous != "" {
			return fmt.Errorf("cmake configurations %q and %q differ only by case", previous, configuration.Name)
		}
		folded[key] = configuration.Name
		known[configuration.Name] = true
	}
	if !known[cfg.Configure.DefaultConfiguration] {
		return fmt.Errorf("cmake.default-configuration %q is not configured", cfg.Configure.DefaultConfiguration)
	}
	if selection := cfg.Configure.CompileCommands; selection != "" && selection != "none" && selection != "default" && !known[selection] {
		return fmt.Errorf("cmake.compile-commands %q is not configured", selection)
	}
	return nil
}

func (cfg *Config) validateVariables(path string, variables map[string]any) error {
	for name, value := range variables {
		if !cmakeCacheNameRe.MatchString(name) {
			return fmt.Errorf("%s.%s: invalid CMake cache variable", path, name)
		}
		if _, err := cacheValueString(value); err != nil {
			return fmt.Errorf("%s.%s: %w", path, name, err)
		}
		if name == "CMAKE_BUILD_TYPE" && isMultiConfig(cfg) {
			return fmt.Errorf("%s.CMAKE_BUILD_TYPE requires a single-config generator such as Ninja", path)
		}
		if cmkOwnedCacheVariables[name] {
			return fmt.Errorf("%s.%s is managed by cmk", path, name)
		}
	}
	return nil
}

var cmkOwnedCacheVariables = map[string]bool{
	"CMAKE_CONFIGURATION_TYPES":     true,
	"CMAKE_DEFAULT_BUILD_TYPE":      true,
	"CMAKE_EXPORT_COMPILE_COMMANDS": true,
	"CMAKE_PROJECT_INCLUDE":         true,
	"CMAKE_SUPPRESS_REGENERATION":   true,
	"CMAKE_C_COMPILER_LAUNCHER":     true,
	"CMAKE_CXX_COMPILER_LAUNCHER":   true,
}

func validateCMakeArgs(path string, args []string) error {
	for _, argument := range args {
		ownsConfigureLocation := !strings.HasPrefix(argument, "-D") &&
			(strings.HasPrefix(argument, "-G") || strings.HasPrefix(argument, "-S") || strings.HasPrefix(argument, "-B"))
		if ownsConfigureLocation || argument == "--preset" || strings.HasPrefix(argument, "--preset=") || argument == "--fresh" {
			return fmt.Errorf("%s contains %q, which is managed by cmk", path, argument)
		}
		if !strings.HasPrefix(argument, "-D") {
			continue
		}
		name, _, _ := strings.Cut(argument[2:], "=")
		if index := strings.IndexByte(name, ':'); index >= 0 {
			name = name[:index]
		}
		if cmkOwnedCacheVariables[name] {
			return fmt.Errorf("%s defines %s, which is managed by cmk", path, name)
		}
	}
	return nil
}

func variableArgs(variables map[string]any, vars map[string]string) []string {
	keys := slices.Sorted(maps.Keys(variables))
	args := make([]string, 0, len(keys))
	for _, key := range keys {
		value, _ := cacheValueString(variables[key])
		args = append(args, "-D"+key+"="+expandVars(value, vars))
	}
	return args
}

func cacheValueString(value any) (string, error) {
	switch value := value.(type) {
	case string:
		return value, nil
	case bool:
		if value {
			return "ON", nil
		}
		return "OFF", nil
	case int:
		return strconv.Itoa(value), nil
	case int64:
		return strconv.FormatInt(value, 10), nil
	case uint64:
		return strconv.FormatUint(value, 10), nil
	case float64:
		return strconv.FormatFloat(value, 'g', -1, 64), nil
	case nil:
		return "", fmt.Errorf("value must be a scalar")
	default:
		return "", fmt.Errorf("value must be a string, boolean, or number")
	}
}
