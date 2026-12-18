package cmk

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/zhscn/clangup/internal/clangup"
	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/projectfile"
)

var (
	clangupHostToolchains = clangup.ListHostToolchains
	initLookPath          = exec.LookPath
)

type scaffoldConfigs struct {
	Asan      bool
	Ubsan     bool
	Tsan      bool
	Fuzz      bool
	Hardening bool
}

var scaffoldConfigChoiceNames = []string{"asan", "ubsan", "tsan", "fuzz", "hardening"}

func (c scaffoldConfigs) any() bool {
	return c.Asan || c.Ubsan || c.Tsan || c.Fuzz || c.Hardening
}

func (c scaffoldConfigs) names() []string {
	names := []string{"Debug", "Release"}
	if c.Asan {
		names = append(names, "Asan")
	}
	if c.Ubsan {
		names = append(names, "Ubsan")
	}
	if c.Tsan {
		names = append(names, "Tsan")
	}
	if c.Fuzz {
		names = append(names, "Fuzz")
	}
	return names
}

func parseScaffoldConfigs(items []string, allowNumbers bool) (scaffoldConfigs, error) {
	var cfg scaffoldConfigs
	var sawNone, sawAny bool
	for _, item := range items {
		for _, raw := range strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		}) {
			tok := strings.ToLower(strings.TrimSpace(raw))
			if tok == "" {
				continue
			}
			switch tok {
			case "none":
				sawNone = true
			case "0":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				sawNone = true
			case "asan":
				cfg.Asan, sawAny = true, true
			case "1":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				cfg.Asan, sawAny = true, true
			case "ubsan":
				cfg.Ubsan, sawAny = true, true
			case "2":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				cfg.Ubsan, sawAny = true, true
			case "tsan":
				cfg.Tsan, sawAny = true, true
			case "3":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				cfg.Tsan, sawAny = true, true
			case "fuzz":
				cfg.Fuzz, sawAny = true, true
			case "4":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				cfg.Fuzz, sawAny = true, true
			case "hardening":
				cfg.Hardening, sawAny = true, true
			case "5":
				if !allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
				}
				cfg.Hardening, sawAny = true, true
			default:
				if allowNumbers {
					return scaffoldConfigs{}, fmt.Errorf("unknown choice %q (enter numbers 1-5, names %s, or none)", raw, strings.Join(scaffoldConfigChoiceNames, "/"))
				}
				return scaffoldConfigs{}, fmt.Errorf("unknown configuration extra %q (valid: %s, none)", raw, strings.Join(scaffoldConfigChoiceNames, ", "))
			}
		}
	}
	if sawNone && sawAny {
		return scaffoldConfigs{}, fmt.Errorf("%q cannot be combined with other configuration extras", "none")
	}
	return cfg, nil
}

func scaffoldToolchainChannel(selector string) string {
	channel, _, _ := strings.Cut(strings.TrimSpace(selector), "@")
	return strings.ToLower(channel)
}

func scaffoldUsesLibcxx(selector string) bool {
	switch scaffoldToolchainChannel(selector) {
	case "libcxx":
		return true
	case "gcc":
		return false
	case "default":
		return runtime.GOOS == "darwin"
	default:
		return runtime.GOOS == "darwin"
	}
}

func scaffoldIsGCC(selector string) bool {
	return scaffoldToolchainChannel(selector) == "gcc"
}

type newOptions struct {
	Yes          bool
	Toolchain    string
	Launcher     string
	Asan         bool
	Configs      []string
	Modules      bool
	ToolchainSet bool
	LauncherSet  bool
	AsanSet      bool
	ConfigsSet   bool
}

var newProjectNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type initOptions struct {
	Force        bool
	Yes          bool
	Toolchain    string
	Launcher     string
	Asan         bool
	Gitignore    bool
	ToolchainSet bool
	LauncherSet  bool
	AsanSet      bool
	GitignoreSet bool
}

type initEnv struct {
	Toolchains         []clangup.InstalledToolchain
	DefaultToolchain   string
	Launcher           string
	IgnoreGlobs        []string
	HasRepoOrGitignore bool
	MissingGitignore   []string
}

type initPlan struct {
	Toolchain       string
	Launcher        string
	Asan            bool
	NewTemplate     bool
	Configs         scaffoldConfigs
	IgnoreGlobs     []string
	UpdateGitignore bool
}

var cmkGitignoreEntries = []string{
	".clangup/",
	"build/",
	"compile_commands.json",
	"CMakeUserPresets.json",
	"cmk.dev.yaml",
}

func isTerminalFile(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && (st.Mode()&os.ModeCharDevice) != 0
}

