package cmk

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// doctorChecker prints ✓/•/!/✗ lines and remembers whether anything failed.
type doctorChecker struct{ failed bool }

func (c *doctorChecker) ok(f string, a ...any)   { fmt.Printf("  ✓ "+f+"\n", a...) }
func (c *doctorChecker) note(f string, a ...any) { fmt.Printf("  • "+f+"\n", a...) }
func (c *doctorChecker) warn(f string, a ...any) { fmt.Printf("  ! "+f+"\n", a...) }
func (c *doctorChecker) fail(f string, a ...any) {
	c.failed = true
	fmt.Printf("  ✗ "+f+"\n", a...)
}

// cmdDoctor reports the project's resolved setup in one place: toolchain,
// build tools, compiler launcher, deps in the store, build dirs, and where
// cmk keeps things. It never installs or builds anything.
func cmdDoctor() error {
	p, err := openProject()
	if err != nil {
		return err
	}
	c := &doctorChecker{}

	fmt.Println("project:")
	c.ok("root %s", p.Root)
	if !p.Managed {
		c.note("foreign CMake project (cmk drives existing build trees; cmake configures them)")
	} else if _, err := os.Stat(filepath.Join(p.Root, lockFileName)); err == nil {
		c.ok("cmk.yaml + cmk.lock present")
	} else {
		c.note("cmk.yaml present; cmk.lock appears on first sync/config")
	}

	fmt.Println("toolchain:")
	doctorToolchain(c, p)

	fmt.Println("build tools:")
	var doctorTools *BuildTools
	if p.Managed {
		doctorTools = locateBuildTools(p.Cfg, p.Lock)
		p.tools = doctorTools
		doctorBuildTool(c, "cmake", p.Cfg.Configure.Version, doctorTools.CMakeBin, doctorTools.CMakeBinDir != "")
		needNinja := p.Cfg.Configure.Ninja != ""
		if !needNinja {
			for _, preset := range p.Cfg.Configure.Presets {
				if strings.HasPrefix(strings.ToLower(effectiveGenerator(p.Cfg, preset)), "ninja") {
					needNinja = true
					break
				}
			}
		}
		if needNinja {
			doctorBuildTool(c, "ninja", p.Cfg.Configure.Ninja, doctorTools.NinjaBin, doctorTools.NinjaBinDir != "")
		}
	} else {
		checkTool(c, "cmake")
	}

	if p.Managed && hasMultiConfigPreset(p.Cfg) {
		fmt.Println("configurations (multi-config):")
		doctorConfigurations(c, p)
	}

	if l := p.Cfg.Configure.CompilerLauncher; l != "" {
		fmt.Println("compiler launcher:")
		doctorLauncher(c, p, l)
	}

	if len(p.Cfg.Deps) > 0 {
		fmt.Println("deps (shared store):")
		doctorDeps(c, p)
	}

	fmt.Println("build dirs:")
	if len(p.BuildDirs) == 0 {
		c.note("none yet (run cmk config)")
	} else {
		tc := doctorStaleToolchain(p)
		for _, d := range p.listBuildDirs() {
			abs := p.BuildDirs[d]
			switch {
			case !p.Managed:
				c.note("%s — existing CMake build tree", d)
			case tc == nil:
				c.ok("%s", d) // toolchain unavailable; staleness not assessable
			default:
				if reason := p.treeAt(abs, "").reconfigureReason(tc); reason != "" {
					c.note("%s — stale: %s (next build reconfigures)", d, reason)
				} else {
					c.ok("%s — configuration current", d)
				}
			}
			doctorModuleTree(c, abs)
		}
	}

	if p.Cfg.Install.Prefix != "" {
		fmt.Println("install:")
		if pfx, err := p.installPrefix(""); err == nil {
			c.ok("prefix %s", pfx)
		}
	}

	fmt.Println("locations:")
	fmt.Printf("  store      %s\n", storeDir())
	fmt.Printf("  tools      %s\n", toolsDir())
	fmt.Printf("  downloads  %s\n", downloadsDir())
	if p.Managed {
		if p.Cfg.Configure.emitUserPresets() {
			fmt.Printf("  presets    %s (machine-local, gitignored)\n", filepath.Join(p.Root, "CMakeUserPresets.json"))
		} else {
			fmt.Println("  presets    disabled (cmake.user-presets: false)")
		}
	}

	if c.failed {
		return fmt.Errorf("problems found")
	}
	fmt.Println("all good")
	return nil
}

