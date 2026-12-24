# Developing the Buck2 template

Edit the [shared workspace](../../templates/buck2/common/) and the selected
[Clang](../../templates/buck2/clang/) or [GCC](../../templates/buck2/gcc/) preset
directly. The Python suite reads the checkout. Set
`CMK_TEMPLATE_DIR="$PWD/templates"` at the repository root when trying local
edits with `cmk new`. See [template distribution](../../templates/README.md#distribution)
for publication and caching.
The integration suite combines these files with the `rules/` directory
of a separate rules_cppm checkout. Use an absolute path to that checkout
in `CMK_RULES_CPPM`. CI resolves the latest stable `vMAJOR.MINOR.PATCH`
tag once per run and checks out that commit for both compiler jobs. The [architecture guide](https://github.com/zhscn/rules_cppm/blob/main/docs/architecture.md) describes
the boundary between project policy and the module graph.

## Decide where a change belongs

Would the project still need this feature if it used only headers and
ordinary C++ sources? If so, look first at Prelude and the consuming
project. Prelude archives the module objects and runs tests.
The project selects [test-only compile flags](modules.md#compile-test-only-code)
and builds a separate executable for tests that import modules.

Keep reusable project defaults in the cmk template. A generated workspace
owns those files and can update its rule cell independently. Keep compiler
distribution in clangup and developer commands in cmk. For example,
`cmk prepare` queries the configured graph for editor inputs. The rule
cell supplies the compilation commands and the artifacts needed to load
imported BMIs.

Change rules_cppm when the compiler's import graph determines which actions
to run, which module names a target may import or which BMIs it must read.
Test that change both in the standalone rule consumer and in the template
suite below.

## Find the implementation

| Area | Entry points |
| --- | --- |
| Project creation and public API | [Starter](../../internal/cmk/project/create.go), [target definitions](https://github.com/zhscn/rules_cppm/blob/main/rules/defs.bzl) |
| Compile requirements and published outputs | [outputs](https://github.com/zhscn/rules_cppm/blob/main/rules/outputs.bzl), [providers](https://github.com/zhscn/rules_cppm/blob/main/rules/providers.bzl), [Prelude interop](https://github.com/zhscn/rules_cppm/blob/main/rules/native.bzl) |
| Configuration and compiler arguments | [Aliases](../../templates/buck2/common/buck/config/defs.bzl), [toolchain](../../templates/buck2/clang/buck/toolchains/defs.bzl), [module tools](https://github.com/zhscn/rules_cppm/blob/main/rules/toolchain.bzl) |
| Modules and links | [Scanning and compilation](https://github.com/zhscn/rules_cppm/blob/main/rules/compile.bzl), [graph](https://github.com/zhscn/rules_cppm/blob/main/rules/graph.bzl), [planning](https://github.com/zhscn/rules_cppm/blob/main/rules/modules.bzl), [standard modules](https://github.com/zhscn/rules_cppm/blob/main/rules/stdlib.bzl) |
| Module tests | [Test helper](../../templates/buck2/common/buck/testing/defs.bzl), [mtest sources](../../templates/common/vendor/mtest/), [test targets](../../templates/buck2/common/math/BUCK), [partition cases](../../templates/buck2/common/math/square.cc) and [public API test](../../templates/buck2/common/math/test.cc) |
| Dependencies | [Prelude source examples and prebuilt SDKs](dependencies.md) |
| GCC backend | [Toolchain](../../templates/buck2/gcc/buck/toolchains/defs.bzl), [Mapper](https://github.com/zhscn/rules_cppm/blob/main/rules/artifacts.bzl), [Standard library](https://github.com/zhscn/rules_cppm/blob/main/rules/stdlib.py) |

## Run the test suite

Use the [Linux workflow](../../.github/workflows/cmk-buck2.yml) for the tool versions
and installation layout. In addition to the [workspace tools](workspace.md#set-up-local-tools),
install a stable Rust toolchain, the system libstdc++ and zlib
development packages, Git, tar and GNU patch. Put DotSlash
and `rustc` on `PATH`. Replace `/opt/llvm` below with the installation
that supplies Clang, clang-scan-deps, llvm-dwp,
llvm-dwarfdump, llvm-profdata and llvm-cov. Use the matching gcov for GCC tests.
Both backends use [one mtest source tree](../../templates/common/vendor/mtest/).
The Buck2 [cell targets](../../templates/buck2/common/vendor/mtest/BUCK)
and the [CMake adapter](../../templates/cmake/modules/vendor/mtest/) belong to their respective templates. The Clang
and GCC module test configurations exercise discovery, selection by source
ID and process isolation through `buck2 run`. Integration tests fetch the
pinned GoogleTest archive from GitHub.

```sh
export CMK_RULES_CPPM=/path/to/rules_cppm
export BUCK2="$PWD/templates/buck2/common/buck2"
export LLVM_PREFIX=/opt/llvm
go test -tags integration ./internal/cmk -run 'Test(NewBuckProject|BuckToolsIntegration)'
cd buck2
python3 tests/ci.py
```

[The local CI suite](../../buck2/tests/ci.py) fails on skips. It creates disposable
consumers of the rule cell and uses `BUCK2` and `LLVM_PREFIX` from
the environment. [Integration cases](../../buck2/tests/cases/) are grouped by
feature and use the [workspace fixture](../../buck2/tests/workspace.py). For a
narrower run, pass test names to
[the integration runner](../../buck2/tests/integration.py).

```sh
python3 tests/integration.py Project.test_starter Project.test_project_config
python3 tests/integration.py Project.test_module_test_configuration Project.test_gcc_module_test_configuration
python3 tests/integration.py Project.test_source_cell_starter Project.test_source_cell_diamond
python3 tests/integration.py Project.test_vendor_sources Project.test_patched_module
python3 tests/integration.py Project.test_prelude_git_fetch Project.test_local_archive
python3 tests/integration.py Project.test_module_link_modes Project.test_pic_unrelated_shared_dep
python3 tests/integration.py Project.test_reexported_module_link Project.test_shared_module_consumer
python3 tests/integration.py Project.test_module_test_configuration Project.test_starter_coverage Project.test_optional_public_header
python3 tests/integration.py Project.test_prelude_toolchain Project.test_toolchain_prefix Project.test_toolchain_distribution
python3 tests/integration.py Project.test_split_dwarf Project.test_clang_coverage
RULES_CPPM_GCC=1 python3 tests/integration.py Project.test_gcc_coverage
python3 tests/integration.py Project.test_independent_toolchain Project.test_prelude_module_api
python3 tests/integration.py Project.test_module_cache_upload Project.test_standard_bmi_outputs
python3 tests/integration.py Project.test_clang_import_diagnostic Project.test_header_flags_stay_local
```

To exercise the [remote preset](workspace.md#remote-execution-and-shared-caching),
put a freshly built `cmk` and NativeLink 1.10.3 on `PATH`. From `buck2/`
run `python3 tests/remote.py` with the same environment. The test starts
a temporary worker and cache on loopback, checks the executor for each
build stage, then builds in a second workspace to verify cache reuse.
It also checks editor inputs, local developer tools and the test runner
on both executors. Use an isolated machine or a trusted environment
because the temporary service accepts commands from local clients.

The source cell tests use temporary local Git repositories.
`test_independent_toolchain` imports a library into a workspace with its
own platforms and Clang flags. It checks the consumer's configuration
on both sides of the import and the test runner's availability.
The diamond test pins a different revision of the shared dependency in the consuming
workspace, verifies both importers use one BMI and checks the final link.
It also exercises a cell alias and a conflicting second provider.

Run the [GCC tests](extensions.md#gcc-backend) separately with GCC 16
and libstdc++ module sources.

## Compiler compatibility probes

From the rules_cppm checkout, run `python3 tests/compat/probe.py --clang /usr/bin/clang++` for the CI smoke
test. For the full comparison use a Clang installation with libc++ modules,
GCC 16 with libstdc++ module sources, CMake 4.5 and Ninja on Linux x86-64.

```sh
python3 tests/compat/probe.py --extended \
  --clang "$LLVM_PREFIX/bin/clang++" --gcc /usr/bin/g++ > matrix.jsonl
```

Each compiler runs in isolated directories. Matching baseline configurations
must succeed. Cross-configuration outcomes are observations, including
rejected imports, unavailable features and layout disagreements. Compare
the application and peer module maps to see whether CMake shared a BMI.
The enum probe compares the archive with the consumer. The string probe
compares a textual libstdc++ header with a default standard module by
passing only an integer across the boundary. Use the integration suite for
Buck visibility, diamonds and link strategies.

## Compare configured variants

Use `Project.test_module_link_modes` to check static, PIC and shared
links of one module diamond. `Project.test_pic_unrelated_shared_dep`
changes the public flags of a sibling library and checks the original
application's compilation database and the actions Buck2 reran.

Use `Project.test_modifiers` to compare standard BMI paths and Clang
arguments for hardening, ASan and ThinLTO. With `RULES_CPPM_GCC=1`,
`Project.test_gcc_standard_module_variants` selects both libstdc++ ABIs
in a single build and checks the string layout observed by each program.
The test uses the RTTI modifier to select the ABI flag in its own toolchain.

## Measure planning cost

From `buck2`, run `python3 tests/graph_workload.py --size 31` on Linux with the same
environment as the integration suite. Use 3n+1 modules for complete diamonds.
Each graph gets an isolated daemon. The plan time includes startup, analysis,
scanning and dynamic planning. The following build measures the remaining
compilations and link. Peak memory is the cumulative daemon high water mark
from procfs. The edit changes the first module's function body.

A chain of n modules carries n(n−1)/2 prior module references in compiler
commands, while each fan-out leaf needs just one. Each target publishes
its own commands through `CxxCompilationDbInfo`. Prelude traverses the
configured graph when an editor requests a recursive database. The
external cmk tools query that provider and `ModuleCompilationInfo`.
A compilation database entry can reference BMIs through a response file.
Tracking the text of that file alone misses changes to a BMI at the same
path. The lint rule resolves `ModuleCommands` from the configured target's
dynamic value to keep the command's artifact dependencies and header tags.
The same commands feed both `cmk prepare` for one translation unit and
`cmk compdb` for the configured graph. `--source-only` uses
`ModuleCompilationInfo.source_command` before the scan. With v0.6.0, the
adapter takes the static arguments from the module's Prelude entry.
The local export action reuses the rule cell's `stdlib.py` to resolve
standard module sources for each configured driver. Ordinary C++
commands come from Prelude. The module graph carries typed source artifacts,
direct and exported dependencies, and a plan artifact per target. The
source checker requests only the sources. The impact query requests plans,
which require scanning. The consuming tool owns both output formats.

For checks that produce a Make depfile, invoke `ModuleTools.dep_processor`
with `validate <raw> <output>` and supply Buck2 action metadata through
`CPP_INPUTS`. This uses the compiler's input validation and keeps the
processor's internal files private.

From `buck2`, run `python3 tests/graph_workload.py --size 100 --profile` separately
to measure the application target's analysis allocations.