func cmdInit(options initOptions, in io.Reader, errOut io.Writer) error {
	root, err := findProjectRoot()
	if err != nil {
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	interactive := !options.Yes && isTerminalFile(in) && isTerminalFile(errOut)
	return runInit(root, options, in, errOut, interactive)
}

func runInit(root string, options initOptions, in io.Reader, errOut io.Writer, interactive bool) error {
	path := filepath.Join(root, configFileName)
	if _, err := os.Stat(path); err == nil && !options.Force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", path)
	}

	host, err := clangup.LoadProject(root)
	if err != nil {
		return err
	}
	if host != nil {
		if options.ToolchainSet && normalizeChoice(options.Toolchain) != host.Selector() {
			return fmt.Errorf("edit toolchain in %s to change the existing selection", clangup.ProjectFile)
		}
		options.ToolchainSet = true
		options.Toolchain = host.Selector()
	}
	env := detectInitEnv(root)
	plan := initPlan{
		Toolchain:       env.DefaultToolchain,
		Launcher:        env.Launcher,
		Asan:            options.Asan,
		IgnoreGlobs:     env.IgnoreGlobs,
		UpdateGitignore: options.Gitignore,
	}
	if options.ToolchainSet {
		plan.Toolchain = normalizeChoice(options.Toolchain)
	}
	if options.LauncherSet {
		plan.Launcher = normalizeChoice(options.Launcher)
	}

	if interactive {
		if err := promptInitPlan(bufio.NewScanner(in), errOut, env, options, &plan, true); err != nil {
			return err
		}
	}

	rendered := renderCmkYAML(plan)
	if err := validateRenderedConfig(rendered, root); err != nil {
		return fmt.Errorf("invalid generated %s: %w", configFileName, err)
	}
	if host == nil {
		data := renderClangupYAML(plan)
		if _, err := clangup.ParseProjectConfig([]byte(data)); err != nil {
			return err
		}
		manifest := filepath.Join(root, clangup.ProjectFile)
		if err := os.WriteFile(manifest, []byte(data), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(errOut, "cmk: wrote", manifest)
	}
	if err := os.WriteFile(path, []byte(rendered), 0o644); err != nil {
		return err
	}

	fmt.Fprintf(errOut, "cmk: wrote %s%s\n", path, formatInitSummary(plan))

	if plan.UpdateGitignore {
		added, err := ensureGitignoreEntries(root, cmkGitignoreEntries)
		if err != nil {
			return err
		}
		if len(added) > 0 {
			fmt.Fprintf(errOut, "cmk: updated %s (+%s)\n", filepath.Join(root, ".gitignore"), strings.Join(added, ", +"))
		}
	} else if !interactive && env.HasRepoOrGitignore && len(env.MissingGitignore) > 0 {
		fmt.Fprintf(errOut, "cmk: hint: pass --gitignore to add %s to .gitignore\n", strings.Join(env.MissingGitignore, ", "))
	}
	return nil
}

func normalizeChoice(value string) string {
	trimmed := strings.TrimSpace(value)
	switch strings.ToLower(trimmed) {
	case "", "none", "system":
		return ""
	default:
		return trimmed
	}
}

var scaffoldChannels = []string{"default", "libcxx", "gcc"}

// An installed channel can outlive its releases in the public index.
// Suggest maintained channels for new projects and accept any explicit selector.
func scaffoldToolchains() []clangup.InstalledToolchain {
	installed, err := clangupHostToolchains(hostTarget())
	if err != nil {
		return nil
	}
	var choices []clangup.InstalledToolchain
	for _, tc := range installed {
		if tc.Status != toolchain.Deleted && slices.Contains(scaffoldChannels, tc.Channel) {
			choices = append(choices, tc)
		}
	}
	return choices
}

func detectHostEnv() initEnv {
	env := initEnv{Toolchains: scaffoldToolchains()}
	if len(env.Toolchains) > 0 {
		env.DefaultToolchain = env.Toolchains[0].PreferredSelector()
	}
	for _, candidate := range []string{"ccache", "sccache"} {
		if _, err := initLookPath(candidate); err == nil {
			env.Launcher = candidate
			break
		}
	}
	return env
}

func detectInitEnv(root string) initEnv {
	env := detectHostEnv()
	for _, dir := range []string{"third_party", "vendor", "external"} {
		if st, err := os.Stat(filepath.Join(root, dir)); err == nil && st.IsDir() {
			env.IgnoreGlobs = append(env.IgnoreGlobs, dir+"/**")
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".gitignore")); err == nil {
		env.HasRepoOrGitignore = true
	} else if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		env.HasRepoOrGitignore = true
	}
	env.MissingGitignore = missingGitignoreEntries(root, cmkGitignoreEntries)
	return env
}

