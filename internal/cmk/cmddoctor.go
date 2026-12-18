package cmk

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/tools"
)

// doctorChecker prints ✓/•/!/✗ lines and remembers whether anything failed.
type doctorChecker struct {
	out    io.Writer
	failed bool
}

func (c *doctorChecker) ok(f string, a ...any)   { fmt.Fprintf(c.out, "  ✓ "+f+"\n", a...) }
func (c *doctorChecker) note(f string, a ...any) { fmt.Fprintf(c.out, "  • "+f+"\n", a...) }
func (c *doctorChecker) warn(f string, a ...any) { fmt.Fprintf(c.out, "  ! "+f+"\n", a...) }
func (c *doctorChecker) fail(f string, a ...any) {
	c.failed = true
	fmt.Fprintf(c.out, "  ✗ "+f+"\n", a...)
}

// cmdDoctor reports the project's resolved setup in one place: toolchain,
// build tools, compiler launcher, deps in the store, build dirs, and where
// cmk keeps things. It never installs or builds anything.
func cmdDoctor(out io.Writer) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	c := &doctorChecker{out: out}

	fmt.Fprintln(c.out, "project:")
	c.ok("root %s", p.Root)
	if !p.Managed {
		c.note("foreign CMake project (cmk drives existing build trees; cmake configures them)")
	} else if _, err := os.Stat(filepath.Join(p.Root, lockFileName)); err == nil {
		c.ok("cmk.yaml + cmk.lock present")
	} else {
		c.note("cmk.yaml present; cmk.lock appears on first sync/config")
	}

	if p.Host != nil {
		c.ok("%s", clangup.ProjectFile)
	}
	fmt.Fprintln(c.out, "toolchain:")
	if err := p.resolveHost(clangup.SyncOptions{Inspect: true}); err != nil {
		c.fail("%v", err)
		p.hostEnv = &clangup.ProjectEnvironment{}
	}
	tc := doctorToolchain(c, p)

	fmt.Fprintln(c.out, "build tools:")
	var doctorTools *BuildTools
	if p.Managed {
		doctorTools, _ = p.buildTools()
		doctorBuildTool(c, "cmake", doctorTools.CMakeVersion, doctorTools.CMakeBin, doctorTools.CMakeBinDir != "")
		needNinja := doctorTools.NinjaVersion != ""
		if !needNinja {
			for _, preset := range p.Cfg.Configure.Presets {
				if strings.HasPrefix(strings.ToLower(effectiveGenerator(p.Cfg, preset)), "ninja") {
					needNinja = true
					break
				}
			}
		}
		if needNinja {
			doctorBuildTool(c, "ninja", doctorTools.NinjaVersion, doctorTools.NinjaBin, doctorTools.NinjaBinDir != "")
		}
	} else {
		checkTool(c, "cmake")
	}

	if p.Managed && hasMultiConfigPreset(p.Cfg) {
		fmt.Fprintln(c.out, "configurations (multi-config):")
		doctorConfigurations(c, p)
	}

	if l := p.Cfg.Configure.CompilerLauncher; l != "" {
		fmt.Fprintln(c.out, "compiler launcher:")
		doctorLauncher(c, p, l)
	}

	if len(p.Cfg.Deps) > 0 {
		fmt.Fprintln(c.out, "deps (shared store):")
		doctorDeps(c, p)
	}

	fmt.Fprintln(c.out, "build dirs:")
	if len(p.BuildDirs) == 0 {
		c.note("none yet (run cmk config)")
	} else {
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
		fmt.Fprintln(c.out, "install:")
		if pfx, err := p.installPrefix(""); err == nil {
			c.ok("prefix %s", pfx)
		}
	}

	fmt.Fprintln(c.out, "locations:")
	fmt.Fprintf(c.out, "  store      %s\n", storeDir())
	if dir, err := tools.Root(); err != nil {
		c.fail("%v", err)
	} else {
		fmt.Fprintf(c.out, "  tools      %s\n", dir)
	}
	fmt.Fprintf(c.out, "  downloads  %s\n", downloadsDir())
	if p.Managed {
		if p.Cfg.Configure.emitUserPresets() {
			fmt.Fprintf(c.out, "  presets    %s (machine-local, gitignored)\n", filepath.Join(p.Root, "CMakeUserPresets.json"))
		} else {
			fmt.Fprintln(c.out, "  presets    disabled (cmake.user-presets: false)")
		}
	}

	if c.failed {
		return fmt.Errorf("problems found")
	}
	fmt.Fprintln(c.out, "all good")
	return nil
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