// doctorStaleToolchain resolves the toolchain for staleness assessment
// without installing anything (doctor's contract). nil when unavailable.
func doctorStaleToolchain(p *Project) *Toolchain {
	if p.toolchainSelector() == "" {
		tc, err := systemToolchain()
		if err != nil {
			return nil
		}
		return tc
	}
	tc, err := locateToolchain(p.toolchainSelector(), p.Lock)
	if err != nil {
		return nil
	}
	return tc // may be nil: not installed
}

func checkTool(c *doctorChecker, name string) {
	if path, err := exec.LookPath(name); err == nil {
		c.ok("%s (%s)", name, path)
	} else {
		c.fail("%s not found on PATH", name)
	}
}

func doctorBuildTool(c *doctorChecker, name, version, path string, installed bool) {
	if version == "" {
		checkTool(c, name)
		return
	}
	if installed && path != "" {
		c.ok("%s %s (%s)", name, version, path)
		return
	}
	c.note("%s %s (not installed yet; will download on next config)", name, version)
}

func doctorToolchain(c *doctorChecker, p *Project) {
	selector := p.toolchainSelector()
	if selector == "" {
		tc, err := systemToolchain()
		if err != nil {
			if !p.Managed {
				// Nothing here needs a compiler of cmk's own: existing
				// build trees carry theirs in the cache, and fmt/lint
				// take clang-format/clang-tidy from PATH.
				c.note("%v", err)
				c.note("existing build directories keep their configured compiler")
				return
			}
			c.fail("%v", err)
			return
		}
		c.ok("system compiler %s", tc.CXX)
		c.note("no toolchain selector set — existing build directories keep their configured compiler")
		return
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		c.warn("clangup toolchains are not available on %s; this host would use the system compiler", runtime.GOOS)
		return
	}

	tc, err := locateToolchain(selector, p.Lock)
	if err != nil {
		c.fail("%v", err)
		return
	}
	if tc == nil {
		c.fail("clangup %s not installed (cmk config installs it, or run: clangup ensure %s)", selector, selector)
		return
	}
	c.ok("clangup %s", tc.Selector)
	if tc.File != "" {
		c.ok("toolchain.cmake present — configures via -DCMAKE_TOOLCHAIN_FILE")
	} else {
		c.warn("no toolchain.cmake — configures with explicit C/C++ compiler paths")
	}
	stdlib := tc.CXXStdlib
	if stdlib == "" {
		stdlib = "system"
	}
	c.note("default C++ stdlib: %s", stdlib)
	if tc.ScanDeps != "" {
		c.ok("module scanner %s", tc.ScanDeps)
	} else if strings.HasSuffix(tc.CXX, "clang++") {
		c.warn("clang-scan-deps missing from the selected toolchain")
	}
	if path := tc.Tools["clangd"]; path != "" {
		c.note("clangd %s", path)
	}
	if tc.StdlibModulesJSON != "" {
		c.note("bundled libc++ manifest %s", tc.StdlibModulesJSON)
	}
}

