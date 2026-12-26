package toolchain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Kind string

const (
	Compiler Kind = "toolchain"
	Runtime  Kind = "runtime"
	Sysroot  Kind = "sysroot"
)

func KindOf(selector string) Kind {
	name, _, _ := strings.Cut(selector, "@")
	switch name {
	case "clang", "gcc":
		return Compiler
	case "libcxx":
		return Runtime
	case "el7", "el8", "musl":
		return Sysroot
	}
	return ""
}

func ValidateSelector(selector string, kind Kind) error {
	_, exact, pinned := strings.Cut(selector, "@")
	if kind == "" {
		return fmt.Errorf("unknown component %q", selector)
	}
	if KindOf(selector) != kind || pinned && !exactReleasePattern.MatchString(exact) {
		return fmt.Errorf("invalid %s selector %q", kind, selector)
	}
	return nil
}

func Supports(component, target string) bool {
	const x = "x86_64-unknown-linux-gnu"
	const a = "aarch64-unknown-linux-gnu"
	gnu := target == x || target == a
	musl := target == "aarch64-unknown-linux-musl" || target == "x86_64-unknown-linux-musl"
	name, _, _ := strings.Cut(component, "@")
	switch name {
	case "clang", "gcc":
		return gnu || target == "arm64-apple-darwin"
	case "libcxx":
		return target == "source" || gnu || musl || target == "arm64-apple-darwin"
	case "el7":
		return target == x
	case "el8":
		return target == a
	case "musl":
		return musl
	}
	return false
}

func Destination(root, component, exact, target string) string {
	return filepath.Join(root, string(KindOf(component))+"s", component, exact, target)
}

// LLVM installs target-specific libraries and configuration headers under
// the canonical triple on Linux. Darwin uses a single SDK layout.
func RuntimeLibDir(prefix, target string) string {
	if target == "arm64-apple-darwin" {
		return filepath.Join(prefix, "lib")
	}
	return filepath.Join(prefix, "lib", target)
}

func RuntimeHeaderDir(prefix, target string) string {
	if target == "arm64-apple-darwin" {
		return filepath.Join(prefix, "include/c++/v1")
	}
	return filepath.Join(prefix, "include", target, "c++/v1")
}

func checkPayload(root, component, target string) error {
	var files []string
	switch KindOf(component) {
	case Compiler:
		cc, cxx := CompilerPaths(component)
		files = []string{cc, cxx}
	case Runtime:
		if target == "source" {
			files = []string{"build-linux.sh", "version", "llvm/LICENSE.TXT", "llvm/runtimes/CMakeLists.txt"}
			for _, name := range []string{"libcxx", "libcxxabi", "libunwind", "compiler-rt", "openmp"} {
				files = append(files, filepath.Join("llvm", name, "CMakeLists.txt"))
			}
			break
		}
		lib := RuntimeLibDir("", target)
		files = []string{
			filepath.Join(RuntimeHeaderDir("", target), "__config_site"),
			"include/c++/v1/vector", "include/omp.h", "share/libc++/v1/std.cppm", "share/libc++/v1/std.compat.cppm",
			filepath.Join(lib, "libc++.a"), filepath.Join(lib, "libc++.modules.json"), filepath.Join(lib, "libomp.a"),
		}
		if target != "arm64-apple-darwin" {
			files = append(files, "version")
			if strings.HasSuffix(target, "-gnu") {
				files = append(files, filepath.Join("resource/lib", target, "libclang_rt.msan.a"))
			}
			for _, file := range []string{"libc++abi.a", "libunwind.a", "libc++.so", "libc++abi.so", "libunwind.so", "libomp.so"} {
				files = append(files, filepath.Join(lib, file))
			}
			for _, file := range []string{"libclang_rt.builtins.a", "clang_rt.crtbegin.o", "clang_rt.crtend.o",
				"libclang_rt.asan.a", "libclang_rt.profile.a", "libclang_rt.ubsan_standalone.a", "libclang_rt.fuzzer.a"} {
				files = append(files, filepath.Join("resource/lib", target, file))
			}
		}
	case Sysroot:
		files = []string{"usr/include/stdio.h", "usr/include/features.h"}
		if component == "musl" {
			files = append(files, "usr/lib/crt1.o", "usr/lib/libc.a")
		} else {
			files = append(files, "usr/lib64/crt1.o", "usr/lib64/libc.so", "lib64/libc.so.6")
		}
	default:
		return fmt.Errorf("unknown component %q", component)
	}
	for _, name := range files {
		if st, err := os.Stat(filepath.Join(root, name)); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("%s is missing %s", component, name)
		}
	}
	return nil
}
