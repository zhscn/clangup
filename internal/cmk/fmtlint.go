package cmk

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var cppSourceExts = map[string]bool{
	".c":   true,
	".c++": true,
	".cc":  true,
	".cpp": true,
	".cxx": true,
}

var cppModuleExts = map[string]bool{
	".ccm":  true,
	".cppm": true,
	".c++m": true,
	".cxxm": true,
	".ixx":  true,
	".mxx":  true,
	".mpp":  true,
}

var cppHeaderExts = map[string]bool{
	".h":   true,
	".h++": true,
	".hh":  true,
	".hpp": true,
	".hxx": true,
}

func isCppFile(path string) bool {
	ext := filepath.Ext(path)
	if cppSourceExts[ext] || cppModuleExts[ext] {
		return true
	}
	return cppHeaderExts[ext]
}

func gitList(root string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	var files []string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// selectFiles resolves the file selection shared by fmt and lint into
// absolute paths. Without an explicit mode it selects changes relative to
// HEAD.
func selectFiles(p *Project, all, staged, unstaged bool, ignore []string, verbose bool) ([]string, error) {
	modes := 0
	for _, b := range []bool{all, staged, unstaged} {
		if b {
			modes++
		}
	}
	if modes > 1 {
		return nil, errors.New("select at most one of --all/--staged/--unstaged")
	}

	var files []string
	var err error
	switch {
	case all:
		files, err = gitList(p.Root, "ls-files")
	case staged:
		files, err = gitList(p.Root, "diff", "--name-only", "--cached")
	case unstaged:
		files, err = gitList(p.Root, "diff", "--name-only")
	default:
		files, err = gitList(p.Root, "diff", "--name-only", "HEAD")
		if err != nil {
			files, err = gitList(p.Root, "diff", "--name-only", "--cached")
		}
	}
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		abs := filepath.Join(p.Root, f)
		if _, statErr := os.Stat(abs); statErr != nil {
			continue
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		if ignored(f, ignore) {
			if verbose {
				fmt.Println("Skipping (ignored):", f)
			}
			continue
		}
		if !isCppFile(f) {
			if verbose {
				fmt.Println("Skipping (not C/C++):", f)
			}
			continue
		}
		out = append(out, abs)
	}
	sort.Strings(out)
	if verbose {
		fmt.Printf("Found %d candidate file(s).\n", len(files))
	}
	return out, nil
}

// isBuildTreeDir reports whether dir looks like a CMake/Ninja build tree.
func isBuildTreeDir(dir string) bool {
	return fileExists(filepath.Join(dir, "CMakeCache.txt")) ||
		fileExists(filepath.Join(dir, "build.ninja"))
}

func isIgnoredRel(rel string, patterns []string, isDir bool) bool {
	if len(patterns) == 0 || rel == "" || rel == "." {
		return false
	}
	slash := filepath.ToSlash(rel)
	if ignored(slash, patterns) {
		return true
	}
	if isDir && ignored(slash+"/", patterns) {
		return true
	}
	return false
}

// walkCppDir recursively finds C/C++ files under dir, skipping hidden
// directories, CMake/Ninja build trees, and configured ignore globs.
func walkCppDir(root, dir string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == dir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if isBuildTreeDir(path) {
				if verbose && out != nil {
					fmt.Fprintln(out, "Skipping (build tree):", path)
				}
				return filepath.SkipDir
			}
			if root != "" {
				if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					if isIgnoredRel(rel, ignore, true) {
						if verbose && out != nil {
							fmt.Fprintln(out, "Skipping (ignored):", filepath.ToSlash(rel))
						}
						return filepath.SkipDir
					}
				}
			}
			return nil
		}
		if !isCppFile(path) {
			return nil
		}
		if root != "" {
			if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				if isIgnoredRel(rel, ignore, false) {
					if verbose && out != nil {
						fmt.Fprintln(out, "Skipping (ignored):", filepath.ToSlash(rel))
					}
					return nil
				}
			}
		}
		files = append(files, filepath.Clean(path))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func resolveExplicitFiles(files []string) ([]string, error) {
	return resolveExplicitPaths("", files, nil, false, io.Discard)
}

