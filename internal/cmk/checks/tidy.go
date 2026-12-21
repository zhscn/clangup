// Package checks interprets developer tool output from build system adapters.
package checks

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Note struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
	rawLines []string
}

type Diagnostic struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Check    string `json:"check,omitempty"`
	Notes    []Note `json:"notes,omitempty"`
	rawLines []string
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

func IsTidyNoise(line string) bool {
	trimmed := strings.TrimSpace(stripANSI(line))
	return trimmed == "" || tidyNoiseRe.MatchString(trimmed)
}

// ParseTidy parses clang-tidy diagnostic blocks (with attached
// source snippets and notes) from text, preserving original colored lines for
// terminal rendering while normalizing metadata for deduplication and JSON.
func ParseTidy(root, text string) []Diagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var diags []Diagnostic
	var cur *Diagnostic
	var curNote *Note
	var prefix []string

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
					curNote = &Note{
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
				cur = &Diagnostic{
					File:     file,
					Line:     lineNum,
					Column:   colNum,
					Severity: sev,
					Message:  msg,
					Check:    check,
					rawLines: append(prefix, rawLine),
				}
				prefix = nil
				continue
			}
		} else if m := diagNoLocRe.FindStringSubmatch(plain); m != nil {
			flush()
			cur = &Diagnostic{
				Severity: m[1],
				Message:  m[2],
				Check:    m[3],
				rawLines: append(prefix, rawLine),
			}
			prefix = nil
			continue
		}

		if curNote != nil {
			curNote.rawLines = append(curNote.rawLines, rawLine)
		} else if cur != nil {
			cur.rawLines = append(cur.rawLines, rawLine)
		} else if !IsTidyNoise(rawLine) {
			prefix = append(prefix, rawLine)
		}
	}
	flush()
	return diags
}

func (d *Diagnostic) Key() string {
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

// Deduplicate collapses identical diagnostics (e.g. shared headers
// reported by multiple translation units) and sorts them deterministically by
// file, line, column, severity, check, and message.
func Deduplicate(diags []Diagnostic) []Diagnostic {
	if len(diags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(diags))
	out := make([]Diagnostic, 0, len(diags))
	for _, d := range diags {
		key := d.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b Diagnostic) int {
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

// Text preserves the compiler's excerpts, colors and associated notes.
func (d Diagnostic) Text() string {
	var b strings.Builder
	for _, line := range d.rawLines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, n := range d.Notes {
		for _, line := range n.rawLines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
