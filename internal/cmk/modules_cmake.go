package cmk

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhscn/clangup/internal/cmk/cxxmodules"
)

type moduleCheckOptions struct {
	treeOptions
	cxxmodules.Options
	InterfaceExts []string
	SourceExts    []string
	PrivateDir    string
	PlatformDir   string
}

func (opts *moduleCheckOptions) applyLayoutDefaults() {
	opts.InterfaceExts = normalizeExtensions(opts.InterfaceExts, []string{".cppm"})
	opts.SourceExts = normalizeExtensions(opts.SourceExts, []string{".cc", ".cpp", ".cxx"})
	opts.PrivateDir = strings.Trim(opts.PrivateDir, "/")
	if opts.PrivateDir == "" {
		opts.PrivateDir = "detail"
	}
	opts.PlatformDir = strings.Trim(opts.PlatformDir, "/")
	if opts.PlatformDir == "" {
		opts.PlatformDir = "platform"
	}
}

func (opts moduleCheckOptions) implementationExt(ext string) bool {
	return slices.Contains(opts.SourceExts, ext) && !slices.Contains(opts.InterfaceExts, ext)
}

type moduleFileEntry struct {
	AbsPath       string
	RelDisplay    string
	InModuleSet   bool
	Visibility    string // "PUBLIC", "PRIVATE", "INTERFACE", or ""
	BaseDir       string // absolute base dir (for --strict-names)
	PlatformScope string // non-empty in directory mode for platform/<os>/ files
	Parsed        cxxmodules.Unit
}

// inspectTargetEntries runs the core consistency checks over one target.
func inspectTargetEntries(targetName, moduleName string, entries []moduleFileEntry, opts moduleCheckOptions) []cxxmodules.Finding {
	var findings []cxxmodules.Finding
	var providers []cxxmodules.File

	for _, e := range entries {
		u := e.Parsed
		if e.InModuleSet {
			if !u.Kind.IsProvider() {
				msg := fmt.Sprintf("in CXX_MODULES but is a %s", u.Kind)
				if u.Kind == cxxmodules.Implementation {
					msg += fmt.Sprintf(" (`module %s;`)", u.Primary)
				}
				msg += ". Exclude it from discovery and add it as a regular target source, or declare a module interface or partition"
				findings = append(findings, cxxmodules.Finding{
					Code:    "non-bmi-in-module-set",
					Target:  targetName,
					File:    e.RelDisplay,
					Line:    u.DeclLine,
					Message: msg,
				})
				continue
			}
			providers = append(providers, cxxmodules.File{
				Path: e.RelDisplay, Unit: u, Visibility: e.Visibility, PlatformScope: e.PlatformScope,
			})
			if opts.StrictNames && e.BaseDir != "" && moduleName != "" {
				if errMsg := checkModulePathName(moduleName, e.BaseDir, e.AbsPath, opts, u); errMsg != "" {
					findings = append(findings, cxxmodules.Finding{
						Code:    "module-name-mismatch",
						Target:  targetName,
						File:    e.RelDisplay,
						Line:    u.DeclLine,
						Message: errMsg,
					})
				}
			}
		} else if u.Kind.IsProvider() {
			msg := fmt.Sprintf("declares %s `%s` but is not in a CXX_MODULES file set", u.Kind, u.FullName())
			msg += " (add it to a FILE_SET of type CXX_MODULES)"
			findings = append(findings, cxxmodules.Finding{
				Code:    "bmi-outside-module-set",
				Target:  targetName,
				File:    e.RelDisplay,
				Line:    u.DeclLine,
				Message: msg,
			})
		}
	}

	return append(findings, cxxmodules.Check(targetName, providers)...)
}

func checkModulePathName(moduleName, baseDir, absFile string, opts moduleCheckOptions, u cxxmodules.Unit) string {
	rel, err := filepath.Rel(baseDir, absFile)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return cxxmodules.CheckPath(sanitizeModuleIdentifier(moduleName), rel, opts.PlatformDir, opts.implementationExt(strings.ToLower(filepath.Ext(rel))), u)
}

