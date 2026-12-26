package cmk

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhscn/clangup/internal/clangup"
)

func adapterDir() string {
	return filepath.Join(cacheDir(), "toolchains")
}

// Clang searches for configuration relative to its executable. A symlink to
// the host driver resolves back into the unconfigured toolchain.
func linkDriver(src, dst string) error {
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	if err = os.Link(real, dst); err == nil {
		return nil
	}
	in, err := os.Open(real)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// A recipe may use one driver invocation for both compilation and linking.
// Keep the common target options once and preserve their order.
func driverArgs(compile, link []string) []string {
	args := slices.Clone(compile)
	for _, arg := range link {
		if !slices.Contains(compile, arg) {
			args = append(args, arg)
		}
	}
	return args
}

// The adapter contains local paths. Relocating an installation changes
// the adapter directory while preserving the portable configuration ID.
func (tc *Toolchain) adapt(v *clangup.Configuration, create bool) error {
	h := sha256.New()
	fmt.Fprintf(h, "cmk-driver/v2\x00%s\x00%s\x00%s\x00%s", v.ID, tc.Root, v.CC, v.CXX)
	for _, r := range []*clangup.ResolveResult{v.Runtime, v.Sysroot} {
		if r != nil {
			fmt.Fprintf(h, "\x00%s", r.Install.Prefix)
		}
	}
	dir := filepath.Join(adapterDir(), fmt.Sprintf("%x", h.Sum(nil)[:16]))
	tc.File = filepath.Join(dir, "toolchain.cmake")
	adapted := len(v.CompileFlags)+len(v.LinkFlags)+len(v.CCompileFlags)+len(v.CLinkFlags) > 0
	if adapted {
		tc.Root = dir
		driver := v.Compiler.Component
		cxx := "g++"
		if driver == "clang" {
			if strings.Contains(v.Target, "-linux-") {
				driver = v.Target + "-clang"
			}
			cxx = driver + "++"
		}
		tc.CC = filepath.Join(dir, "bin", driver)
		tc.CXX = filepath.Join(dir, "bin", cxx)
	}
	if !create || fileExists(tc.File) {
		return nil
	}
	lock, err := lockAdapters()
	if err != nil {
		return err
	}
	defer unlockFile(lock)
	if fileExists(tc.File) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".cmk-toolchain-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if adapted {
		if err := tc.writeDrivers(stage, v); err != nil {
			return err
		}
	} else if err := os.Symlink(filepath.Join(tc.Root, "bin"), filepath.Join(stage, "bin")); err != nil {
		return err
	}
	if err := tc.writeCMakeToolchain(stage, v); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

func (tc *Toolchain) writeDrivers(dir string, v *clangup.Configuration) error {
	host := v.Compiler.Install.Prefix
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		return err
	}
	// Hard-linked Clang drivers and GCC wrapper scripts survive an uninstall.
	// Keep a direct reference that clean --prune can check offline.
	if err := os.Symlink(v.CC, filepath.Join(dir, ".compiler")); err != nil {
		return err
	}
	c := driverArgs(v.CCompileFlags, v.CLinkFlags)
	cxx := driverArgs(v.CompileFlags, v.LinkFlags)
	if v.Compiler.Component == "gcc" {
		for name, args := range map[string][]string{"gcc": append([]string{v.CC}, c...), "g++": append([]string{v.CXX}, cxx...)} {
			script := "#!/bin/sh\nexec " + shellQuote(args) + " \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
				return err
			}
		}
	} else {
		if err := os.Symlink(v.Runtime.Install.Prefix, filepath.Join(dir, "runtime")); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(host, "lib"), filepath.Join(dir, "lib")); err != nil {
			return err
		}
		if err := linkDriver(v.CC, filepath.Join(bin, "clang")); err != nil {
			return err
		}
		aliases := []string{"clang++"}
		if filepath.Base(tc.CC) != "clang" {
			aliases = append(aliases, filepath.Base(tc.CC), filepath.Base(tc.CXX))
		}
		for _, name := range aliases {
			if err := linkDriver(filepath.Join(bin, "clang"), filepath.Join(bin, name)); err != nil {
				return err
			}
		}
		for name, args := range map[string][]string{"clang": c, "clang++": cxx} {
			var cfg strings.Builder
			cfg.WriteString("--start-no-unused-arguments\n")
			for _, arg := range args {
				cfg.WriteString(shellQuote([]string{arg}) + "\n")
			}
			cfg.WriteString("--end-no-unused-arguments\n")
			if err := os.WriteFile(filepath.Join(bin, name+".cfg"), []byte(cfg.String()), 0644); err != nil {
				return err
			}
		}
	}
	entries, err := os.ReadDir(filepath.Join(host, "bin"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "clang" || name == "clang++" || name == filepath.Base(tc.CC) || name == filepath.Base(tc.CXX) || strings.HasSuffix(name, ".cfg") {
			continue
		}
		if err := os.Symlink(filepath.Join(host, "bin", name), filepath.Join(bin, name)); err != nil {
			return err
		}
	}
	return nil
}

