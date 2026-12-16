package cmk

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// cmdConfig configures a managed CMake build tree with toolchain and
// dependency exports injected. With --if-stale (the IDE integration mode), it
// configures only when missing or stale so file watchers converge; with
// --fresh, it discards CMake's cached variables and reconfigures from scratch.
func cmdConfig(options configOptions, extraArgs []string) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	if !p.Managed {
		return fmt.Errorf("cmk config requires %s", configFileName)
	}
	if options.Preset != "" && options.BuildDir != "" {
		return fmt.Errorf("pass either --preset or --build, not both")
	}
	if options.Fresh && options.IfStale {
		return fmt.Errorf("pass either --fresh or --if-stale, not both")
	}

	var tree *buildTree
	if options.BuildDir != "" {
		buildDir, err := filepath.Abs(options.BuildDir)
		if err != nil {
			return err
		}
		tree = p.treeAt(buildDir, "")
		if options.IfStale && tree.preset() == nil {
			return fmt.Errorf("%s is not a build directory declared by %s", p.relToRoot(tree.dir), configFileName)
		}
	} else {
		preset, err := resolvePreset(p.Cfg, options.Preset)
		if err != nil {
			return err
		}
		tree = p.treeFor(preset, "")
	}

	if options.IfStale {
		fmt.Fprintf(os.Stderr, "cmk: ensuring configuration of %s\n", tree.dir)
		if err := tree.ensureConfigured(configureAuto); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "cmk: configuration ready: %s\n", tree.dir)
		return nil
	}
	return tree.configureWithOptions(extraArgs, options.Fresh)
}

func presetBuildDir(p *Project, preset *PresetCfg) string {
	dir := "build"
	if preset != nil && preset.BuildDir != "" {
		dir = expandVars(preset.BuildDir, p.vars())
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(p.Root, dir)
	}
	return filepath.Clean(dir)
}

// regenerate re-runs cmake on an existing build tree to bring back a
// generated artifact cmk needs but did not find — a file API reply, a
// compile database. A managed tree goes through the full configure path.
// A foreign tree is somebody else's: cmk did not choose its generator,
// compiler or cache variables and must not replace them, so it gets a
// plain in-place reconfigure that only plants what is missing.
func (t *buildTree) regenerate(defines ...string) error {
	if !t.foreign {
		return t.configure(stampExtra(t.dir))
	}
	return t.regenerateForeign(defines...)
}

// regenerateForeign runs `cmake -B <dir>` against a build tree cmk does not
// own. The existing cache supplies the source dir, the generator and every
// option, so the tree survives intact; cmk adds only the file API queries
// and the given defines. Deliberately no --fresh, no toolchain injection
// and no stamp: cmk is a guest here.
func (t *buildTree) regenerateForeign(defines ...string) error {
	dir, p := t.dir, t.p
	if _, err := os.Stat(filepath.Join(dir, "CMakeCache.txt")); err != nil {
		return fmt.Errorf("%s is not a configured CMake build directory; configure it with `cmake -B %s` first",
			dir, p.relToRoot(dir))
	}
	lock, err := lockBuildDir(dir)
	if err != nil {
		return err
	}
	defer unlockFile(lock)

	if err := t.ensureFileAPI(); err != nil {
		return err
	}
	args := append([]string{"-B", dir}, defines...)
	fmt.Fprintf(os.Stderr, "+ cmake %s\n", shellQuote(args))
	if err := runStreaming(p.commandEnv(), "cmake", args...); err != nil {
		return fmt.Errorf("cmake reconfigure of %s failed: %w", dir, err)
	}
	return nil
}

// configure is the single configure path: resolve the toolchain, sync
// deps, compute the injection, run cmake (--fresh when the injection
// changed), and refresh the generated artifacts (injection stamp, file
// API queries, CMakeUserPresets.json, root compile_commands.json). Both
// `cmk config` and build-time auto-reconfigure (ensureConfigured) land
// here, so a reconfigure behaves identically no matter what triggered it.
func (t *buildTree) configure(extraArgs []string) error {
	return t.configureWithOptions(extraArgs, false)
}

