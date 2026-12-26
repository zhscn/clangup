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
// ID includes the exact component release, target and artifact digest so
// dependency stamps change whenever the selected toolchain changes.
type Toolchain struct {
	ID       string
	Selector string
	Config   *clangup.Configuration
	Root     string
	CC       string
	CXX      string
	File     string
	Tools    map[string]string
}

var (
	clangupEnsure = clangup.Ensure
	clangupLocate = clangup.Locate
)

func effectiveSelector(selector, pin string) string {
	if selector != "" && strings.HasPrefix(pin, selector+"@") {
		return pin
	}
	return selector
}

func componentPin(r *clangup.ResolveResult) ComponentPin {
	if r == nil {
		return ComponentPin{}
	}
	return ComponentPin{Selector: r.ExactSelector(), ManifestSHA256: r.ManifestSHA256, ArtifactSHA256: r.ArtifactSHA256}
}

// The compiler belongs to the host. Runtime and sysroot digests identify
// artifacts for a particular target, even when release numbers match.
func (pin *LockToolchain) resolve(selector, target string, resolve func(string, string) (*clangup.ResolveResult, error)) (*clangup.ResolveResult, error) {
	var part ComponentPin
	switch toolchain.KindOf(selector) {
	case toolchain.Compiler:
		part = pin.Compiler
	case toolchain.Runtime:
		if pin.Target == target {
			part = pin.Runtime
		}
	case toolchain.Sysroot:
		if pin.Target == target {
			part = pin.Sysroot
		}
	}
	selected := effectiveSelector(selector, part.Selector)
	r, err := resolve(selected, target)
	if err != nil || r == nil {
		return r, err
	}
	if selected != r.Component && selected != r.ExactSelector() || r.Target != target {
		return nil, fmt.Errorf("unexpected component for %s on %s", selected, target)
	}
	if part.Selector != selected {
		return r, nil
	}
	if (part.ManifestSHA256 != "" && part.ManifestSHA256 != r.ManifestSHA256) ||
		(part.ArtifactSHA256 != "" && part.ArtifactSHA256 != r.ArtifactSHA256) {
		return nil, fmt.Errorf("%s for %s differs from the digests in %s", part.Selector, target, lockFileName)
	}
	return r, nil
}

func configurationPin(v *clangup.Configuration) LockToolchain {
	return LockToolchain{
		Target: v.Target, Linkage: v.Linkage,
		Compiler: componentPin(v.Compiler), Runtime: componentPin(v.Runtime), Sysroot: componentPin(v.Sysroot),
	}
}

func toolchainError(err error) error {
	var deleted *clangup.DeletedReleaseError
	if errors.As(err, &deleted) {
		return fmt.Errorf("%w. Run `cmk update toolchain` to update the selected components", err)
	}
	return err
}

func resolveToolchain(spec compilerSpec, lock *Lock) (*Toolchain, bool, error) {
	return configuredToolchain(spec, lock, true)
}

func locateToolchain(spec compilerSpec, lock *Lock) (*Toolchain, error) {
	tc, _, err := configuredToolchain(spec, lock, false)
	return tc, err
}

func configuredToolchain(spec compilerSpec, lock *Lock, install bool) (*Toolchain, bool, error) {
	if spec.Compiler == "" {
		tc, err := systemToolchain()
		if err == nil && install && lock != nil {
			if pin := lock.Toolchains[platform.Host()]; pin != nil && !pin.empty() {
				delete(lock.Toolchains, platform.Host())
				return tc, true, nil
			}
		}
		return tc, false, err
	}
	pin := lock.hostToolchain()
	resolve := clangupLocate
	if install {
		resolve = clangupEnsure
	}
	v, err := clangup.Configure(clangup.Config(spec), func(selector, target string) (*clangup.ResolveResult, error) {
		return pin.resolve(selector, target, resolve)
	})
	if err != nil {
		return nil, false, toolchainError(err)
	}
	if v == nil {
		return nil, false, nil
	}
	if !fileExists(v.CC) || !fileExists(v.CXX) {
		return nil, false, fmt.Errorf("clangup toolchain is missing its C/C++ compiler")
	}
	next := configurationPin(v)
	tc := &Toolchain{
		ID:       next.Compiler.Selector + "#" + v.Target + ":sha256:" + v.ID,
		Selector: next.Compiler.Selector, Config: v,
		Root: v.Compiler.Install.Prefix, CC: v.CC, CXX: v.CXX, Tools: v.Compiler.Install.Tools,
	}
	if err := tc.adapt(v, install); err != nil {
		return nil, false, err
	}
	dirty := *pin != next
	if install {
		*pin = next
	}
	return tc, dirty, nil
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

func (tc *Toolchain) hasSysroot() bool {
	return tc != nil && tc.Config != nil && tc.Config.Sysroot != nil
}

// Override pkg-config's built-in host search path even when the target
// contains no .pc files. Project and recipe dependencies use PKG_CONFIG_PATH.
func sysrootPkgDirs(root string) string {
	return strings.Join([]string{root + "/usr/lib64/pkgconfig", root + "/usr/lib/pkgconfig", root + "/usr/share/pkgconfig"}, ":")
}

func (tc *Toolchain) configurePkg(env map[string]string) {
	if !tc.hasSysroot() {
		return
	}
	root := tc.Config.Sysroot.Install.Prefix
	if pkgPath := env["PKG_CONFIG_PATH"]; pkgPath != "" {
		// cmk installs dependencies under absolute host paths. Re-rooting
		// these prefixes would produce nonexistent include and library paths.
		env["PKG_CONFIG_LIBDIR"] = pkgPath
		env["PKG_CONFIG_SYSROOT_DIR"] = ""
	} else {
		env["PKG_CONFIG_PATH"] = ""
		env["PKG_CONFIG_LIBDIR"] = sysrootPkgDirs(root)
		env["PKG_CONFIG_SYSROOT_DIR"] = root
	}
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
				if tool := tc.Tools[name]; tool != "" && fileExists(tool) {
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

// The generated toolchain file sets both compilers unconditionally. When the project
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
