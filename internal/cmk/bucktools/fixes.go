package bucktools

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type replacement struct {
	Path   string `yaml:"FilePath"`
	Offset int    `yaml:"Offset"`
	Length int    `yaml:"Length"`
	Text   string `yaml:"ReplacementText"`
}

type tidyFixes struct {
	Diagnostics []struct {
		Level   string `yaml:"Level"`
		Message struct {
			Edits []replacement `yaml:"Replacements"`
		} `yaml:"DiagnosticMessage"`
	} `yaml:"Diagnostics"`
}

type sourceEdits struct {
	digest    string
	edits     []replacement
	formatted []byte
	mode      os.FileMode
	updated   []byte
}

func applyFixes(root, kind string, reports []checkReport) ([]string, error) {
	allowed := map[string]bool{}
	readonly := map[string]bool{}
	for _, r := range reports {
		for _, name := range r.Files {
			top, _, _ := strings.Cut(name, string(filepath.Separator))
			if !filepath.IsLocal(name) || filepath.Clean(name) != name || top == ".git" {
				continue
			}
			if top == "buck-out" {
				readonly[name] = true
			} else {
				allowed[name] = true
			}
		}
	}

	files := map[string]*sourceEdits{}
	for _, r := range reports {
		for _, f := range r.Findings {
			// Git cell diagnostics remain in the recheck, even when local files change.
			if f.Kind == kind && readonly[f.Source] {
				continue
			}
			if f.Kind != kind || !allowed[f.Source] {
				return nil, fmt.Errorf("unexpected %s finding for %s", f.Kind, f.Source)
			}
			if err := collectFixes(root, f, allowed, files); err != nil {
				return nil, fmt.Errorf("%s: %w", f.Source, err)
			}
		}
	}

	// Validate every file and every edit before the first write. A second
	// digest check catches edits made while the batch was being prepared.
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		if err := files[name].prepare(filepath.Join(root, name)); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, name := range names {
		if err := files[name].write(filepath.Join(root, name)); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return names, nil
}

func collectFixes(root string, f finding, allowed map[string]bool, files map[string]*sourceEdits) error {
	source := func(name string) (*sourceEdits, error) {
		digest := f.Digests[name]
		if digest == "" {
			return nil, fmt.Errorf("missing input digest for %s", name)
		}
		file := files[name]
		if file == nil {
			file = &sourceEdits{digest: digest}
			files[name] = file
		} else if file.digest != digest {
			return nil, fmt.Errorf("inconsistent input digests for %s", name)
		}
		return file, nil
	}
	if f.Kind == "fmt" {
		if f.Formatted == nil {
			return fmt.Errorf("missing formatted source")
		}
		data, err := base64.StdEncoding.DecodeString(*f.Formatted)
		if err != nil {
			return err
		}
		file, err := source(f.Source)
		if err != nil {
			return err
		}
		if file.formatted != nil && !bytes.Equal(file.formatted, data) {
			return fmt.Errorf("conflicting format styles")
		}
		file.formatted = data
		return nil
	}
	var fixes tidyFixes
	if err := yaml.Unmarshal([]byte(f.Fixes), &fixes); err != nil {
		return err
	}
	for _, d := range fixes.Diagnostics {
		if d.Level == "Error" {
			return fmt.Errorf("resolve compiler errors before applying fixes")
		}
	}
	// Some diagnostics need coordinated edits across files. Leave the entire
	// suggestion pending if a file is outside the selected source set.
diagnostic:
	for _, d := range fixes.Diagnostics {
		for i, edit := range d.Message.Edits {
			name := filepath.Clean(edit.Path)
			if filepath.IsAbs(name) {
				var err error
				name, err = filepath.Rel(root, name)
				if err != nil {
					return err
				}
			}
			if !allowed[name] {
				continue diagnostic
			}
			d.Message.Edits[i].Path = name
		}
		for _, edit := range d.Message.Edits {
			file, err := source(edit.Path)
			if err != nil {
				return err
			}
			file.edits = append(file.edits, edit)
		}
	}
	return nil
}

func (f *sourceEdits) read(name string) ([]byte, error) {
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if real != name || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular source file with no symlinks")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != f.digest {
		return nil, fmt.Errorf("source changed since the check")
	}
	f.mode = info.Mode().Perm()
	return data, nil
}

func (f *sourceEdits) prepare(name string) error {
	data, err := f.read(name)
	if err != nil {
		return err
	}
	if f.formatted != nil {
		f.updated = f.formatted
		return nil
	}
	slices.SortFunc(f.edits, func(a, b replacement) int { return cmp.Compare(a.Offset, b.Offset) })
	var out bytes.Buffer
	last, end := -1, 0
	for _, e := range slices.Compact(f.edits) {
		if e.Offset < end || e.Offset == last {
			return fmt.Errorf("conflicting replacements at byte %d", e.Offset)
		}
		if e.Offset > len(data) || e.Length < 0 || e.Length > len(data)-e.Offset {
			return fmt.Errorf("replacement outside input at byte %d", e.Offset)
		}
		out.Write(data[end:e.Offset])
		out.WriteString(e.Text)
		last, end = e.Offset, e.Offset+e.Length
	}
	out.Write(data[end:])
	f.updated = out.Bytes()
	return nil
}

func (f *sourceEdits) write(name string) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".cmk-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(f.updated)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if _, err := f.read(name); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), f.mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}
