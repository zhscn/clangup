package cmk

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhscn/clangup/internal/cxxmodules"
)

//go:embed cmake/CmkModules.cmake
var cmkModulesCMake []byte

// --- Static module layout & declaration checker ---

type moduleCheckReport struct {
	Mode          string               `json:"mode"`
	Targets       int                  `json:"targets,omitempty"`
	ModuleUnits   int                  `json:"module_units"`
	SourceFiles   int                  `json:"source_files"`
	Findings      []cxxmodules.Finding `json:"findings"`
	StrictNames   bool                 `json:"strict_names,omitempty"`
	InspectedPath string               `json:"inspected_path,omitempty"`
}

type moduleCheckOptions struct {
	treeOptions
	Buck          bool
	Advisory      bool
	StrictNames   bool
	ModuleName    string
	InterfaceExts []string
	SourceExts    []string
	PrivateDir    string
	PlatformDir   string
	JSON          bool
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
	rel = filepath.ToSlash(rel)
	ext := filepath.Ext(rel)
	path := strings.TrimSuffix(rel, ext)
	parts := strings.Split(path, "/")
	if len(parts) > 2 && parts[0] == opts.PlatformDir {
		parts = parts[2:]
	}
	rootName := sanitizeModuleIdentifier(moduleName)
	implementation := opts.implementationExt(strings.ToLower(ext))
	if opts.Buck {
		rootName = moduleName
		implementation = u.Kind == cxxmodules.InternalPartition
	}
	expected := expectedModuleNames(rootName, parts, implementation)
	got := u.FullName()
	if slices.Contains(expected, got) {
		return ""
	}
	return fmt.Sprintf("module `%s` does not match path `%s` (expected %s)", got, filepath.ToSlash(rel), strings.Join(expected, " or "))
}

func expectedModuleNames(rootName string, parts []string, implementation bool) []string {
	// mod.cppm names the containing directory. The root can also use M.cppm.
	if parts[len(parts)-1] == "mod" || (len(parts) == 1 && parts[0] == rootName) {
		parts = parts[:len(parts)-1]
	}
	if implementation {
		return []string{rootName + ":" + strings.Join(append(parts, "impl"), ".")}
	}
	if len(parts) == 0 {
		return []string{rootName}
	}
	dotted := strings.Join(parts, ".")
	return []string{rootName + ":" + dotted, rootName + "." + dotted}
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
			if !pathWithinDir(abs, sourceRoot) || pathWithinDir(abs, buildRoot) {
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
					if len(fs.BaseDirectories) > 0 {
						bd := filepath.FromSlash(fs.BaseDirectories[0])
						if !filepath.IsAbs(bd) {
							bd = filepath.Join(sourceRoot, bd)
						}
						baseDir = filepath.Clean(bd)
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

	for key := range graph {
		report.Findings = append(report.Findings, cxxmodules.CheckGraph(graph, key, opts.Advisory)...)
	}
	if opts.Advisory {
		report.Findings = append(report.Findings, cxxmodules.ReviewVisibility(graph)...)
	}

	sortFindings(report.Findings)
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
	sortFindings(report.Findings)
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

func sortFindings(findings []cxxmodules.Finding) {
	slices.SortFunc(findings, func(a, b cxxmodules.Finding) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		return strings.Compare(a.Message, b.Message)
	})
}

// --- CLI commands: `cmk modules cmake` and `cmk modules check` ---

func newModulesCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "modules",
		Short: "C++ module layout helpers and static checks",
	}
	command.AddCommand(newModulesCMakeCommand(), newModulesCheckCommand())
	return command
}

func newModulesCMakeCommand() *cobra.Command {
	var output string
	command := &cobra.Command{
		Use:   "cmake",
		Short: "Print or write the standalone CmkModules.cmake helper",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if output == "" {
				_, err := command.OutOrStdout().Write(cmkModulesCMake)
				return err
			}
			if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(output, cmkModulesCMake, 0o644); err != nil {
				return err
			}
			fmt.Fprintln(command.ErrOrStderr(), "cmk: wrote", output)
			return nil
		},
	}
	command.Flags().StringVarP(&output, "output", "o", "", "Write CmkModules.cmake to a file instead of stdout")
	return command
}

func newModulesCheckCommand() *cobra.Command {
	var options moduleCheckOptions
	command := &cobra.Command{
		Use:   "check [dir... | --buck manifest...]",
		Short: "Check C++ module file sets, visibility, partition imports and exports, and naming",
		Args:  cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			return cmdModulesCheck(args, options, command.OutOrStdout(), command.ErrOrStderr())
		},
	}
	flags := command.Flags()
	addTreeFlags(flags, &options.treeOptions)
	registerTreeFlagCompletions(command, &options.treeOptions)
	flags.BoolVar(&options.Advisory, "advisory", false, "Review unused module edges and public visibility in configured graphs")
	flags.BoolVar(&options.Buck, "buck", false, "Read rules_cpp [module-sources] manifests instead of module directories")
	flags.BoolVar(&options.StrictNames, "strict-names", false, "Also verify module names match directory paths")
	flags.StringVar(&options.ModuleName, "module", "", "Root module name for --strict-names")
	flags.StringArrayVar(&options.InterfaceExts, "interface-ext", nil, "Module interface extension (repeatable, default .cppm)")
	flags.StringArrayVar(&options.SourceExts, "source-ext", nil, "Implementation partition extension (repeatable, default .cc, .cpp, .cxx)")
	flags.StringVar(&options.PrivateDir, "private-dir", "detail", "Directory name for private module providers at any depth")
	flags.StringVar(&options.PlatformDir, "platform-dir", "platform", "Subdirectory for platform-scoped module units")
	flags.BoolVar(&options.JSON, "json", false, "Emit machine-readable JSON output")
	return command
}

