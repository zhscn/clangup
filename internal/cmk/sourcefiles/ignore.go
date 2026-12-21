package sourcefiles

import (
	"regexp"
	"strings"
)

// globMatch supports * (no /), ** (any), ?. A pattern without a slash
// matches against the basename, so "*.pb.h" matches at any depth.
func globMatch(pattern, relPath string) bool {
	target := relPath
	if !strings.Contains(pattern, "/") {
		if i := strings.LastIndexByte(relPath, '/'); i >= 0 {
			target = relPath[i+1:]
		}
	}
	re, err := globToRe(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(target)
}

func globToRe(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	runes := []rune(pattern)
	b.WriteString("(?s)^")
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch c {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				i++
				// collapse "**/" to also match zero directories
				if i+1 < len(runes) && runes[i+1] == '/' {
					i++
					b.WriteString(`(?:.*/)?`)
				} else {
					b.WriteString(`.*`)
				}
			} else {
				b.WriteString(`[^/]*`)
			}
		case '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func ignored(rel string, patterns []string) bool {
	for _, p := range patterns {
		if globMatch(p, rel) {
			return true
		}
	}
	return false
}
