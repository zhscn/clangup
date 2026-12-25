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
	if kind == "" || KindOf(selector) != kind || pinned && !deletedReleasePattern.MatchString(exact) {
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
		return gnu || musl || target == "arm64-apple-darwin"
	case "el7":
		return target == x
	case "el8":
		return target == a
	case "musl":
		return musl
	}
	return false
}

func (record InstallRecord) Destination(root string) string {
	return filepath.Join(root, string(KindOf(record.Component))+"s", record.Component, record.Exact(), record.Target)
}

func checkPayload(root, component, target string) error {
	var files []string
	switch KindOf(component) {
	case Compiler:
		cc, cxx := CompilerPaths(component)
		files = []string{cc, cxx}
	case Runtime:
		files = []string{"include/c++/v1/__config_site", "lib/libc++.a", "lib/libc++.modules.json", "share/libc++/v1/std.cppm", "share/libc++/v1/std.compat.cppm"}
		if target != "arm64-apple-darwin" {
			files = append(files, "lib/libunwind.a", "lib/libc++abi.a")
			for _, file := range []string{"libclang_rt.builtins.a", "clang_rt.crtbegin.o", "clang_rt.crtend.o"} {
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
