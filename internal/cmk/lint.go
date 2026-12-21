package cmk

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zhscn/clangup/internal/cmk/checks"
	"github.com/zhscn/clangup/internal/cmk/sourcefiles"
)

func lintCommandArgs(dir string, warningsAsErrors, fix, useColor bool) []string {
	args := []string{"-p", dir}
	if warningsAsErrors {
		args = append(args, "-warnings-as-errors=*")
	}
	if fix {
		args = append(args, "--fix")
	}
	if useColor {
		args = append(args, "--use-color")
	}
	return args
}

type lintJSONReport struct {
	Files       int                 `json:"files"`
	Warnings    int                 `json:"warnings"`
	Errors      int                 `json:"errors"`
	Diagnostics []checks.Diagnostic `json:"diagnostics"`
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
		if !checks.IsTidyNoise(line) {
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
	variant := variantOptions{treeOptions: options.treeOptions}
	if options.JSON {
		variant.progress = errOut
	}
	tree, err := resolveBuildTree(variant, false)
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
	lintDBDir, selectedConfig, err := tree.toolingDatabase()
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
		files, err = sourcefiles.ResolvePaths(p.Root, explicitPaths, p.Cfg.Lint.Ignore, options.Verbose, logOut)
		if err != nil {
			return exitErr(2, err)
		}
	} else {
		files, err = sourcefiles.Select(p.Root, options.Scope, p.Cfg.Lint.Ignore, options.Verbose, logOut)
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
				Diagnostics: []checks.Diagnostic{},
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
	clangTidy, err := p.tool("clang-tidy")
	if err != nil {
		return exitErr(2, err)
	}
	if err := tree.prepareDependencies(lintDBDir, files, jobs, options.Verbose); err != nil {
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

	tidyArgs := lintCommandArgs(lintDBDir, options.WarningsAsErrors, options.Fix && !parallelFix, useColor)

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
		diags      []checks.Diagnostic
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
		diags := checks.ParseTidy(p.Root, stdoutText)
		if len(diags) == 0 && strings.TrimSpace(stderrText) != "" {
			diags = checks.ParseTidy(p.Root, stderrText)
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

	var allDiags []checks.Diagnostic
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

	deduped := checks.Deduplicate(allDiags)
	if deduped == nil {
		deduped = []checks.Diagnostic{}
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
		fmt.Fprint(out, d.Text())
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

func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