func (t *buildTree) configureWithOptions(extraArgs []string, forceFresh bool) error {
	if err := validateCMakeArgs("cmk config arguments", extraArgs); err != nil {
		return err
	}
	dir, p := t.dir, t.p
	preset := t.preset()
	if preset == nil && !t.foreign {
		var err error
		preset, err = resolvePreset(p.Cfg, "")
		if err != nil {
			return err
		}
		t.selected = preset
	}
	// Serialize configures of one build dir so two cmk invocations never run
	// CMake into the same cache. Automatic configuration rechecks staleness
	// after acquiring this same lock and can skip work completed by a winner.
	lock, err := lockBuildDir(dir)
	if err != nil {
		return err
	}
	defer unlockFile(lock)
	return t.configureLocked(extraArgs, forceFresh)
}

// configureLocked performs a configure while the caller holds the build
// directory lock. Keeping the lock boundary outside this implementation lets
// ensureConfigured recheck staleness after waiting without releasing the lock
// before CMake starts.
func (t *buildTree) configureLocked(extraArgs []string, forceFresh bool) error {
	dir, p := t.dir, t.p
	preset := t.preset()
	bt, err := p.buildTools()
	if err != nil {
		return err
	}
	tc, err := p.toolchain()
	if err != nil {
		return err
	}
	depsDirty, err := syncDeps(p, tc, nil, false)
	if depsDirty {
		if saveErr := saveLock(p.Root, p.Lock); saveErr != nil && err == nil {
			err = saveErr
		}
	}
	if err != nil {
		return err
	}
	if err := prepareRustPackages(p, tc, dir); err != nil {
		return err
	}

	injected, stampArgs, err := computeInjection(p, tc, preset, extraArgs)
	if err != nil {
		return err
	}

	gen := effectiveGenerator(p.Cfg, preset)
	cmakeArgs := []string{"-S", p.Root, "-B", dir, "-G", gen}
	// When the injection changed since this build dir was last
	// configured, cached find_package() results (Boost_DIR, OPENSSL_*)
	// can short-circuit to the previous dep entries — store entries are
	// immutable, so the old paths still exist and the staleness would
	// be silent. --fresh discards the cache and re-finds everything.
	// Likewise, if CMakeCache.txt was modified outside cmk or configured
	// with a different cmake/ninja binary, --fresh restores a clean tree.
	changed := injectionChanged(dir, stampArgs)
	toolMismatch := cacheToolMismatch(dir, bt, gen)
	externalCacheEdit := cacheModifiedOutsideCMK(dir)
	if forceFresh || changed || toolMismatch != "" || externalCacheEdit {
		if _, err := os.Stat(filepath.Join(dir, "CMakeCache.txt")); err == nil {
			switch {
			case forceFresh && !changed && toolMismatch == "" && !externalCacheEdit:
				fmt.Fprintf(os.Stderr, "cmk: reconfiguring %s with --fresh\n", dir)
			case toolMismatch != "":
				fmt.Fprintf(os.Stderr, "cmk: %s; reconfiguring %s with --fresh\n", toolMismatch, dir)
			case externalCacheEdit && !changed:
				fmt.Fprintf(os.Stderr, "cmk: CMakeCache.txt was modified outside cmk; reconfiguring %s with --fresh\n", dir)
			default:
				fmt.Fprintf(os.Stderr, "cmk: injected configuration changed; reconfiguring %s with --fresh\n", dir)
			}
			cmakeArgs = append(cmakeArgs, "--fresh")
		}
	}
	cmakeArgs = append(cmakeArgs, injected...)

	// Queries must exist before cmake runs so this configure's generate
	// step writes the reply ensureConfigured reads.
	if err := t.ensureFileAPI(); err != nil {
		return err
	}
	cmakeBin := bt.cmakeBin()
	fmt.Fprintf(os.Stderr, "+ %s %s\n", shellQuote([]string{cmakeBin}), shellQuote(cmakeArgs))
	if err := runStreaming(p.commandEnv(p.toolchainEnv(tc, os.Getenv("PATH"))), cmakeBin, cmakeArgs...); err != nil {
		return fmt.Errorf("cmake configure failed: %w", err)
	}
	// The stamp's mtime doubles as the staleness baseline: written after
	// cmake finishes, every configure input is at least as old as it.
	presetName := ""
	if preset != nil {
		presetName = preset.Name
	}
	writeInjectionStamp(dir, stampArgs, extraArgs, presetName)
	if err := writeUserPresets(p, tc); err != nil {
		return err
	}
	return t.syncRootCompileCommands()
}

