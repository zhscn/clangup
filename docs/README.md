# Documentation

This repository provides two command-line tools — **`clangup`** (versioned C/C++ toolchains and host build tools) and **`cmk`** (CMake project runner and Buck2 C++ module tooling) — along with prebuilt toolchain pipelines and IDE integration.

Use this index to find the right guide for your workflow.

---

## 1. Toolchains & host build tools

| Guide | What it covers |
| --- | --- |
| [Managing toolchains (`clangup`)](toolchains.md) | `default`, `libcxx`, and `gcc` channels; host OS/glibc/CPU ISA requirements; Clang package revisions and BMI caches; `clangup tool` (`cmake`, `ninja`, `cmk`); offline archive imports; handling deleted upstream releases; `clangup doctor`. |

## 2. CMake projects with `cmk`

| Guide | What it covers |
| --- | --- |
| [Daily CMake workflow](cmake/workflow.md) | Scaffolding with `cmk new`/`init`, adopting existing or foreign CMake trees, presets vs. multi-config sanitizers, automatic reconfiguration, `build`/`run`/`test`/`install`/`tu`, `fmt`/`lint`, `ccache`, `env`/`shell`, `cmk.user.yaml`, and IDE setup. |
| [C++20 and C++23 modules](cmake/cxx-modules.md) | `import std;` with CMake 4.5+, skipping unused partition BMIs with `4.5.2-clangup.1`, directory-based targets via `CmkModules.cmake`, static layout & dependency graph checks (`cmk modules check`), `cmk prepare`, and exporting modular libraries. |
| [External dependency store & recipes](cmake/dependencies.md) | Choosing between `FetchContent` and `cmk` recipes, content-addressed caching, patches, `.cmk-exports`, `pkg-config`, prerequisite ordering (`needs`), `cmk dev` local checkout overlays, and `cmk clean`. |
| [In-tree Rust crates](cmake/rust.md) | Cargo workspace aggregation, bidirectional CXX calls from modules, generated headers, cross-language ThinLTO and static archive extraction. |

## 3. Buck2 C++ module projects (`rules_cppm`)

