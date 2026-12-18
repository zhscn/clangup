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
)

//go:embed cmake/CmkModules.cmake
var cmkModulesCMake []byte

type moduleUnitKind int

const (
	moduleKindNone moduleUnitKind = iota
	moduleKindPrimaryInterface
	moduleKindPartitionInterface
	moduleKindInternalPartition
	moduleKindImplementation
)

func (k moduleUnitKind) String() string {
	switch k {
	case moduleKindPrimaryInterface:
		return "primary module interface"
	case moduleKindPartitionInterface:
		return "module partition interface"
	case moduleKindInternalPartition:
		return "internal module partition"
	case moduleKindImplementation:
		return "module implementation unit"
	default:
		return "non-module source"
	}
}

func (k moduleUnitKind) providesBMI() bool {
	return k == moduleKindPrimaryInterface || k == moduleKindPartitionInterface || k == moduleKindInternalPartition
}

type moduleImport struct {
	Name        string
	IsPartition bool
	Exported    bool
	Line        int
}

type parsedModuleUnit struct {
	Kind      moduleUnitKind
	Primary   string // e.g. "net" or "net.http"
	Partition string // e.g. "detail" (empty unless partition)
	DeclLine  int
	Imports   []moduleImport
}

func (u parsedModuleUnit) fullName() string {
	if u.Primary == "" {
		return ""
	}
	if u.Partition != "" {
		return u.Primary + ":" + u.Partition
	}
	return u.Primary
}

func (u parsedModuleUnit) resolvedImportName(imp moduleImport) string {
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
				i++
			}
			out = append(out, cxxToken{kind: tokPreproc, line: startLine})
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

