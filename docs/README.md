# Documentation

This repository provides two command-line tools — **`clangup`** (versioned C/C++ toolchains and host build tools) and **`cmk`** (CMake project runner and developer tools) — along with prebuilt toolchain pipelines and IDE integration.

Use this index to find the right guide for your workflow.

---

## 1. Toolchains & host build tools

| Guide | What it covers |
| --- | --- |
| [Managing toolchains (`clangup`)](toolchains.md) | `clang`, `libcxx`, and `gcc` components; host OS/glibc/CPU ISA requirements; Clang package revisions and BMI caches; `clangup tool` (`cmake`, `ninja`, `cmk`); offline reuse of installed releases; handling deleted upstream releases; `clangup doctor`. |

## 2. CMake projects with `cmk`

| Guide | What it covers |
| --- | --- |
| [Daily CMake workflow](cmake/workflow.md) | Scaffolding with `cmk new`/`init`, adopting existing or foreign CMake trees, presets vs. multi-config sanitizers, automatic reconfiguration, `build`/`run`/`test`/`install`/`tu`, `fmt`/`lint`, `ccache`, `env`/`shell`, `cmk.user.yaml`, and IDE setup. |
| [C++20 and C++23 modules](cmake/cxx-modules.md) | `import std;` with CMake 4.5+, skipping unused partition BMIs with `4.5.2-clangup.1`, directory-based targets via `CmkModules.cmake`, static layout & dependency graph checks (`cmk modules check`), `cmk prepare`, and exporting modular libraries. |
| [External dependency store & recipes](cmake/dependencies.md) | Choosing between `FetchContent` and `cmk` recipes, content-addressed caching, patches, `.cmk-exports`, `pkg-config`, prerequisite ordering (`needs`), `cmk dev` local checkout overlays, and `cmk clean`. |
| [In-tree Rust crates](cmake/rust.md) | Cargo workspace aggregation, bidirectional CXX calls from modules, generated headers, cross-language ThinLTO and static archive extraction. |

## 3. Reference & release policy

| Document | What it covers |
| --- | --- |
| [Reference manual](reference.md) | Complete specification of `cmk.yaml`, `cmk.user.yaml`, `cmk.lock`, and `cmk.dev.yaml`; CMake injection & staleness rules; dependency recipe contract; complete `cmk` & `clangup` CLI reference; JSON schemas; environment variables and filesystem layout. |
| [Release policy](releases.md) | 1.x stability guarantees, installing prereleases, verifying `SHA256SUMS` and GitHub build attestations, and the release publishing pipeline. |

## 4. Internals, design notes & maintainer guides

| Document | What it covers |
| --- | --- |
| [Linux libc++ module manifest](internals/linux-libcxx-module-manifest.md) | Why Clang 23's `-print-library-module-manifest-path` can disagree with LLD on static libc++, how `clangup`'s patch fixes it, and how to reproduce and maintain it across LLVM upgrades. |
| [Build configurations across C++ dependencies](internals/cxx-build-configurations.md) | Design analysis comparing multi-configuration dependency graphs across Bazel, Cargo, CMake 4.5, `cmk`, and Buck2, including `std` BMI selection and Debug inline tests. |
| [Building toolchain components](../distribution/README.md) | Release inputs (`distribution/releases.json`), multi-target component CI workflows, deleting superseded releases, and package assembly. |
| [Building Clang components](../distribution/llvm/README.md) | Clang builds and target runtimes, Clang 23.1.8 C++ module patches, IR PGO, ThinLTO, and Linux x86-64 BOLT optimization. |
| [Building GCC](../distribution/gcc/README.md) | GCC 16.2 profiled bootstrap on Linux and Apple Silicon, local builds, and build checkpoints. |
| [Building managed tools](../tools/README.md) | Building and publishing patched CMake (`4.5.2-clangup.1`) and Ninja (`1.13.2`) releases to R2. |
| [Docker builder image](../docker/clangup-builder/README.md) | EL7 (`linux/amd64`) and EL8 (`linux/arm64`) base build environment image. |
| [Docker bootstrap seed image](../docker/clangup-seed/README.md) | Bootstrap GCC and Clang seed image (`version.env`) used to build Linux compilers from an empty bucket. |
| [Project templates](../templates/README.md) | CMake project layouts, local testing, R2 publication and the configurable index cache. |