type toolchainOption struct {
	selector string
	label    string
}

func buildToolchainMenu(installed []clangup.InstalledToolchain) []toolchainOption {
	var menu []toolchainOption
	seen := map[string]bool{}
	add := func(selector, label string) {
		if seen[selector] {
			return
		}
		seen[selector] = true
		menu = append(menu, toolchainOption{selector: selector, label: label})
	}
	for i, tc := range installed {
		preferred := tc.PreferredSelector()
		tag := "installed " + tc.Version + "-" + strconv.Itoa(tc.Release)
		if tc.IsDefault {
			tag += ", default"
		}
		add(preferred, fmt.Sprintf("%s (%s)", preferred, tag))
		if i == 0 && tc.Status == toolchain.Current {
			exact := tc.ExactSelector()
			add(exact, fmt.Sprintf("%s (pinned release)", exact))
		}
	}
	add("", "system (CC/CXX or PATH)")
	return menu
}

func readPromptLine(scanner *bufio.Scanner) (string, bool) {
	if !scanner.Scan() {
		return "", false
	}
	return strings.TrimSpace(scanner.Text()), true
}

func promptInitPlan(scanner *bufio.Scanner, out io.Writer, env initEnv, options initOptions, plan *initPlan, askGitignore bool) error {
	if !options.ToolchainSet {
		if len(env.Toolchains) > 0 {
			menu := buildToolchainMenu(env.Toolchains)
			fmt.Fprintln(out, "Detected clangup toolchains:")
			for i, item := range menu {
				fmt.Fprintf(out, "  %d) %s\n", i+1, item.label)
			}
			fmt.Fprint(out, "Toolchain [1, or selector]: ")
			if line, ok := readPromptLine(scanner); ok && line != "" {
				if idx, err := strconv.Atoi(line); err == nil && idx >= 1 && idx <= len(menu) {
					plan.Toolchain = menu[idx-1].selector
				} else {
					plan.Toolchain = normalizeChoice(line)
				}
			}
		} else {
			fmt.Fprint(out, "Toolchain selector (e.g. libcxx, gcc, default, or Enter for system) [system]: ")
			if line, ok := readPromptLine(scanner); ok && line != "" {
				plan.Toolchain = normalizeChoice(line)
			}
		}
	}

	if !options.LauncherSet && env.Launcher != "" {
		fmt.Fprintf(out, "Enable compiler launcher (%s)? [Y/n]: ", env.Launcher)
		if line, ok := readPromptLine(scanner); ok && line != "" {
			switch strings.ToLower(line) {
			case "y", "yes":
				plan.Launcher = env.Launcher
			case "n", "no", "none":
				plan.Launcher = ""
			default:
				plan.Launcher = line
			}
		}
	}

	if plan.NewTemplate {
		if !options.AsanSet {
			promptNewConfigs(scanner, out, plan)
		}
	} else if !options.AsanSet {
		if plan.Asan {
			fmt.Fprint(out, "Include an Asan configuration (-fsanitize=address,undefined)? [Y/n]: ")
		} else {
			fmt.Fprint(out, "Add an Asan configuration (-fsanitize=address,undefined)? [y/N]: ")
		}
		if line, ok := readPromptLine(scanner); ok && line != "" {
			switch strings.ToLower(line) {
			case "y", "yes":
				plan.Asan = true
			case "n", "no":
				plan.Asan = false
			}
		}
	}

	if askGitignore && !options.GitignoreSet && env.HasRepoOrGitignore && len(env.MissingGitignore) > 0 {
		fmt.Fprintf(out, "Update .gitignore (%s)? [Y/n]: ", strings.Join(env.MissingGitignore, ", "))
		plan.UpdateGitignore = true
		if line, ok := readPromptLine(scanner); ok {
			switch strings.ToLower(line) {
			case "n", "no":
				plan.UpdateGitignore = false
			}
		}
	}
	return scanner.Err()
}

