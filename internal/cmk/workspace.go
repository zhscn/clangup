package cmk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Discovery only looks for markers. Commands choose which project owns
// their inputs before loading configuration or touching build state.
type workspaceRoots struct {
	cwd, managed, cache string
}

func discoverRoots() (workspaceRoots, error) {
	dir, err := os.Getwd()
	if err != nil {
		return workspaceRoots{}, err
	}
	roots := workspaceRoots{cwd: dir}
	for {
		if roots.managed == "" && fileExists(filepath.Join(dir, configFileName)) {
			roots.managed = dir
		}
		if roots.cache == "" && fileExists(filepath.Join(dir, "CMakeCache.txt")) {
			roots.cache = dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return roots, nil
		}
		dir = parent
	}
}

func (r workspaceRoots) projectRoot() string {
	if r.managed != "" {
		return r.managed
	}
	if r.cache != "" {
		return r.cache
	}
	cmd := exec.Command("git", "rev-parse", "--show-superproject-working-tree", "--show-toplevel")
	cmd.Env = append(os.Environ(), "GIT_DISCOVERY_ACROSS_FILESYSTEM=1")
	if out, err := cmd.Output(); err == nil {
		head, _, _ := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
		if head != "" {
			return head
		}
	}
	return r.cwd
}

func findProjectRoot() (string, error) {
	r, err := discoverRoots()
	if err != nil {
		return "", err
	}
	return r.projectRoot(), nil
}

// Formatting needs a source root and optionally a Clang pin. Loading a
// build tree or resolving dependency overrides would tie it to build state.
type sourceWorkspace struct {
	Root     string
	selector string
}

func openSourceWorkspace() (*sourceWorkspace, error) {
	r, err := discoverRoots()
	if err != nil {
		return nil, err
	}
	w := &sourceWorkspace{Root: r.projectRoot()}
	if r.managed != "" {
		cfg, _, err := loadConfig(r.managed)
		if err != nil {
			return nil, err
		}
		w.selector = cfg.Toolchain.selectorFor(runtime.GOOS, runtime.GOARCH)
	}
	return w, nil
}

func lookupTool(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s not found on PATH", name)
	}
	return path, nil
}

func (w *sourceWorkspace) tool(name string) (string, error) {
	if w.selector == "" {
		return lookupTool(name)
	}
	lock, err := loadLock(w.Root)
	if err != nil {
		return "", err
	}
	pin := lock.toolchainFor(runtime.GOOS, runtime.GOARCH)
	selector := effectiveSelector(w.selector, pin.Selector)
	compiler, err := clangupEnsure(selector, hostTarget())
	if err != nil {
		return "", toolchainError(err)
	}
	if compiler == nil || compiler.Install == nil || compiler.Install.Prefix == "" {
		return "", fmt.Errorf("invalid compiler installation for %s", selector)
	}
	tc := Toolchain{Root: compiler.Install.Prefix, Selector: selector, Tools: compiler.Install.Tools}
	return tc.command(name)
}