// injectionParts is the decomposed cmk injection — everything cmk adds on
// top of the project's own CMake configuration. The configure argv
// (argv), the stamp identity (stampArgs), and the generated
// CMakeUserPresets.json (writeUserPresets) are all projections of one
// value, so they cannot drift apart.
type injectionParts struct {
	preset    string
	generator string
	// toolchain is the toolchain-file-vs-compiler-vars decision for
	// cmk's own configure. writeUserPresets re-makes this decision per
	// preset, since a preset may bring its own CMAKE_TOOLCHAIN_FILE.
	toolchain []string
	// launcher is the CMAKE_<LANG>_COMPILER_LAUNCHER injection.
	launcher []string
	// common are defines every projection carries
	// (CMAKE_EXPORT_COMPILE_COMMANDS).
	common []string
	// argvOnly are defines for cmk-managed build dirs only, deliberately
	// absent from the generated presets: CMAKE_SUPPRESS_REGENERATION
	// belongs where cmk itself runs the staleness checks
	// (ensureConfigured); an IDE-driven configure keeps CMake's own
	// regen rules.
	argvOnly []string
	// exports are the dep store injections (-D<Name>_ROOT=… or whatever
	// the recipes export).
	exports []string
	// multiConfig is the multi-config setup: CMAKE_CONFIGURATION_TYPES,
	// CMAKE_DEFAULT_BUILD_TYPE, and the per-configuration flag cache
	// variables (CMAKE_<LANG>_FLAGS_<CONFIG> etc.).
	multiConfig []string
	// userArgs are the expanded CMake variables and arguments, plus the selected
	// preset's args and ad-hoc CLI args when configuring.
	userArgs []string
	// CMake caches package lookups even when the search path changes.
	envStamp []string
	// toolStamp folds managed cmake/ninja versions and paths into the
	// identity so changing cmake.version or cmake.ninja reconfigures fresh.
	toolStamp []string
	// rustStamp folds cmk.yaml rust crate definitions into the identity.
	rustStamp []string
}