func sanitizeModuleIdentifier(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			if i == 0 && c >= '0' && c <= '9' {
				b.WriteByte('_')
			}
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

// --- Build-tree mode (CMake File API codemodel-v2) ---

type codemodelFullReply struct {
	Paths struct {
		Source string `json:"source"`
		Build  string `json:"build"`
	} `json:"paths"`
	Configurations []struct {
		Name    string `json:"name"`
		Targets []struct {
			Name     string `json:"name"`
			JSONFile string `json:"jsonFile"`
		} `json:"targets"`
	} `json:"configurations"`
}

type moduleEdge struct{ ID string }
type codemodelTargetDetail struct {
	ID                                                string
	CompileDependencies, InterfaceCompileDependencies []moduleEdge
	Name                                              string `json:"name"`
	Type                                              string `json:"type"`
	Imported                                          bool   `json:"imported"`
	FileSets                                          []struct {
		Name            string   `json:"name"`
		Type            string   `json:"type"`
		Visibility      string   `json:"visibility"`
		BaseDirectories []string `json:"baseDirectories"`
	} `json:"fileSets"`
	CompileGroups []struct {
		Language string `json:"language"`
	} `json:"compileGroups"`
	Sources []struct {
		Path              string `json:"path"`
		IsGenerated       bool   `json:"isGenerated"`
		CompileGroupIndex *int   `json:"compileGroupIndex"`
		FileSetIndex      *int   `json:"fileSetIndex"`
	} `json:"sources"`
}

// checkBuildTreeModules inspects configured targets via CMake File API
// codemodel-v2 without modifying disk or triggering configure.
func checkBuildTreeModules(buildDir, config string, opts moduleCheckOptions) (*moduleCheckReport, error) {
	replyDir := filepath.Join(buildDir, ".cmake/api/v1/reply")
	var cm codemodelFullReply
	if err := readReplyObject(replyDir, "codemodel-v2", &cm); err != nil {
		return nil, err
	}
	if len(cm.Configurations) == 0 {
		return nil, fmt.Errorf("no configurations in codemodel reply for %s", buildDir)
	}
	if config == "" && len(cm.Configurations) > 1 {
		var err error
		config, err = foreignConfig(buildDir, "")
		if err != nil {
			return nil, err
		}
		if config == "" {
			return nil, fmt.Errorf("cannot select a configuration for %s", buildDir)
		}
	}
	cfgIdx := 0
	if config != "" {
		found := -1
		for i, c := range cm.Configurations {
			if c.Name == config {
				found = i
				break
			}
		}
		if found < 0 {
			return nil, fmt.Errorf("configuration %q not found in %s", config, buildDir)
		}
		cfgIdx = found
	}

	sourceRoot := filepath.Clean(filepath.FromSlash(cm.Paths.Source))
	buildRoot := filepath.Clean(filepath.FromSlash(cm.Paths.Build))
	opts.applyLayoutDefaults()

	report := &moduleCheckReport{
		Mode:          "build-tree",
		StrictNames:   opts.StrictNames,
		InspectedPath: buildDir,
		Findings:      []cxxmodules.Finding{},
	}

	graph := map[string]cxxmodules.Target{}
	nestedBuild := buildRoot != sourceRoot && pathWithinDir(buildRoot, sourceRoot)
	for _, ref := range cm.Configurations[cfgIdx].Targets {
		data, err := os.ReadFile(filepath.Join(replyDir, ref.JSONFile))
		if err != nil {
			return nil, fmt.Errorf("reading target %q: %w", ref.Name, err)
		}
		var tgt codemodelTargetDetail
		if err := json.Unmarshal(data, &tgt); err != nil {
			return nil, fmt.Errorf("decoding target %q from %s: %w", ref.Name, ref.JSONFile, err)
		}
		if tgt.Imported || strings.HasPrefix(tgt.Name, "@") {
			continue
		}

		var entries []moduleFileEntry
		targetHasModuleSet := false
		for _, fs := range tgt.FileSets {
			if fs.Type == "CXX_MODULES" {
				targetHasModuleSet = true
				break
			}
		}

		for _, s := range tgt.Sources {
			if s.IsGenerated {
				continue
			}
			abs := filepath.FromSlash(s.Path)
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(sourceRoot, abs)
			}
			abs = filepath.Clean(abs)
			// Only inspect files inside the project source tree and outside buildDir.
			if !pathWithinDir(abs, sourceRoot) || (nestedBuild && pathWithinDir(abs, buildRoot)) {
				continue
			}

			inModSet := false
			visibility := ""
			baseDir := ""
			if s.FileSetIndex != nil && *s.FileSetIndex >= 0 && *s.FileSetIndex < len(tgt.FileSets) {
				fs := tgt.FileSets[*s.FileSetIndex]
				if fs.Type == "CXX_MODULES" {
					inModSet = true
					visibility = fs.Visibility
					for _, base := range fs.BaseDirectories {
						bd := filepath.FromSlash(base)
						if !filepath.IsAbs(bd) {
							bd = filepath.Join(sourceRoot, bd)
						}
						if pathWithinDir(abs, bd) {
							baseDir = filepath.Clean(bd)
							break
						}
					}
				} else if fs.Type == "HEADERS" {
					continue
				}
			}

			if !inModSet {
				// Skip non-CXX sources (C, ASM, headers, resources).
				if s.CompileGroupIndex == nil || *s.CompileGroupIndex < 0 || *s.CompileGroupIndex >= len(tgt.CompileGroups) {
					continue
				}
				if tgt.CompileGroups[*s.CompileGroupIndex].Language != "CXX" {
					continue
				}
			}

			parsed, err := cxxmodules.ParseFile(abs)
			if err != nil {
				return nil, fmt.Errorf("reading source for target %q: %w", tgt.Name, err)
			}
			relDisplay := abs
			if r, err := filepath.Rel(sourceRoot, abs); err == nil {
				relDisplay = filepath.ToSlash(r)
			}
			entries = append(entries, moduleFileEntry{
				AbsPath:     abs,
				RelDisplay:  relDisplay,
				InModuleSet: inModSet,
				Visibility:  visibility,
				BaseDir:     baseDir,
				Parsed:      parsed,
			})
			report.SourceFiles++
			if inModSet {
				report.ModuleUnits++
			}
		}

		if tgt.ID != "" {
			t := cxxmodules.Target{Name: tgt.Name, Incomplete: true}
			for _, e := range tgt.CompileDependencies {
				t.Direct = append(t.Direct, e.ID)
			}
			for _, e := range tgt.InterfaceCompileDependencies {
				t.Forward = append(t.Forward, e.ID)
			}
			for _, e := range entries {
				t.Files = append(t.Files, cxxmodules.File{Path: e.RelDisplay, Unit: e.Parsed, Visibility: e.Visibility})
			}
			graph[tgt.ID] = t
		}
		if len(entries) > 0 || targetHasModuleSet {
			report.Targets++
			moduleName := tgt.Name
			if strings.HasSuffix(tgt.Type, "_LIBRARY") {
				moduleName = strings.TrimSuffix(moduleName, "_lib")
			}
			if opts.ModuleName != "" {
				moduleName = opts.ModuleName
			}
			report.Findings = append(report.Findings,
				inspectTargetEntries(tgt.Name, moduleName, entries, opts)...)
		}
	}

	report.CheckTargets(graph, opts.Advisory)
	cxxmodules.SortFindings(report.Findings)
	return report, nil
}

