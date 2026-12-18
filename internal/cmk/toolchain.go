package cmk

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

// Toolchain describes the system compilers or a clangup installation.
// ID includes the exact channel release, target and artifact digest so
// dependency stamps change whenever the selected toolchain changes.
type Toolchain struct {
	ID                string
	Selector          string
	DeletedUpstream   bool
	Root              string
	CC                string
	CXX               string
	File              string
	CXXStdlib         string
	StdlibModulesJSON string
	Tools             map[string]string
}

var (
	clangupEnsure = clangup.Ensure
	clangupLocate = clangup.Locate
)

func exactSelector(result *clangup.ResolveResult) string {
	return fmt.Sprintf("%s@%s-%d", result.Channel, result.Version, result.Release)
}

func effectiveSelector(selector string, pin *LockToolchain) string {
	if pin == nil || pin.Selector == "" {
		return selector
	}
	if strings.Contains(selector, "@") {
		return selector
	}
	if strings.HasPrefix(pin.Selector, selector+"@") {
		return pin.Selector
	}
	return selector
}

func toolchainFromResult(result *clangup.ResolveResult) (*Toolchain, error) {
	if result == nil || result.Channel == "" ||
		result.Version == "" || result.Release < 1 || result.Target == "" ||
		result.Install == nil || result.Install.Prefix == "" ||
		result.Install.CC == "" || result.Install.CXX == "" {
		return nil, fmt.Errorf("clangup returned an incomplete ensure result")
	}
	if !fileExists(result.Install.CC) || !fileExists(result.Install.CXX) {
		return nil, fmt.Errorf("clangup toolchain is missing its C/C++ compiler")
	}
	selector := exactSelector(result)
	return &Toolchain{
		ID:                selector + "#" + result.Target + ":sha256:" + result.ArtifactSHA256,
		Selector:          selector,
		DeletedUpstream:   result.RemoteStatus == toolchain.Deleted,
		Root:              result.Install.Prefix,
		CC:                result.Install.CC,
		CXX:               result.Install.CXX,
		File:              result.Install.ToolchainFile,
		CXXStdlib:         result.CXXStdlib(),
		StdlibModulesJSON: result.Install.StdlibModulesJSON,
		Tools:             result.Install.Tools,
	}, nil
}

func toolchainError(err error) error {
	var deleted *clangup.DeletedReleaseError
	if errors.As(err, &deleted) {
		return fmt.Errorf("%w. Run `cmk update toolchain` to upgrade the host toolchain", err)
	}
	return err
}

// resolveToolchain resolves and installs the requested channel through
// clangup's Go consumer API. A floating channel is pinned to the exact release
// and target returned by clangup.
func resolveToolchain(selector string, lock *Lock) (tc *Toolchain, lockDirty bool, err error) {
	if selector == "" {
		tc, err := systemToolchain()
		return tc, false, err
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil, false, fmt.Errorf("clangup toolchains are unavailable on %s", runtime.GOOS)
	}
	lockDirty = lock.dirty
	pin := lock.toolchainFor(runtime.GOOS, runtime.GOARCH)
	requested := effectiveSelector(selector, pin)
	target := pin.Target
	if target == "" {
		target = hostTarget()
	}
	result, err := clangupEnsure(requested, target)
	if err != nil {
		return nil, false, toolchainError(err)
	}
	tc, err = toolchainFromResult(result)
	if err != nil {
		return nil, false, err
	}
	if pin.Selector != tc.Selector ||
		pin.Target != result.Target ||
		pin.ManifestSHA256 != result.ManifestSHA256 ||
		pin.ArtifactSHA256 != result.ArtifactSHA256 {
		*pin = LockToolchain{
			Selector:       tc.Selector,
			Target:         result.Target,
			ManifestSHA256: result.ManifestSHA256,
			ArtifactSHA256: result.ArtifactSHA256,
		}
		lockDirty = true
	}
	return tc, lockDirty, nil
}

