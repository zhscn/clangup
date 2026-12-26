---
name: cmk
description: Configure, build, test, format, and lint CMake projects with cmk. Use for cmk.yaml projects, CmkModules.cmake targets and module checks, Rust/C++ interop with Cargo, CXX, explicit cmk requests, or changes to cmk itself.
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
Use `CMK_TEMPLATE_DIR` for a trusted local template tree.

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
  paths. Check `CC` and `CXX` before overriding compiler flags.

## Clang settings

For CMake, look for `.clang-format` (or `_clang-format`) and
`.clang-tidy` starting in the source directory and walking up. Check
`.clang-format-ignore` before investigating skipped files. For nested
styles, use `BasedOnStyle: InheritParentConfig` or `InheritParentConfig: true`
in clang-format and clang-tidy respectively. Set `Checks`, `WarningsAsErrors`,
`HeaderFilterRegex` and `ExtraArgs` in `.clang-tidy`. Use `lint.ignore` in
`cmk.yaml` to narrow Git or directory selections for linting.

For CMake projects in Git, `cmk fmt --all` and `cmk lint --all` select tracked
files. Check a new module project before staging with `cmk fmt --check src app tests`
and `cmk lint src app tests`. Outside Git, `--all` walks the workspace.

## C++ modules

For a new module project, use `cmk new myapp --modules -y` (CMake 3.30+).
From `myapp/`, run `cmk run myapp`, `cmk test` and `cmk test -c Release`.
The static library owns `src/`. Its application and public API test are
ordinary consumers. Keep `tests/greet_test.cc` active in every configuration.

The CMake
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
- For LLVM standard modules, set `toolchain.default` to
  `{compiler: clang, runtime: libcxx}`. Use `cmk config --fresh` after
  switching libraries. Rebuild BMIs and precompiled headers after changing
  any component revision, even when the LLVM version stays the same.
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
the `clangup` executable is not required on `PATH`. For manual component discovery,
use `clangup list --remote [component]`.

Use `cmk new app --toolchain clang --runtime libcxx` to generate a managed
LLVM configuration. For Linux cross builds, set `target`, `runtime: libcxx`
and the matching `sysroot` in the host's compiler mapping. For x86-64, use
`el7` for glibc 2.17 or `el8` for glibc 2.28. ARM64 uses `el8` for glibc.
Use `musl` on either architecture for musl.
Read `sdk.abi` from the sysroot manifest for libc, UAPI, CPU and loader
requirements. The sysroot version identifies the snapshot. Check the linked
Linux ELF with `clangup audit --target "$target" --sysroot "$selector" ./app`.
Use `--rootfs` to include deployed shared libraries and `--diff` to compare
with a previous binary.

Linux Clang with libc++ defaults to `linkage: static`. Native GCC uses its
bundled libstdc++ and libgcc and defaults to `shared`. Select static GCC
libraries with `cmk new app --toolchain gcc --linkage static` or set
`toolchain.linux` to `{compiler: gcc, linkage: static}`.

Use `clangup config` for JSON with real compiler paths and separate compile
and link argument arrays. For standalone CMake projects and recipes,
`cmk toolchain clang --runtime libcxx` or `cmk toolchain gcc --linkage static`
prints a directory with `bin/` and `toolchain.cmake`. A managed recipe inherits
configured `CC` and `CXX`. Pass `-DCMAKE_TOOLCHAIN_FILE="$CMK_TOOLCHAIN_FILE"`
when available for CMake target detection and package search.

A release marked deleted upstream can still work from a local installation.
Check the [toolchain guide](https://github.com/zhscn/clangup/blob/main/docs/toolchains.md) before
changing pins. `cmk update` respects exact versions in `cmk.yaml`.
`cmk update toolchain` upgrades the compiler, runtime and sysroot together.
It rewrites exact selectors in the active host entry and updates `cmk.lock`.
Changing the target triple retains the host compiler pin and resolves target
components again. Investigate digest mismatches before refreshing pins.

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
- **Verify.** Inspect the final link inputs. Expect one aggregate Rust archive
  with cmk. Run the same CLI and
  RPC tests for each supported entry point and configuration. Cover errors,
  cancellation, bounded streaming and shutdown with work in flight.

## Developing cmk

Maintain CMake starters under `templates/`. Set `CMK_TEMPLATE_DIR="$PWD/templates"`
at the repository root to try local changes with `cmk new`. The main branch
publishes templates independently of CLI releases.

Run development commands from the root of the clangup repository. The
implementation lives in `internal/cmk` and the entry point in `cmd/cmk`.
Module parsing and graph checks live in `internal/cmk/cxxmodules`. CMake
source selection lives in `modules_cmake.go`.
Format edited Go files with `gofmt` and verify Go changes with
`go test ./...`. To exercise changed behavior against another project, build
a temporary binary from `./cmd/cmk`; the installed binary may be older.
Toolchain integration uses `internal/clangup` to resolve component identities
and driver arguments. Keep generated files and recipe driver adapters in
`internal/cmk/adapter.go`.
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
