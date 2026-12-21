// Package cxxmodules checks C++ named module declarations and partition imports
// within a target. Callers supply the selected sources and their visibility.
package cxxmodules

import (
	"os"
	"strings"
)

type Kind int

const (
	None Kind = iota
	PrimaryInterface
	PartitionInterface
	InternalPartition
	Implementation
)

func (k Kind) String() string {
	switch k {
	case PrimaryInterface:
		return "primary module interface"
	case PartitionInterface:
		return "module partition interface"
	case InternalPartition:
		return "internal module partition"
	case Implementation:
		return "module implementation unit"
	default:
		return "non-module source"
	}
}

func (k Kind) IsProvider() bool {
	return k == PrimaryInterface || k == PartitionInterface || k == InternalPartition
}

type Import struct {
	Name        string
	IsPartition bool
	Conditional bool
	Exported    bool
	Line        int
}

type Unit struct {
	Kind      Kind
	Primary   string // e.g. "net" or "net.http"
	Partition string // e.g. "detail" (empty unless partition)
	DeclLine  int
	Imports   []Import
}

func (u Unit) FullName() string {
	if u.Primary == "" {
		return ""
	}
	if u.Partition != "" {
		return u.Primary + ":" + u.Partition
	}
	return u.Primary
}

func (u Unit) ResolvedImportName(imp Import) string {
	if imp.IsPartition && u.Primary != "" {
		return u.Primary + ":" + imp.Name
	}
	return imp.Name
}

// --- Lightweight C++20/23 module preamble & import scanner ---

type cxxTokKind int

const (
	tokEOF cxxTokKind = iota
	tokIdent
	tokPunct
	tokString
	tokPreproc
)

type cxxToken struct {
	kind cxxTokKind
	text string
	line int
}

// tokenizeCXX scans a C++ source file into coarse tokens needed for module and
// import directives: identifiers, single-char punctuation, string/char literals,
// and preprocessor directive lines (which are skipped as atomic markers).
func tokenizeCXX(src []byte) []cxxToken {
	// Strip UTF-8 BOM if present.
	if len(src) >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
		src = src[3:]
	}
	var out []cxxToken
	n := len(src)
	i := 0
	line := 1
	atLineStart := true

	advance := func() byte {
		b := src[i]
		i++
		if b == '\n' {
			line++
			atLineStart = true
		} else if b != ' ' && b != '\t' && b != '\r' && b != '\f' && b != '\v' {
			atLineStart = false
		}
		return b
	}

	skipLineSplice := func() bool {
		if i+1 < n && src[i] == '\\' {
			if src[i+1] == '\n' {
				i += 2
				line++
				return true
			}
			if i+2 < n && src[i+1] == '\r' && src[i+2] == '\n' {
				i += 3
				line++
				return true
			}
		}
		return false
	}

	for i < n {
		if skipLineSplice() {
			continue
		}
		c := src[i]

		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			advance()
			continue
		}

		// Line comment
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n {
				if skipLineSplice() {
					continue
				}
				if src[i] == '\n' {
					break
				}
				i++
			}
			continue
		}

		// Block comment
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i < n {
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					i += 2
					break
				}
				if src[i] == '\n' {
					line++
				}
				i++
			}
			continue
		}

		// Preprocessor directive at logical start of line.
		if c == '#' && atLineStart {
			directive := ""
			startLine := line
			i++
			for i < n {
				if skipLineSplice() {
					continue
				}
				if src[i] == '/' && i+1 < n && src[i+1] == '/' {
					i += 2
					for i < n && src[i] != '\n' {
						if skipLineSplice() {
							continue
						}
						i++
					}
					break
				}
				if src[i] == '/' && i+1 < n && src[i+1] == '*' {
					i += 2
					for i < n {
						if src[i] == '*' && i+1 < n && src[i+1] == '/' {
							i += 2
							break
						}
						if src[i] == '\n' {
							line++
						}
						i++
					}
					continue
				}
				if src[i] == '\n' {
					break
				}
				if directive == "" && isCXXIdentStart(src[i]) {
					start := i
					for i < n && isCXXIdentPart(src[i]) {
						i++
					}
					directive = string(src[start:i])
					continue
				}
				i++
			}
			out = append(out, cxxToken{kind: tokPreproc, text: directive, line: startLine})
			atLineStart = false
			continue
		}

		// Raw string literal: R"delim(...)delim" (with optional u8/u/U/L prefix).
		if rawStart := matchRawStringPrefix(src, i); rawStart > i {
			startLine := line
			i = skipRawString(src, rawStart, &line)
			atLineStart = false
			out = append(out, cxxToken{kind: tokString, line: startLine})
			continue
		}

		// Regular string or char literal.
		if c == '"' || c == '\'' {
			startLine := line
			quote := c
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
					i++
					break
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
			atLineStart = false
			out = append(out, cxxToken{kind: tokString, line: startLine})
			continue
		}

		// Identifier
		if isCXXIdentStart(c) {
			startLine := line
			start := i
			i++
			for i < n && isCXXIdentPart(src[i]) {
				i++
			}
			atLineStart = false
			out = append(out, cxxToken{kind: tokIdent, text: string(src[start:i]), line: startLine})
			continue
		}

		// Punctuation / numbers
		startLine := line
		atLineStart = false
		out = append(out, cxxToken{kind: tokPunct, text: string(c), line: startLine})
		i++
	}
	return out
}

func isCXXIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isCXXIdentPart(b byte) bool {
	return isCXXIdentStart(b) || (b >= '0' && b <= '9')
}

// matchRawStringPrefix checks whether src[i:] starts a C++ raw string literal
// prefix like R", uR", UR", LR", or u8R" and returns the index of '"'.
func matchRawStringPrefix(src []byte, i int) int {
	n := len(src)
	prefixes := []string{"R\"", "uR\"", "UR\"", "LR\"", "u8R\""}
	for _, p := range prefixes {
		if i+len(p) <= n && string(src[i:i+len(p)]) == p {
			return i + len(p) - 1
		}
	}
	return i
}

func skipRawString(src []byte, quoteIdx int, line *int) int {
	n := len(src)
	i := quoteIdx + 1
	delimStart := i
	for i < n && src[i] != '(' && src[i] != '\n' && i-delimStart <= 16 {
		i++
	}
	if i >= n || src[i] != '(' {
		return quoteIdx + 1
	}
	delim := string(src[delimStart:i])
	endSeq := ")" + delim + "\""
	i++ // skip '('
	for i < n {
		if src[i] == '\n' {
			*line++
		}
		if src[i] == ')' && i+len(endSeq) <= n && string(src[i:i+len(endSeq)]) == endSeq {
			return i + len(endSeq)
		}
		i++
	}
	return n
}