// locateToolchain reports an already installed toolchain without changing
// local state. It is used by doctor; a missing installation returns nil.
func locateToolchain(selector string, lock *Lock) (*Toolchain, error) {
	if selector == "" {
		return systemToolchain()
	}
	requested := effectiveSelector(selector, lock.toolchainFor(runtime.GOOS, runtime.GOARCH))
	target := lock.toolchainFor(runtime.GOOS, runtime.GOARCH).Target
	if target == "" {
		target = hostTarget()
	}
	resolved, err := clangupLocate(requested, target)
	if err != nil {
		return nil, toolchainError(err)
	}
	if resolved == nil || resolved.Install == nil {
		return nil, nil
	}
	return toolchainFromResult(resolved)
}

func hostTarget() string { return platform.HostTarget() }

func systemToolchain() (*Toolchain, error) {
	cc := os.Getenv("CC")
	cxx := os.Getenv("CXX")
	if cc == "" && cxx == "" {
		for _, pair := range [][2]string{{"clang", "clang++"}, {"gcc", "g++"}, {"cc", "c++"}} {
			if ccPath, err1 := exec.LookPath(pair[0]); err1 == nil {
				if cxxPath, err2 := exec.LookPath(pair[1]); err2 == nil {
					cc, cxx = ccPath, cxxPath
					break
				}
			}
		}
	} else {
		if cc == "" {
			cc = findCompiler(companionCompiler(cxx, true), "clang", "gcc", "cc")
		}
		if cxx == "" {
			cxx = findCompiler(companionCompiler(cc, false), "clang++", "g++", "c++")
		}
	}
	if cc == "" || cxx == "" {
		return nil, fmt.Errorf("no C/C++ compiler found (set CC/CXX or install clang)")
	}
	verLine := "unknown"
	if out, err := exec.Command(cxx, "--version").Output(); err == nil {
		verLine, _, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	}
	return &Toolchain{
		ID:    "system:" + verLine,
		CC:    cc,
		CXX:   cxx,
		Tools: map[string]string{},
	}, nil
}

func companionCompiler(compiler string, wantC bool) string {
	base := filepath.Base(compiler)
	if wantC {
		switch base {
		case "clang++":
			return "clang"
		case "g++":
			return "gcc"
		case "c++":
			return "cc"
		}
	} else {
		switch base {
		case "clang":
			return "clang++"
		case "gcc":
			return "g++"
		case "cc":
			return "c++"
		}
	}
	return ""
}

func findCompiler(candidates ...string) string {
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	return ""
}

