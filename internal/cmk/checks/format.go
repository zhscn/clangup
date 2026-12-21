package checks

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"sort"
	"strings"
)

type FormatReplacement struct {
	Line   int `json:"line"`
	Column int `json:"column"`
	Length int `json:"length"`
}

type clangFormatXMLReplacements struct {
	Items []struct {
		Offset int `xml:"offset,attr"`
		Length int `xml:"length,attr"`
	} `xml:"replacement"`
}

// ParseFormatReplacements converts clang-format's --output-replacements-xml
// byte offsets into 1-based line and column positions against src.
func ParseFormatReplacements(xmlData, src []byte) ([]FormatReplacement, error) {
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
	out := make([]FormatReplacement, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		off := max(0, min(it.Offset, len(src)))
		idx := sort.Search(len(lineStarts), func(i int) bool { return lineStarts[i] > off }) - 1
		if idx < 0 {
			idx = 0
		}
		out = append(out, FormatReplacement{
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

// UnifiedDiff renders a standard 3-line-context unified diff between before and after.
func UnifiedDiff(label string, before, after []byte) string {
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