// Return the same installation for staleness checks without installing it.
func doctorToolchain(c *doctorChecker, p *Project) *Toolchain {
	if !p.Managed {
		c.note("existing build directories keep their configured compilers")
		return nil
	}
	selector := p.toolchainSelector()
	if selector != "" && runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		c.fail("clangup toolchains are unavailable on %s", runtime.GOOS)
		return nil
	}
	var tc *Toolchain
	var err error
	if selector == "" {
		tc, err = systemToolchain()
	} else if p.hostEnv != nil && p.hostEnv.Toolchain != nil {
		tc, err = toolchainFromResult(p.hostEnv.Toolchain)
	}
	if err != nil {
		c.fail("%v", err)
		return nil
	}
	if tc == nil {
		c.fail("clangup %s is missing. Run clangup sync or cmk config", selector)
		return nil
	}
	if selector == "" {
		c.note("system compilers (CMake discovers module tools during configuration)")
	} else {
		c.ok("clangup %s", tc.Selector)
		if tc.DeletedUpstream {
			c.warn("this release was deleted upstream. Run `clangup update --project toolchain` before setting up a new machine")
		}
	}
	for _, compiler := range []string{tc.CC, tc.CXX} {
		if path, err := exec.LookPath(compiler); err != nil {
			c.fail("compiler %v", err)
		} else {
			c.ok("compiler %s", path)
		}
	}
	if selector == "" {
		return tc
	}
	if tc.File != "" {
		c.ok("toolchain file %s", tc.File)
	} else {
		c.note("no toolchain.cmake, using explicit compiler paths")
	}
	stdlib := tc.CXXStdlib
	if stdlib == "" {
		stdlib = "system"
	}
	c.note("default C++ stdlib: %s", stdlib)
	if scanner := tc.bundledTool("clang-scan-deps"); scanner != "" {
		c.ok("bundled module scanner %s", scanner)
	} else if strings.HasSuffix(tc.CXX, "clang++") {
		c.warn("clang-scan-deps missing from the selected toolchain")
	}
	if path := tc.bundledTool("clangd"); path != "" {
		c.note("clangd %s", path)
	}
	if tc.StdlibModulesJSON != "" {
		c.note("bundled libc++ manifest %s", tc.StdlibModulesJSON)
	}
	return tc
}

func doctorModuleTree(c *doctorChecker, dir string) {
	cache, err := readCMakeCache(filepath.Join(dir, "CMakeCache.txt"))
	if err != nil {
		return
	}
	data := cxxCompilerDescription(dir, cache)
	if data == nil {
		if cache["CMAKE_CXX_COMPILER"] != "" {
			c.note("  C++ compiler description unavailable")
		}
		return
	}
	id := compilerSetting(data, "CMAKE_CXX_COMPILER_ID")
	c.note("  C++ compiler: %s %s (%s)", id, compilerSetting(data, "CMAKE_CXX_COMPILER_VERSION"), compilerSetting(data, "CMAKE_CXX_COMPILER"))
	if lib := configuredStdlib(data); lib != "" {
		c.note("  C++ standard library: %s", lib)
	}
	doctorModuleScanning(c, dir, cache)
	doctorImportStd(c, data)
	doctorModuleLayout(c, dir)
}

func doctorImportStd(c *doctorChecker, data []byte) {
	if why := compilerSetting(data, "CMAKE_CXX_COMPILER_IMPORT_STD_ERROR_MESSAGE"); why != "" {
		c.note("  import std unavailable: %s", why)
		return
	}
	path := compilerSetting(data, "CMAKE_CXX_STDLIB_MODULES_JSON")
	if path == "" {
		c.note("  import std: no module manifest recorded by CMake")
		return
	}
	names, err := moduleSources(path)
	switch {
	case err != nil:
		c.warn("  import std: %v", err)
	case !slices.Contains(names, "std"):
		c.warn("  import std: %s has no std module", path)
	default:
		c.note("  import std: found sources for %s (manifest %s)", strings.Join(names, ", "), path)
	}
}

func doctorModuleLayout(c *doctorChecker, dir string) {
	report, err := checkBuildTreeModules(dir, "", moduleCheckOptions{})
	if err != nil {
		// Foreign builds may never have requested a codemodel.
		if idx, indexErr := readReplyIndex(filepath.Join(dir, ".cmake/api/v1/reply")); indexErr == nil {
			if _, requested := idx.Reply["codemodel-v2"]; requested {
				c.warn("  module layout: %v (reconfigure the build tree)", err)
			}
		}
		return
	}
	if report.ModuleUnits == 0 && len(report.Findings) == 0 {
		return
	}
	if len(report.Findings) == 0 {
		c.note("  module layout: %d module unit(s) checked across %d target(s); no issues", report.ModuleUnits, report.Targets)
		return
	}
	const maxDoctorFindings = 10
	for i, f := range report.Findings {
		if i >= maxDoctorFindings {
			c.warn("  module layout: ... and %d more (run `cmk modules check` for full output)", len(report.Findings)-maxDoctorFindings)
			break
		}
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		c.warn("  module layout: %s: [%s] %s", loc, f.Code, f.Message)
	}
}

