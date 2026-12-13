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
	ensure, syncIndex := clangupEnsure, clangupSyncIndex
	t.Cleanup(func() { clangupEnsure, clangupSyncIndex = ensure, syncIndex })
	synced := false
	clangupSyncIndex = func() error {
		synced = true
		return nil
	}
	clangupEnsure = func(selector, target string) (*clangup.ResolveResult, error) {
		if selector != wantSelector || target != hostTarget() || synced != (selector == "libcxx-pgo") {
			t.Fatalf("ensure(%q, %q), index refreshed = %v", selector, target, synced)
		}
		version := "23.1.5"
		if strings.Contains(selector, "@") {
			version = "23.1.4"
		}
		return &clangup.ResolveResult{
			Channel: "libcxx-pgo", Version: version, Release: 1, Target: target,
			ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64),
			Install: &clangup.InstallResult{Prefix: ".", CC: configFileName, CXX: configFileName},
		}, nil
	}
}

func TestUpdateToolchain(t *testing.T) {
	const old, latest = "libcxx-pgo@23.1.4-1", "libcxx-pgo@23.1.5-1"
	host, osKey := platform.Host(), platform.OS(runtime.GOOS)
	other := "linux-x86_64"
	if host == other {
		other = "macos-aarch64"
	}
	for _, tt := range []struct {
		name, selectors, wantSelector, wantPin string
		all                                    bool
	}{
		{"platform", "  default: " + old + "\n  " + osKey + ": " + old + "\n  " + host + ": 'SELECT'  # keep", "libcxx-pgo", latest, false},
		{"os", "  default: " + old + "\n  " + osKey + ": \"SELECT\"", "libcxx-pgo", latest, false},
		{"default", "  {default: SELECT, " + other + ": " + old + "}", "libcxx-pgo", latest, false},
		{"floating", "  default: libcxx-pgo", "libcxx-pgo", latest, false},
		{"current", "  default: " + latest, "libcxx-pgo", latest, false},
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
				host: {Selector: old}, other: {Selector: "gcc@23.1.0-1"},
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
			want := LockToolchain{Selector: tt.wantPin, Target: hostTarget(), ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64)}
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
	const config = "version: 1\ntoolchain: {default: libcxx-pgo@23.1.4-1}\ndependencies:\n  fmt:\n    script: fmt.sh\n    source: {git: ./missing, ref: main}\n"
	const lock = "version: 1\n"
	for _, failure := range []string{"index", "install", "dependency", "lock"} {
		t.Run(failure, func(t *testing.T) {
			t.Chdir(t.TempDir())
			stubToolchainUpdate(t, "libcxx-pgo")
			if err := os.WriteFile(configFileName, []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(lockFileName, []byte(lock), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"toolchain"}
			switch failure {
			case "index":
				clangupSyncIndex = func() error { return errors.New("index unavailable") }
			case "install":
				clangupEnsure = func(string, string) (*clangup.ResolveResult, error) { return nil, errors.New("install failed") }
			case "dependency":
				args = append(args, "fmt")
			case "lock":
				// Make the lock destination unavailable after loading the project.
				syncIndex := clangupSyncIndex
				clangupSyncIndex = func() error {
					if err := os.Remove(lockFileName); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(lockFileName, 0o755); err != nil {
						t.Fatal(err)
					}
					return syncIndex()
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
