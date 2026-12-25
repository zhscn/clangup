package cmk

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/platform"
)

func stubToolchainUpdate(t *testing.T, wantSelector string) {
	t.Helper()
	t.Setenv("CMK_CACHE_DIR", t.TempDir())
	ensure := clangupEnsure
	t.Cleanup(func() { clangupEnsure = ensure })
	clangupEnsure = func(selector, target string) (*clangup.ResolveResult, error) {
		if selector != wantSelector || target != hostTarget() {
			t.Fatalf("ensure(%q, %q)", selector, target)
		}
		version := "23.1.5"
		if strings.Contains(selector, "@") {
			version = "23.1.4"
		}
		return &clangup.ResolveResult{
			Component: "clang", Version: version, Release: 1, Target: target,
			ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64),
			Install: &clangup.InstallResult{Prefix: ".", CC: configFileName, CXX: configFileName},
		}, nil
	}
}

func TestUpdateToolchain(t *testing.T) {
	const old, latest = "clang@23.1.4-1", "clang@23.1.5-1"
	host, osKey := platform.Host(), platform.OS(runtime.GOOS)
	other := "linux-x86_64"
	if host == other {
		other = "macos-aarch64"
	}
	for _, tt := range []struct {
		name, selectors, wantSelector, wantPin string
		all                                    bool
	}{
		{"platform", "  default: " + old + "\n  " + osKey + ": " + old + "\n  " + host + ": 'SELECT'  # keep", "clang", latest, false},
		{"os", "  default: " + old + "\n  " + osKey + ": \"SELECT\"", "clang", latest, false},
		{"mapping", "  default: {compiler: SELECT}  # keep", "clang", latest, false},
		{"default", "  {default: SELECT, " + other + ": " + old + "}", "clang", latest, false},
		{"floating", "  default: clang", "clang", latest, false},
		{"current", "  default: " + latest, "clang", latest, false},
		{"general update", "  default: SELECT", old, old, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			stubToolchainUpdate(t, tt.wantSelector)
			template := "# " + old + "\nversion: 1\n\ntoolchain:\n" + tt.selectors + "\n"
			if !tt.all {
				template += "dependencies:\n  fmt:\n    script: fmt.sh\n    source: {git: ./missing, ref: main}\n"
			}
			if err := os.WriteFile(configFileName, []byte(strings.ReplaceAll(template, "SELECT", old)), 0o644); err != nil {
				t.Fatal(err)
			}
			lock := &Lock{Toolchains: map[string]*LockToolchain{
				host: {Compiler: ComponentPin{Selector: old}}, other: {Compiler: ComponentPin{Selector: "gcc@23.1.0-1"}},
			}}
			if err := saveLock(root, lock); err != nil {
				t.Fatal(err)
			}
			args := []string{"toolchain"}
			if tt.all {
				args = nil
			}
			if err := cmdUpdate(args); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(configFileName)
			if err != nil || string(data) != strings.ReplaceAll(template, "SELECT", tt.wantPin) {
				t.Fatalf("cmk.yaml after update (%v):\n%s", err, data)
			}
			got, err := loadLock(root)
			if err != nil {
				t.Fatal(err)
			}
			want := LockToolchain{Target: hostTarget(), Compiler: ComponentPin{Selector: tt.wantPin, ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64)}}
			if pin := got.Toolchains[host]; pin == nil || *pin != want {
				t.Errorf("host pin = %+v, want %+v", pin, want)
			}
			if pin := got.Toolchains[other]; pin == nil || *pin != *lock.Toolchains[other] {
				t.Errorf("other platform changed: %+v", pin)
			}
		})
	}
}

