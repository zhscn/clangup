package clangup

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhscn/clangup/internal/abi"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

// Config selects the compiler for the host and libraries for the target.
// Each component can be pinned independently.
type Config struct {
	Compiler string `yaml:"compiler" json:"compiler"`
	Runtime  string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Sysroot  string `yaml:"sysroot,omitempty" json:"sysroot,omitempty"`
	Target   string `yaml:"target,omitempty" json:"target,omitempty"`
	Linkage  string `yaml:"linkage,omitempty" json:"linkage,omitempty"`
}

func (c Config) Normalize(host string) (Config, error) {
	if err := toolchain.ValidateSelector(c.Compiler, toolchain.Compiler); err != nil {
		return c, err
	}
	if c.Target == "" {
		c.Target = host
	}
	if !toolchain.Supports(c.Compiler, host) {
		return c, fmt.Errorf("unsupported compiler host %q", host)
	}
	if c.Linkage != "" && c.Linkage != "static" && c.Linkage != "shared" {
		return c, fmt.Errorf("invalid runtime linkage %q", c.Linkage)
	}
	compiler, _, _ := strings.Cut(c.Compiler, "@")
	if compiler == "gcc" {
		if c.Runtime != "" || c.Sysroot != "" || c.Target != host {
			return c, fmt.Errorf("GCC uses its native target and bundled runtime")
		}
		if c.Linkage == "" {
			c.Linkage = "shared"
		}
		return c, nil
	}
	if c.Runtime == "" {
		if c.Sysroot != "" || c.Linkage != "" || c.Target != host {
			return c, fmt.Errorf("Clang cross compilation, sysroot and linkage require a runtime")
		}
		return c, nil
	}
	if err := toolchain.ValidateSelector(c.Runtime, toolchain.Runtime); err != nil {
		return c, err
	}
	if c.Target == "source" || !toolchain.Supports(c.Runtime, c.Target) {
		return c, fmt.Errorf("%s cannot use %s for %s", c.Compiler, c.Runtime, c.Target)
	}
	if c.Linkage == "" {
		c.Linkage = "static"
	}
	if (c.Target == "arm64-apple-darwin" || host == "arm64-apple-darwin") && (host != c.Target || c.Linkage != "static") {
		return c, fmt.Errorf("Darwin requires a native host and static libc++")
	}
	if c.Sysroot != "" {
		if err := toolchain.ValidateSelector(c.Sysroot, toolchain.Sysroot); err != nil {
			return c, err
		}
		if !toolchain.Supports(c.Sysroot, c.Target) {
			return c, fmt.Errorf("sysroot %s does not support %s", c.Sysroot, c.Target)
		}
	} else if c.Target != host {
		return c, fmt.Errorf("cross target %s requires a sysroot", c.Target)
	}
	return c, nil
}

type Configuration struct {
	ID                string         `json:"id"`
	Target            string         `json:"target"`
	Linkage           string         `json:"linkage,omitempty"`
	Compiler          *ResolveResult `json:"toolchain"`
	Runtime           *ResolveResult `json:"runtime,omitempty"`
	Sysroot           *ResolveResult `json:"sysroot,omitempty"`
	CC                string         `json:"cc"`
	CXX               string         `json:"cxx"`
	CompileFlags      []string       `json:"compile_flags"`
	LinkFlags         []string       `json:"link_flags"`
	CCompileFlags     []string       `json:"c_compile_flags"`
	CLinkFlags        []string       `json:"c_link_flags"`
	StdlibModulesJSON string         `json:"stdlib_modules_json,omitempty"`
}

func (r *ResolveResult) ExactSelector() string {
	return fmt.Sprintf("%s@%s-%d", r.Component, r.Version, r.Release)
}