// --- Directory mode (no build tree required) ---

func checkModuleDirectory(dir, displayRoot string, opts moduleCheckOptions) (*moduleCheckReport, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(absDir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}

	opts.applyLayoutDefaults()

	report := &moduleCheckReport{
		Mode:          "directory",
		StrictNames:   opts.StrictNames,
		InspectedPath: absDir,
		Findings:      []cxxmodules.Finding{},
	}

	var entries []moduleFileEntry
	err = filepath.WalkDir(absDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == absDir {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		isImpl := opts.implementationExt(ext)
		if !isImpl && !slices.Contains(opts.InterfaceExts, ext) {
			return nil
		}

		relFromDir, _ := filepath.Rel(absDir, path)
		relSlash := filepath.ToSlash(relFromDir)
		var platScope string
		if rest, ok := strings.CutPrefix(relSlash, opts.PlatformDir+"/"); ok {
			osName, _, scoped := strings.Cut(rest, "/")
			if !scoped {
				return nil
			}
			platScope = strings.ToLower(osName)
		}
		parsed, err := cxxmodules.ParseFile(path)
		if err != nil {
			return err
		}
		relDisplay := relSlash
		if displayRoot != "" {
			if r, err := filepath.Rel(displayRoot, path); err == nil && !strings.HasPrefix(r, "..") {
				relDisplay = filepath.ToSlash(r)
			}
		}

		visibility := "PUBLIC"
		if isImpl || strings.Contains("/"+relSlash, "/"+opts.PrivateDir+"/") {
			visibility = "PRIVATE"
		}
		report.ModuleUnits++
		report.SourceFiles++

		entries = append(entries, moduleFileEntry{
			AbsPath:       path,
			RelDisplay:    relDisplay,
			InModuleSet:   true,
			Visibility:    visibility,
			BaseDir:       absDir,
			PlatformScope: platScope,
			Parsed:        parsed,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	moduleName := opts.ModuleName
	if moduleName == "" {
		moduleName = filepath.Base(absDir)
	}
	report.Targets = 1
	report.Findings = inspectTargetEntries(moduleName, moduleName, entries, opts)
	cxxmodules.SortFindings(report.Findings)
	return report, nil
}

func normalizeExtensions(exts, defaults []string) []string {
	if len(exts) == 0 {
		return defaults
	}
	out := make([]string, 0, len(exts))
	for _, e := range exts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		return defaults
	}
	return out
}

func pathWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Module inspection must never create or reconfigure a tree. Only implicit
// requests with no unambiguous tree may fall back to a source directory.
func resolveModuleCheckTree(p *Project, opts treeOptions) (dir, config string, err error) {
	if opts != (treeOptions{}) {
		if !p.Managed && opts.BuildDir == "" && opts.Preset == "" && len(p.BuildDirs) > 1 {
			return "", "", fmt.Errorf("multiple CMake build trees found; select one with --build before choosing a configuration")
		}
		return p.resolveVariant(opts.BuildDir, opts.Preset, opts.Config)
	}
	if p.Managed {
		preset, err := resolvePreset(p.Cfg, "")
		if err != nil {
			return "", "", err
		}
		if !fileExists(filepath.Join(presetBuildDir(p, preset), "CMakeCache.txt")) {
			return "", "", nil
		}
	} else if len(p.BuildDirs) != 1 {
		return "", "", nil
	}
	return p.resolveVariant("", "", "")
}

// checkCMakeModules reads existing metadata, or inspects source directories
// when the caller wants to validate the layout before configuring.
func checkCMakeModules(dirs []string, options moduleCheckOptions) (*moduleCheckReport, error) {
	if len(dirs) > 0 {
		if options.treeOptions != (treeOptions{}) {
			return nil, fmt.Errorf("pass directory path(s) or build-tree flags (-b/-p/-c), not both")
		}
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		report := &moduleCheckReport{Mode: "directory", StrictNames: options.StrictNames, Findings: []cxxmodules.Finding{}}
		for _, dir := range dirs {
			r, err := checkModuleDirectory(dir, cwd, options)
			if err != nil {
				return nil, err
			}
			report.Targets += r.Targets
			report.ModuleUnits += r.ModuleUnits
			report.SourceFiles += r.SourceFiles
			report.Findings = append(report.Findings, r.Findings...)
		}
		cxxmodules.SortFindings(report.Findings)
		return report, nil
	}
	p, err := openProject()
	if err != nil {
		return nil, err
	}
	dir, config, err := resolveModuleCheckTree(p, options.treeOptions)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		src := filepath.Join(p.Root, "src")
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			return checkModuleDirectory(src, p.Root, options)
		}
		return nil, fmt.Errorf("no configured build directory found; run `cmk config` or pass a source directory (e.g. `cmk modules check src`)")
	}
	report, err := checkBuildTreeModules(dir, config, options)
	if err != nil {
		return nil, fmt.Errorf("reading module metadata from %s: %w (run `cmk config` first, or pass a source directory)", p.relToRoot(dir), err)
	}
	return report, nil
}
