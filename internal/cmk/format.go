package cmk

import (
	"bytes"
	"encoding/json"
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

type fmtJSONFile struct {
	File         string                     `json:"file"`
	Changed      bool                       `json:"changed"`
	Replacements []checks.FormatReplacement `json:"replacements,omitempty"`
	Diff         string                     `json:"diff,omitempty"`
}

type fmtJSONReport struct {
	Checked int           `json:"checked"`
	Changed int           `json:"changed"`
	DryRun  bool          `json:"dry_run"`
	Files   []fmtJSONFile `json:"files"`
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

	p, err := openSourceWorkspace()
	if err != nil {
		return exitErr(2, err)
	}
	var files []string
	if len(explicitPaths) > 0 {
		files, err = sourcefiles.ResolvePaths(p.Root, explicitPaths, nil, options.Verbose, logOut)
	} else {
		files, err = sourcefiles.Select(p.Root, options.Scope, nil, options.Verbose, logOut)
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
	clangFormat, err := p.tool("clang-format")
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
		replacements []checks.FormatReplacement
		diff         string
	}
	results, errs := runParallel(files, jobs, func(abs string) (res, error) {
		if options.Diff {
			before, err := os.ReadFile(abs)
			if err != nil {
				return res{}, err
			}
			cmd := exec.Command(clangFormat, "--assume-filename="+abs)
			cmd.Stdin = bytes.NewReader(before)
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
			// Clang 22 writes nothing for ignored stdin. A whitespace-only
			// file can also format to empty, so ask Clang which case applies.
			if len(after) == 0 && len(before) > 0 {
				list := exec.Command(clangFormat, "--list-ignored", abs)
				list.Dir = p.Root
				ignored, err := list.Output()
				if err != nil {
					return res{}, fmt.Errorf("%s: checking format exclusions: %w", abs, err)
				}
				if len(ignored) > 0 {
					return res{file: abs}, nil
				}
			}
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
				diff:        checks.UnifiedDiff(label, before, after),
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
			var repls []checks.FormatReplacement
			if options.JSON {
				src, readErr := os.ReadFile(abs)
				if readErr == nil {
					repls, _ = checks.ParseFormatReplacements(output, src)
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