func TestUpdateToolchainFailurePreservesProject(t *testing.T) {
	const config = "version: 1\ntoolchain: {default: clang@23.1.4-1}\ndependencies:\n  fmt:\n    script: fmt.sh\n    source: {git: ./missing, ref: main}\n"
	const lock = "version: 1\n"
	for _, failure := range []string{"install", "dependency", "lock"} {
		t.Run(failure, func(t *testing.T) {
			t.Chdir(t.TempDir())
			stubToolchainUpdate(t, "clang")
			if err := os.WriteFile(configFileName, []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(lockFileName, []byte(lock), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"toolchain"}
			switch failure {
			case "install":
				clangupEnsure = func(string, string) (*clangup.ResolveResult, error) { return nil, errors.New("install failed") }
			case "dependency":
				args = append(args, "fmt")
			case "lock":
				// Make the lock destination unavailable after loading the project.
				ensure := clangupEnsure
				clangupEnsure = func(selector, target string) (*clangup.ResolveResult, error) {
					if err := os.Remove(lockFileName); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(lockFileName, 0o755); err != nil {
						t.Fatal(err)
					}
					return ensure(selector, target)
				}
			}
			if err := cmdUpdate(args); err == nil {
				t.Fatal("expected update failure")
			}
			if data, err := os.ReadFile(configFileName); err != nil || string(data) != config {
				t.Fatalf("cmk.yaml changed (%v):\n%s", err, data)
			}
			if failure != "lock" {
				if data, err := os.ReadFile(lockFileName); err != nil || string(data) != lock {
					t.Fatalf("cmk.lock changed (%v):\n%s", err, data)
				}
			}
		})
	}
}

func TestDeletedPinRequiresExplicitUpgrade(t *testing.T) {
	const selector = "clang@23.1.7-1"
	lock := &Lock{}
	pin := lock.hostToolchain()
	*pin = LockToolchain{Target: hostTarget(), Compiler: ComponentPin{Selector: selector, ArtifactSHA256: "pinned"}}
	before := *pin
	ensure, locate := clangupEnsure, clangupLocate
	t.Cleanup(func() { clangupEnsure, clangupLocate = ensure, locate })
	deleted := func(requested, target string) (*clangup.ResolveResult, error) {
		if requested != selector || target != hostTarget() {
			t.Fatalf("unexpected toolchain request %s for %s", requested, target)
		}
		return nil, &clangup.DeletedReleaseError{Component: "clang", Exact: "23.1.7-1", Current: "23.1.8-1"}
	}
	clangupEnsure, clangupLocate = deleted, deleted
	for _, name := range []string{"clang", selector} {
		_, dirty, resolveErr := resolveToolchain(compilerSpec{Compiler: name}, lock)
		_, locateErr := locateToolchain(compilerSpec{Compiler: name}, lock)
		for _, err := range []error{resolveErr, locateErr} {
			var de *clangup.DeletedReleaseError
			if !errors.As(err, &de) || !strings.Contains(err.Error(), "cmk update toolchain") || !strings.Contains(err.Error(), selector) {
				t.Errorf("unhelpful deletion error: %v", err)
			}
		}
		if *pin != before || dirty {
			t.Fatalf("deleted pin changed: %+v", pin)
		}
	}
}

func TestTargetToolchainMapping(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux targets")
	}
	root := t.TempDir()
	const spec = "version: 1\ntoolchain:\n  linux: {compiler: clang, runtime: libcxx, target: aarch64-unknown-linux-gnu, sysroot: el8, linkage: shared}\n"
	if err := validateRenderedConfig(spec, root); err != nil {
		t.Fatal(err)
	}
	for before, after := range map[string]string{
		"runtime: libcxx": "runtime: gcc",
		"sysroot: el8":    "sysroot: el7",
		"linkage: shared": "linkage: dynamic",
		"compiler: clang": "other: clang",
	} {
		if err := validateRenderedConfig(strings.Replace(spec, before, after, 1), root); err == nil {
			t.Errorf("accepted %s", after)
		}
	}
}

func TestUpdatePinnedComponentsTogether(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux sysroot")
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("CMK_CACHE_DIR", t.TempDir())
	const before = "version: 1\ntoolchain:\n  linux: {compiler: 'clang@22.1.8-1', runtime: libcxx@22.1.8-1, target: aarch64-unknown-linux-musl, sysroot: \"musl@1.2.5-1\"} # keep\n"
	const after = "version: 1\ntoolchain:\n  linux: {compiler: 'clang@23.1.8-12', runtime: libcxx@23.1.8-2, target: aarch64-unknown-linux-musl, sysroot: \"musl@1.2.5-3\"} # keep\n"
	if err := os.WriteFile(configFileName, []byte(before), 0644); err != nil {
		t.Fatal(err)
	}
	ensure := clangupEnsure
	t.Cleanup(func() { clangupEnsure = ensure })
	clangupEnsure = func(name, target string) (*clangup.ResolveResult, error) {
		version, revision := "23.1.8", 12
		switch name {
		case "clang":
		case "libcxx":
			revision = 2
		case "musl":
			version, revision = "1.2.5", 3
		default:
			t.Fatalf("expected floating selector, got %s", name)
		}
		return &clangup.ResolveResult{
			Component: name, Version: version, Release: revision, Target: target,
			ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64),
			Install: &clangup.InstallResult{Prefix: root, CC: configFileName, CXX: configFileName},
		}, nil
	}
	if err := cmdUpdate([]string{"toolchain"}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(configFileName); err != nil || string(data) != after {
		t.Fatalf("cmk.yaml after update (%v):\n%s", err, data)
	}
	lock, err := loadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	pin := lock.hostToolchain()
	if pin.Compiler.Selector != "clang@23.1.8-12" || pin.Runtime.Selector != "libcxx@23.1.8-2" || pin.Sysroot.Selector != "musl@1.2.5-3" || pin.Target != "aarch64-unknown-linux-musl" {
		t.Fatalf("inconsistent pins: %+v", pin)
	}
}

func TestComponentPinScopeAndDigest(t *testing.T) {
	pin := LockToolchain{
		Target:   "aarch64-unknown-linux-musl",
		Compiler: ComponentPin{Selector: "clang@23.1.8-1", ManifestSHA256: "locked"},
		Runtime:  ComponentPin{Selector: "libcxx@23.1.8-1", ArtifactSHA256: "locked"},
		Sysroot:  ComponentPin{Selector: "musl@1.2.5-1", ManifestSHA256: "locked"},
	}
	for _, name := range []string{"clang", "libcxx", "musl"} {
		for _, changed := range []bool{false, true} {
			target := pin.Target
			if changed {
				target = "x86_64-unknown-linux-musl"
			}
			if name == "clang" {
				target = hostTarget()
			}
			locked := name == "clang" || !changed
			_, err := pin.resolve(name, target, func(selector, target string) (*clangup.ResolveResult, error) {
				if strings.Contains(selector, "@") != locked {
					t.Fatalf("wrong selector %s for %s", selector, target)
				}
				version := "23.1.8"
				if name == "musl" {
					version = "1.2.5"
				}
				return &clangup.ResolveResult{Component: name, Version: version, Release: 1, Target: target, ManifestSHA256: "new", ArtifactSHA256: "new"}, nil
			})
			if locked != (err != nil) || err != nil && !strings.Contains(err.Error(), lockFileName) {
				t.Fatalf("%s on %s: %v", name, target, err)
			}
		}
	}
}
