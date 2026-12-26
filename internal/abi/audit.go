package abi

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

type Options struct {
	Target       string    `json:"target,omitempty"`
	Baseline     *Baseline `json:"abi,omitempty"`
	RootFS       string    `json:"rootfs,omitempty"`
	LibraryDirs  []string  `json:"library_dirs,omitempty"`
	DenyAbsolute bool      `json:"deny_absolute_rpath,omitempty"`
	Previous     string    `json:"previous,omitempty"`
}

type Report struct {
	Schema string `json:"schema"`
	Options
	Images   []*Image `json:"images"`
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	Changes  []string `json:"changes,omitempty"`
	OK       bool     `json:"ok"`
}

func versionOf(label string) (string, string) {
	if label == "GLIBC_ABI_DT_RELR" {
		return "GLIBC", "2.36"
	}
	family, version, _ := strings.Cut(label, "_")
	switch family {
	case "GLIBC", "CXXABI", "GLIBCXX", "GCC":
		if numeric(version) {
			return family, version
		}
	}
	return "", ""
}

func newer(a, b string) bool {
	for a != "" || b != "" {
		var x, y string
		x, a, _ = strings.Cut(a, ".")
		y, b, _ = strings.Cut(b, ".")
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			return len(x) > len(y)
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func (r *Report) check(img *Image, dependency bool) {
	fail := func(s string) { r.Errors = append(r.Errors, img.Path+": "+s) }
	r.Images = append(r.Images, img)
	if r.Target != "" && !strings.HasPrefix(r.Target, img.Arch+"-") {
		fail(fmt.Sprintf("ELF architecture %s does not match %s", img.Arch, r.Target))
	}
	if r.DenyAbsolute {
		for _, entry := range slices.Concat(img.RPath, img.RunPath) {
			for _, p := range strings.Split(entry, ":") {
				if strings.HasPrefix(p, "/") {
					fail("absolute runtime search path " + p)
				}
			}
		}
	}
	b := r.Baseline
	if b == nil {
		return
	}
	if img.Interpreter != "" && img.Interpreter != b.Interpreter {
		fail(fmt.Sprintf("interpreter %s, expected %s", img.Interpreter, b.Interpreter))
	}
	if img.CPU != "" && (level(img.CPU) == 0 || level(img.CPU) > level(b.CPU)) {
		fail(fmt.Sprintf("requires %s, expected %s", img.CPU, b.CPU))
	}
	for _, n := range img.Needed {
		if b.Libc == "musl" && n == "libc.so.6" || b.Libc == "glibc" && (n == "libc.so" || strings.HasPrefix(n, "libc.musl-")) {
			fail("dependency " + n + " conflicts with " + b.Libc)
		}
	}
	for _, v := range img.Versions {
		if !strings.HasPrefix(v.Version, "GLIBC_") {
			continue
		}
		_, version := versionOf(v.Version)
		if b.Libc == "glibc" && version != "" && !newer(version, b.LibcVersion) {
			continue
		}
		// Private references between the distribution's own libc and loader
		// are validated against the actual provider in a staged root.
		if v.Version == "GLIBC_PRIVATE" && dependency && b.Libc == "glibc" {
			continue
		}
		symbols := ""
		if len(v.Symbols) > 0 {
			symbols = " (" + strings.Join(v.Symbols, ", ") + ")"
		}
		msg := fmt.Sprintf("%s requires %s%s, target %s %s", v.Library, v.Version, symbols, b.Libc, b.LibcVersion)
		if v.Optional {
			r.Warnings = append(r.Warnings, img.Path+": optional "+msg)
		} else {
			fail(msg)
		}
	}
}

func (r *Report) compare(prev, cur *Image) {
	for _, family := range []string{"GLIBC", "GLIBCXX", "CXXABI", "GCC"} {
		a, b := prev.Minimum[family], cur.Minimum[family]
		if newer(b, a) {
			r.Errors = append(r.Errors, fmt.Sprintf("%s minimum increased from %s to %s", family, orNone(a), b))
		}
	}
	if cur.Arch != prev.Arch || cur.Interpreter != prev.Interpreter {
		r.Errors = append(r.Errors, "changed architecture or interpreter")
	}
	if level(cur.CPU) > max(1, level(prev.CPU)) {
		r.Errors = append(r.Errors, "raised declared ISA to "+cur.CPU)
	}
	for _, lib := range cur.Needed {
		if !slices.Contains(prev.Needed, lib) {
			r.Changes = append(r.Changes, "added dependency "+lib)
		}
	}
	for _, lib := range prev.Needed {
		if !slices.Contains(cur.Needed, lib) {
			r.Changes = append(r.Changes, "removed dependency "+lib)
		}
	}
}

func orNone(v string) string {
	if v == "" {
		return "none"
	}
	return v
}

func inspectPath(name string) (*Image, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Inspect(name, f)
}

func Audit(opts Options, files []string) (*Report, error) {
	if opts.Baseline != nil {
		if opts.Target == "" {
			return nil, fmt.Errorf("--abi-file requires --target")
		}
		if err := opts.Baseline.Validate(opts.Target); err != nil {
			return nil, err
		}
	}
	if opts.Previous != "" && len(files) != 1 {
		return nil, fmt.Errorf("--diff requires one current artifact")
	}
	if len(opts.LibraryDirs) > 0 && opts.RootFS == "" {
		return nil, fmt.Errorf("--library-dir requires --rootfs")
	}
	for _, dir := range opts.LibraryDirs {
		if !strings.HasPrefix(dir, "/") {
			return nil, fmt.Errorf("expected target-absolute library directory %q", dir)
		}
	}
	r := &Report{Schema: "clangup.audit/v1", Options: opts}
	for _, name := range files {
		img, err := inspectPath(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		r.check(img, false)
		if opts.Previous != "" {
			prev, err := inspectPath(opts.Previous)
			if err != nil {
				return nil, fmt.Errorf("previous artifact: %w", err)
			}
			r.compare(prev, img)
		}
		if opts.RootFS != "" {
			if err := r.walk(img); err != nil {
				return nil, err
			}
		}
	}
	r.OK = len(r.Errors) == 0
	return r, nil
}