func promptNewConfigs(scanner *bufio.Scanner, out io.Writer, plan *initPlan) {
	hardeningDesc := "libstdc++ assertions (-D_GLIBCXX_ASSERTIONS) on Debug & sanitizer configs"
	if scaffoldUsesLibcxx(plan.Toolchain) {
		hardeningDesc = "libc++ debug checks (_LIBCPP_HARDENING_MODE_DEBUG) on Debug & sanitizer configs"
	}
	fmt.Fprintln(out, "Extra build configurations (Debug and Release are always included):")
	fmt.Fprintln(out, "  1) asan       AddressSanitizer + UBSan (-fsanitize=address,undefined)")
	fmt.Fprintln(out, "  2) ubsan      UndefinedBehaviorSanitizer (-fsanitize=undefined)")
	fmt.Fprintln(out, "  3) tsan       ThreadSanitizer (-fsanitize=thread)")
	fmt.Fprintln(out, "  4) fuzz       libFuzzer + ASan + UBSan (-fsanitize=fuzzer-no-link,address,undefined; Clang)")
	fmt.Fprintf(out, "  5) hardening  %s\n", hardeningDesc)

	defaultLabel := "none"
	if plan.Configs.Asan {
		defaultLabel = "1"
	}
	for {
		fmt.Fprintf(out, "Select extras (comma-separated numbers/names, or 'none') [%s]: ", defaultLabel)
		line, ok := readPromptLine(scanner)
		if !ok || line == "" {
			return
		}
		switch strings.ToLower(line) {
		case "y", "yes":
			return
		case "n", "no":
			plan.Configs = scaffoldConfigs{}
			return
		}
		parsed, err := parseScaffoldConfigs([]string{line}, true)
		if err != nil {
			fmt.Fprintf(out, "  %v\n", err)
			continue
		}
		plan.Configs = parsed
		return
	}
}

