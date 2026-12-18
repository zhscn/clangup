package clangup

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/platform"
	"github.com/zhscn/clangup/internal/projectfile"
)

func stubToolchainUpdate(t *testing.T, wantSelector string) {
	t.Helper()
	ensure := projectEnsure
	t.Cleanup(func() { projectEnsure = ensure })
	projectEnsure = func(selector, target string) (*ResolveResult, error) {
		if selector != wantSelector || target != platform.HostTarget() {
			t.Fatalf("ensure(%q, %q)", selector, target)
		}
		version := "23.1.5"
		if strings.Contains(selector, "@") {
			version = "23.1.4"
		}
		return &ResolveResult{
			Channel: "libcxx", Version: version, Release: 1, Target: target,
			ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64),
			Install: &InstallResult{Prefix: ".", CC: ProjectFile, CXX: ProjectFile},
		}, nil
	}
}

func TestUpdateToolchain(t *testing.T) {
	const old, latest = "libcxx@23.1.4-1", "libcxx@23.1.5-1"
	host, osKey := platform.Host(), platform.OS(runtime.GOOS)
	other := "linux-x86_64"
	if host == other {
		other = "macos-aarch64"
	}
	for _, tt := range []struct {
		name, selectors, wantSelector, wantPin string
		all                                    bool
	}{
		{"platform", "  default: " + old + "\n  " + osKey + ": " + old + "\n  " + host + ": 'SELECT'  # keep", "libcxx", latest, false},
		{"os", "  default: " + old + "\n  " + osKey + ": \"SELECT\"", "libcxx", latest, false},
		{"default", "  {default: SELECT, " + other + ": " + old + "}", "libcxx", latest, false},
		{"floating", "  default: libcxx", "libcxx", latest, false},
		{"current", "  default: " + latest, "libcxx", latest, false},
		{"general update", "  default: SELECT", old, old, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			stubToolchainUpdate(t, tt.wantSelector)
			template := "# " + old + "\nversion: 1\n\ntoolchain:\n" + tt.selectors + "\n"
			if err := os.WriteFile(ProjectFile, []byte(strings.ReplaceAll(template, "SELECT", old)), 0o644); err != nil {
				t.Fatal(err)
			}
			lock := &projectfile.Lock{Version: 1, Toolchains: map[string]*projectfile.ToolchainPin{
				host: {Selector: old}, other: {Selector: "gcc@23.1.0-1"},
			}}
			if err := projectfile.SaveLock(root, lock); err != nil {
				t.Fatal(err)
			}
			args := []string{"toolchain"}
			if tt.all {
				args = nil
			}
			if err := updateProject(args); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(ProjectFile)
			if err != nil || string(data) != strings.ReplaceAll(template, "SELECT", tt.wantPin) {
				t.Fatalf("clangup.yaml after update (%v):\n%s", err, data)
			}
			got, err := projectfile.LoadLock(root)
			if err != nil {
				t.Fatal(err)
			}
			want := projectfile.ToolchainPin{Selector: tt.wantPin, Target: platform.HostTarget(), ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64)}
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
	const config = "version: 1\ntoolchain: {default: libcxx@23.1.4-1}\n"
	const lock = "version: 1\n"
	for _, failure := range []string{"install", "undeclared tool", "lock"} {
		t.Run(failure, func(t *testing.T) {
			t.Chdir(t.TempDir())
			stubToolchainUpdate(t, "libcxx")
			if err := os.WriteFile(ProjectFile, []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(ProjectLockFile, []byte(lock), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"toolchain"}
			switch failure {
			case "install":
				projectEnsure = func(string, string) (*ResolveResult, error) { return nil, errors.New("install failed") }
			case "undeclared tool":
				args = append(args, "fmt")
			case "lock":
				// Make the lock destination unavailable after loading the project.
				ensure := projectEnsure
				projectEnsure = func(selector, target string) (*ResolveResult, error) {
					if err := os.Remove(ProjectLockFile); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(ProjectLockFile, 0o755); err != nil {
						t.Fatal(err)
					}
					return ensure(selector, target)
				}
			}
			if err := updateProject(args); err == nil {
				t.Fatal("expected update failure")
			}
			if data, err := os.ReadFile(ProjectFile); err != nil || string(data) != config {
				t.Fatalf("clangup.yaml changed (%v):\n%s", err, data)
			}
			if failure != "lock" {
				if data, err := os.ReadFile(ProjectLockFile); err != nil || string(data) != lock {
					t.Fatalf("cmk.lock changed (%v):\n%s", err, data)
				}
			}
		})
	}
}

func TestDeletedPinRequiresExplicitUpgrade(t *testing.T) {
	const selector = "libcxx@23.1.7-1"
	root := t.TempDir()
	pin := &projectfile.ToolchainPin{Selector: selector, Target: platform.HostTarget(), ArtifactSHA256: "pinned"}
	if err := projectfile.SaveLock(root, &projectfile.Lock{Version: 1, Toolchains: map[string]*projectfile.ToolchainPin{platform.Host(): pin}}); err != nil {
		t.Fatal(err)
	}
	ensure, locate := projectEnsure, projectLocate
	t.Cleanup(func() { projectEnsure, projectLocate = ensure, locate })
	deleted := func(requested, target string) (*ResolveResult, error) {
		if requested != selector || target != platform.HostTarget() {
			t.Fatalf("unexpected toolchain request %s for %s", requested, target)
		}
		return nil, &DeletedReleaseError{Channel: "libcxx", Exact: "23.1.7-1", Current: "23.1.8-1"}
	}
	projectEnsure, projectLocate = deleted, deleted
	for _, name := range []string{"libcxx", selector} {
		p := &Project{Root: root, Config: ProjectConfig{Version: 1, Toolchain: ToolchainSelectors{"default": name}}}
		_, resolveErr := p.Sync(SyncOptions{})
		_, locateErr := p.Sync(SyncOptions{Inspect: true})
		for _, err := range []error{resolveErr, locateErr} {
			var de *DeletedReleaseError
			if !errors.As(err, &de) || !strings.Contains(err.Error(), "clangup update --project toolchain") || !strings.Contains(err.Error(), selector) {
				t.Errorf("unhelpful deletion error: %v", err)
			}
		}
		if after, err := projectfile.LoadLock(root); err != nil || *after.Toolchains[platform.Host()] != *pin {
			t.Fatalf("deleted pin changed: %+v", pin)
		}
	}
}

func updateProject(args []string) error {
	p, err := currentProject()
	if err != nil {
		return err
	}
	_, err = p.Sync(SyncOptions{Update: true, Names: args})
	return err
}

func TestMatchingChannelPin(t *testing.T) {
	pin := &projectfile.ToolchainPin{Selector: "libcxx@23.1.0-1", Target: platform.HostTarget()}
	if !matchesSelector("libcxx", pin) || matchesSelector("default", pin) || matchesSelector("libcxx@23.1.0-2", pin) {
		t.Fatal(pin)
	}
}
func TestToolchainSelectorUsesHostPlatform(t *testing.T) {
	cfg := ToolchainSelectors{
		"default": "fallback", "linux": "libcxx", "macos": "default",
		"linux-aarch64": "gcc",
	}
	if got := cfg.SelectorFor("linux", "amd64"); got != "libcxx" {
		t.Fatalf("linux selector = %q", got)
	}
	if got := cfg.SelectorFor("linux", "arm64"); got != "gcc" {
		t.Fatalf("Linux aarch64 selector = %q", got)
	}
	if got := cfg.SelectorFor("darwin", "arm64"); got != "default" {
		t.Fatalf("macOS selector = %q", got)
	}
	if got := cfg.SelectorFor("freebsd", "amd64"); got != "fallback" {
		t.Fatalf("fallback selector = %q", got)
	}
}
