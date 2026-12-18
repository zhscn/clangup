package cmk

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhscn/clangup/internal/clangup/tools"
)

// BuildTools holds the resolved cmake, ctest, and ninja executables for a
// project. When cmake.version or cmake.ninja is set in cmk.yaml, the tool is
// downloaded into the shared tools directory and pinned in cmk.lock; otherwise
// it resolves from PATH.
type BuildTools struct {
	CMakeVersion string
	CMakeBin     string
	CTestBin     string
	CMakeBinDir  string // non-empty only when managed by clangup

	NinjaVersion string
	NinjaBin     string
	NinjaBinDir  string // non-empty only when managed by clangup
}

func (bt *BuildTools) cmakeBin() string {
	if bt != nil && bt.CMakeBin != "" {
		return bt.CMakeBin
	}
	return "cmake"
}

func (bt *BuildTools) ctestBin() string {
	if bt != nil && bt.CTestBin != "" {
		return bt.CTestBin
	}
	return "ctest"
}

func (bt *BuildTools) ninjaBin() string {
	if bt != nil && bt.NinjaBin != "" {
		return bt.NinjaBin
	}
	return "ninja"
}

// managedBinDirs returns the bin directories of managed build tools (cmake,
// ninja) in precedence order so callers can prepend them to PATH.
func (bt *BuildTools) managedBinDirs() []string {
	if bt == nil {
		return nil
	}
	var dirs []string
	if bt.CMakeBinDir != "" {
		dirs = append(dirs, bt.CMakeBinDir)
	}
	if bt.NinjaBinDir != "" && bt.NinjaBinDir != bt.CMakeBinDir {
		dirs = append(dirs, bt.NinjaBinDir)
	}
	return dirs
}

func (bt *BuildTools) stampEntries() []string {
	if bt == nil {
		return nil
	}
	var out []string
	if bt.CMakeVersion != "" {
		out = append(out, "cmake:"+bt.CMakeVersion+":"+bt.CMakeBin)
	}
	if bt.NinjaVersion != "" {
		out = append(out, "ninja:"+bt.NinjaVersion+":"+bt.NinjaBin)
	}
	return out
}

type buildTool struct {
	name, version, field string
}

func requestedTools(cfg *Config) []buildTool {
	if cfg == nil {
		cfg = &Config{}
	}
	return []buildTool{
		{"cmake", cfg.Configure.Version, "cmake.version"},
		{"ninja", cfg.Configure.Ninja, "cmake.ninja"},
	}
}

func resolveBuildTools(cfg *Config, lock *Lock) (*BuildTools, bool, error) {
	return buildToolPaths(cfg, lock, true)
}

// Doctor uses the same path selection without installing tools or changing pins.
func buildToolPaths(cfg *Config, lock *Lock, install bool) (*BuildTools, bool, error) {
	bt := &BuildTools{}
	dirty := false
	for _, tool := range requestedTools(cfg) {
		if tool.version == "" {
			if tool.name == "cmake" {
				bt.CMakeBin, _ = exec.LookPath("cmake")
				bt.CTestBin, _ = exec.LookPath("ctest")
			} else {
				bt.NinjaBin, _ = exec.LookPath("ninja")
			}
			continue
		}
		pin := lock.toolPin(tool.name, runtime.GOOS, runtime.GOARCH)
		if pin != nil && !pin.Matches(tool.version) {
			pin = nil
		}
		var found *tools.Installation
		var err error
		if install {
			found, err = tools.Ensure(tool.name, tool.version, pin)
		} else {
			found, err = tools.Locate(tool.name, tool.version)
		}
		if err != nil {
			return bt, dirty, err
		}
		if tool.name == "cmake" {
			bt.CMakeVersion = tool.version
		} else {
			bt.NinjaVersion = tool.version
		}
		if found == nil {
			continue
		}
		if pin != nil && pin.SHA256 != found.SHA256 {
			return bt, dirty, fmt.Errorf("installed %s@%s does not match cmk.lock", tool.name, tool.version)
		}
		if install && lock != nil && pin == nil {
			*lock.toolFor(tool.name, runtime.GOOS, runtime.GOARCH) = found.Pin
			dirty = true
		}
		if tool.name == "cmake" {
			bt.CMakeBin = found.Path
			bt.CMakeBinDir = filepath.Dir(found.Path)
			bt.CTestBin = filepath.Join(bt.CMakeBinDir, "ctest")
		} else {
			bt.NinjaBin = found.Path
			bt.NinjaBinDir = filepath.Dir(found.Path)
		}
	}
	return bt, dirty, nil
}

func verifyLockedTools(cfg *Config, lock *Lock) error {
	for _, tool := range requestedTools(cfg) {
		if tool.version == "" {
			continue
		}
		pin := lock.toolPin(tool.name, runtime.GOOS, runtime.GOARCH)
		if pin == nil || !pin.Matches(tool.version) {
			return fmt.Errorf("--locked: cmk.lock does not match %s in cmk.yaml; run `cmk config` (or `cmk update %s`) and commit the lock", tool.field, tool.name)
		}
	}
	return nil
}

// prependPath prepends dirs ahead of existingPath without duplicates.
func prependPath(existingPath string, dirs ...string) string {
	var parts []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		parts = append(parts, d)
	}
	for _, d := range filepath.SplitList(existingPath) {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		parts = append(parts, d)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

// --- Post-hoc CMakeCache.txt tool detection ---

// readCMakeCacheVar returns the value of a single CMakeCache.txt entry
// (KEY:TYPE=VALUE) if present.
func readCMakeCacheVar(buildDir, key string) (string, bool) {
	file, err := os.Open(filepath.Join(buildDir, "CMakeCache.txt"))
	if err != nil {
		return "", false
	}
	defer file.Close()
	prefix := key + ":"
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		if _, val, ok := strings.Cut(line[len(prefix):], "="); ok {
			return val, true
		}
	}
	return "", false
}

func sameExecutablePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(ca)
	rb, err2 := filepath.EvalSymlinks(cb)
	return err1 == nil && err2 == nil && ra == rb
}

// cacheModifiedOutsideCMK reports whether CMakeCache.txt is newer than cmk's
// configure stamp.
func cacheModifiedOutsideCMK(buildDir string) bool {
	cacheInfo, err := os.Stat(filepath.Join(buildDir, "CMakeCache.txt"))
	if err != nil {
		return false
	}
	stampInfo, err := os.Stat(filepath.Join(buildDir, injectionStampFile))
	if err != nil {
		return false
	}
	return cacheInfo.ModTime().After(stampInfo.ModTime())
}

// cacheToolMismatch reports whether CMakeCache.txt was configured by a
// different cmake or ninja than the managed tools expected by cmk.
func cacheToolMismatch(buildDir string, bt *BuildTools, generator string) string {
	if bt == nil {
		return ""
	}
	if bt.CMakeBinDir != "" {
		if got, ok := readCMakeCacheVar(buildDir, "CMAKE_COMMAND"); ok && !sameExecutablePath(got, bt.CMakeBin) {
			return fmt.Sprintf("CMakeCache.txt was configured by %s instead of managed cmake %s", got, bt.CMakeVersion)
		}
	}
	if bt.NinjaBinDir != "" && strings.HasPrefix(strings.ToLower(generator), "ninja") {
		if got, ok := readCMakeCacheVar(buildDir, "CMAKE_MAKE_PROGRAM"); ok && !sameExecutablePath(got, bt.NinjaBin) {
			return fmt.Sprintf("CMakeCache.txt uses %s instead of managed ninja %s", got, bt.NinjaVersion)
		}
	}
	return ""
}