func formatInitSummary(plan initPlan) string {
	var parts []string
	if plan.Toolchain != "" {
		parts = append(parts, "toolchain: "+plan.Toolchain)
	} else {
		parts = append(parts, "toolchain: system")
	}
	if plan.Launcher != "" {
		parts = append(parts, "launcher: "+plan.Launcher)
	}
	if plan.NewTemplate {
		if plan.Configs.any() {
			summary := "configurations: " + strings.Join(plan.Configs.names(), "/")
			if plan.Configs.Hardening {
				summary += " (+hardening)"
			}
			parts = append(parts, summary)
		}
	} else if plan.Asan {
		parts = append(parts, "configurations: Debug/Release/Asan")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func validateRenderedConfig(rendered, root string) error {
	cfg := &Config{
		Deps:      map[string]*DepCfg{},
		Rust:      map[string]*RustCrateCfg{},
		Env:       map[string]string{},
		TargetEnv: map[string]map[string]string{},
	}
	if err := projectfile.Decode([]byte(rendered), cfg); err != nil {
		return err
	}
	if cfg.Version != 1 {
		return fmt.Errorf("version must be 1")
	}
	if err := normalizeConfig(cfg); err != nil {
		return err
	}
	return validateConfig(cfg, root)
}

func yamlInlineString(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return strconv.Quote(s)
	}
	return strings.TrimSpace(string(out))
}

func renderClangupYAML(plan initPlan) string {
	var b strings.Builder
	b.WriteString("version: 1\n\n")
	b.WriteString("# Toolchain selectors are resolved in exact-platform, OS, default order.\n")
	b.WriteString("# Channels: " + strings.Join(scaffoldChannels, ", ") + " (or <channel>@<ver>-<rel>).\n")
	if plan.Toolchain != "" {
		b.WriteString("toolchain:\n")
		b.WriteString("  default: " + yamlInlineString(plan.Toolchain) + "\n")
	} else {
		b.WriteString("# toolchain:\n")
		b.WriteString("#   default: default\n")
		b.WriteString("#   linux: libcxx\n")
		b.WriteString("#   macos: default\n")
	}

	b.WriteString(`
# Pin the tools used by this project. clangup sync records each host in cmk.lock.
# tools:
#   cmake: "4.5.1"  # Use "4.5.1-clangup.1" for the patched build.
#   ninja: "1.13.2"
`)
	return b.String()
}

func renderCmkYAML(plan initPlan) string {
	var b strings.Builder
	b.WriteString(schemaModeline)
	b.WriteString("\nversion: 1\n\n")

	b.WriteString("# Defaults when omitted: Ninja Multi-Config in ./build with Debug and Release.\n")
	b.WriteString("cmake:\n")
	b.WriteString("  compile-commands: default\n")
	if plan.Launcher != "" {
		b.WriteString("  launcher: " + yamlInlineString(plan.Launcher) + "\n")
	} else {
		b.WriteString("  # launcher: ccache\n")
	}
	b.WriteString("  # user-presets: false\n\n")

	b.WriteString("  # A preset is a separate configure/build tree. A configuration is selected\n")
	b.WriteString("  # inside every multi-config tree with cmk build -p <preset> -c <config>.\n")
	b.WriteString("  # presets:\n")
	b.WriteString("  #   default:\n")
	b.WriteString("  #     build-dir: build/default\n")
	b.WriteString("  #   minimal:\n")
	b.WriteString("  #     inherits: default\n")
	b.WriteString("  #     build-dir: build/minimal\n")
	b.WriteString("  #     variables:\n")
	b.WriteString("  #       ENABLE_OPTIONAL_FEATURES: false\n")
	b.WriteString("  #   release:\n")
	b.WriteString("  #     build-dir: build/release\n")
	b.WriteString("  #     generator: Ninja\n")
	b.WriteString("  #     build-type: Release\n\n")

	if plan.NewTemplate {
		renderNewConfigurations(&b, plan)
	} else {
		b.WriteString("  # A configuration's compile/link flags become CMAKE_<LANG>_FLAGS_<CONFIG>\n")
		b.WriteString("  # cache variables. A custom configuration lists its full flag set.\n")
		if plan.Asan {
			b.WriteString("  configurations:\n")
			b.WriteString("    - name: Debug\n")
			b.WriteString("    - name: Release\n")
			b.WriteString("    - name: Asan\n")
			b.WriteString("      compile: [\"-g\", \"-O1\", \"-fsanitize=address,undefined\", \"-fno-omit-frame-pointer\"]\n")
			b.WriteString("      link: [\"-fsanitize=address,undefined\"]\n")
		} else {
			b.WriteString("  # configurations:\n")
			b.WriteString("  #   - name: Debug\n")
			b.WriteString("  #   - name: Release\n")
			b.WriteString("  #   - name: Asan\n")
			b.WriteString("  #     compile: [\"-g\", \"-O1\", \"-fsanitize=address,undefined\", \"-fno-omit-frame-pointer\"]\n")
			b.WriteString("  #     link: [\"-fsanitize=address,undefined\"]\n")
		}
	}

	b.WriteString("\n# External dependencies use immutable sources and project-owned recipes.\n")
	b.WriteString("# Archive sha256 digests and Git commits are pinned in cmk.lock.\n")
	b.WriteString("# dependencies:\n")
	b.WriteString("#   zlib:\n")
	b.WriteString("#     script: cmk/deps/zlib.sh\n")
	b.WriteString("#     cmake-name: ZLIB\n")
	b.WriteString("#     source:\n")
	b.WriteString("#       url: https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz\n\n")

	b.WriteString("# In-tree Rust staticlib crates are built via Cargo and exposed to CMake\n")
	b.WriteString("# as find_package(<cmake-name>) targets (<cmake-name>::<cmake-name>).\n")
	b.WriteString("# rust:\n")
	b.WriteString("#   my_crate:\n")
	b.WriteString("#     manifest: crates/my_crate/Cargo.toml\n")
	b.WriteString("#     cxxbridge: true\n")
	b.WriteString("#     headers: [my_crate/api.h]\n")
	b.WriteString("#     lto: linker-plugin\n\n")

	b.WriteString("# install:\n")
	b.WriteString("#   prefix: ${PROJECT_ROOT}/dist\n")
	b.WriteString("#   strip: true\n\n")

	b.WriteString("# env:\n")
	b.WriteString("#   MY_VAR: ${PROJECT_ROOT}/config\n\n")
	b.WriteString("# target-env:\n")
	b.WriteString("#   my_server:\n")
	b.WriteString("#     ASAN_OPTIONS: detect_leaks=1\n\n")

	if len(plan.IgnoreGlobs) > 0 {
		quoted := make([]string, len(plan.IgnoreGlobs))
		for i, g := range plan.IgnoreGlobs {
			quoted[i] = yamlInlineString(g)
		}
		list := "[" + strings.Join(quoted, ", ") + "]"
		b.WriteString("format:\n")
		b.WriteString("  ignore: " + list + "\n\n")
		b.WriteString("lint:\n")
		b.WriteString("  ignore: " + list + "\n")
	} else {
		b.WriteString("# format:\n")
		b.WriteString("#   command: tools/clang-format\n")
		b.WriteString("#   ignore: [third_party/**]\n\n")
		b.WriteString("# lint:\n")
		b.WriteString("#   command: tools/clang-tidy\n")
		b.WriteString("#   ignore: [third_party/**]\n")
		b.WriteString("#   header-filter: ^(src|include)/\n")
	}
	return b.String()
}

type newConfigTemplate struct {
	name    string
	enabled bool
	comment string
	compile []string
	link    []string
}

func yamlStringList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = strconv.Quote(item)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func renderNewConfigurations(b *strings.Builder, plan initPlan) {
	b.WriteString("  # A configuration's compile/link flags become CMAKE_<LANG>_FLAGS_<CONFIG>\n")
	b.WriteString("  # cache variables. A custom configuration lists its full flag set; setting\n")
	b.WriteString("  # flags on Debug/Release replaces CMake's defaults for that configuration.\n")

	useLibcxx := scaffoldUsesLibcxx(plan.Toolchain)
	debugHardeningFlag := "-D_GLIBCXX_ASSERTIONS"
	debugHardeningDesc := "libstdc++ assertions"
	releaseHardeningFlag := "-D_GLIBCXX_ASSERTIONS"
	releaseHardeningDesc := "libstdc++ assertions"
	if useLibcxx {
		debugHardeningFlag = "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG"
		debugHardeningDesc = "libc++ debug checks"
		releaseHardeningFlag = "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_FAST"
		releaseHardeningDesc = "fast libc++ checks"
	}

	extras := []newConfigTemplate{
		{
			name:    "Asan",
			enabled: plan.Configs.Asan,
			compile: []string{"-g", "-O1", "-fsanitize=address,undefined", "-fno-omit-frame-pointer"},
			link:    []string{"-fsanitize=address,undefined"},
		},
		{
			name:    "Ubsan",
			enabled: plan.Configs.Ubsan,
			compile: []string{"-g", "-O1", "-fsanitize=undefined", "-fno-sanitize-recover=all", "-fno-omit-frame-pointer"},
			link:    []string{"-fsanitize=undefined"},
		},
		{
			name:    "Tsan",
			enabled: plan.Configs.Tsan,
			compile: []string{"-g", "-O1", "-fsanitize=thread", "-fno-omit-frame-pointer"},
			link:    []string{"-fsanitize=thread"},
		},
		{
			name:    "Fuzz",
			enabled: plan.Configs.Fuzz,
			comment: "Uses fuzzer-no-link so regular apps/tests stay linkable; link fuzz targets with -fsanitize=fuzzer.",
			compile: []string{"-g", "-O1", "-fsanitize=fuzzer-no-link,address,undefined", "-fno-omit-frame-pointer"},
			link:    []string{"-fsanitize=address,undefined"},
		},
	}

	if !plan.Configs.any() {
		b.WriteString("  # configurations:\n")
		b.WriteString("  #   - name: Debug\n")
		b.WriteString("  #     compile: [\"-g\"]\n")
		b.WriteString("  #     cxx: [" + strconv.Quote(debugHardeningFlag) + "]\n")
		b.WriteString("  #   - name: Release\n")
		b.WriteString("  #     compile: [\"-O3\", \"-DNDEBUG\"]\n")
		b.WriteString("  #     cxx: [" + strconv.Quote(releaseHardeningFlag) + "]\n")
		for _, item := range extras {
			b.WriteString("  #   - name: " + item.name + "\n")
			if item.comment != "" {
				b.WriteString("  #     # " + item.comment + "\n")
			}
			b.WriteString("  #     compile: " + yamlStringList(item.compile) + "\n")
			b.WriteString("  #     link: " + yamlStringList(item.link) + "\n")
		}
		return
	}

	b.WriteString("  configurations:\n")
	b.WriteString("    - name: Debug\n")
	if plan.Configs.Hardening {
		b.WriteString("      compile: [\"-g\"]\n")
		b.WriteString("      cxx: [" + strconv.Quote(debugHardeningFlag) + "]\n")
	} else {
		b.WriteString("      # Enable " + debugHardeningDesc + " (explicit -g keeps CMake's Debug info):\n")
		b.WriteString("      # compile: [\"-g\"]\n")
		b.WriteString("      # cxx: [" + strconv.Quote(debugHardeningFlag) + "]\n")
	}
	b.WriteString("    - name: Release\n")
	b.WriteString("      # Enable " + releaseHardeningDesc + " (explicit -O3 -DNDEBUG keeps CMake's Release defaults):\n")
	b.WriteString("      # compile: [\"-O3\", \"-DNDEBUG\"]\n")
	b.WriteString("      # cxx: [" + strconv.Quote(releaseHardeningFlag) + "]\n")

	for _, item := range extras {
		prefix := "    # "
		fieldPrefix := "    #   "
		if item.enabled {
			prefix = "    "
			fieldPrefix = "      "
		}
		b.WriteString(prefix + "- name: " + item.name + "\n")
		if item.comment != "" {
			b.WriteString(fieldPrefix + "# " + item.comment + "\n")
		}
		b.WriteString(fieldPrefix + "compile: " + yamlStringList(item.compile) + "\n")
		if plan.Configs.Hardening {
			b.WriteString(fieldPrefix + "cxx: [" + strconv.Quote(debugHardeningFlag) + "]\n")
		}
		b.WriteString(fieldPrefix + "link: " + yamlStringList(item.link) + "\n")
	}
}

func normalizeGitignoreRule(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "/")
	line = strings.TrimSuffix(line, "/**")
	line = strings.TrimSuffix(line, "/*")
	line = strings.TrimSuffix(line, "/")
	return line
}

