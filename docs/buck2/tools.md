# Developer tools

Run commands from the root of the [starter project](README.md#start-a-project).
Use the target and modifiers of the build you are investigating — a library
requested directly can have a different configuration from the same library
reached through an application.

- For editor navigation across targets, [export a configured compilation database](#index-a-configured-project).
- To work on one file, [find its owner](#find-the-target) and [prepare editor inputs](#prepare-one-file-for-an-editor).
- To enforce project conventions, [run `cmk` source checks](#optional-developer-tools) or [validate module declarations](#module-validation).
- To investigate an unexpected rebuild, compare the [impact report and action logs](#explain-a-rebuild).

## Find the target

```sh
./buck2 root --kind project
./buck2 targets //app: //math:
./buck2 uquery 'owner("app/main.cc")'
./buck2 uquery 'deps(//app:app, 1)'
./buck2 cquery 'deps(//app:app, 1)' -m release
```

`uquery` shows declared ownership and dependency edges. `cquery` resolves
the configuration and `select()` expressions. To see which modules a source
file actually imports, inspect the scan results from `[plan]`.

## Build a single translation unit

Quote labels that contain square brackets. Use `--show-output` for a label
and path, or `--show-full-simple-output` to print the absolute path alone.

| Task | Starter command |
| --- | --- |
| Inspect executed tool commands | `./buck2 log what-ran` after a build |
| Inspect imports and BMI decisions for one target | `./buck2 build '//math:math[plan]' --show-output` |
| Compile an object and its prerequisites | `./buck2 build '//app:app[object][main.cc]' --show-output` |
| Build a binary module interface | `./buck2 build '//math:math[bmi][math.cppm]' --show-output` |
| Materialize editor inputs for one file | `cmk prepare //app:app main.cc` |
| List compile commands for one target | `./buck2 build '//app:app[compilation-database]' -m release --show-output` |

Use the package-relative source path from the plan, including any subdirectories
or generated file names. For example, a target containing `src/api.cppm` exposes
`//lib:net[object][src/api.cppm]` and `//lib:net[bmi][src/api.cppm]`.
These selectors reuse the configured compilation and its imported BMIs.
Discovery can scan other units; unrelated objects and final links stay out of
the request. The BMI selector reports an error for an object-only source.
Prelude's `[objects]` exposes the same object by its output path, for example
`//lib:net[objects][units/src/api.cppm.o]`.

## Prepare one file for an editor

With `cmk` installed, materialize a single-file compilation database (and all
imported BMIs / generated headers it requires) for either a module unit or an
ordinary Prelude C++ source:

```sh
# Unique owner resolved from a file path (add --buck2 in a mixed CMake+Buck2 workspace)
db=$(cmk prepare --buck2 app/main.cc)

# Explicit target + package-relative source (for shared or generated files)
db=$(cmk prepare //app:app main.cc -m release)

"$LLVM_PREFIX/bin/clang-tidy" -p "$(dirname "$db")" app/main.cc
```

`cmk prepare` prints the absolute path to the generated single-entry
`compile_commands.json`. The selected target and modifiers determine the
command even for shared or generated sources. To check one file with Clang,
run [the native check](#clang-syntax-and-semantic-checks) for that configuration,
for example `./buck2 build '//app:app[check][main.cc]' -m release`.
Use the [recursive database](#index-a-configured-project)
for whole-project indexing.

## Index a configured project

Use `cmk compdb` in a trusted Buck2 workspace with rules_cppm v0.6.0 or
newer. It writes `compile_commands.json` in the workspace root and prints
its absolute path. The database covers the selected targets and their
configured dependencies, including ordinary Prelude sources, generated
sources and module units. Headers use the commands of their including
translation units.

### clangd

Use the full database for Clang builds. Buck2 runs the module scans and
prepares imported BMIs, so clangd's background index can parse consumers
that have never been opened. Use clangd from the same LLVM installation.
Specify the database directory so clangd can also resolve commands for
standard library sources outside the project.

```sh
db=$(cmk compdb //app:app -m release)
"$LLVM_PREFIX/bin/clangd" --experimental-modules-support --compile-commands-dir="$(dirname "$db")"
```

Pass those flags to the language server started by the editor.
Keep the referenced Buck2 artifacts available. Refresh the database after
changing the toolchain, BUCK declarations, generated inputs or module imports,
and after cleaning the build. GCC's module mapper and CMIs work with GCC.
clangd uses its own Clang frontend and cannot load GCC CMIs. With GCC or a
source-only database, check references in unopened importers before relying
on a project-wide rename. Foreground navigation can work even when the
background index is incomplete.

### clice

clice builds its own PCMs from the source commands. Use the following
alternative to export the database even while a module interface has errors.

```sh
cmk compdb //app:app -m debug --source-only
clice lint --index
```

Both modes materialize generated inputs such as headers and source files.
`--source-only` skips the rules_cppm scans and BMI builds. For module targets,
cmk uses the configured compiler and its standard library manifest to add
source commands for `std` and `std.compat` when available. A source-only
export includes both available providers so adding an import to an existing
file works before the next build. A full Clang export follows the actual
imports and supplies the `std` BMI to `std.compat`.

### Separate configurations

Use `-o` for an output file relative to the calling directory, or give an
absolute path. Keep separate databases for incompatible configurations and
for workspaces where CMake also publishes a root database. Repeat `-m` in
build order. Multiple labels and package patterns can share one export.

```sh
cmk compdb //app:app //math:math -m debug --source-only -o .clice/db/debug/compile_commands.json
cmk compdb //app:app -m release --source-only -o .clice/db/release/compile_commands.json
```

For example, select either database in `clice.toml`.

```toml
default_configuration = "debug"

[[rules]]
configuration = "debug"
compile_commands = [".clice/db/debug"]

[[rules]]
configuration = "release"
compile_commands = [".clice/db/release"]
```

The starter excludes `.clice` and `.cache/clangd` from Buck2 file watching.
In an existing project, append these paths to `[project] ignore` in
`.buckconfig` if indexing triggers file-change notifications.

### Prelude database

The `[compilation-database]` and `[full-compilation-database]` subtargets
list commands for one module target. Prelude can also traverse the graph
directly. Its database references response files and BMIs in `buck-out`.
It omits the implicit standard library source commands.

```sh
./buck2 bxl prelude//cxx/tools/compilation_database.bxl:generate -m release -- \
  --targets root//app:app --recursive true --include-headers false
```

Replace `root` with the project's cell name.

## Optional developer tools

In a trusted Buck2 workspace, `cmk` uses BXL to select C++ inputs from the
configured targets under `//...`. A new file matched by a `BUCK` glob is
eligible before `git add`. A tracked file outside those targets stays
untouched. Use `-m` to choose a configuration or pass labels to narrow the
selection.

```sh
cmk fmt                         # format workspace sources and headers in place
cmk fmt --diff                  # preview changes
cmk lint                        # check configured Clang translation units
cmk check                       # check both, read-only
cmk check --all                 # rerun both checks for the same inputs
cmk fmt --diff //app:app //math:math
cmk lint //app:app --deps -m release
cmk prepare --buck2 app/main.cc
cmk prepare //app:app main.cc -m release
cmk impact //app:app
```

Buck2 reuses results for unchanged inputs. Cached findings still appear in
the report. Use `--all` on `fmt`, `lint` or `check` to force fresh checks
across the configured workspace. Use explicit labels with `--deps` to include
their configured dependencies, which can include locally vendored code.

### Clang syntax and semantic checks

Use `cmk check --syntax` for compiler feedback while editing. It selects
C++ targets in the active configuration and requests their native `[check]`
subtargets. Each Clang action checks types, templates and other language
rules with `-fsyntax-only`. Buck2 reuses successful checks across invocations.

```sh
cmk check --syntax
cmk check --syntax //app:app --deps -m release
./buck2 build '//app:app[check]'
./buck2 build '//app:app[check][main.cc]'
```

A target check covers its own translation units. Add `--deps` to check the
implementations of its dependencies too. Imported BMIs are always prepared
as needed. Generating a project BMI also produces its provider's object.
Run a full build to verify code generation and linking.

Module targets require `rules_cppm` v0.7.0 or newer for `[check]`.
Inspect the available subtargets with `./buck2 audit subtargets //app:app`. If an eligible target
lacks this subtarget, cmk reports the target and stops. Syntax checks use
compiler diagnostics. The `--all` and `--json` flags apply to the combined
formatting and lint check.

### How `cmk` Buck2 checks work

BXL reads Prelude's `CxxCompilationDbInfo` and rules_cppm's
`ModuleCompilationInfo`. Formatting checks handwritten sources and headers.
Lint runs once per Clang translation unit with its compile command, generated
headers and imported BMIs. It requires `headers_dep_files` and
`ModuleTools.dep_processor`.

With no labels, `cmk fmt` writes changes unless you pass `--check`,
`--dry-run` or `--diff`. With explicit labels, `cmk fmt` defaults to
read-only. Use `cmk fmt //app:app --fix` or `cmk lint --fix` to apply
fixes. `cmk check` is always read-only.

Before writing, cmk verifies file digests and excludes generated files,
Git external cells, symlinks and files outside the selection. It rechecks
the result after editing. Lint refuses fixes on compiler errors and skips
cross-file fixes that touch unselected files.

Exit code `0` means clean, `1` means findings (including warnings), and
`2` means a check could not run. `--json` emits `targets` and `diagnostics`.

- **Clang config tracking**: Place `.clang-format` (or `_clang-format`), `.clang-format-ignore`, and `.clang-tidy` at the workspace root or in subdirectories (nested files can use `BasedOnStyle: InheritParentConfig` or `InheritParentConfig: true`). Set `Checks` explicitly in `.clang-tidy`. `cmk` queries source directories via BXL and fingerprints matching config files across those directories and their ancestors into the `CMK_CLANG_CONFIG` action key, so adding, editing, or deleting a config file invalidates affected checks even in directories without a `BUCK` file.
- **Executable & embedded BXL cell**: `cmk` resolves Buck2 via `BUCK2`, `<root>/buck2`, or `buck2` on `PATH` (in that order). It packages its embedded BXL scripts into a local Git bundle under `<UserCacheDir>/cmk/bxl/` and attaches it for the invocation as the `cmk_bxl` cell at `.cmk_bxl` (reserve both names for `cmk`). When a local `clang-format` or `clang-tidy` binary changes in place without changing its path, run `./buck2 clean` before trusting cached check reports.

### Mixed CMake and Buck2 workspaces

When the backend is ambiguous, `cmk` walks upward to the nearest `.buckconfig`, `cmk.yaml`, or `CMakeCache.txt`. CMake takes precedence on a tie.

- Select Buck2 with target labels (`//app:app`, `//...`), `-m <modifier>`, `--deps`, or `cmk prepare --buck2 <file>`.
- For `cmk lint` and `cmk check --syntax`, a file path alone leaves backend selection to workspace discovery. If Buck2 wins, supply a target label or use `-b`, `-p`, or `-c` to select a CMake build tree.
- For `cmk fmt`, explicit paths and Git selections (`--staged`, `--unstaged`, `--branch`, `--commit`) use the [standalone formatter](../cmake/workflow.md#cmk-fmt-and-cmk-lint). These can edit files outside the Buck2 graph.
- `cmk modules check <dir>` checks the directory using CMake helper conventions before configuration.

See the [Reference manual](../reference.md#modules-formatting-linting--buck2-bxl-tools) for all flags.

## Module validation

With `cmk` installed, validate module layout, visibility, partition re-exports, and cross-target provider edges across configured targets:

```sh
cmk modules check
cmk modules check //app:app -m release --strict-names
cmk modules check //app:app //math:math -m debug -m asan --advisory --json
```

In a Buck2 workspace, omitting labels discovers all targets providing `ModuleCompilationInfo` under `//...` (pass explicit labels or a subtree pattern like `//net/...` to limit analysis in large workspaces). In a mixed workspace with `cmk.yaml`, pass a label or `-m` to select Buck2; passing a directory runs CMake layout checks instead.

`cmk` reads `ModuleCompilationInfo.graph` through BXL (which resolves `select()` and may materialize generated sources, without running module scans or compilation) and applies its [built-in static module checker](../cmake/cxx-modules.md#diagnostic-codes):

- Diagnoses `duplicate-module`, `duplicate-provider`, `missing-provider`, `hidden-provider`, `interface-imports-impl-partition`, `unexported-interface-partition`, and (with `--strict-names`) `module-name-mismatch`.
- Recognizes `std` and `std.compat` as implicit standard modules.
- With `--advisory`, reports `review-module-edge`, `review-public-module`, and `review-forwarded-edge` without changing the exit code. Verify header, link, and [re-exported function](linking.md#linking-re-exported-modules) uses before narrowing visibility.
- Reads source text before preprocessing, so conditional `#if` imports are treated conservatively; build each relevant configuration to verify active conditional imports.

## Explain a rebuild

Run `cmk impact //app:app` (with the relevant `-m` modifiers) to print the configured module graph as JSON:

- Look up a module in `importers` to find its direct target and source-file consumers.
- Inspect `units` for each unit's BMI decision (`reason`), direct `imports`, and `indirect` modules Clang must load.

These edges show *possible* impact; an unchanged intermediate BMI can stop recompilation. To inspect what actually ran across two builds of the same target and configuration, capture their Build IDs in `before` and `after`:

```sh
./buck2 log what-ran --trace-id "$after" --skip-cache-hits
./buck2 log diff action-divergence --trace-id1 "$before" --trace-id2 "$after"
```

Compare compiler arguments and configuration labels first. A different `-fmodule-file` artifact indicates a changed BMI input; trace the first changed scan or compile back to the source or header diff. `action-divergence` reports different outputs for a shared action. Without both build logs, report potential consumers from `cmk impact` separately from observed executions.