func parseCXXModuleSource(src []byte) parsedModuleUnit {
	tokens := tokenizeCXX(src)
	var unit parsedModuleUnit
	n := len(tokens)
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
					if unit.Kind == moduleKindNone {
						unit.Primary = modName
						unit.Partition = partName
						unit.DeclLine = declLine
						switch {
						case exported && partName != "":
							unit.Kind = moduleKindPartitionInterface
						case exported:
							unit.Kind = moduleKindPrimaryInterface
						case partName != "":
							unit.Kind = moduleKindInternalPartition
						default:
							unit.Kind = moduleKindImplementation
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
						unit.Imports = append(unit.Imports, moduleImport{
							Name:        impName,
							IsPartition: isPart,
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

func parseCXXModuleFile(path string) (parsedModuleUnit, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return parsedModuleUnit{}, err
	}
	return parseCXXModuleSource(data), nil
}

// --- Static module layout & declaration checker ---

type moduleFinding struct {
	Code    string `json:"code"`
	Target  string `json:"target,omitempty"`
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

type moduleCheckReport struct {
	Mode          string          `json:"mode"`
	Targets       int             `json:"targets,omitempty"`
	ModuleUnits   int             `json:"module_units"`
	SourceFiles   int             `json:"source_files"`
	Findings      []moduleFinding `json:"findings"`
	StrictNames   bool            `json:"strict_names,omitempty"`
	InspectedPath string          `json:"inspected_path,omitempty"`
}

type moduleCheckOptions struct {
	treeOptions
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
	Parsed        parsedModuleUnit
}

// Directory checks cover all target platforms. A common file participates in
// every build, and CMake can enable several platform directories together.
func platformScopesOverlap(a, b string) bool {
	return platformIncludes(a, b) || platformIncludes(b, a)
}

func platformIncludes(platform, scope string) bool {
	if scope == "" || scope == platform {
		return true
	}
	switch platform {
	case "linux", "freebsd":
		return scope == "unix"
	case "macos", "darwin":
		return scope == "unix" || scope == "macos" || scope == "darwin"
	}
	return false
}

// inspectTargetEntries runs the core consistency checks over one target.
func inspectTargetEntries(targetName, moduleName string, entries []moduleFileEntry, opts moduleCheckOptions) []moduleFinding {
	var findings []moduleFinding

	providers := make(map[string][]moduleFileEntry)

	for _, e := range entries {
		u := e.Parsed
		if e.InModuleSet {
			if !u.Kind.providesBMI() {
				msg := fmt.Sprintf("in CXX_MODULES but is a %s", u.Kind)
				if u.Kind == moduleKindImplementation {
					msg += fmt.Sprintf(" (`module %s;`)", u.Primary)
				}
				msg += ". Exclude it from discovery and add it as a regular target source, or declare a module interface or partition"
				findings = append(findings, moduleFinding{
					Code:    "non-bmi-in-module-set",
					Target:  targetName,
					File:    e.RelDisplay,
					Line:    u.DeclLine,
					Message: msg,
				})
				continue
			}
			full := u.fullName()
			for _, prev := range providers[full] {
				if !platformScopesOverlap(e.PlatformScope, prev.PlatformScope) {
					continue
				}
				findings = append(findings, moduleFinding{
					Code:    "duplicate-module",
					Target:  targetName,
					File:    e.RelDisplay,
					Line:    u.DeclLine,
					Message: fmt.Sprintf("module `%s` already provided by %s", full, prev.RelDisplay),
				})
				break
			}
			providers[full] = append(providers[full], e)

			if opts.StrictNames && e.BaseDir != "" && moduleName != "" {
				if errMsg := checkModulePathName(moduleName, e.BaseDir, e.AbsPath, opts, u); errMsg != "" {
					findings = append(findings, moduleFinding{
						Code:    "module-name-mismatch",
						Target:  targetName,
						File:    e.RelDisplay,
						Line:    u.DeclLine,
						Message: errMsg,
					})
				}
			}
		} else if u.Kind.providesBMI() {
			msg := fmt.Sprintf("declares %s `%s` but is not in a CXX_MODULES file set", u.Kind, u.fullName())
			msg += " (add it to a FILE_SET of type CXX_MODULES)"
			findings = append(findings, moduleFinding{
				Code:    "bmi-outside-module-set",
				Target:  targetName,
				File:    e.RelDisplay,
				Line:    u.DeclLine,
				Message: msg,
			})
		}
	}

	interfaces := make(map[string][]moduleFileEntry)
	for _, e := range entries {
		u := e.Parsed
		if !e.InModuleSet || !u.Kind.providesBMI() {
			continue
		}
		isInterface := u.Kind == moduleKindPrimaryInterface || u.Kind == moduleKindPartitionInterface
		if isInterface {
			interfaces[u.Primary] = append(interfaces[u.Primary], e)
		}
		for _, imp := range u.Imports {
			dep := u.resolvedImportName(imp)
			f := moduleFinding{Target: targetName, File: e.RelDisplay, Line: imp.Line}
			for _, provider := range providers[dep] {
				if !platformScopesOverlap(e.PlatformScope, provider.PlatformScope) {
					continue
				}
				switch {
				case e.Visibility == "PUBLIC" && provider.Visibility == "PRIVATE":
					f.Code = "public-imports-private"
					f.Message = fmt.Sprintf("PUBLIC module `%s` imports `%s`, which is provided by PRIVATE module %s "+
						"(move the import to an implementation file or make the required declarations part of a public interface)",
						u.fullName(), dep, provider.RelDisplay)
				case isInterface && provider.Parsed.Kind == moduleKindInternalPartition:
					f.Code = "interface-imports-impl-partition"
					f.Message = fmt.Sprintf("interface `%s` imports implementation partition `%s` from %s. Its declarations may be unreachable to consumers. Move the import to an implementation unit or share declarations through an interface partition",
						u.fullName(), dep, provider.RelDisplay)
				}
				if f.Code == "public-imports-private" {
					break
				}
			}
			if f.Code != "" {
				findings = append(findings, f)
			}
		}
	}
	for _, units := range interfaces {
		findings = append(findings, checkPartitionExports(targetName, units)...)
	}
	return findings
}

// A platform-specific interface can re-export different partitions on each
// platform. Follow each platform's export chain separately so a Linux export
// cannot satisfy an unrelated macOS build.
func checkPartitionExports(target string, units []moduleFileEntry) []moduleFinding {
	scopes := []string{}
	for _, e := range units {
		if e.PlatformScope != "" && !slices.Contains(scopes, e.PlatformScope) {
			scopes = append(scopes, e.PlatformScope)
		}
	}
	if len(scopes) == 0 {
		scopes = append(scopes, "")
	}
	var findings []moduleFinding
	reported := make(map[string]bool)
	for _, scope := range scopes {
		active := make(map[string]moduleFileEntry)
		for _, e := range units {
			if !platformIncludes(scope, e.PlatformScope) {
				continue
			}
			active[e.Parsed.Partition] = e
		}
		exported, complete := exportedPartitions(active)
		if !complete {
			continue
		}
		for _, e := range active {
			u := e.Parsed
			if u.Kind != moduleKindPartitionInterface || exported[u.Partition] || reported[e.RelDisplay] {
				continue
			}
			reported[e.RelDisplay] = true
			msg := fmt.Sprintf("primary interface `%s` does not re-export `%s`", u.Primary, u.fullName())
			if scope != "" {
				msg += " on " + scope
			}
			findings = append(findings, moduleFinding{
				Code:    "unexported-interface-partition",
				Target:  target,
				File:    e.RelDisplay,
				Line:    u.DeclLine,
				Message: msg + ". Add `export import :" + u.Partition + ";` to the primary interface or a re-exported interface partition",
			})
		}
	}
	return findings
}

// Missing interfaces can be generated or outside the inspected directory.
// An incomplete export chain cannot establish that a partition is unreachable.
func exportedPartitions(units map[string]moduleFileEntry) (map[string]bool, bool) {
	seen := map[string]bool{"": true}
	queue := []string{""}
	for len(queue) > 0 {
		unit, ok := units[queue[0]]
		if !ok {
			return nil, false
		}
		queue = queue[1:]
		for _, imp := range unit.Parsed.Imports {
			if imp.Exported && imp.IsPartition && !seen[imp.Name] {
				seen[imp.Name] = true
				queue = append(queue, imp.Name)
			}
		}
	}
	return seen, true
}

func checkModulePathName(moduleName, baseDir, absFile string, opts moduleCheckOptions, u parsedModuleUnit) string {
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
	expected := expectedModuleNames(rootName, parts, opts.implementationExt(strings.ToLower(ext)))
	got := u.fullName()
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

type codemodelTargetDetail struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Imported bool   `json:"imported"`
	FileSets []struct {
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
		Findings:      []moduleFinding{},
	}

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

			parsed, err := parseCXXModuleFile(abs)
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
		Findings:      []moduleFinding{},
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
		parsed, err := parseCXXModuleFile(path)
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

func sortFindings(findings []moduleFinding) {
	slices.SortFunc(findings, func(a, b moduleFinding) int {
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
		Use:   "check [dir...]",
		Short: "Check C++ module file sets, visibility, partition imports and exports, and naming",
		Args:  cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			return cmdModulesCheck(args, options, command.OutOrStdout(), command.ErrOrStderr())
		},
	}
	flags := command.Flags()
	addTreeFlags(flags, &options.treeOptions)
	registerTreeFlagCompletions(command, &options.treeOptions)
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
			Findings:    []moduleFinding{},
		}
		for _, d := range dirs {
			r, rerr := checkModuleDirectory(d, cwd, options)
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

	if len(report.Findings) > 0 {
		return &exitCodeError{code: 1, silent: true}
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
