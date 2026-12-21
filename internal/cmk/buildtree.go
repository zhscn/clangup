package cmk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/zhscn/clangup/internal/cmk/fileapi"
)

// buildTree is one CMake build directory seen in the context of its
// project: which preset produced it, which configuration commands
// address, and — through the project — whether cmk owns it at all.
//
// Nearly every operation cmk performs is on a build tree rather than on
// the project as a whole, and each one used to take (*Project, dir) and
// often a preset alongside. Carrying them together is what keeps two
// commands from making different decisions about the same directory.
type buildTree struct {
	p       *Project
	dir     string
	config  string
	policy  configurePolicy
	foreign bool
	// selected is the preset the caller picked, when a caller picked one
	// (`cmk config -p <preset>`, the bootstrap of a preset's first build).
	// Otherwise the tree reports the preset recorded in its own stamp.
	selected *PresetCfg
	recorded *PresetCfg
	lookedUp bool
}

// treeAt is the build tree at dir, whose preset is whatever that
// directory records.
func (p *Project) treeAt(dir, config string) *buildTree {
	return &buildTree{p: p, dir: dir, config: config, foreign: !p.Managed}
}

// treeFor is the build tree a preset configures into.
func (p *Project) treeFor(preset *PresetCfg, config string) *buildTree {
	return &buildTree{p: p, dir: presetBuildDir(p, preset), config: config, foreign: !p.Managed, selected: preset}
}

// preset is the preset this tree is configured by: the caller's choice
// when there was one, else the identity recorded in the injection stamp
// (see presetForDir). Looked up once — it reads the stamp.
func (t *buildTree) preset() *PresetCfg {
	if t.foreign {
		return nil
	}
	if t.selected != nil {
		return t.selected
	}
	if !t.lookedUp {
		t.recorded, t.lookedUp = presetForDir(t.p, t.dir), true
	}
	return t.recorded
}

// resolveBuildTree is the shared preamble of build, run, test, install,
// build-tu and lint: it opens the project and dispatches once between
// managed cmk.yaml projects (which own preset selection, bootstrap, and
// staleness reconfiguration) and foreign CMake trees (which preserve their
// existing cache and regeneration rules).
//
// Skipping the build disables automatic configuration. Explicit lock
// validation still applies before running, testing or installing artifacts.
func resolveBuildTree(options variantOptions, noBuild bool) (*buildTree, error) {
	policy, err := configurePolicyFromFlags(options.Locked, options.NoConfig)
	if err != nil {
		return nil, err
	}
	p, err := openProject()
	if err != nil {
		return nil, err
	}
	p.progress = options.progress
	if noBuild && policy == configureAuto {
		policy = configureSkip
	}
	if !p.Managed {
		return p.resolveForeignTree(options.treeOptions, policy)
	}
	return p.resolveManagedTree(options.treeOptions, policy)
}

func (p *Project) resolveForeignTree(options treeOptions, policy configurePolicy) (*buildTree, error) {
	if options.Preset != "" {
		return nil, fmt.Errorf("--preset requires a cmk.yaml project")
	}
	dir, err := p.resolveBuildDir(options.BuildDir)
	if err != nil {
		return nil, err
	}
	config, err := foreignConfig(dir, options.Config)
	if err != nil {
		return nil, err
	}
	return &buildTree{p: p, dir: dir, config: config, foreign: true, policy: policy}, nil
}

func (p *Project) resolveManagedTree(options treeOptions, policy configurePolicy) (*buildTree, error) {
	bootstrapped, err := bootstrapTree(p, options.BuildDir, options.Preset, policy)
	if err != nil {
		return nil, err
	}
	dir, preset, config, err := p.resolveManagedVariant(options.BuildDir, options.Preset, options.Config)
	if err != nil {
		return nil, err
	}
	tree := &buildTree{p: p, dir: dir, config: config, selected: preset, policy: policy}
	if !bootstrapped {
		if err := tree.ensureConfigured(); err != nil {
			return nil, err
		}
	}
	return tree, nil
}

// build runs `cmake --build` on the tree. No post-build compile_commands
// sync is needed: configure suppresses the regen rule, so a build can
// never reconfigure behind cmk's back — resolveBuildTree already brought
// everything in step.
func (t *buildTree) build(jobs int, targets []string, cleanFirst, verbose bool, passthrough []string) error {
	env, err := t.p.buildEnv()
	if err != nil {
		return err
	}
	return t.p.runStreaming(env, t.p.cmakeBin(), cmakeBuildArgs(t.dir, t.config, jobs, targets, cleanFirst, verbose, passthrough)...)
}

// hasNinjaTarget probes whether the Ninja build graph defines name (for
// example CMake 4.5's `test_prep/all` or `install_prep/<component>`). Non-Ninja
// trees or hosts without ninja return false so callers fall back to `all`.
func (t *buildTree) hasNinjaTarget(name string) bool {
	if !fileExists(filepath.Join(t.dir, "build.ninja")) {
		return false
	}
	ninjaBin := t.p.ninjaBin()
	if !filepath.IsAbs(ninjaBin) {
		var err error
		ninjaBin, err = exec.LookPath(ninjaBin)
		if err != nil {
			return false
		}
	}
	args := []string{"-C", t.dir}
	if t.config != "" {
		if !fileExists(filepath.Join(t.dir, "build-"+t.config+".ninja")) {
			return false
		}
		args = append(args, "-f", "build-"+t.config+".ninja")
	}
	args = append(args, "-t", "query", name)
	return exec.Command(ninjaBin, args...).Run() == nil
}

// --- CMake file API ---

// ensureFileAPI plants the shared stateless queries used by cmk and its IDE
// consumers: codemodel for targets and project structure, cache for configured
// variables, cmakeFiles for staleness detection (see ensureConfigured), and
// toolchains for the configured compiler model. CMake rewrites the replies on
// every configure.
func (t *buildTree) ensureFileAPI() error {
	queryDir := filepath.Join(t.dir, ".cmake/api/v1/query")
	if err := os.MkdirAll(queryDir, 0o755); err != nil {
		return err
	}
	for _, query := range fileapi.ProjectModelQueries {
		marker := filepath.Join(queryDir, query)
		if _, err := os.Stat(marker); os.IsNotExist(err) {
			if err := os.WriteFile(marker, nil, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// Only commands with automatic configuration may repair missing replies.
func (t *buildTree) collectTargets() ([]fileapi.Target, error) {
	cm, err := fileapi.ReadCodeModel(t.dir)
	if err != nil {
		if t.policy != configureAuto {
			return nil, fmt.Errorf("cannot read CMake metadata from %s: %w", t.dir, err)
		}
		if err := t.regenerate(); err != nil {
			return nil, err
		}
		cm, err = fileapi.ReadCodeModel(t.dir)
		if err != nil {
			return nil, err
		}
	}
	return cm.Targets(t.config)
}

func (t *buildTree) executableTargets() ([]fileapi.Target, error) {
	all, err := t.collectTargets()
	if err != nil {
		return nil, err
	}
	var out []fileapi.Target
	for _, target := range all {
		if target.Executable() {
			out = append(out, target)
		}
	}
	return out, nil
}