// injectionParts assembles the injection for one configured preset. extraArgs
// are ad-hoc CLI arguments recorded for automatic reconfiguration.
func (p *Project) injectionParts(tc *Toolchain, preset *PresetCfg, extraArgs []string) (*injectionParts, error) {
	vars := p.vars()
	exports, err := allDepExports(p)
	if err != nil {
		return nil, err
	}
	exports = append(exports, allRustExports(p, presetBuildDir(p, preset))...)
	presetName := ""
	if preset != nil {
		presetName = preset.Name
	}
	in := &injectionParts{
		preset:    presetName,
		generator: effectiveGenerator(p.Cfg, preset),
		launcher:  launcherArgs(p.Cfg.Configure.CompilerLauncher),
		common:    []string{"-DCMAKE_EXPORT_COMPILE_COMMANDS=ON"},
		// cmk owns reconfiguration (see ensureConfigured): the generated
		// build system gets no regen rule, so a stale configure can never
		// be re-run by ninja with an environment cmk didn't control.
		argvOnly:  []string{"-DCMAKE_SUPPRESS_REGENERATION=ON"},
		exports:   exports,
		userArgs:  append(variableArgs(p.Cfg.Configure.Variables, vars), expandAll(p.Cfg.Configure.Args, vars)...),
		envStamp:  envStampEntries(p.projectEnv(vars, os.Getenv("PKG_CONFIG_PATH"))),
		toolStamp: p.tools.stampEntries(),
		rustStamp: rustStampEntries(p),
	}
	if preset != nil {
		if preset.BuildType != "" {
			in.userArgs = append(in.userArgs, "-DCMAKE_BUILD_TYPE="+expandVars(preset.BuildType, vars))
		}
		in.userArgs = append(in.userArgs, variableArgs(preset.Variables, vars)...)
		in.userArgs = append(in.userArgs, expandAll(preset.Args, vars)...)
	}
	in.userArgs = append(in.userArgs, extraArgs...)
	if p.tools != nil && p.tools.NinjaBinDir != "" &&
		strings.HasPrefix(strings.ToLower(in.generator), "ninja") &&
		!definesVar(in.userArgs, "CMAKE_MAKE_PROGRAM") {
		in.common = append(in.common, "-DCMAKE_MAKE_PROGRAM="+p.tools.NinjaBin)
	}
	in.toolchain = tc.cmakeArgs(in.userArgs)
	// With a project toolchain file the system compiler paths only appear
	// in the environment. CMake reads CC and CXX on the first configure.
	if tc.Root == "" && definesVar(in.userArgs, "CMAKE_TOOLCHAIN_FILE") {
		in.toolStamp = append(in.toolStamp, "CC="+tc.CC, "CXX="+tc.CXX)
	}
	if tc.ID != "" {
		in.toolStamp = append(in.toolStamp, "toolchain:"+tc.ID)
	}
	if isMultiConfig(p.Cfg, preset) {
		in.multiConfig = append(in.multiConfig,
			"-DCMAKE_CONFIGURATION_TYPES="+strings.Join(configuredConfigurations(p.Cfg), ";"))
		if d := p.Cfg.Configure.DefaultConfiguration; d != "" {
			in.multiConfig = append(in.multiConfig, "-DCMAKE_DEFAULT_BUILD_TYPE="+d)
		}
		in.multiConfig = append(in.multiConfig, configFlagArgs(p)...)
	}
	return in, nil
}

// argv is the configure argument list. Order matters to CMake — a later
// -D wins — so the user's args come last.
func (in *injectionParts) argv() []string {
	var out []string
	out = append(out, in.toolchain...)
	out = append(out, in.launcher...)
	out = append(out, in.common...)
	out = append(out, in.argvOnly...)
	out = append(out, in.exports...)
	out = append(out, in.multiConfig...)
	out = append(out, in.userArgs...)
	return out
}

// stampArgs is the injection identity recorded in the stamp: the argv
// (which already carries the per-configuration flag cache variables) plus
// the project environment.
func (in *injectionParts) stampArgs() []string {
	out := in.argv()
	out = append(out, "preset:"+in.preset, "generator:"+in.generator)
	out = append(out, in.envStamp...)
	out = append(out, in.toolStamp...)
	return append(out, in.rustStamp...)
}

// computeInjection is the argv/stamp projection of injectionParts.
func computeInjection(p *Project, tc *Toolchain, preset *PresetCfg, extraArgs []string) (injected, stampArgs []string, err error) {
	parts, err := p.injectionParts(tc, preset, extraArgs)
	if err != nil {
		return nil, nil, err
	}
	return parts.argv(), parts.stampArgs(), nil
}

func envStampEntries(env map[string]string) []string {
	keys := slices.Sorted(maps.Keys(env))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, "env:"+k+"="+env[k])
	}
	return out
}