func cmdModulesCheck(dirs []string, options moduleCheckOptions, stdout, stderr io.Writer) error {
	if options.Buck && (options.BuildDir != "" || options.Preset != "" || options.Config != "") {
		return exitErr(2, fmt.Errorf("--buck cannot be combined with CMake build-tree flags (-b/-p/-c)"))
	}
	if options.Buck && len(dirs) == 0 {
		return exitErr(2, fmt.Errorf("--buck requires a rules_cpp [module-sources] manifest"))
	}
	if len(dirs) > 0 && (options.BuildDir != "" || options.Preset != "" || options.Config != "") {
		return exitErr(2, fmt.Errorf("pass directory path(s) or build-tree flags (-b/-p/-c), not both"))
	}

	var report *moduleCheckReport
	var err error

	if len(dirs) > 0 {
		cwd, _ := os.Getwd()
		combined := &moduleCheckReport{
			Mode:        "directory",
			StrictNames: options.StrictNames,
			Findings:    []cxxmodules.Finding{},
		}
		read := checkModuleDirectory
		if options.Buck {
			combined.Mode = "buck"
			read = checkBuckModules
		}
		for _, d := range dirs {
			r, rerr := read(d, cwd, options)
			if rerr != nil {
				return exitErr(2, rerr)
			}
			combined.Targets += r.Targets
			combined.ModuleUnits += r.ModuleUnits
			combined.SourceFiles += r.SourceFiles
			combined.Findings = append(combined.Findings, r.Findings...)
		}
		sortFindings(combined.Findings)
		report = combined
	} else {
		// Prefer inspecting the configured build tree via File API codemodel-v2.
		p, perr := openProject()
		if perr != nil {
			return exitErr(2, perr)
		}
		dir, cfg, selErr := resolveModuleCheckTree(p, options.treeOptions)
		if selErr != nil {
			return exitErr(2, selErr)
		}
		if dir != "" {
			report, err = checkBuildTreeModules(dir, cfg, options)
			if err != nil {
				return exitErr(2, fmt.Errorf("reading module metadata from %s: %w (run `cmk config` first, or pass a source directory)", p.relToRoot(dir), err))
			}
		} else {
			// Fallback: no configured build tree yet; check src/ if present.
			srcDir := filepath.Join(p.Root, "src")
			if st, serr := os.Stat(srcDir); serr == nil && st.IsDir() {
				report, err = checkModuleDirectory(srcDir, p.Root, options)
				if err != nil {
					return exitErr(2, err)
				}
			} else {
				return exitErr(2, fmt.Errorf("no configured build directory found; run `cmk config` or pass a source directory (e.g. `cmk modules check src`)"))
			}
		}
	}

	if options.JSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return exitErr(2, err)
		}
	} else {
		for _, f := range report.Findings {
			loc := f.File
			if f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			if f.Target != "" {
				fmt.Fprintf(stdout, "%s: [%s] (%s) %s\n", loc, f.Code, f.Target, f.Message)
			} else {
				fmt.Fprintf(stdout, "%s: [%s] %s\n", loc, f.Code, f.Message)
			}
		}
		if len(report.Findings) == 0 {
			fmt.Fprintf(stderr, "cmk: module check clean (%d module units, %d C++ files)\n", report.ModuleUnits, report.SourceFiles)
		} else {
			fmt.Fprintf(stderr, "cmk: %d module layout issue(s) found\n", len(report.Findings))
		}
	}

	for _, f := range report.Findings {
		if !strings.HasPrefix(f.Code, "review-") {
			return &exitCodeError{code: 1, silent: true}
		}
	}
	return nil
}

func resolveModuleCheckTree(p *Project, opts treeOptions) (dir, config string, err error) {
	if opts.BuildDir != "" && opts.Preset != "" {
		return "", "", fmt.Errorf("pass either --build or --preset, not both")
	}
	if opts.BuildDir != "" {
		abs, err := filepath.Abs(opts.BuildDir)
		if err != nil {
			return "", "", err
		}
		return abs, opts.Config, nil
	}
	if opts.Preset != "" {
		if !p.Managed {
			return "", "", fmt.Errorf("--preset requires %s", configFileName)
		}
		pr, err := resolvePreset(p.Cfg, opts.Preset)
		if err != nil {
			return "", "", err
		}
		return presetBuildDir(p, pr), opts.Config, nil
	}
	if p.Managed {
		pr, err := resolvePreset(p.Cfg, "")
		if err == nil && pr != nil {
			d := presetBuildDir(p, pr)
			if fileExists(filepath.Join(d, "CMakeCache.txt")) {
				return d, opts.Config, nil
			}
		}
	}
	if len(p.BuildDirs) == 1 {
		for _, abs := range p.BuildDirs {
			return abs, opts.Config, nil
		}
	}
	return "", "", nil
}