func missingGitignoreEntries(root string, desired []string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	covered := map[string]bool{}
	if err == nil {
		for line := range strings.Lines(string(data)) {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
				continue
			}
			covered[normalizeGitignoreRule(trimmed)] = true
		}
	}
	var missing []string
	for _, entry := range desired {
		if !covered[normalizeGitignoreRule(entry)] {
			missing = append(missing, entry)
		}
	}
	return missing
}

func ensureGitignoreEntries(root string, desired []string) ([]string, error) {
	missing := missingGitignoreEntries(root, desired)
	if len(missing) == 0 {
		return nil, nil
	}
	path := filepath.Join(root, ".gitignore")
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var b strings.Builder
	b.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		b.WriteByte('\n')
	}
	for _, entry := range missing {
		b.WriteString(entry)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return nil, err
	}
	return missing, nil
}

func resolveNewProjectPath(arg string) (string, string, error) {
	dir := filepath.Clean(strings.TrimSpace(arg))
	if dir == "" || dir == "." || dir == ".." || dir == string(filepath.Separator) {
		return "", "", fmt.Errorf("invalid project path %q", arg)
	}
	projectName := filepath.Base(dir)
	if !newProjectNameRe.MatchString(projectName) {
		return "", "", fmt.Errorf("invalid project name %q (use letters, digits, _, -, or .)", projectName)
	}
	return dir, projectName, nil
}

