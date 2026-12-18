package cmk

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/clangup"
)

// BuildTools keeps CMake and CTest together when the project pins CMake.
type BuildTools struct {
	CMakeSHA256  string
	CMakeVersion string
	CMakeBin     string
	CTestBin     string
	CMakeBinDir  string // non-empty only when managed by clangup

	NinjaSHA256  string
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
		out = append(out, "cmake:"+bt.CMakeVersion+":"+bt.CMakeBin+":"+bt.CMakeSHA256)
	}
	if bt.NinjaVersion != "" {
		out = append(out, "ninja:"+bt.NinjaVersion+":"+bt.NinjaBin+":"+bt.NinjaSHA256)
	}
	return out
}

func buildToolsFromEnvironment(project *clangup.Project, env *clangup.ProjectEnvironment) *BuildTools {
	bt := &BuildTools{}
	if project != nil {
		bt.CMakeVersion = project.Config.Tools["cmake"]
		bt.NinjaVersion = project.Config.Tools["ninja"]
	}
	if bt.CMakeVersion == "" {
		bt.CMakeBin, _ = exec.LookPath("cmake")
		bt.CTestBin, _ = exec.LookPath("ctest")
	} else if t := env.Tools["cmake"]; t != nil {
		bt.CMakeBin = t.Path
		bt.CMakeBinDir = filepath.Dir(t.Path)
		bt.CTestBin = filepath.Join(bt.CMakeBinDir, "ctest")
		bt.CMakeSHA256 = t.SHA256
	}
	if bt.NinjaVersion == "" {
		bt.NinjaBin, _ = exec.LookPath("ninja")
	} else if t := env.Tools["ninja"]; t != nil {
		bt.NinjaBin = t.Path
		bt.NinjaBinDir = filepath.Dir(t.Path)
		bt.NinjaSHA256 = t.SHA256
	}
	return bt
}

// dependencyID excludes machine-specific installation paths from store keys.
func (bt *BuildTools) dependencyID(id string) string {
	if bt == nil {
		return id
	}
	if bt.CMakeVersion != "" {
		id += "|cmake:" + bt.CMakeVersion + ":" + bt.CMakeSHA256
	}
	if bt.NinjaVersion != "" {
		id += "|ninja:" + bt.NinjaVersion + ":" + bt.NinjaSHA256
	}
	return id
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