func (tc *Toolchain) command(name string) (string, error) {
	if path := tc.Tools[name]; path != "" && fileExists(path) {
		return path, nil
	}
	if tc.Root != "" {
		path := filepath.Join(tc.Root, "bin", name)
		if fileExists(path) {
			return path, nil
		}
		return "", fmt.Errorf("toolchain %s does not provide %s", tc.Selector, name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s not found on PATH", name)
	}
	return path, nil
}

// Optional compiler tools must come from the selected installation. A
// same-named executable on PATH may belong to a different LLVM release.
func (tc *Toolchain) bundledTool(name string) string {
	if tc == nil || tc.Root == "" {
		return ""
	}
	path, err := tc.command(name)
	if err != nil {
		return ""
	}
	if _, err := exec.LookPath(path); err != nil {
		return ""
	}
	return path
}

func (tc *Toolchain) symbolizer() string {
	if os.Getenv("LLVM_SYMBOLIZER_PATH") != "" {
		return ""
	}
	return tc.bundledTool("llvm-symbolizer")
}

// environment supplies the same tools to the build, recipes, presets and
// developer shells. The caller chooses when to expand the inherited PATH.
func (tc *Toolchain) environment(bt *BuildTools, inheritedPath string, extraBins ...string) map[string]string {
	env := map[string]string{"CC": tc.CC, "CXX": tc.CXX}
	if tc.File != "" {
		env["CMK_TOOLCHAIN_FILE"] = tc.File
	}
	dirs := bt.managedBinDirs()
	if tc.Root != "" {
		dirs = append(dirs, filepath.Join(tc.Root, "bin"))
		// Darwin uses the system archive tools selected by the SDK.
		if runtime.GOOS != "darwin" {
			for _, name := range []string{"ar", "nm", "ranlib"} {
				tool := tc.Tools[name]
				if tool == "" {
					tool = filepath.Join(tc.Root, "bin", "llvm-"+name)
				}
				if fileExists(tool) {
					env[strings.ToUpper(name)] = tool
				}
			}
		}
	}
	if len(dirs)+len(extraBins) > 0 {
		env["PATH"] = prependPath(inheritedPath, append(dirs, extraBins...)...)
	}
	return env
}

// Project PATH entries replace the inherited tail but keep managed tools first.
func (p *Project) toolchainEnv(tc *Toolchain, inheritedPath string, extraBins ...string) map[string]string {
	if path, ok := p.Cfg.Env["PATH"]; ok {
		inheritedPath = expandVars(path, p.vars())
	}
	return tc.environment(p.tools, inheritedPath, extraBins...)
}

// The clangup file sets both compilers unconditionally. When the project
// selects a compiler explicitly, supply only the remaining default. A
// custom toolchain file may also select its own scanner.
func (tc *Toolchain) cmakeArgs(userArgs []string) []string {
	user := map[string]string{}
	collectDefines(user, userArgs, nil)
	userFile, hasFile := user["CMAKE_TOOLCHAIN_FILE"]
	_, hasCC := user["CMAKE_C_COMPILER"]
	_, hasCXX := user["CMAKE_CXX_COMPILER"]
	_, hasChainload := user["VCPKG_CHAINLOAD_TOOLCHAIN_FILE"]
	_, hasScanner := user["CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS"]
	useFile := tc.File != "" && !hasCC && !hasCXX
	chainload := useFile && isVcpkgToolchain(userFile) && !hasChainload

	var args []string
	switch {
	case useFile && !hasFile:
		args = append(args, "-DCMAKE_TOOLCHAIN_FILE="+tc.File)
	case chainload:
		args = append(args, "-DVCPKG_CHAINLOAD_TOOLCHAIN_FILE="+tc.File)
	case hasFile && tc.Root == "" && tc.File == "":
		// CC and CXX remain available as environment defaults.
		return nil
	default:
		if !hasCC {
			args = append(args, "-DCMAKE_C_COMPILER="+tc.CC)
		}
		if !hasCXX {
			args = append(args, "-DCMAKE_CXX_COMPILER="+tc.CXX)
		}
	}
	if !hasCXX && (!hasFile || chainload) && !hasScanner {
		if scanner := tc.bundledTool("clang-scan-deps"); scanner != "" {
			args = append(args, "-DCMAKE_CXX_COMPILER_CLANG_SCAN_DEPS="+scanner)
		}
	}
	return args
}

func isVcpkgToolchain(path string) bool {
	return strings.Contains(strings.ToLower(path), "vcpkg")
}

// Both toolchain defaults and generated presets need CMake's last value
// for each cache entry. Keep the original argv intact for CMake itself.
func collectDefines(dst map[string]string, args []string, skipped func(string)) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if (a == "-D" || a == "--toolchain") && i+1 < len(args) {
			i++
			if a == "--toolchain" {
				dst["CMAKE_TOOLCHAIN_FILE"] = args[i]
				continue
			}
			a += args[i]
		}
		if path, ok := strings.CutPrefix(a, "--toolchain="); ok {
			dst["CMAKE_TOOLCHAIN_FILE"] = path
			continue
		}
		if !strings.HasPrefix(a, "-D") {
			if skipped != nil {
				skipped(a)
			}
			continue
		}
		if key, value, ok := strings.Cut(a[2:], "="); ok {
			name, _, _ := strings.Cut(key, ":")
			dst[name] = value
		}
	}
}

func definesVar(args []string, name string) bool {
	defines := map[string]string{}
	collectDefines(defines, args, nil)
	_, ok := defines[name]
	return ok
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