func cmdNew(name string, options newOptions, in io.Reader, errOut io.Writer) error {
	interactive := !options.Yes && isTerminalFile(in) && isTerminalFile(errOut)
	return runNew(name, options, in, errOut, interactive)
}

func runNew(name string, options newOptions, in io.Reader, errOut io.Writer, interactive bool) error {
	dir, projectName, err := resolveNewProjectPath(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%s already exists", dir)
	}

	env := detectHostEnv()
	plan := initPlan{
		Toolchain:   env.DefaultToolchain,
		Launcher:    env.Launcher,
		NewTemplate: true,
		Configs:     scaffoldConfigs{Asan: options.Asan},
	}
	if options.ToolchainSet {
		plan.Toolchain = normalizeChoice(options.Toolchain)
	}
	if options.LauncherSet {
		plan.Launcher = normalizeChoice(options.Launcher)
	}
	if options.ConfigsSet {
		parsed, err := parseScaffoldConfigs(options.Configs, false)
		if err != nil {
			return err
		}
		plan.Configs = parsed
	}

	if interactive {
		promptOpts := initOptions{
			ToolchainSet: options.ToolchainSet,
			LauncherSet:  options.LauncherSet,
			AsanSet:      options.AsanSet || options.ConfigsSet,
		}
		if err := promptInitPlan(bufio.NewScanner(in), errOut, env, promptOpts, &plan, false); err != nil {
			return err
		}
	}

	if plan.Configs.Fuzz && scaffoldIsGCC(plan.Toolchain) {
		fmt.Fprintln(errOut, "cmk: note: Fuzz uses Clang's -fsanitize=fuzzer-no-link and is not supported by GCC")
	}

	rendered := renderCmkYAML(plan)
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	if err := validateRenderedConfig(rendered, absDir); err != nil {
		return fmt.Errorf("invalid generated %s: %w", configFileName, err)
	}

	manifest := renderClangupYAML(plan)
	if _, err := clangup.ParseProjectConfig([]byte(manifest)); err != nil {
		return err
	}
	files := map[string]string{
		clangup.ProjectFile: manifest,
		"cmk.yaml":          rendered,
		".gitignore":        gitignoreTemplate,
		".clang-format":     clangFormatTemplate,
		".clang-tidy":       clangTidyTemplate,
	}
	if options.Modules {
		modName := sanitizeModuleIdentifier(projectName)
		replacer := strings.NewReplacer("{name}", projectName, "{mod}", modName)
		files["CMakeLists.txt"] = replacer.Replace(modulesCMakeListsTemplate)
		files["cmake/CmkModules.cmake"] = string(cmkModulesCMake)
		files["src/mod.cppm"] = replacer.Replace(modulesModCppmTemplate)
		files["src/greet.cppm"] = replacer.Replace(modulesGreetCppmTemplate)
		files["src/greet.cc"] = replacer.Replace(modulesGreetCcTemplate)
		files["app/main.cc"] = replacer.Replace(modulesMainCcTemplate)
		files["tests/greet_test.cc"] = replacer.Replace(modulesGreetTestCcTemplate)
	} else {
		files["CMakeLists.txt"] = strings.ReplaceAll(cmakeListsTemplate, "{name}", projectName)
		files["src/main.cc"] = mainCcTemplate
	}
	for rel, content := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
		fmt.Fprintln(errOut, "cmk: warning: git init failed:", err)
	}
	run := "cmk run"
	if options.Modules {
		run += " " + projectName
	}
	fmt.Fprintf(errOut, "cmk: created %s%s\n  cd %s && %s\n", dir, formatInitSummary(plan), dir, run)
	return nil
}