// resolveExplicitPaths resolves file and directory arguments into deduplicated
// absolute paths. Explicit files preserve order (regardless of extension);
// directories are walked recursively for C/C++ files while skipping hidden
// directories, CMake/Ninja build trees, and ignore patterns.
func resolveExplicitPaths(root string, paths []string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	seen := map[string]bool{}
	resolved := make([]string, 0, len(paths))
	add := func(abs string) {
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			resolved = append(resolved, abs)
		}
	}
	for _, raw := range paths {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("file not found: %s", abs)
		}
		if info.IsDir() {
			found, err := walkCppDir(root, abs, ignore, verbose, out)
			if err != nil {
				return nil, err
			}
			for _, f := range found {
				add(f)
			}
			continue
		}
		add(abs)
	}
	return resolved, nil
}

func verifyGitRef(root, ref string) bool {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return cmd.Run() == nil
}

func resolveBranchBase(root, requested string) (string, error) {
	if requested != "" && requested != "auto" {
		if !verifyGitRef(root, requested) {
			return "", fmt.Errorf("branch base %q is not a valid git ref", requested)
		}
		return requested, nil
	}
	for _, candidate := range []string{"origin/main", "main"} {
		if verifyGitRef(root, candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("cannot resolve branch base; pass --branch=<ref>")
}

func filterScopedFiles(p *Project, candidates []string, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	seen := map[string]bool{}
	var files []string
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		abs := candidate
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(p.Root, candidate)
		}
		abs = filepath.Clean(abs)
		rel, err := filepath.Rel(p.Root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if verbose && out != nil {
				fmt.Fprintln(out, "Skipping (outside project):", candidate)
			}
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if ignored(rel, ignore) || !isCppFile(rel) {
			continue
		}
		files = append(files, abs)
	}
	sort.Strings(files)
	return files, nil
}

func selectScopedFiles(p *Project, scope scopeOptions, ignore []string, verbose bool, out io.Writer) ([]string, error) {
	var candidates []string
	var err error
	switch {
	case scope.Commit != "":
		if !verifyGitRef(p.Root, scope.Commit) {
			return nil, fmt.Errorf("commit %q is not a valid git ref", scope.Commit)
		}
		candidates, err = gitList(p.Root, "diff", "--name-only", "--diff-filter=AM", scope.Commit+"^!")
	case scope.Branch != "":
		base, baseErr := resolveBranchBase(p.Root, scope.Branch)
		if baseErr != nil {
			return nil, baseErr
		}
		candidates, err = gitList(p.Root, "diff", "--name-only", "--diff-filter=AM", base+"...HEAD")
	case scope.All:
		files, gitErr := selectFiles(p, true, false, false, ignore, verbose)
		if gitErr == nil {
			return files, nil
		}
		// Outside a git repository, fall back to walking the project tree
		// while skipping hidden directories, build trees, and ignored globs.
		if _, statErr := os.Stat(filepath.Join(p.Root, ".git")); os.IsNotExist(statErr) {
			return walkCppDir(p.Root, p.Root, ignore, verbose, out)
		}
		return nil, gitErr
	default:
		return selectFiles(p, scope.All, scope.Staged, scope.Unstaged, ignore, verbose)
	}
	if err != nil {
		return nil, err
	}
	return filterScopedFiles(p, candidates, ignore, verbose, out)
}

func selectLintScopeFiles(p *Project, options lintOptions) ([]string, error) {
	return selectScopedFiles(p, options.scopeOptions, p.Cfg.Lint.Ignore, options.Verbose, os.Stdout)
}

type fmtJSONReplacement struct {
	Line   int `json:"line"`
	Column int `json:"column"`
	Length int `json:"length"`
}

type fmtJSONFile struct {
	File         string               `json:"file"`
	Changed      bool                 `json:"changed"`
	Replacements []fmtJSONReplacement `json:"replacements,omitempty"`
	Diff         string               `json:"diff,omitempty"`
}

type fmtJSONReport struct {
	Checked int           `json:"checked"`
	Changed int           `json:"changed"`
	DryRun  bool          `json:"dry_run"`
	Files   []fmtJSONFile `json:"files"`
}

type clangFormatXMLReplacements struct {
	Items []struct {
		Offset int `xml:"offset,attr"`
		Length int `xml:"length,attr"`
	} `xml:"replacement"`
}

// parseClangFormatReplacements converts clang-format's --output-replacements-xml
// byte offsets into 1-based line and column positions against src.
func parseClangFormatReplacements(xmlData, src []byte) ([]fmtJSONReplacement, error) {
	var parsed clangFormatXMLReplacements
	if err := xml.Unmarshal(xmlData, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Items) == 0 {
		return nil, nil
	}
	lineStarts := []int{0}
	for i, b := range src {
		if b == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	out := make([]fmtJSONReplacement, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		off := max(0, min(it.Offset, len(src)))
		idx := sort.Search(len(lineStarts), func(i int) bool { return lineStarts[i] > off }) - 1
		if idx < 0 {
			idx = 0
		}
		out = append(out, fmtJSONReplacement{
			Line:   idx + 1,
			Column: off - lineStarts[idx] + 1,
			Length: it.Length,
		})
	}
	return out, nil
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

func splitDiffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// unifiedDiff renders a standard 3-line-context unified diff between before and after.
func unifiedDiff(label string, before, after []byte) string {
	a := splitDiffLines(before)
	b := splitDiffLines(after)
	if len(a) == len(b) && bytes.Equal(before, after) {
		return ""
	}

	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}

	ops := make([]diffOp, 0, len(a)+len(b))
	for i := 0; i < prefix; i++ {
		ops = append(ops, diffOp{' ', a[i]})
	}

	midA := a[prefix : len(a)-suffix]
	midB := b[prefix : len(b)-suffix]
	if len(midA)*len(midB) <= 2_000_000 {
		m, n := len(midA), len(midB)
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if midA[i] == midB[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m && j < n {
			if midA[i] == midB[j] {
				ops = append(ops, diffOp{' ', midA[i]})
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				ops = append(ops, diffOp{'-', midA[i]})
				i++
			} else {
				ops = append(ops, diffOp{'+', midB[j]})
				j++
			}
		}
		for ; i < m; i++ {
			ops = append(ops, diffOp{'-', midA[i]})
		}
		for ; j < n; j++ {
			ops = append(ops, diffOp{'+', midB[j]})
		}
	} else {
		for _, l := range midA {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range midB {
			ops = append(ops, diffOp{'+', l})
		}
	}

	for i := len(a) - suffix; i < len(a); i++ {
		ops = append(ops, diffOp{' ', a[i]})
	}

	const ctx = 3
	type hunkRange struct{ start, end int }
	var hunks []hunkRange
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		s := max(0, i-ctx)
		e := min(len(ops), i+ctx+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = max(hunks[len(hunks)-1].end, e)
		} else {
			hunks = append(hunks, hunkRange{s, e})
		}
	}
	if len(hunks) == 0 {
		return ""
	}

	// Precompute 1-based line numbers before each op.
	aLine := make([]int, len(ops)+1)
	bLine := make([]int, len(ops)+1)
	ai, bi := 1, 1
	for i, op := range ops {
		aLine[i], bLine[i] = ai, bi
		switch op.kind {
		case ' ':
			ai++
			bi++
		case '-':
			ai++
		case '+':
			bi++
		}
	}
	aLine[len(ops)], bLine[len(ops)] = ai, bi

	var buf strings.Builder
	fmt.Fprintf(&buf, "--- a/%s\n+++ b/%s\n", label, label)
	for _, h := range hunks {
		oldCount, newCount := 0, 0
		for _, op := range ops[h.start:h.end] {
			if op.kind != '+' {
				oldCount++
			}
			if op.kind != '-' {
				newCount++
			}
		}
		oldStart := aLine[h.start]
		if oldCount == 0 {
			oldStart--
		}
		newStart := bLine[h.start]
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&buf, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, op := range ops[h.start:h.end] {
			buf.WriteByte(op.kind)
			buf.WriteString(op.line)
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

func cmdFmt(explicitPaths []string, options fmtOptions, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	logOut := out
	if options.JSON {
		logOut = errOut
	}
	checkMode := options.DryRun || options.Check || options.Diff

	p, err := openProject()
	if err != nil {
		return exitErr(2, err)
	}
	var files []string
	if len(explicitPaths) > 0 {
		files, err = resolveExplicitPaths(p.Root, explicitPaths, p.Cfg.Fmt.Ignore, options.Verbose, logOut)
	} else {
		files, err = selectScopedFiles(p, options.scopeOptions, p.Cfg.Fmt.Ignore, options.Verbose, logOut)
	}
	if err != nil {
		return exitErr(2, err)
	}
	if len(files) == 0 {
		if options.JSON {
			return writeJSON(out, fmtJSONReport{
				Checked: 0,
				Changed: 0,
				DryRun:  checkMode,
				Files:   []fmtJSONFile{},
			})
		}
		fmt.Fprintln(out, "No source files to format.")
		return nil
	}
	if options.Verbose {
		for _, file := range files {
			fmt.Fprintln(logOut, file)
		}
	}
	clangFormat, err := p.configuredTool("clang-format", p.Cfg.Fmt.Command)
	if err != nil {
		return exitErr(2, err)
	}

	jobs := options.Jobs
	if jobs <= 0 {
		jobs = defaultJobs()
	}

	type res struct {
		file         string
		wouldChange  bool
		replacements []fmtJSONReplacement
		diff         string
	}
	results, errs := runParallel(files, jobs, func(abs string) (res, error) {
		if options.Diff {
			before, err := os.ReadFile(abs)
			if err != nil {
				return res{}, err
			}
			cmd := exec.Command(clangFormat, abs)
			cmd.Dir = p.Root
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = err.Error()
				}
				return res{}, fmt.Errorf("%s: %s", abs, msg)
			}
			after := stdout.Bytes()
			if bytes.Equal(before, after) {
				return res{file: abs}, nil
			}
			label := abs
			if rel, relErr := filepath.Rel(p.Root, abs); relErr == nil && !strings.HasPrefix(rel, "..") {
				label = filepath.ToSlash(rel)
			}
			return res{
				file:        abs,
				wouldChange: true,
				diff:        unifiedDiff(label, before, after),
			}, nil
		}
		if checkMode {
			cmd := exec.Command(clangFormat, "--output-replacements-xml", abs)
			cmd.Dir = p.Root
			output, err := cmd.CombinedOutput()
			if err != nil {
				return res{}, fmt.Errorf("%s: %s", abs, strings.TrimSpace(string(output)))
			}
			if !bytes.Contains(output, []byte("<replacement ")) {
				return res{file: abs}, nil
			}
			var repls []fmtJSONReplacement
			if options.JSON {
				src, readErr := os.ReadFile(abs)
				if readErr == nil {
					repls, _ = parseClangFormatReplacements(output, src)
				}
			}
			return res{file: abs, wouldChange: true, replacements: repls}, nil
		}
		before, err := os.ReadFile(abs)
		if err != nil {
			return res{}, err
		}
		cmd := exec.Command(clangFormat, "-i", abs)
		cmd.Dir = p.Root
		outBytes, err := cmd.CombinedOutput()
		if err != nil {
			return res{}, fmt.Errorf("%s: %s", abs, strings.TrimSpace(string(outBytes)))
		}
		after, err := os.ReadFile(abs)
		if err != nil {
			return res{}, err
		}
		return res{file: abs, wouldChange: !bytes.Equal(before, after)}, nil
	})

	var firstErr error
	changed := 0
	jsonFiles := make([]fmtJSONFile, 0, len(results))
	for i, r := range results {
		if errs[i] != nil {
			fmt.Fprintln(errOut, "cmk:", errs[i])
			if firstErr == nil {
				firstErr = errors.New("clang-format failed on some files")
			}
			continue
		}
		if r.wouldChange {
			if !options.JSON {
				if options.Diff {
					fmt.Fprint(out, r.diff)
				} else if checkMode {
					fmt.Fprintln(out, r.file)
				}
			}
			changed++
		}
		if options.JSON {
			jsonFiles = append(jsonFiles, fmtJSONFile{
				File:         r.file,
				Changed:      r.wouldChange,
				Replacements: r.replacements,
				Diff:         r.diff,
			})
		}
	}
	if firstErr != nil {
		return exitErr(2, firstErr)
	}
	if options.JSON {
		if err := writeJSON(out, fmtJSONReport{
			Checked: len(files),
			Changed: changed,
			DryRun:  checkMode,
			Files:   jsonFiles,
		}); err != nil {
			return exitErr(2, err)
		}
		if checkMode && changed > 0 {
			return &exitCodeError{code: 1, silent: true}
		}
		return nil
	}
	if checkMode {
		if changed > 0 {
			return exitErr(1, fmt.Errorf("%d file(s) need formatting.", changed))
		}
		return nil
	}
	fmt.Fprintf(out, "Formatted %d file(s), %d changed.\n", len(files), changed)
	return nil
}

func writeJSON(out io.Writer, value any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

// compileDBFiles returns the sorted source files in compile_commands.json.
func compileDBFiles(buildDir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(buildDir, "compile_commands.json"))
	if err != nil {
		return nil, fmt.Errorf("no compile_commands.json in %s; run `cmk config` first", buildDir)
	}
	var entries []struct {
		Directory string `json:"directory"`
		File      string `json:"file"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []string
	for _, e := range entries {
		f := e.File
		if !filepath.IsAbs(f) {
			f = filepath.Join(e.Directory, f)
		}
		f = filepath.Clean(f)
		if !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}

func lintCommandArgs(dir string, cfg LintCfg, warningsAsErrors, fix, useColor bool) []string {
	args := []string{"-p", dir}
	if cfg.HeaderFilter != "" {
		args = append(args, "-header-filter="+cfg.HeaderFilter)
	}
	if warningsAsErrors || cfg.WarningsAsErrors {
		args = append(args, "-warnings-as-errors=*")
	}
	if fix {
		args = append(args, "--fix")
	}
	if useColor {
		args = append(args, "--use-color")
	}
	return append(args, cfg.ExtraArgs...)
}

type lintNote struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
	rawLines []string
}

type lintDiagnostic struct {
	File     string     `json:"file"`
	Line     int        `json:"line"`
	Column   int        `json:"column"`
	Severity string     `json:"severity"`
	Message  string     `json:"message"`
	Check    string     `json:"check,omitempty"`
	Notes    []lintNote `json:"notes,omitempty"`
	rawLines []string
}

type lintJSONReport struct {
	Files       int              `json:"files"`
	Warnings    int              `json:"warnings"`
	Errors      int              `json:"errors"`
	Diagnostics []lintDiagnostic `json:"diagnostics"`
}

var (
	ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	diagLocRe    = regexp.MustCompile(`^(.+?):(\d+):(\d+): (warning|error|fatal error|note): (.+?)(?: \[([^\]]+)\])?$`)
	diagNoLocRe  = regexp.MustCompile(`^(warning|error|fatal error): (.+?)(?: \[([^\]]+)\])?$`)
	tidyNoiseRe  = regexp.MustCompile(`^(?:\d+ warnings?(?: and \d+ errors?)? generated\.|Suppressed \d+ warnings? .*|Use -header-filter=.*|\d+ warnings? treated as errors?\.?|Error while processing .+\.)$`)
)

func stripANSI(s string) string {
	return ansiEscapeRe.ReplaceAllString(s, "")
}

func canonicalDiagPath(root, file string) string {
	if file == "" {
		return ""
	}
	if !filepath.IsAbs(file) && root != "" {
		file = filepath.Join(root, file)
	}
	return filepath.Clean(file)
}

func isClangTidyNoiseLine(line string) bool {
	trimmed := strings.TrimSpace(stripANSI(line))
	return trimmed == "" || tidyNoiseRe.MatchString(trimmed)
}

// parseClangTidyOutput parses clang-tidy diagnostic blocks (with attached
// source snippets and notes) from text, preserving original colored lines for
// terminal rendering while normalizing metadata for deduplication and JSON.
func parseClangTidyOutput(root, text string) []lintDiagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var diags []lintDiagnostic
	var cur *lintDiagnostic
	var curNote *lintNote

	flush := func() {
		if curNote != nil && cur != nil {
			cur.Notes = append(cur.Notes, *curNote)
			curNote = nil
		}
		if cur != nil {
			diags = append(diags, *cur)
			cur = nil
		}
	}

	for raw := range strings.Lines(text) {
		rawLine := strings.TrimRight(raw, "\r\n")
		plain := stripANSI(rawLine)

		if m := diagLocRe.FindStringSubmatch(plain); m != nil {
			file := canonicalDiagPath(root, m[1])
			lineNum, _ := strconv.Atoi(m[2])
			colNum, _ := strconv.Atoi(m[3])
			sev := m[4]
			msg := m[5]
			check := m[6]
			if sev == "note" {
				if cur != nil {
					if curNote != nil {
						cur.Notes = append(cur.Notes, *curNote)
					}
					curNote = &lintNote{
						File:     file,
						Line:     lineNum,
						Column:   colNum,
						Message:  msg,
						rawLines: []string{rawLine},
					}
					continue
				}
			} else {
				flush()
				cur = &lintDiagnostic{
					File:     file,
					Line:     lineNum,
					Column:   colNum,
					Severity: sev,
					Message:  msg,
					Check:    check,
					rawLines: []string{rawLine},
				}
				continue
			}
		} else if m := diagNoLocRe.FindStringSubmatch(plain); m != nil {
			flush()
			cur = &lintDiagnostic{
				Severity: m[1],
				Message:  m[2],
				Check:    m[3],
				rawLines: []string{rawLine},
			}
			continue
		}

		if curNote != nil {
			curNote.rawLines = append(curNote.rawLines, rawLine)
		} else if cur != nil {
			cur.rawLines = append(cur.rawLines, rawLine)
		}
	}
	flush()
	return diags
}

func (d *lintDiagnostic) dedupKey() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s:%d:%d:%s:%s:%s", d.File, d.Line, d.Column, d.Severity, d.Check, d.Message)
	for _, n := range d.Notes {
		fmt.Fprintf(&b, "\x00%s:%d:%d:%s", n.File, n.Line, n.Column, n.Message)
	}
	return b.String()
}

func severityRank(sev string) int {
	switch sev {
	case "fatal error":
		return 0
	case "error":
		return 1
	case "warning":
		return 2
	default:
		return 3
	}
}

// deduplicateDiagnostics collapses identical diagnostics (e.g. shared headers
// reported by multiple translation units) and sorts them deterministically by
// file, line, column, severity, check, and message.
func deduplicateDiagnostics(diags []lintDiagnostic) []lintDiagnostic {
	if len(diags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(diags))
	out := make([]lintDiagnostic, 0, len(diags))
	for _, d := range diags {
		key := d.dedupKey()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b lintDiagnostic) int {
		if c := cmp.Compare(a.File, b.File); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Line, b.Line); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Column, b.Column); c != 0 {
			return c
		}
		if c := cmp.Compare(severityRank(a.Severity), severityRank(b.Severity)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Check, b.Check); c != 0 {
			return c
		}
		return cmp.Compare(a.Message, b.Message)
	})
	return out
}

// resolveApplyReplacements looks for clang-apply-replacements next to
// clang-tidy first, then through the project toolchain / PATH. Returns ""
// when unavailable so cmk lint --fix can fall back to serial mode.
func resolveApplyReplacements(p *Project, clangTidyPath string) string {
	if clangTidyPath != "" {
		sibling := filepath.Join(filepath.Dir(clangTidyPath), "clang-apply-replacements")
		if path, err := exec.LookPath(sibling); err == nil {
			return path
		}
	}
	if path, err := p.tool("clang-apply-replacements"); err == nil {
		return path
	}
	return ""
}

func dirHasYAMLFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func filterNonNoiseLines(text string) string {
	var kept []string
	for raw := range strings.Lines(text) {
		line := strings.TrimRight(raw, "\r\n")
		if !isClangTidyNoiseLine(line) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func cmdLint(explicitPaths []string, options lintOptions, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	logOut := out
	if options.JSON {
		logOut = errOut
	}

	// clang-tidy reads this build dir's compile_commands.json; on a stale
	// configuration its diagnostics reflect flags nobody builds with, so
	// lint resolves its tree exactly like the build commands do.
	tree, err := resolveBuildTree(variantOptions{treeOptions: options.treeOptions}, false)
	if err != nil {
		return exitErr(2, err)
	}
	p, dir := tree.p, tree.dir
	cdbPath := filepath.Join(dir, "compile_commands.json")
	if _, err := os.Stat(cdbPath); err != nil {
		if !os.IsNotExist(err) {
			return exitErr(2, err)
		}
		fmt.Fprintf(errOut, "compile_commands.json missing in %s — running `cmake` to generate it.\n", dir)
		// In a foreign tree the export is simply off; turning it on is the
		// one change cmk makes, and it leaves the rest of the cache alone.
		if err := tree.regenerate("-DCMAKE_EXPORT_COMPILE_COMMANDS=ON"); err != nil {
			return exitErr(2, err)
		}
		if _, err := os.Stat(cdbPath); err != nil {
			return exitErr(2, fmt.Errorf("compile_commands.json still missing after refresh; ensure CMAKE_EXPORT_COMPILE_COMMANDS=ON in %s", dir))
		}
	}
	lintDBDir, selectedConfig, err := tree.lintCompilationDatabase()
	if err != nil {
		return exitErr(2, err)
	}
	cdb, err := compileDBFiles(lintDBDir)
	if err != nil {
		return exitErr(2, err)
	}

	var files []string
	if options.Interactive {
		cands := append([]string(nil), cdb...)
		if len(cands) == 0 {
			return exitErr(2, fmt.Errorf("no source files in %s", filepath.Join(lintDBDir, "compile_commands.json")))
		}
		display := make([]string, len(cands))
		for i, candidate := range cands {
			rel, relErr := filepath.Rel(p.Root, candidate)
			if relErr == nil {
				display[i] = rel
			} else {
				display[i] = candidate
			}
		}
		sel, err := completingRead(display)
		if err != nil {
			return exitErr(2, err)
		}
		if sel == "" {
			return exitErr(2, errors.New("no source file selected"))
		}
		for i, shown := range display {
			if shown == sel {
				files = []string{cands[i]}
				break
			}
		}
		if len(files) == 0 {
			return exitErr(2, fmt.Errorf("selected file %q not found in compile database", sel))
		}
	} else if len(explicitPaths) > 0 {
		files, err = resolveExplicitPaths(p.Root, explicitPaths, p.Cfg.Lint.Ignore, options.Verbose, logOut)
		if err != nil {
			return exitErr(2, err)
		}
	} else {
		files, err = selectScopedFiles(p, options.scopeOptions, p.Cfg.Lint.Ignore, options.Verbose, logOut)
		if err != nil {
			return exitErr(2, err)
		}
	}
	if len(files) == 0 {
		if options.JSON {
			return writeJSON(out, lintJSONReport{
				Files:       0,
				Warnings:    0,
				Errors:      0,
				Diagnostics: []lintDiagnostic{},
			})
		}
		fmt.Fprintln(out, "No source files to lint.")
		return nil
	}
	if options.Verbose {
		if selectedConfig != "" {
			fmt.Fprintln(logOut, "CMake configuration:", selectedConfig)
		}
		fmt.Fprintln(logOut, "Compilation database:", filepath.Join(lintDBDir, "compile_commands.json"))
		for _, file := range files {
			fmt.Fprintln(logOut, file)
		}
	}

	jobs := options.Jobs
	if jobs <= 0 {
		jobs = defaultJobs()
	}

	useColor := !options.JSON && stdoutIsTerminal()
	clangTidy, err := p.configuredTool("clang-tidy", p.Cfg.Lint.Command)
	if err != nil {
		return exitErr(2, err)
	}
	if err := tree.prepareLintRustDeps(jobs, options.Verbose); err != nil {
		return exitErr(2, err)
	}
	if err := tree.prepareLintModuleDeps(lintDBDir, files, jobs, options.Verbose); err != nil {
		return exitErr(2, err)
	}

	parallelFix := false
	applyTool := ""
	fixesDir := ""
	workerJobs := jobs
	if options.Fix {
		if jobs > 1 && len(files) > 1 {
			applyTool = resolveApplyReplacements(p, clangTidy)
			if applyTool != "" {
				var mkErr error
				fixesDir, mkErr = os.MkdirTemp("", "cmk-lint-fixes-*")
				if mkErr != nil {
					return exitErr(2, mkErr)
				}
				defer os.RemoveAll(fixesDir)
				parallelFix = true
			} else {
				if options.Verbose {
					fmt.Fprintln(logOut, "clang-apply-replacements not found; running --fix serially.")
				}
				workerJobs = 1
			}
		} else {
			workerJobs = 1
		}
	}

	tidyArgs := lintCommandArgs(lintDBDir, p.Cfg.Lint, options.WarningsAsErrors, options.Fix && !parallelFix, useColor)

	type lintItem struct {
		idx  int
		file string
	}
	items := make([]lintItem, len(files))
	for i, f := range files {
		items[i] = lintItem{idx: i, file: f}
	}

	type res struct {
		file       string
		diags      []lintDiagnostic
		toolStderr string
		failed     bool
	}
	results, errs := runParallel(items, workerJobs, func(it lintItem) (res, error) {
		args := append([]string(nil), tidyArgs...)
		if parallelFix {
			args = append(args, "--export-fixes="+filepath.Join(fixesDir, fmt.Sprintf("fix-%06d.yaml", it.idx)))
		}
		args = append(args, it.file)
		cmd := exec.Command(clangTidy, args...)
		cmd.Dir = p.Root
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		failed := false
		if err != nil {
			if _, ok := err.(*exec.ExitError); !ok {
				return res{}, fmt.Errorf("clang-tidy failed to start for %s: %w", it.file, err)
			}
			failed = true
		}
		stdoutText, stderrText := stdout.String(), stderr.String()
		diags := parseClangTidyOutput(p.Root, stdoutText)
		if len(diags) == 0 && strings.TrimSpace(stderrText) != "" {
			diags = parseClangTidyOutput(p.Root, stderrText)
		}
		var toolErr string
		if failed && len(diags) == 0 {
			parts := []string{}
			if s := filterNonNoiseLines(stderrText); s != "" {
				parts = append(parts, s)
			}
			if s := strings.TrimSpace(stdoutText); s != "" {
				parts = append(parts, s)
			}
			toolErr = strings.Join(parts, "\n")
			if toolErr == "" {
				toolErr = "clang-tidy exited with an error and no diagnostics"
			}
		}
		return res{
			file:       it.file,
			diags:      diags,
			toolStderr: toolErr,
			failed:     failed,
		}, nil
	})

	var allDiags []lintDiagnostic
	findingFailures := 0
	toolFailures := 0
	for i, r := range results {
		if errs[i] != nil {
			fmt.Fprintln(errOut, errs[i])
			toolFailures++
			continue
		}
		allDiags = append(allDiags, r.diags...)
		if r.toolStderr != "" {
			fmt.Fprintf(errOut, "── %s ──\n%s\n", r.file, r.toolStderr)
			toolFailures++
			continue
		}
		if r.failed {
			findingFailures++
		}
	}

	deduped := deduplicateDiagnostics(allDiags)
	if deduped == nil {
		deduped = []lintDiagnostic{}
	}
	totalWarnings, totalErrors := 0, 0
	for _, d := range deduped {
		switch d.Severity {
		case "error", "fatal error":
			totalErrors++
		case "warning":
			totalWarnings++
		}
	}

	if toolFailures > 0 {
		return exitErr(2, fmt.Errorf("%d/%d file(s) failed to run clang-tidy", toolFailures, len(files)))
	}

	if parallelFix && dirHasYAMLFiles(fixesDir) {
		applyCmd := exec.Command(applyTool, "--ignore-insert-conflict", fixesDir)
		applyCmd.Dir = p.Root
		if outBytes, err := applyCmd.CombinedOutput(); err != nil {
			if msg := strings.TrimSpace(string(outBytes)); msg != "" {
				fmt.Fprintln(errOut, msg)
			}
			return exitErr(2, fmt.Errorf("clang-apply-replacements failed: %w", err))
		}
	}

	if options.JSON {
		if err := writeJSON(out, lintJSONReport{
			Files:       len(files),
			Warnings:    totalWarnings,
			Errors:      totalErrors,
			Diagnostics: deduped,
		}); err != nil {
			return exitErr(2, err)
		}
		if findingFailures > 0 || totalErrors > 0 {
			return &exitCodeError{code: 1, silent: true}
		}
		return nil
	}

	type fileCounts struct {
		file             string
		warnings, errors int
	}
	countsByFile := map[string]*fileCounts{}
	var fileOrder []string
	for _, d := range deduped {
		for _, line := range d.rawLines {
			fmt.Fprintln(out, line)
		}
		for _, n := range d.Notes {
			for _, line := range n.rawLines {
				fmt.Fprintln(out, line)
			}
		}
		key := d.File
		if key == "" {
			key = "<general>"
		}
		fc := countsByFile[key]
		if fc == nil {
			fc = &fileCounts{file: key}
			countsByFile[key] = fc
			fileOrder = append(fileOrder, key)
		}
		switch d.Severity {
		case "error", "fatal error":
			fc.errors++
		case "warning":
			fc.warnings++
		}
	}

	if len(fileOrder) > 0 {
		fmt.Fprintln(out, "\nLint summary:")
		for _, key := range fileOrder {
			fc := countsByFile[key]
			var parts []string
			if fc.warnings > 0 {
				parts = append(parts, fmt.Sprintf("%d warning(s)", fc.warnings))
			}
			if fc.errors > 0 {
				parts = append(parts, fmt.Sprintf("%d error(s)", fc.errors))
			}
			fmt.Fprintf(out, "  %s: %s\n", fc.file, strings.Join(parts, ", "))
		}
	}

	if findingFailures > 0 || totalErrors > 0 {
		return exitErr(1, fmt.Errorf("%d/%d file(s) failed clang-tidy (%d error(s), %d warning(s))", findingFailures, len(files), totalErrors, totalWarnings))
	}
	fmt.Fprintf(out, "Linted %d file(s), %d warning(s).\n", len(files), totalWarnings)
	return nil
}

// prepareLintRustDeps refreshes generated Rust headers for clang-tidy, which
// reads compilation commands without asking CMake to build their targets.
func (t *buildTree) prepareLintRustDeps(jobs int, verbose bool) error {
	if t.foreign {
		return nil
	}
	rustTargets := map[string]bool{}
	for name, crate := range t.p.Cfg.Rust {
		if crate.CxxBridge || len(crate.Headers) != 0 {
			rustTargets[rustCargoTargetName(rustCMakeName(name, crate))] = true
		}
	}
	if len(rustTargets) == 0 {
		return nil
	}
	targets, err := t.collectTargets()
	if err != nil {
		return err
	}
	var generators []string
	for _, target := range targets {
		if target.Type == "UTILITY" && rustTargets[target.Name] {
			generators = append(generators, target.Name)
		}
	}
	if len(generators) == 0 {
		return nil
	}
	return t.build(jobs, generators, false, verbose, nil)
}

func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