// Configure computes driver arguments from component identities and paths.
// The resolver controls installation. Locate returns nil for missing inputs.
func Configure(c Config, resolve func(string, string) (*ResolveResult, error)) (*Configuration, error) {
	host := platform.HostTarget()
	c, err := c.Normalize(host)
	if err != nil {
		return nil, err
	}
	v := &Configuration{Target: c.Target, Linkage: c.Linkage}
	h := sha256.New()
	fmt.Fprintf(h, "config/v5 %s %s\n", c.Target, c.Linkage)
	for _, part := range []struct {
		selector, target string
		out              **ResolveResult
	}{
		{c.Compiler, host, &v.Compiler}, {c.Runtime, c.Target, &v.Runtime}, {c.Sysroot, c.Target, &v.Sysroot},
	} {
		if part.selector == "" {
			continue
		}
		r, err := resolve(part.selector, part.target)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, nil
		}
		if r.Install == nil || r.Install.Prefix == "" || r.Target != part.target || (part.selector != r.Component && part.selector != r.ExactSelector()) {
			return nil, fmt.Errorf("invalid installation for %s on %s", part.selector, part.target)
		}
		*part.out = r
		fmt.Fprintf(h, "%s %s %s %s\n", r.ExactSelector(), r.Target, r.ManifestSHA256, r.ArtifactSHA256)
	}
	inst := v.Compiler.Install
	v.ID = fmt.Sprintf("%x", h.Sum(nil))
	v.CC, v.CXX = inst.CC, inst.CXX
	v.CompileFlags, v.LinkFlags = []string{}, []string{}
	v.CCompileFlags, v.CLinkFlags = []string{}, []string{}
	if v.Compiler.Component == "gcc" && v.Linkage == "static" {
		v.CLinkFlags = []string{"-static-libgcc"}
		v.LinkFlags = []string{"-static-libstdc++", "-static-libgcc"}
	}
	if v.Runtime != nil {
		if sdk := v.Runtime.SDK; sdk != nil {
			if sdk.Compiler != v.Compiler.Component || sdk.CompilerVersion != v.Compiler.Version {
				return nil, fmt.Errorf("%s requires %s@%s, got %s", v.Runtime.ExactSelector(), sdk.Compiler, sdk.CompilerVersion, v.Compiler.ExactSelector())
			}
			if !slices.Contains(sdk.Linkages, v.Linkage) {
				return nil, fmt.Errorf("%s does not support %s linkage", v.Runtime.ExactSelector(), v.Linkage)
			}
			if root := v.Sysroot; root != nil {
				expected, ok := sdk.SysrootFor(root.Component)
				if !ok {
					return nil, fmt.Errorf("%s does not support sysroot %s", v.Runtime.ExactSelector(), root.ExactSelector())
				}
				if root.Version != expected.Version {
					return nil, fmt.Errorf("%s requires sysroot %s@%s, got %s", v.Runtime.ExactSelector(), root.Component, expected.Version, root.ExactSelector())
				}
				var baseline *abi.Baseline
				if root.SDK != nil {
					baseline = root.SDK.ABI
				}
				if !expected.ABI.Equal(baseline) {
					return nil, fmt.Errorf("%s and %s have inconsistent Linux ABI metadata", v.Runtime.ExactSelector(), root.ExactSelector())
				}
			}
		} else if v.Compiler.Version != v.Runtime.Version {
			return nil, fmt.Errorf("Clang %s and libc++ %s must have the same LLVM version", v.Compiler.Version, v.Runtime.Version)
		}
		v.libcxxFlags()
	}
	return v, nil
}

