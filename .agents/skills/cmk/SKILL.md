---
name: cmk
description: Configure, build, test, format, and lint CMake projects with cmk. Use for Buck2 scaffolding and rules_cppm module checks, cmk.yaml projects, CmkModules.cmake targets and module checks, Rust/C++ interop with Cargo, CXX or Buck2 advanced linking, explicit cmk requests, or changes to cmk itself.
---

# cmk Workflow

Prefer cmk commands in projects containing `cmk.yaml`. Check `cmk --version`
and `cmk <command> --help` for the installed CLI. Use `cmk doctor` to inspect
project and build state without configuring or building. For host toolchains,
use `clangup doctor`.

Consult the [workflow guide](https://github.com/zhscn/clangup/blob/main/docs/cmake/workflow.md) for
everyday commands and the [reference](https://github.com/zhscn/clangup/blob/main/docs/reference.md)
for configuration, flags, and environment variables. In the clangup checkout,
use the docs from the revision being edited.

## Project operations

`cmk new` uses the shared template cache in `$CLANGUP_HOME/templates/v1/`.
The first run downloads from R2. The index stays fresh for 24 hours by default.
Set `CMK_TEMPLATE_TTL` to a duration such as `30m` or `48h`, or use `0` to
refresh the index on every creation. An unchanged digest reuses the installed files.
If a refresh fails offline, cmk warns and reuses the installed tree.
Use `CMK_TEMPLATE_DIR` for a trusted local template tree. Buck2 also
needs Git access to the selected rules_cppm tag.

- Use `cmk new <name> -y` for a new project or `cmk init` to adopt an existing
  project when requested. In scripts, pass the executable target explicitly,
  as in `cmk run myapp -- --help`. Multiple executables trigger a picker
  that requires fzf and a terminal.
- Use `-p` for a managed preset, `-c` for a multi-config configuration, and
  `-b` for an existing build directory; `-p` and `-b` are alternatives.
  For existing-tree operations, relative `-b` paths resolve from the current
  directory first, then fall back to known project-relative build names.
  `cmk config -b <path>` resolves directly from the current directory and can
  configure a new directory. Preset `build-dir` values are
  project-relative. Build-time commands do not create an explicit `-b` tree.
- Without `cmk.yaml`, `cmk build -b <dir>` and other tree operations use the
  existing CMake cache and regeneration rules. Preset selection requires
  `cmk.yaml`; multi-config selection uses the tree's cached configurations,
  defaulting to `CMAKE_DEFAULT_BUILD_TYPE` or the first configured type.
- Build, run, test, install, build-tu, prepare, and lint configure missing
  selected presets and reconfigure stale managed trees. Run `cmk config` to
  validate and apply `cmk.yaml` edits. Select with `cmk config -p <preset>` or
  `cmk config -b <path>`; pass extra CMake arguments after `--`.
  Keep the generated YAML `cmk.lock` (`version: 1`) versioned; it pins
  toolchains, managed build tools, and dependency identities per platform, plus
  resolved dependency sources.
- `--locked` fails on stale locks or configuration, including unconfigured
  trees; configure before using it in CI. `--no-config` bypasses staleness
  checks. `cmk config` reconfigures; `cmk config --fresh` also discards cached
  CMake variables. IDEs use `cmk config --if-stale -p <preset>` to configure
  only missing or stale trees, leaving current trees untouched so file watchers
  converge. `--fresh` and `--if-stale` are alternatives; `--if-stale` rejects
  extra CMake arguments.
- For individual source files in Ninja trees, prefer `cmk build-tu src/foo.cpp`
  (alias `cmk tu`). Pass paths relative to the current directory or absolute
  paths; use `-p`/`-b` and `-c` to select the tree and configuration. Ninja
  supplies the source-to-object mapping, so exporting `compile_commands.json`
  is not required. Exact object targets and target substrings also work;
  exact target and source-path matches take precedence over substring matches.
  A single ambiguous argument prompts for an object target; ambiguity with
  multiple arguments is an error. With no arguments, select interactively.
  This builds the selected objects without linking.
- Run `cmk check --syntax` for Clang semantic checks on the selected CMake
  configuration. Pass source files or directories to narrow the compilation
  database, for example `cmk check --syntax -c Debug src/`. Use the matching
  LLVM `clang-check`. Ninja prepares imported BMIs. cmk checks each selected
  translation unit on every run. Verify linking with `cmk build`.
- Scope `cmk fmt` and `cmk lint` to relevant files or `--staged`/`--branch`
  selections supported by the command. Lint uses the build tree's
  `compile_commands.json` and attempts to generate it when missing.
  Multi-config lint selects one configuration with `-c` or the resolved default
  and writes its filtered database under `<build-dir>/.cmk/lint/`.
- Use `cmk env` or `cmk shell` for resolved toolchain and dependency search
  paths. Linux clangup `libcxx` toolchains default to libc++.

## Clang settings

For CMake and Buck2, look for `.clang-format` (or `_clang-format`) and
`.clang-tidy` starting in the source directory and walking up. Check
`.clang-format-ignore` before investigating skipped files. For nested
styles, use `BasedOnStyle: InheritParentConfig` or `InheritParentConfig: true`
in clang-format and clang-tidy respectively. Set `Checks`, `WarningsAsErrors`,
`HeaderFilterRegex` and `ExtraArgs` in `.clang-tidy`. Use `lint.ignore` in
`cmk.yaml` to narrow Git or directory selections for linting.

For CMake projects in Git, `cmk fmt --all` and `cmk lint --all` select tracked
files. Check a new module project before staging with `cmk fmt --check src app tests`
and `cmk lint src app tests`. Outside Git, `--all` walks the workspace.

## Buck2 projects

Use `cmk new demo --buck2` in a new directory outside other Buck2 workspaces.
cmk copies the Buck2 template and uses Git to fetch the latest stable
rules_cppm cell into `buck/rules_cppm/`. Use `--buck2=v0.7.0` for a fixed
tag. Read `buck/rules_cppm/VERSION` for the tag and commit. Add `--gcc` for GCC 16.
The Clang and GCC templates use Python 3.11+ for build actions.
Use the project's `./buck2` for builds and tests. Check
DotSlash on PATH. Set the absolute `llvm_prefix` or `gcc_prefix` under
`[rules_cppm]` in `.buckconfig.local` for machine-specific paths. An explicit
toolchain `prefix` takes precedence. Run `./buck2 test //math:math` and
`./buck2 run //app:app -m release`. Inspect executed commands with
`./buck2 log what-ran`. The chosen compiler preset supplies
`buck/config/backend.bzl` and the registration in `buck/toolchains/`.
Use `full_lto` for GCC and reserve `thin_lto` for Clang. Set workspace policy
in the root `PACKAGE`. For example, `cpp_config(aliases = {"release":
["release", "no_lto"]})` keeps the other Release settings.

For modules with inline cases, load `mtest_module` from
`//buck/testing:defs.bzl`. Pass ordinary module attributes and list
integration targets in `tests`. The template includes `vendor/mtest/`.
In Debug, guard the macro header, `import mtest;` and `MTEST_CASE` with
`#ifdef ENABLE_TEST`. The `:unit` runner walks the module's own linker
section. Run `./buck2 run //math:unit -- --list-ids` and select by
`--filter opposite`, `--exact 'multiply opposite signs'` or `--id file:line`.
Use the printed ID for duplicate names. An empty selection fails. Cases
share a process by default. For a crash or hang, check the last `[RUN]`
line and rerun with `--isolate --timeout 5s` after the Buck2 separator.

Use GoogleTest in a separate importer for public API tests in all modes.
Load `GTEST_MAIN` from the same helper and add it to the importing
`cxx_module_binary` dependencies. Only the integration build needs GoogleTest.

Check `cpp_config()` in the root `PACKAGE` and the selected compilation mode
when diagnosing missing tests. Inline tests default to the root cell.
Use `cpp_config(inline_tests = False)` for the project or
`set_inline_tests(False)` from `//buck/config:defs.bzl` in a child `PACKAGE`.
For Clang coverage, look in `.coverage/` or set `LLVM_PROFILE_FILE` for an
isolated run.

For Buck2 module targets, write `import std;` or `import std.compat;`
in the source. Check the vendored `rules_cppm` version first. With v0.5.0,
add the matching standard target to `deps`. With implicit standard modules,
keep ABI flags in the C++ toolchain and inspect `cpp_std` actions with
`./buck2 log what-ran` for each configuration.

The starter defaults to local execution. For a trusted REAPI service, check
that the project has the root `remote` flag file and `buck/platforms/`.
From the root, use `./buck2 build @remote //app:app -m release` to prefer
workers for this invocation. Keep the default platform local. Local-only
editor actions can run alongside remote builds. After a test build, check
`test.run` in `./buck2 log what-ran` separately. The test process runs
locally by default.
Keep `[buck2_re_client]` settings in `~/.buckconfig.d/remote` or override
them per checkout in `.buckconfig.local`. See the
[remote execution guide](https://github.com/zhscn/clangup/blob/main/docs/buck2/workspace.md#remote-execution-and-shared-caching)
for endpoint setup and worker requirements.

In trusted workspaces use `cmk modules check //app:app -m release` to
check the selected dependency graph. Repeat modifiers in build order.
Use `//pkg/...` for a subtree. With no labels cmk selects targets providing
`ModuleCompilationInfo` under `//...`. Explicit
labels select Buck2 even beside `cmk.yaml`. Directory arguments check
the CMake helper conventions. cmk reads `ModuleCompilationInfo.graph`
through BXL and may run source generators. Use `--strict-names`, `--advisory` and `--json` as needed.

In a Buck2 workspace, `cmk fmt`, `cmk lint` and `cmk check` default to
configured C++ targets under `//...`. BXL includes untracked files owned by
those targets. Buck2 reuses unchanged results. Use `--all` to rerun checks
on the same inputs. Lint requires Clang.

For compiler feedback, run `cmk check --syntax` or
`cmk check --syntax //app:app --deps -m release`. These request native
Clang `[check]` subtargets and reuse Buck2 action results. Module targets
require `rules_cppm` v0.7.0 or newer. Inspect
`./buck2 audit subtargets //app:app` if the vendored module rules lack
`[check]`. Keep `--all` and `--json` for formatting and lint.

Use `cmk check --json` or `cmk fmt --diff` for read-only checks. Bare
`cmk fmt` edits files in place. With labels, `cmk fmt //app:app` and
`cmk lint //app:app -m release` are read-only by default. Pass `--fix`
only for authorized edits. With explicit labels, `--deps` expands the
selection to dependencies. Explicit paths or Git scopes for `cmk fmt`
can edit files outside the graph. Leave `cmk.yaml` out of Buck2-only workspaces.

For whole-project indexing in a trusted rules_cppm v0.6.0+ workspace,
run `cmk compdb //app:app -m release`. It exports the configured graph to
the workspace root and prints the absolute database path. Use `-o <file>`
to keep configurations separate or protect an existing CMake database.
Use `--source-only` for clice, including while a module is broken. For
clangd, keep the full Clang database and pass
`--experimental-modules-support --compile-commands-dir=<database-directory>`.
With GCC or source-only commands, clangd can miss references in unopened
importers. Refresh after changes to flags, dependencies, imports or generated
inputs. See [editor setup](https://github.com/zhscn/clangup/blob/main/docs/buck2/tools.md#index-a-configured-project).

For a source with one owner use `cmk prepare app/main.cc`. Pass `--buck2`
when a CMake project shares the workspace. For a
specific target use `cmk prepare //app:app main.cc`. Both forms support
ordinary Prelude C++ sources and module units. Inspect possible rebuilds
with `cmk impact //app:app`. cmk loads its embedded BXL through a temporary
external cell configuration. Keep project cells and BUCK files unchanged.

## C++ modules

For a new module project, use `cmk new myapp --modules -y` (CMake 3.30+).
From `myapp/`, run `cmk run myapp`, `cmk test` and `cmk test -c Release`.
The static library owns `src/`. Its application and public API test are
ordinary consumers. Keep `tests/greet_test.cc` active in every configuration.

The CMake and Buck2 starters bundle the same mtest sources. The CMake
starter uses `add_subdirectory(vendor/mtest EXCLUDE_FROM_ALL)` and
`mtest_add_module(myapp_lib myapp CONFIGURATIONS Debug Asan)` under
`if(BUILD_TESTING)`. Pass the static target followed by the C++ module
name. Guard the header, import and inline cases with `ENABLE_TEST`.
Run `cmk run myapp_lib-unit -- --list-ids` or pass `--isolate --timeout 5s`.
Release skips the unit runner. Use `cmk config -- -DBUILD_TESTING=OFF`
to remove both tests and the runtime from the build tree.

For an existing project, keep its target structure. When adopting directory
discovery, use `cmk modules cmake -o cmake/CmkModules.cmake` (CMake 3.28+).
The command overwrites its destination. If a helper already exists, compare
it with the output of `cmk modules cmake` before replacing it.

- Give each helper a directory of module providers, e.g.
  `cmk_module_library(net ROOT libs/net/src)`. Every discovered file enters
  `CXX_MODULES`. Keep ordinary consumers and plain `module net;` units outside
  discovery or use `EXCLUDE_FILES` and add them with `target_sources()`.
  Use `add_executable(server app/main.cc)` for a consumer and
  `target_link_libraries(server PRIVATE net)` to link the library.
- Pair `http/client.cppm` (`export module net:http.client;`) with
  `http/client.cc` (`module net:http.client.impl;` and `import :http.client;`).
  Re-export interface partitions directly or transitively from the primary
  interface. Keep imports of implementation partitions in implementation
  units so consumers can reach the interface declarations. Libraries use
  a private file set for `.cc`, `.cpp`, `.cxx`, and providers under `detail/`
  at any depth. Only import them from private files.
  See the [module guide](https://github.com/zhscn/clangup/blob/main/docs/cmake/cxx-modules.md)
  for file sets, platform filtering, `import std;`, and installation.
- On Linux, the `default` Clang channel can use bundled libc++ for
  `import std;`. Include `-stdlib=libc++` in `cmake.variables.CMAKE_CXX_FLAGS`
  before compiler detection and run `cmk config --fresh` when switching
  libraries. Rebuild BMIs and precompiled headers after changing the
  toolchain package revision, even if the compiler version is unchanged.
- Before configuring, `cmk modules check src --strict-names --module myapp`
  checks a library directory under the naming conventions. After `cmk config`,
  use `cmk modules check` for the actual targets, visibility, and platform.
  Use the same preset and configuration as the build. Explicit CMake tree
  flags require an existing configured tree.
  Directory arguments and build-tree flags are mutually exclusive. Use
  `--json` for automation. Exit 1 reports findings and 2 means the check
  could not complete. Reconfigure after moving files if metadata is stale.
- On Ninja, `cmk prepare -c Debug app/main.cc` builds module dependencies
  and generated Rust headers for tooling. Omit paths for the whole
  configuration. A foreign tree needs `compile_commands.json`.
  `cmk lint` and `cmk check --syntax` prepare their own inputs.

## Configuration

Use quoted `cmake.version` and `cmake.ninja` to manage CMake (including
`ctest`) and Ninja. cmk pins downloads by platform in `cmk.lock` and uses
the corresponding tools from `PATH` when their version fields are omitted.
A numeric CMake version selects Kitware. Use `"4.5.2-clangup.1"` to opt into
the clangup build that skips unused private implementation partition BMIs
on Unix with Clang and Ninja. CMake itself reports `4.5.2`.
For Ninja generators, cmk sets `CMAKE_MAKE_PROGRAM` to the managed Ninja unless
overridden. Commit updated pins after `cmk config` or `cmk update cmake ninja`
before running with `--locked`. Use `cmk doctor` to inspect tool resolution.

With `cmake.generator` omitted, managed projects default to `Ninja Multi-Config`.
Omitted configurations become `Debug` and `Release`, with `Debug` selected by
default. With no presets declared, an implicit `default` preset uses `build`.
Explicit presets default to `build/<preset>`.

Multi-config presets share `cmake.configurations` and
`cmake.default-configuration` (the first configured entry when omitted).
All presets share `cmake.generator`. For single-config builds, set it to
`Ninja` and place `CMAKE_BUILD_TYPE` under `cmake.variables` or a preset's
`variables`. A child inherits the parent's variables and overrides individual
keys. Each preset owns its build directory. Use `cmk config -- -Wno-dev`
for ad-hoc options.

Keep machine-specific environment values such as `CCACHE_DIR` in the
gitignored `cmk.user.yaml` beside `cmk.yaml`. It accepts only `env`.
Local values override matching project defaults and participate in
configure invalidation. Export variables used in `${NAME}` substitutions
in the calling shell. Keep secrets out of generated IDE presets.

cmk generates root `CMakeUserPresets.json` by default; set
`cmake.user-presets: false` to disable generation. Root `compile_commands.json`
mirroring is opt-in: set `cmake.compile-commands: default` to use the default
configuration, or name a configuration for a multi-config tree. Omit the setting
or use `none` to skip mirroring; this leaves build-tree export and lint available.
These switches skip writes and do not remove previously generated root files.

`compile` supplies common C/C++ flags; `c`, `cxx`, and `link` add specific flags.
They populate `CMAKE_*_FLAGS_<CONFIG>`: explicit standard-configuration flags
replace CMake defaults, and custom configurations need complete flag sets.
Toolchain selection checks OS-architecture, then OS, then `default`.
Selected clangup toolchains resolve and install through cmk's in-process Go API;
the `clangup` executable is not required on `PATH`. For manual channel discovery,
use `clangup list --remote [channel]`.

A release marked deleted upstream can still work from a local installation.
Check the [toolchain guide](https://github.com/zhscn/clangup/blob/main/docs/toolchains.md) before
changing pins. `cmk update` respects exact versions in `cmk.yaml`.
`cmk update toolchain` upgrades the host channel and can rewrite an exact
selector in `cmk.yaml` as well as its lock entry.

## Dependencies

Follow the project's dependency strategy. Prefer CMake dependency management
for ordinary libraries; cmk recipes are useful for custom builds or patches.
Read [references/deps.md](references/deps.md) when adding or changing a recipe.

For local dependency work, use `cmk dev <name> <path>` and ignore
`cmk.dev.yaml` in Git. `cmk dev --drop <name>` restores the pin. Local overlays
leave `cmk.yaml` and `cmk.lock` unchanged and are rejected by `--locked`.

## Rust and C++ interop

Use the [CMake Rust guide](https://github.com/zhscn/clangup/blob/main/docs/cmake/rust.md)
and [field reference](https://github.com/zhscn/clangup/blob/main/docs/reference.md#rustname).
Start by identifying the final executable, the linker and the Rust crates
that share dependencies.

- **CMake and Cargo.** Prefer one aggregate `staticlib` per final link.
  Keep components as ordinary Rust crates and depend on them from the
  aggregate package. Workspace membership alone does not link crates.
  Register that package under `rust.<name>` with `manifest` and, when
  needed, `package`. With Cargo on `PATH` and CMake 3.20+, run `cmk config`,
  use `find_package(<cmake-name> CONFIG REQUIRED)` and link
  `<cmake-name>::<cmake-name>`. Building a consumer invokes Cargo for the
  selected configuration. For release-profile `lto: linker-plugin`, verify
  LLVM bitcode compatibility and enable matching C++ LTO flags.
- **CXX.** Keep the build graph acyclic even when calls go both ways.
  Generate one `$CXXBRIDGE_OUT_DIR/bridge.cc` from all bridge declarations
  with `cxxbridge: true`. cmk compiles it. Write headers under
  `$CXXBRIDGE_OUT_DIR/include` and list transitive public includes in
  `headers`. Use `cxxbridge-includes` for private bridge search paths.
  In module units include the header in the global module fragment and
  define callbacks with `extern "C++"` to match ordinary C++ symbols.
- **Static callbacks.** If symbols match but a one-pass linker skips callback
  objects, apply `"$<LINK_LIBRARY:WHOLE_ARCHIVE,cpp_core>"` to the C++
  callback archive at the final link (CMake 3.24+ on Linux). For `RESCAN`,
  check that the group actually contains the required archives. Duplicate
  Rust runtime definitions call for checking aggregation first.
- **Buck2.** Follow the [Prelude Rust guide](https://github.com/zhscn/clangup/blob/main/docs/buck2/extensions.md#advanced-rust-linking)
  for separate `rust_library` targets and native links with
  `advanced_unstable_linking = True`. Leave nightly features enabled.
  The pinned Prelude sets `RUSTC_BOOTSTRAP=1` for unstable interfaces even
  with stable rustc. Check compiler and Prelude versions together. Use
  `rust_binary` for Rust main or `cxx_module_binary` for a C++ main that
  imports modules. Check archive order separately from Rust dependency sharing.
- **Verify.** Inspect the final link inputs. Expect one aggregate Rust archive
  with cmk or individual rlibs with advanced linking. Run the same CLI and
  RPC tests for each supported entry point and configuration. Cover errors,
  cancellation, bounded streaming and shutdown with work in flight.

## Developing cmk

Maintain CMake and Buck2 starters under
[templates/](https://github.com/zhscn/clangup/tree/main/templates).
Each backend combines `common/` with a preset. Set
`CMK_TEMPLATE_DIR="$PWD/templates"` at the repository root to try local
changes with `cmk new`. The [template tests](https://github.com/zhscn/clangup/blob/main/docs/buck2/development.md#run-the-test-suite)
use the checkout. The main branch publishes templates independently of CLI releases.

Run development commands from the root of the clangup repository. The
implementation lives in `internal/cmk` and the entry point in `cmd/cmk`.
Module parsing and graph checks live in `internal/cmk/cxxmodules`. CMake
source selection lives in `modules_cmake.go` and Buck2 manifest handling in
`bucktools/manifest.go`. Both adapters use `checks` for clang-tidy diagnostics.
Format edited Go files with `gofmt` and verify Go changes with
`go test ./...`. To exercise changed behavior against another project, build
a temporary binary from `./cmd/cmk`; the installed binary may be older.
Toolchain integration uses `internal/clangup` for `Ensure` and `Locate`.
Toolchain tests replace the Go consumer hooks.
Build-tree state lives in `.cmk/injection.json` and `.cmk/lock` under the tree.
Multi-config database filtering checks `CMAKE_INTDIR` first, then object output
paths relative to each entry's directory. Preserve this distinction when editing
it: parent directories named `Debug` or `Release` must not select a configuration.
For module helpers and scaffolding, exercise the generated project and
standalone CMake builds with Clang, clang-scan-deps, CMake and Ninja.
Check the verbose output for skipped tests.

```sh
go test -tags integration ./internal/cmk -run 'TestIntegration(NewModules|CmkModules|ModuleRoot)' -count=1 -v
```

When changing module lint, test on a clean Ninja tree. A path in `.modmap`
can name an implicit BMI output in `CXX.dd`; request the producer's object
target in that case. Standalone BMI targets can be requested directly.
Run `go test -tags integration ./internal/cmk -run TestIntegrationLintPreparesModuleModmapsAndBMIs`
with CMake, Ninja, and a local clangup toolchain that provides `clang-tidy`
and `clang-scan-deps`.
Dependency store entries use `.cmk-complete.json` for completion and output
identity; read [references/deps.md](references/deps.md) when changing this cache.