func Parse(src []byte) Unit {
	tokens := tokenizeCXX(src)
	var unit Unit
	n := len(tokens)
	conditionalDepth := 0
	braceDepth := 0
	atStmt := true

	readModuleName := func(pos int) (string, int) {
		if pos >= n || tokens[pos].kind != tokIdent {
			return "", pos
		}
		var b strings.Builder
		b.WriteString(tokens[pos].text)
		pos++
		for pos+1 < n && tokens[pos].kind == tokPunct && tokens[pos].text == "." && tokens[pos+1].kind == tokIdent {
			b.WriteByte('.')
			b.WriteString(tokens[pos+1].text)
			pos += 2
		}
		return b.String(), pos
	}

	skipAttributes := func(pos int) int {
		for pos+1 < n && tokens[pos].kind == tokPunct && tokens[pos].text == "[" && tokens[pos+1].kind == tokPunct && tokens[pos+1].text == "[" {
			pos += 2
			depth := 2
			for pos < n && depth > 0 {
				if tokens[pos].kind == tokPunct && tokens[pos].text == "[" {
					depth++
				} else if tokens[pos].kind == tokPunct && tokens[pos].text == "]" {
					depth--
				}
				pos++
			}
		}
		return pos
	}

	for i := 0; i < n; i++ {
		tok := tokens[i]
		if tok.kind == tokPreproc {
			switch tok.text {
			case "if", "ifdef", "ifndef":
				conditionalDepth++
			case "endif":
				if conditionalDepth > 0 {
					conditionalDepth--
				}
			}
			if braceDepth == 0 {
				atStmt = true
			}
			continue
		}
		if tok.kind == tokPunct {
			switch tok.text {
			case "{":
				braceDepth++
				atStmt = false
			case "}":
				if braceDepth > 0 {
					braceDepth--
				}
				if braceDepth == 0 {
					atStmt = true
				}
			case ";":
				if braceDepth == 0 {
					atStmt = true
				}
			default:
				atStmt = false
			}
			continue
		}

		if braceDepth != 0 || !atStmt {
			atStmt = false
			continue
		}

		// Candidate top-level statement starting with `export`, `module`, or `import`.
		exported := false
		pos := i
		declLine := tok.line
		if tok.kind == tokIdent && tok.text == "export" {
			exported = true
			pos++
			if pos >= n || tokens[pos].kind != tokIdent {
				atStmt = false
				continue
			}
		}

		kw := tokens[pos]
		if kw.kind == tokIdent && kw.text == "module" {
			next := pos + 1
			// Global module fragment: `module;`
			if !exported && next < n && tokens[next].kind == tokPunct && tokens[next].text == ";" {
				i = next
				atStmt = true
				continue
			}
			// Private module fragment: `module :private;`
			if !exported && next+1 < n &&
				tokens[next].kind == tokPunct && tokens[next].text == ":" &&
				tokens[next+1].kind == tokIdent && tokens[next+1].text == "private" {
				end := skipAttributes(next + 2)
				if end < n && tokens[end].kind == tokPunct && tokens[end].text == ";" {
					// Nothing after `module :private;` can be a module decl or import.
					break
				}
			}

			// Module declaration: [export] module <name> [: <part>] [[attrs]] ;
			modName, afterName := readModuleName(next)
			if modName != "" {
				partName := ""
				cur := afterName
				if cur < n && tokens[cur].kind == tokPunct && tokens[cur].text == ":" {
					var okPart string
					okPart, cur = readModuleName(cur + 1)
					if okPart != "" {
						partName = okPart
					} else {
						cur = afterName
					}
				}
				cur = skipAttributes(cur)
				if cur < n && tokens[cur].kind == tokPunct && tokens[cur].text == ";" {
					if unit.Kind == None {
						unit.Primary = modName
						unit.Partition = partName
						unit.DeclLine = declLine
						switch {
						case exported && partName != "":
							unit.Kind = PartitionInterface
						case exported:
							unit.Kind = PrimaryInterface
						case partName != "":
							unit.Kind = InternalPartition
						default:
							unit.Kind = Implementation
						}
					}
					i = cur
					atStmt = true
					continue
				}
			}
		} else if kw.kind == tokIdent && kw.text == "import" {
			next := pos + 1
			if next < n {
				// Header-unit import (`import <...>;` or `import "...";`) — ignore.
				if (tokens[next].kind == tokPunct && tokens[next].text == "<") || tokens[next].kind == tokString {
					atStmt = false
					continue
				}
				isPart := false
				cur := next
				if tokens[cur].kind == tokPunct && tokens[cur].text == ":" {
					isPart = true
					cur++
				}
				impName, afterName := readModuleName(cur)
				if impName != "" {
					end := skipAttributes(afterName)
					if end < n && tokens[end].kind == tokPunct && tokens[end].text == ";" {
						unit.Imports = append(unit.Imports, Import{
							Name:        impName,
							IsPartition: isPart,
							Conditional: conditionalDepth > 0,
							Exported:    exported,
							Line:        declLine,
						})
						i = end
						atStmt = true
						continue
					}
				}
			}
		}

		atStmt = false
	}
	return unit
}

func ParseFile(path string) (Unit, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Unit{}, err
	}
	return Parse(data), nil
}