// CMake records the detected manifest in its compiler description even when
// the cache contains no override. Read the generated values without executing
// project code or assuming that the project uses the driver's default library.
func doctorModuleTree(c *doctorChecker, dir string) {
	cache, err := readCMakeCache(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		return
	}
	version := cache["CMAKE_CACHE_MAJOR_VERSION"] + "." + cache["CMAKE_CACHE_MINOR_VERSION"] + "." + cache["CMAKE_CACHE_PATCH_VERSION"]
	data, err := os.ReadFile(filepath.Join(dir, "CMakeFiles", version, "CMakeCXXCompiler.cmake"))
	if err != nil {
		return
	}
	if why := compilerSetting(data, "CMAKE_CXX_COMPILER_IMPORT_STD_ERROR_MESSAGE"); why != "" {
		c.note("  import std unavailable: %s", why)
		return
	}
	path := compilerSetting(data, "CMAKE_CXX_STDLIB_MODULES_JSON")
	if path == "" {
		return
	}
	names, err := moduleSources(path)
	if err != nil {
		c.warn("  %v", err)
	} else {
		c.note("  %s modules from %s", strings.Join(names, ", "), path)
	}
}

func compilerSetting(data []byte, key string) string {
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "set("+key+" "); ok {
			quoted := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), ")"))
			if len(quoted) >= 2 && quoted[0] == '"' && quoted[len(quoted)-1] == '"' {
				return quoted[1 : len(quoted)-1]
			}
		}
	}
	return ""
}

func moduleSources(manifest string) ([]string, error) {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Modules []struct {
			Name   string `json:"logical-name"`
			Source string `json:"source-path"`
		} `json:"modules"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("%s: %w", manifest, err)
	}
	var names []string
	for _, module := range metadata.Modules {
		if module.Name == "" || module.Source == "" {
			return nil, fmt.Errorf("%s: incomplete module entry", manifest)
		}
		path := module.Source
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(manifest), path)
		}
		if !fileExists(path) {
			return nil, fmt.Errorf("%s: missing module source %s", manifest, path)
		}
		names = append(names, module.Name)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: no standard library modules", manifest)
	}
	return names, nil
}

func doctorConfigurations(c *doctorChecker, p *Project) {
	for _, name := range presetNames(p.Cfg.Configure.Presets) {
		preset := p.Cfg.Configure.Presets[name]
		if !isMultiConfig(p.Cfg, preset) {
			continue
		}
		c.ok("%s — %s (default: %s)", name,
			strings.Join(configuredConfigurations(p.Cfg), ", "),
			p.Cfg.Configure.DefaultConfiguration)
	}
	if len(configFlagArgs(p)) > 0 {
		c.note("configuration flag edits are injected as CMAKE_<LANG>_FLAGS_<CONFIG> cache variables")
	}
}

func doctorLauncher(c *doctorChecker, p *Project, launcher string) {
	path, err := exec.LookPath(launcher)
	if err != nil {
		c.fail("launcher %q not found on PATH (builds proceed without it)", launcher)
		return
	}
	c.ok("%s (%s)", launcher, path)
	if filepath.Base(launcher) == "ccache" {
		if env := p.ccacheEnv(); len(env) > 0 {
			c.ok("CCACHE_BASEDIR=%s, CCACHE_NOHASHDIR — cross-worktree cache reuse", env["CCACHE_BASEDIR"])
		} else {
			c.note("CCACHE_BASEDIR/CCACHE_NOHASHDIR taken from your environment")
		}
	}
}

func doctorDeps(c *doctorChecker, p *Project) {
	for _, name := range sortedDepNames(p.Cfg.Deps) {
		if path, ok := p.devPath(name); ok {
			if loadDevMarker(devEntryDir(p.Root, name, path)) != nil {
				c.warn("%s dev override -> %s (drop with `cmk dev --drop %s`)", name, path, name)
			} else {
				c.warn("%s dev override -> %s (not built; run cmk sync)", name, path)
			}
			continue
		}
		stamp := p.depStampFor(name)
		if stamp == "" {
			c.warn("%s not synced (run cmk sync)", name)
			continue
		}
		entry := entryDir(name, stamp)
		if entryCompleted(entry) {
			c.ok("%s (%s)", name, filepath.Base(entry))
		} else {
			c.fail("%s pinned in cmk.lock but missing from the store (run cmk sync to rebuild)", name)
		}
	}
}
