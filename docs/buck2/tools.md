# Developer tools

Run commands from the root of the [starter project](README.md#start-a-project).
Use the target and modifiers of the build you are investigating — a library
requested directly can have a different configuration from the same library
reached through an application.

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
| Check the selected tools and runtime | `./buck2 run toolchains//:doctor` |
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
command even for shared or generated sources. To run a syntax-only check,
execute its `arguments` in the recorded directory with `-c` replaced by
`-fsyntax-only`. Use the [recursive database](#index-a-configured-project)
for whole-project indexing.

## Index a configured project

The `[compilation-database]` and `[full-compilation-database]` subtargets
list commands for one target (module targets have no separate header commands,
so both return the same file). Run these commands relative to the workspace root.

For a whole application, ask Prelude to traverse its configured dependencies.
The resulting database includes ordinary C++ targets, generated sources, and
module units. Keep the referenced response files and BMIs in place while using
the database:

```sh
db=$(./buck2 bxl prelude//cxx/tools/compilation_database.bxl:generate -m release -- \
  --targets root//app:app --recursive true)
clangd --compile-commands-dir="$(dirname "$db")"
```

Replace `root` with the project's cell name. Pass `--include-headers false`
after `--` to omit separate header entries. Buck2 prepares imported BMIs
even on a cold build without linking the application executable.

## Optional developer tools

Project builds require only Buck2, the local `buck/rules_cppm/` cell, and
registered toolchains. Installing `cmk` adds cached formatting, linting,
module validation, single-TU editor preparation, and impact queries in a
trusted workspace — without needing `cmk.yaml`:

```sh
cmk fmt --diff //app:app //math:math
cmk lint //app:app --deps -m release
cmk check //... --json
cmk prepare --buck2 app/main.cc
cmk prepare //app:app main.cc -m release
cmk impact //app:app
```

### How `cmk` Buck2 checks work

- **Providers required**: The embedded BXL queries Prelude's `CxxCompilationDbInfo` and `rules_cppm`'s `ModuleCompilationInfo` (with typed source nodes and `ModuleCommands`). Lint also requires Clang with `headers_dep_files` and `ModuleTools.dep_processor`.
- **Combined CI check (`cmk check`)**: Runs both formatting and lint across named module targets and ordinary Prelude C++ targets in one invocation. Buck2 executes one formatting action per handwritten source/header and one lint action per Clang translation unit, using the exact compile command, generated headers, and imported BMIs. Exit code `0` means clean, `1` means findings (including warnings), and `2` means a check could not run. `--json` emits `targets` and `diagnostics`.
- **Read-only by default & safe `--fix`**: With Buck2 labels, both `cmk fmt` and `cmk lint` are read-only by default. Pass `--fix` to `fmt` or `lint` to apply verified edits to selected local sources and automatically recheck afterward. (With ordinary file paths instead of labels, `cmk fmt` retains its [CMake behavior](../cmake/workflow.md#cmk-fmt-and-cmk-lint) and formats in place.)
  - `--fix` refuses generated files (`buck-out/`), Git external cells, symlinks, and files outside the selected targets.
  - `cmk lint --fix` refuses to apply fixes if any diagnostic is a compiler error, skips cross-file fixes touching unselected files, and verifies file SHA-256 digests before atomic replacement.
  - Use `--deps` with care alongside `--fix` because it expands selection to configured target dependencies (which may include local vendored code).
- **Clang config tracking**: Place `.clang-format` (or `_clang-format`), `.clang-format-ignore`, and `.clang-tidy` at the workspace root or in subdirectories (nested files can use `BasedOnStyle: InheritParentConfig` or `InheritParentConfig: true`). Set `Checks` explicitly in `.clang-tidy`. `cmk` queries source directories via BXL and fingerprints matching config files across those directories and their ancestors into the `CMK_CLANG_CONFIG` action key, so adding, editing, or deleting a config file invalidates affected checks even in directories without a `BUCK` file.
- **Executable & embedded BXL cell**: `cmk` resolves Buck2 via `BUCK2`, `<root>/buck2`, or `buck2` on `PATH` (in that order). It packages its embedded BXL scripts into a local Git bundle under `<UserCacheDir>/cmk/bxl/` and attaches it for the invocation as the `cmk_bxl` cell at `.cmk_bxl` (reserve both names for `cmk`). When a local `clang-format` or `clang-tidy` binary changes in place without changing its path, run `./buck2 clean` before trusting cached check reports.

### Mixed CMake and Buck2 workspaces

When the backend is ambiguous, `cmk` walks upward to the nearest `.buckconfig`, `cmk.yaml`, or `CMakeCache.txt`. CMake takes precedence on a tie.

- Select Buck2 with target labels (`//app:app`, `//...`), `-m <modifier>`, `--deps`, or `cmk prepare --buck2 <file>`.
- For `cmk lint`, a file path alone leaves backend selection to workspace discovery. If Buck2 wins, supply a target label or use `-b`, `-p`, or `-c` to select a CMake build tree.
- `cmk fmt <path>` formats files in place by default. `cmk modules check <dir>` checks the directory using CMake helper conventions before configuration.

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
- Recognizes `std` and `std.compat` automatically (Clang scanning still checks that the explicit `rules_cppm//:std` / `std.compat` targets are declared).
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
