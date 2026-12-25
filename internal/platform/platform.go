// Package platform defines host keys for cmk.lock and compiler packages.
package platform

import "runtime"

// OS maps a GOOS to the name used in platform keys and artifact
// manifests ("darwin" is spelled "macos").
func OS(goos string) string {
	if goos == "darwin" {
		return "macos"
	}
	return goos
}

// Arch maps a GOARCH to the name used in platform keys and artifact
// manifests ("amd64"/"arm64" are spelled the way clang triples do).
func Arch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return goarch
}

// Name is the "<os>-<arch>" platform key, e.g. "linux-x86_64".
func Name(goos, goarch string) string {
	return OS(goos) + "-" + Arch(goarch)
}

// Host is Name for the running host.
func Host() string { return Name(runtime.GOOS, runtime.GOARCH) }

// HostTarget is the target triple of the running host, or "" on a
// platform clangup publishes no toolchains for.
func HostTarget() string {
	return hostTarget(Host())
}

func hostTarget(key string) string {
	switch key {
	case "linux-x86_64":
		return "x86_64-unknown-linux-gnu"
	case "linux-aarch64":
		return "aarch64-unknown-linux-gnu"
	case "macos-aarch64":
		return "arm64-apple-darwin"
	default:
		return ""
	}
}