`cmk new <name> --buck2` scaffolds a standalone Buck2 workspace combining [project presets and toolchains](../templates/README.md) with a pinned [`rules_cppm`](https://github.com/zhscn/rules_cppm) release.

| Guide | What it covers |
| --- | --- |
| [Buck2 overview & quickstart](buck2/README.md) | Starting a Clang or GCC 16 project, target layout (`cxx_module` / `cxx_module_binary`), and trying the bundled zlib CRC-32 example. |
| [Workspace setup](buck2/workspace.md) | Launcher and cell layout, local LLVM and `clangup` setup, Buck2-managed LLVM archives, adding rules to existing workspaces, Python bootstrap, toolchain diagnostics, rule cell updates, and local build caching. |
| [Modules and targets](buck2/modules.md) | Target rules, `deps` vs. `exported_deps` vs. `export import`, BMI generation rules, module tests and test-only macros, private & optional public headers, generated units, and experimental non-cascading builds. |
| [Build configurations](buck2/configuration.md) | Compilation modes (`dbg`/`opt`/`fastbuild`), `debug`/`release` presets, sanitizer/hardening/LTO/RTTI/exception modifiers, `llvm_runtime` vs. `system_runtime`, project defaults, and inspecting compiler arguments. |
| [External dependencies](buck2/dependencies.md) | Loading `rules_cppm` Git cells, sharing transitive dependencies and `[cell_aliases]`, `http_archive`, `git_fetch`, `extract_archive`, `genrule` patches, system libraries, and prebuilt SDKs. |
| [Linking and deployment](buck2/linking.md) | Static/PIC/shared link styles, local cache upload policies, linking re-exported modules, Linux `RUNPATH` and `runtime_dependency_handling`, staging SDK deliveries, ABI compatibility, and GNU BFD nuances. |
| [Debug information and coverage](buck2/instrumentation.md) | Clang Split DWARF (`[dwp]`), Clang source-based coverage (`llvm-profdata` / `llvm-cov`), and GCC `gcov` (`[gcno]`). |
| [Developer tools & `cmk` BXL checks](buck2/tools.md) | Single-TU builds, compilation databases, Clang semantic checks (`cmk check --syntax`), `cmk fmt`/`lint`/`check`/`prepare`/`impact`/`modules check` via embedded BXL, mixed CMake+Buck2 workspace selection, and explaining rebuilds. |
| [Interoperability and extensions](buck2/extensions.md) | Prelude interoperability, [advanced Rust linking](buck2/extensions.md#advanced-rust-linking), Rust and C++ entry points, Starlark module wrappers and the GCC 16 backend (`--gcc`). |
| [Developing the Buck2 template](buck2/development.md) | Architecture boundaries, repository entry points, running the integration suite (`buck2/tests/ci.py`), compiler compatibility probes, and planning benchmarks. |

## 4. Reference & release policy

| Document | What it covers |
| --- | --- |
| [Reference manual](reference.md) | Complete specification of `cmk.yaml`, `cmk.user.yaml`, `cmk.lock`, and `cmk.dev.yaml`; CMake injection & staleness rules; dependency recipe contract; complete `cmk` & `clangup` CLI reference; JSON schemas; environment variables and filesystem layout. |
| [Release policy](releases.md) | 1.x stability guarantees, installing prereleases, verifying `SHA256SUMS` and GitHub build attestations, and the release publishing pipeline. |

## 5. Internals, design notes & maintainer guides

| Document | What it covers |
| --- | --- |
| [Linux libc++ module manifest](internals/linux-libcxx-module-manifest.md) | Why Clang 23's `-print-library-module-manifest-path` can disagree with LLD on static libc++, how `clangup`'s patch fixes it, and how to reproduce and maintain it across LLVM upgrades. |
| [Build configurations across C++ dependencies](internals/cxx-build-configurations.md) | Design analysis comparing multi-configuration dependency graphs across Bazel, Cargo, CMake 4.5, `cmk`, and Buck2, including `std` BMI selection and Debug inline tests. |
| [A query model for C++ module builds](internals/module-build-queries.md) | Compares an [independent package tool](internals/module-build-queries.md#an-independent-package-tool), an [integrated C++ planner](internals/module-build-queries.md#what-a-dedicated-c-planner-buys) and [direct queries on DICE](internals/module-build-queries.md#a-directly-queryable-module-planner-on-dice). Includes the [archive cell experiment](internals/module-build-queries.md#http-archive-cell-experiment) and a [BXL example](internals/module-build-queries.md#selecting-a-target-after-reading-an-artifact-in-bxl). |
| [Building toolchain channels](../channels/README.md) | Release inputs (`channels/releases.json`), multi-target channel CI workflows, deleting superseded releases, and package assembly. |
| [Building Clang channels](../channels/llvm/README.md) | `default` and `libcxx` driver defaults, Clang 23.1.8 C++ module patches, IR PGO, ThinLTO, and Linux x86-64 BOLT optimization. |
| [Building GCC](../channels/gcc/README.md) | GCC 16.2 profiled bootstrap on Linux and Apple Silicon, local builds, and build checkpoints. |
| [Building managed tools](../tools/README.md) | Building and publishing patched CMake (`4.5.2-clangup.1`) and Ninja (`1.13.2`) releases to R2. |
| [Docker builder image](../docker/clangup-builder/README.md) | EL7 (`linux/amd64`) and EL8 (`linux/arm64`) base build environment image. |
| [Docker bootstrap seed image](../docker/clangup-seed/README.md) | Bootstrap GCC and Clang seed image (`version.env`) used to build all Linux channels from an empty bucket. |
| [Project templates](../templates/README.md) | CMake and Buck2 layouts, local testing, R2 publication and the configurable index cache. |