const cmakeListsTemplate = `cmake_minimum_required(VERSION 3.24...4.5)
project(
  {name}
  VERSION 0.1.0
  LANGUAGES CXX C
)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)   # -std=c++23, not -std=gnu++23

add_executable({name} src/main.cc)

# Scope warnings to our own target. A global add_compile_options() would
# also hit FetchContent/CPM dependencies. Sanitizers live in cmk.yaml's
# Asan configuration (cmk run -c Asan / cmk test -c Asan).
target_compile_options({name} PRIVATE -Wall -Wextra)

# Install rules: cmk install (cmake --install)
include(GNUInstallDirs)
install(TARGETS {name} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

# Tests: cmk test (ctest)
enable_testing()
add_test(NAME {name} COMMAND {name})
`

const mainCcTemplate = `#include <print>

int main() {
  std::println("Hello, world!");
  return 0;
}
`

const modulesCMakeListsTemplate = `cmake_minimum_required(VERSION 3.28...4.5)
project(
  {name}
  VERSION 0.1.0
  LANGUAGES CXX C
)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)   # -std=c++23, not -std=gnu++23

include(CTest)
include(cmake/CmkModules.cmake)

# Keep application and test entry points outside the library's source tree.
cmk_module_library({name}_lib STATIC ROOT src)
target_compile_options({name}_lib PRIVATE -Wall -Wextra)

add_executable({name} app/main.cc)
target_link_libraries({name} PRIVATE {name}_lib)
target_compile_options({name} PRIVATE -Wall -Wextra)

if(BUILD_TESTING)
  add_executable({name}_greet_test tests/greet_test.cc)
  target_link_libraries({name}_greet_test PRIVATE {name}_lib)
  target_compile_options({name}_greet_test PRIVATE -Wall -Wextra)
  add_test(NAME {name}_greet_test COMMAND {name}_greet_test)
endif()

# Install rules: cmk install (cmake --install)
include(GNUInstallDirs)
install(TARGETS {name} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
`

const modulesModCppmTemplate = `export module {mod};

export import :greet;
`

const modulesGreetCppmTemplate = `module;
#include <string>
#include <string_view>

export module {mod}:greet;

export namespace {mod} {
std::string greeting(std::string_view name);
}
`

const modulesGreetCcTemplate = `module;
#include <string>
#include <string_view>

module {mod}:greet.impl;

import :greet;

namespace {mod} {
std::string greeting(std::string_view name) {
  return "Hello, " + std::string(name) + "!";
}
}  // namespace {mod}
`

const modulesMainCcTemplate = `#include <print>

import {mod};

// With CMake 4.5+ and a compatible stdlib manifest, you can replace
// #include <print> with: import std;

int main() {
  std::println("{}", {mod}::greeting("world"));
  return 0;
}
`

const modulesGreetTestCcTemplate = `#include <string>

import {mod};

int main() {
  return {mod}::greeting("modules") == "Hello, modules!" ? 0 : 1;
}
`

const gitignoreTemplate = `.clangup/
build/
.cache/
compile_commands.json
CMakeUserPresets.json
cmk.dev.yaml
`

const clangFormatTemplate = `---
Language:        Cpp
BasedOnStyle:  Google
AccessModifierOffset: -2
IncludeBlocks: Preserve
IndentCaseLabels: false
PointerAlignment: Right
...
`

const clangTidyTemplate = `---
Checks: '
        bugprone-*,
        clang-analyzer-*,
        cppcoreguidelines-*,
        modernize-*,
        performance-*,
        portability-*,
        readability-*,
        -bugprone-easily-swappable-parameters,
        -cppcoreguidelines-avoid-magic-numbers,
        -cppcoreguidelines-non-private-member-variables-in-classes,
        -cppcoreguidelines-pro-type-vararg,
        -modernize-use-nodiscard,
        -modernize-use-ranges,
        -modernize-use-trailing-return-type,
        -readability-identifier-length,
        -readability-function-cognitive-complexity,
        -readability-magic-numbers,
        -readability-math-missing-parentheses,
        -readability-qualified-auto,
        -readability-static-accessed-through-instance
        '

CheckOptions:
  - key: bugprone-exception-escape.CheckMain
    value: false
  - key: cppcoreguidelines-special-member-functions.AllowImplicitlyDeletedCopyOrMove
    value: true
`
