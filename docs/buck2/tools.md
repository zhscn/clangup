# Developer tools

Run commands from the root of the [starter project](README.md#start-a-project).
Use the target and modifiers of the build you are investigating. A library
requested directly can have a different configuration from the same
library reached through an application.

* To work on one file, [find its owner](#find-the-target) and
  [prepare editor inputs](#prepare-one-file-for-an-editor).
* To enforce project conventions, [run source checks](#optional-developer-tools)
  or [validate module declarations](#module-validation).
* To investigate an unexpected rebuild, compare the [impact report and action logs](#explain-a-rebuild).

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
and path, or `--show-full-simple-output` to get the absolute path alone.

| Task | Starter command |
| --- | --- |
| Check the selected tools and runtime | `./buck2 run toolchains//:doctor` |
| Inspect imports and BMI decisions for one target | `./buck2 build '//math:math[plan]' --show-output` |
| Compile an object and its prerequisites | `./buck2 build '//app:app[object][main.cc]' --show-output` |
| Build a binary module interface | `./buck2 build '//math:math[bmi][math.cppm]' --show-output` |
| Materialize editor inputs for one file | `cmk prepare //app:app main.cc` |
| List compile commands for one target | `./buck2 build '//app:app[compilation-database]' -m release --show-output` |

Use the package-relative source path from the plan, including any subdirectories
or generated file name. For example, a target containing `src/api.cppm` exposes
`//lib:net[object][src/api.cppm]` and `//lib:net[bmi][src/api.cppm]`.
These selectors reuse the configured compilation and its imported BMIs. Discovery
can scan other units. Unrelated objects and final links stay out of the request.
The BMI selector reports an error for an object-only source. Prelude's
`[objects]` exposes the same object by its output path, for example
`//lib:net[objects][units/src/api.cppm.o]`.

## Prepare one file for an editor

Install [cmk](#optional-developer-tools) and set `LLVM_PREFIX` to the installation selected by `toolchains//:doctor`.

```sh
db=$(cmk prepare //app:app main.cc)
"$LLVM_PREFIX/bin/clang-tidy" -p "$(dirname "$db")" app/main.cc
```

The selected target and modifiers determine the command even for shared or
generated sources. Buck2 materializes the inputs to that command, including
imported BMIs. To run just a syntax check, execute its `arguments` in the
recorded directory with `-c` replaced by `-fsyntax-only`. Use the [recursive
database](#index-a-configured-project) for project indexing.

## Index a configured project

The `[compilation-database]` and `[full-compilation-database]` subtargets
list commands for the selected target. Module targets have no separate
header commands, so both selectors return the same file. Run these
commands relative to the workspace root.

For a whole application, ask Prelude to traverse the configured dependencies.
The resulting database includes ordinary C++ targets, generated sources
and module units. Prelude prints its path. Keep the referenced response
files and BMIs in place while using the database.

```sh
db=$(./buck2 bxl prelude//cxx/tools/compilation_database.bxl:generate -m release -- \
  --targets root//app:app --recursive true)
clangd --compile-commands-dir="$(dirname "$db")"
```

Replace `root` with the project's cell name. Use `--include-headers false`
after `--` to omit separate header entries. Buck2 prepares imported BMIs
even on a cold build. The application executable can stay unlinked.

## Optional developer tools

[cmk](https://github.com/zhscn/clangup/blob/main/docs/workflow.md#check-buck2-targets)
provides an external CLI for checks, fixes and editor queries in a trusted
workspace. It supplies its own BXL through a local Git bundle. Project
builds only require the rule cell and registered toolchains. Check
`cmk check --help` for support in the installed version.

```sh
cmk fmt --diff //app:app //math:math
cmk lint --deps -m release //app:app
cmk check --json //...
cmk prepare app/main.cc
cmk prepare //app:app main.cc -m release
cmk impact //app:app
```

In a [mixed workspace](../workflow.md#select-a-workspace-for-developer-tools), add `--buck2` to prepare a source by path.
Pass labels for read-only checks. Add `--fix` to fmt or lint to edit selected
files and recheck. `--deps` expands selection to configured target dependencies,
which can include vendored code. Use `cmk check` for both checks in CI.
Buck2 reuses cached actions across these commands. Lint requires Clang and
a matching clang-tidy. When a local clang-format or clang-tidy changes
in place, clean the cache
with `./buck2 clean` before trusting cached reports. Versioned installation
directories let Buck2 distinguish tools by their paths.

The starter puts `.clang-format` and `.clang-tidy` at the workspace root.
Clang searches upward from each source file. Use `.clang-format-ignore`
to exclude files from formatting. Set `Checks` explicitly in `.clang-tidy`
to enable the project's checks. Nested files can inherit parent settings
with `BasedOnStyle: InheritParentConfig` for formatting and
`InheritParentConfig: true` for linting. cmk tracks configuration changes
even in directories without a BUCK file.

The [single-unit outputs](#build-a-single-translation-unit)
and compilation database are directly accessible through
Buck2.

## Module validation

With cmk installed, check a target and its module dependencies in one step.

```sh
cmk modules check //app:app -m release --strict-names
cmk modules check //app:app //math:math -m debug -m asan --advisory --json
```

cmk queries the configured source graph through BXL and runs its
[built-in module checker](../cxx-modules.md#buck2-module-checks).
Run `cmk modules check` in a Buck2 workspace to
discover module libraries and binaries under `//...`. In workspaces
that also have `cmk.yaml`, supply a label to select Buck2. A directory
argument selects CMake layout checks. Use explicit targets to limit
which packages and source generators Buck2 evaluates.

Buck2 materializes the selected source files, including generated units.
The checker can run before scanning or compiling the modules. It uses
direct and forwarded dependency edges to resolve imports.
The checker recognizes the standard modules and diagnoses duplicate,
missing and hidden providers in project sources. Clang scanning also
checks the presence of explicit standard library targets. Add `--advisory`
for findings about unused edges, forwarded dependencies and public modules
that selected consumers never import by name. These suggestions leave the
exit code unchanged. Check header, link and downstream uses before reducing
visibility. In particular, consumers can [call a re-exported function](linking.md#linking-re-exported-modules)
without directly importing its module.

The checker follows `export import` through interface partitions and
flags interfaces that import implementation partitions. It skips
preprocessor directives, so use the actual build to resolve conditional
imports. Rerun the check after changing sources or configuration.

## Explain a rebuild

Run `cmk impact //app:app` to print the configured module graph as JSON. Look up a
module in `importers` for its direct target and file pairs. The corresponding
`units` entry records the BMI decision in `reason`, the direct `imports` and
the additional `indirect` modules Clang must load. These edges describe possible
impact. An unchanged intermediate BMI can stop propagation.

Save the Build IDs of two invocations of the same target and configuration
in the shell variables `before` and `after`. Inspect the actual actions.

```sh
./buck2 log what-ran --trace-id "$after" --skip-cache-hits
./buck2 log diff action-divergence --trace-id1 "$before" --trace-id2 "$after"
```

Compare compiler arguments and configuration labels first. A different
`-fmodule-file` artifact indicates a changed BMI input. Match the first
changed scan or compile to the source diff and its included headers.
Divergence reports different outputs for a shared action. A cache miss
alone cannot identify the changed input. Without both logs, report the
possible consumers from the graph separately from observed executions.