// Compile and link actions can run independently. Both need the target,
// runtime search path and sysroot. Only C++ uses the libc++ headers.
func (v *Configuration) libcxxFlags() {
	rt := v.Runtime.Install.Prefix
	lib := toolchain.RuntimeLibDir(rt, v.Target)
	linux := strings.Contains(v.Target, "-linux-")
	v.StdlibModulesJSON = filepath.Join(lib, "libc++.modules.json")
	common := []string{"--target=" + v.Target, "-B" + lib}
	if v.Sysroot != nil {
		if sdk := v.Sysroot.SDK; sdk != nil && sdk.ABI != nil {
			common = append(common, "-march="+sdk.ABI.CPU)
		}
		root := v.Sysroot.Install.Prefix
		common = append(common, "--sysroot="+root, "--gcc-toolchain="+filepath.Join(root, "usr"))
	}
	if linux {
		common = append(common, "-resource-dir="+filepath.Join(rt, "resource"))
	}
	v.CCompileFlags = append([]string{}, common...)
	v.CompileFlags = append(v.CompileFlags, common...)
	v.CompileFlags = append(v.CompileFlags, "-nostdinc++", "-isystem"+toolchain.RuntimeHeaderDir(rt, v.Target))
	if linux {
		v.CompileFlags = append(v.CompileFlags, "-isystem"+filepath.Join(rt, "include/c++/v1"))
	}
	omp := "-isystem" + filepath.Join(rt, "include")
	v.CompileFlags = append(v.CompileFlags, omp)
	v.CCompileFlags = append(v.CCompileFlags, omp)
	if linux {
		// The target resource directory contains compiler-rt. Builtin
		// headers come from the compiler and follow the C++ headers.
		major, _, _ := strings.Cut(v.Compiler.Version, ".")
		header := "-isystem" + filepath.Join(v.Compiler.Install.Prefix, "lib/clang", major, "include")
		v.CCompileFlags = append(v.CCompileFlags, header)
		v.CompileFlags = append(v.CompileFlags, header)
	}
	v.CLinkFlags = append(common, "-L"+lib)
	if linux {
		v.CLinkFlags = append(v.CLinkFlags, "-fuse-ld=lld", "--rtlib=compiler-rt", "--unwindlib=libunwind")
		if v.Linkage == "static" {
			v.CLinkFlags = append(v.CLinkFlags, "-static-libgcc")
			if v.Sysroot != nil && v.Sysroot.Component == "musl" {
				v.CLinkFlags = append(v.CLinkFlags, "-static")
			}
		}
	}
	v.LinkFlags = append(v.LinkFlags, v.CLinkFlags...)
	v.LinkFlags = append(v.LinkFlags, "-stdlib=libc++")
	if !linux {
		v.LinkFlags = append(v.LinkFlags, "-lc++abi")
	} else if v.Linkage == "static" {
		v.LinkFlags = append(v.LinkFlags, "-static-libstdc++")
	}
}

// BindFlags exposes the same component selections in clangup config and cmk toolchain.
func (cfg *Config) BindFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&cfg.Target, "target", "", "target triple (defaults to host)")
	cmd.Flags().StringVar(&cfg.Runtime, "runtime", "", "target runtime, e.g. libcxx@23.1.8-1")
	cmd.Flags().StringVar(&cfg.Sysroot, "sysroot", "", "target sysroot, e.g. el8@2026.12.1-1")
	cmd.Flags().StringVar(&cfg.Linkage, "linkage", "", "runtime linkage (static or shared)")
}

func newConfigCommand() *cobra.Command {
	var cfg Config
	var format string
	cmd := &cobra.Command{
		Use:   "config <compiler[@version-release]>",
		Short: "Resolve compiler paths and target arguments",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateOutputFormat(format); err != nil {
				return invalidRequest(err)
			}
			cfg.Compiler = args[0]
			if _, err := cfg.Normalize(platform.HostTarget()); err != nil {
				return invalidRequest(err)
			}
			view, err := Configure(cfg, Ensure)
			if err != nil {
				return installFailure(err)
			}
			if format == "json" {
				return writeJSON(cmd, view)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "cc: %s\ncxx: %s\ntarget: %s\nlinkage: %s\n", view.CC, view.CXX, view.Target, view.Linkage)
			fmt.Fprintf(out, "compile_flags: %q\nlink_flags: %q\nc_compile_flags: %q\nc_link_flags: %q\n", view.CompileFlags, view.LinkFlags, view.CCompileFlags, view.CLinkFlags)
			return nil
		},
	}
	cfg.BindFlags(cmd)
	cmd.Flags().StringVar(&format, "format", "json", outputFormatHelp)
	return cmd
}