// Foreign trees may have no File API replies. Only use a version directory
// matching the cache, and avoid guessing between multiple development builds.
func cxxCompilerDescription(dir string, cache map[string]string) []byte {
	base := cache["CMAKE_CACHE_MAJOR_VERSION"] + "." + cache["CMAKE_CACHE_MINOR_VERSION"] + "." + cache["CMAKE_CACHE_PATCH_VERSION"]
	matches := func(version string) bool {
		return filepath.IsLocal(version) && filepath.Base(version) == version && (version == base || strings.HasPrefix(version, base+"-"))
	}
	root := filepath.Join(dir, "CMakeFiles")
	read := func(version string) []byte {
		data, _ := os.ReadFile(filepath.Join(root, version, "CMakeCXXCompiler.cmake"))
		return data
	}
	idx, err := readReplyIndex(filepath.Join(dir, ".cmake/api/v1/reply"))
	if err == nil && matches(idx.CMake.Version.String) {
		return read(idx.CMake.Version.String)
	}
	entries, _ := os.ReadDir(root)
	var version string
	for _, entry := range entries {
		if entry.IsDir() && matches(entry.Name()) {
			if version != "" {
				return nil
			}
			version = entry.Name()
		}
	}
	if version == "" {
		return nil
	}
	return read(version)
}

// The manifest can be overridden independently of the library the compiler
// links. Report the latter only when CMake recorded an unambiguous choice.
func configuredStdlib(data []byte) string {
	if lib := compilerSetting(data, "CMAKE_CXX_STANDARD_LIBRARY"); lib != "" {
		return lib
	}
	libs := strings.Split(compilerSetting(data, "CMAKE_CXX_IMPLICIT_LINK_LIBRARIES"), ";")
	libcxx, libstdcxx := slices.Contains(libs, "c++"), slices.Contains(libs, "stdc++")
	if libcxx == libstdcxx {
		return ""
	}
	if libcxx {
		return "libc++"
	}
	return "libstdc++"
}

// A toolchain file can set the scanner without a cache entry. Prefer
// the generated command, which also shows when GCC scans in the driver.
func doctorModuleScanning(c *doctorChecker, dir string, cache map[string]string) {
	scanner := cache["CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS"]
	if strings.HasPrefix(cache["CMAKE_GENERATOR"], "Ninja") {
		command, ok := ninjaScanCommand(dir)
		switch {
		case command != "":
			c.note("  named modules: Ninja scan rules generated")
			args := splitCommandTokens(command)
			if slices.Contains(args, "-fdeps-format=p1689r5") {
				c.note("  module scanner: integrated compiler scan")
				return
			}
			if i := slices.Index(args, "-format=p1689"); i > 0 {
				scanner = args[i-1]
			}
		case ok:
			c.note("  named modules: no Ninja scan rules generated")
		}
	}
	if scanner == "" {
		return
	}
	if strings.HasSuffix(scanner, "-NOTFOUND") || scanner == "NOTFOUND" {
		c.note("  module scanner: clang-scan-deps not found by CMake")
		return
	}
	if filepath.IsAbs(scanner) {
		if _, err := exec.LookPath(scanner); err != nil {
			c.warn("  module scanner unavailable: %s", scanner)
			return
		}
	}
	c.note("  module scanner: %s", scanner)
}

// An empty command with ok=true means the rules file had no C++ scan rule.
// A missing or unreadable rules file leaves scanning status unknown.
func ninjaScanCommand(dir string) (command string, ok bool) {
	f, err := os.Open(filepath.Join(dir, "CMakeFiles", "rules.ninja"))
	if err != nil {
		return "", false
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	inScan := false
	for lines.Scan() {
		line := lines.Text()
		if strings.HasPrefix(line, "rule ") {
			inScan = strings.HasPrefix(line, "rule CXX_SCAN__")
		} else if inScan {
			if cmd, found := strings.CutPrefix(strings.TrimSpace(line), "command = "); found {
				return cmd, true
			}
		}
	}
	return "", lines.Err() == nil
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
