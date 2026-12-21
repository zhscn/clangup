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
	cwd, managed, cache, buck string
	buckDefault               bool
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
		if roots.buck == "" && fileExists(filepath.Join(dir, ".buckconfig")) {
			roots.buck = dir
			roots.buckDefault = roots.managed == "" && roots.cache == ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return roots, nil
		}
		dir = parent
	}
}

func findBuckRoot(explicit bool) (string, error) {
	r, err := discoverRoots()
	if err != nil {
		return "", err
	}
	if !explicit && !r.buckDefault {
		return "", nil
	}
	if r.buck == "" {
		return "", fmt.Errorf("no Buck2 workspace (.buckconfig) found")
	}
	return filepath.EvalSymlinks(r.buck)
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
	if r.buckDefault {
		return &sourceWorkspace{Root: r.buck}, nil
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
	tc, _, err := resolveToolchain(w.selector, lock)
	if err != nil {
		return "", err
	}
	return tc.command(name)
}