func (tc *Toolchain) writeCMakeToolchain(dir string, v *clangup.Configuration) error {
	var b strings.Builder
	tool := func(key, path string) {
		fmt.Fprintf(&b, "set(%s \"${CMAKE_CURRENT_LIST_DIR}/bin/%s\")\n", key, filepath.Base(path))
	}
	tool("CMAKE_C_COMPILER", tc.CC)
	tool("CMAKE_CXX_COMPILER", tc.CXX)
	tool("CMAKE_ASM_COMPILER", tc.CC)
	for _, name := range []string{"ar", "ranlib", "nm"} {
		if path := tc.Tools[name]; path != "" && strings.Contains(v.Target, "-linux-") {
			tool("CMAKE_"+strings.ToUpper(name), path)
		}
	}
	if path := tc.Tools["clang-scan-deps"]; path != "" {
		b.WriteString("if(NOT DEFINED CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS)\n")
		tool("CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", path)
		b.WriteString("endif()\n")
	}
	if v.Target != hostTarget() {
		arch, _, _ := strings.Cut(v.Target, "-")
		fmt.Fprintf(&b, "set(CMAKE_SYSTEM_NAME Linux)\nset(CMAKE_SYSTEM_PROCESSOR %s)\n", arch)
	}
	if v.Sysroot != nil {
		if err := os.Symlink(v.Sysroot.Install.Prefix, filepath.Join(dir, "sysroot")); err != nil {
			return err
		}
		b.WriteString(`set(CMAKE_SYSROOT "${CMAKE_CURRENT_LIST_DIR}/sysroot")
set(CMAKE_FIND_ROOT_PATH_MODE_PROGRAM NEVER)
set(CMAKE_FIND_ROOT_PATH_MODE_LIBRARY ONLY)
set(CMAKE_FIND_ROOT_PATH_MODE_INCLUDE ONLY)
set(CMAKE_FIND_ROOT_PATH_MODE_PACKAGE ONLY)
set(PKG_CONFIG_USE_CMAKE_PREFIX_PATH FALSE)
if(NOT "$ENV{CMK_TOOLCHAIN_FILE}" STREQUAL "${CMAKE_CURRENT_LIST_FILE}" OR NOT DEFINED ENV{PKG_CONFIG_LIBDIR})
  unset(ENV{PKG_CONFIG_PATH})
  set(ENV{PKG_CONFIG_SYSROOT_DIR} "${CMAKE_SYSROOT}")
`)
		fmt.Fprintf(&b, "  set(ENV{PKG_CONFIG_LIBDIR} \"%s\")\nendif()\n", sysrootPkgDirs("${CMAKE_SYSROOT}"))
	}
	return os.WriteFile(filepath.Join(dir, "toolchain.cmake"), []byte(b.String()), 0644)
}

// Standalone recipes use the same adapter as managed projects.
func newToolchainCommand() *cobra.Command {
	var spec compilerSpec
	cmd := &cobra.Command{
		Use:   "toolchain <compiler[@version-release]>",
		Short: "Prepare a CMake and recipe toolchain directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec.Compiler = args[0]
			tc, _, err := resolveToolchain(spec, &Lock{})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), filepath.Dir(tc.File))
			return nil
		},
	}
	(*clangup.Config)(&spec).BindFlags(cmd)
	registerRuntimeCompletions(cmd)
	return cmd
}