// launcherArgs resolves the configured compiler launcher (ccache/sccache)
// and returns the CMAKE_<LANG>_COMPILER_LAUNCHER injection. An absent
// launcher is a warning, not an error: better to build slowly than to
// fail because ccache isn't installed on this host.
func launcherArgs(launcher string) []string {
	if launcher == "" {
		return nil
	}
	path, err := exec.LookPath(launcher)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cmk: warning: launcher %q not found on PATH; building without it\n", launcher)
		return nil
	}
	return []string{
		"-DCMAKE_C_COMPILER_LAUNCHER=" + path,
		"-DCMAKE_CXX_COMPILER_LAUNCHER=" + path,
	}
}

const injectionStampFile = ".cmk/injection.json"

func injectionHash(args []string) string {
	h := sha256.New()
	for _, a := range args {
		h.Write([]byte(a))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// injectionStamp is the .cmk/injection.json record: the injection identity
// hash, plus the ad-hoc CLI args (`cmk config -- -DFOO=ON`) that were
// part of it — recorded so an automatic reconfigure re-applies them
// instead of silently dropping them with the --fresh cache wipe. An
// explicit `cmk config` remains authoritative and resets them.
type injectionStamp struct {
	Hash   string   `json:"hash"`
	Preset string   `json:"preset,omitempty"`
	Extra  []string `json:"extra,omitempty"`
}

// loadInjectionStamp returns the recorded stamp, or nil when the build tree
// has no valid cmk injection identity.
func loadInjectionStamp(dir string) *injectionStamp {
	data, err := os.ReadFile(filepath.Join(dir, injectionStampFile))
	if err != nil {
		return nil
	}
	var st injectionStamp
	if json.Unmarshal(data, &st) != nil || st.Hash == "" {
		return nil
	}
	return &st
}

// stampExtra returns the ad-hoc CLI args recorded by the last configure.
func stampExtra(dir string) []string {
	if st := loadInjectionStamp(dir); st != nil {
		return st.Extra
	}
	return nil
}

// injectionChanged reports whether the build tree records the requested
// injection identity.
func injectionChanged(dir string, args []string) bool {
	st := loadInjectionStamp(dir)
	return st == nil || st.Hash != injectionHash(args)
}

func writeInjectionStamp(dir string, args, extra []string, preset string) {
	path := filepath.Join(dir, injectionStampFile)
	data, err := json.Marshal(&injectionStamp{Hash: injectionHash(args), Preset: preset, Extra: extra})
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			err = os.WriteFile(path, append(data, '\n'), 0o644)
		}
	}
	if err != nil {
		// Not fatal for this run, but without a stamp every subsequent
		// build reconfigures with --fresh; say why instead of looping
		// silently.
		fmt.Fprintf(os.Stderr, "cmk: warning: cannot write %s: %v (every build will reconfigure until this is fixed)\n",
			path, err)
	}
}

// resolvePreset picks the named preset, the configured default, the
// single defined preset, or none.
func resolvePreset(cfg *Config, name string) (*PresetCfg, error) {
	presets := cfg.Configure.Presets
	if name != "" {
		pr, ok := presets[name]
		if !ok {
			return nil, fmt.Errorf("preset %q not found (known: %s)", name, strings.Join(presetNames(presets), ", "))
		}
		return pr, nil
	}
	if d := cfg.Configure.DefaultPreset; d != "" {
		pr, ok := presets[d]
		if !ok {
			return nil, fmt.Errorf("cmake.default-preset %q does not name a preset", d)
		}
		return pr, nil
	}
	switch len(presets) {
	case 0:
		return nil, nil
	case 1:
		for _, pr := range presets {
			return pr, nil
		}
	}
	return nil, fmt.Errorf("multiple presets defined; pick one of: %s (or set cmake.default-preset)",
		strings.Join(presetNames(presets), ", "))
}

func presetNames(presets map[string]*PresetCfg) []string {
	return slices.Sorted(maps.Keys(presets))
}
