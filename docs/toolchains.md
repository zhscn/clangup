# Managing toolchains with clangup

The compiler runs on the build host. Its target determines which headers, startup objects and libraries the resulting program can use. Keep the compiler installed once and create a separate configuration for each target and runtime policy.

| Input | Selection | What it provides |
| --- | --- | --- |
| Host toolchain | `clang` or `gcc` | Compiler, tools and host defaults. GCC includes its native libstdc++ and libgcc. |
| Target runtime | `libcxx` | LLVM libc++, standard module sources and CPU OpenMP. Linux packages also supply libc++abi, libunwind and compiler-rt. |
| Target sysroot | `el7`, `el8` or `musl` | C library, system headers and startup files. Native builds can use the host SDK. |
| Local configuration | `clangup config` | Host compiler paths, target settings and separate compile and link argument lists. |

## Choosing a component

Use `clangup config clang` for host defaults. Linux Clang uses the system libstdc++ and linker. On macOS it uses the Apple SDK. Add `--runtime libcxx` for LLVM libc++ and its `std` and `std.compat` modules. Current libc++ packages require the matching upstream Clang version. Each component has its own package revision.

The Linux Clang package includes the LLVM tools, headers and shared libraries.
Projects that link LLVM components statically or use `find_package(LLVM)`, `find_package(Clang)`
or `find_package(LLD)` need a separate LLVM development installation.

Use `clangup config` to consume the resolved components directly. It ensures each package is installed and writes JSON to standard output. The following example runs separate compile and link actions.

```python
import json
import subprocess

cfg = json.loads(subprocess.check_output(
    ["clangup", "config", "clang", "--runtime", "libcxx"]
))
subprocess.run([cfg["cxx"], *cfg["compile_flags"], "-std=c++20",
                "-c", "main.cc", "-o", "main.o"], check=True)
subprocess.run([cfg["cxx"], *cfg["link_flags"], "main.o", "-o", "app"],
               check=True)
```

Each list applies to one compiler invocation. Keep each string as a separate argument. For C, use `cc` with `c_compile_flags` and `c_link_flags`. The `toolchain`, `runtime` and `sysroot` entries report the selected components and their installation paths. Optional entries appear only when selected.

### Resolve a split SDK

Each component manifest carries its [SDK role and compatibility requirements](../distribution/README.md#sdk-compatibility).
`clangup config` checks the selected runtime against the compiler, linkage
and any explicit sysroot. The installation record preserves these requirements
for local resolution. Packaging revisions can differ when the required
component names and upstream versions match. The host compiler runs on the
build machine even when the runtime and sysroot target another architecture.

## CMake and recipe entry points

Use `cmk toolchain` to prepare a directory for standalone CMake builds and shell recipes. It accepts the same compiler, runtime, sysroot, target and linkage selections and prints the directory path. It can run outside a project.

```sh
prefix=$(cmk toolchain clang --runtime libcxx)
"$prefix/bin/clang++" -print-library-module-manifest-path
cmake -S . -B build -DCMAKE_TOOLCHAIN_FILE="$prefix/toolchain.cmake"
```

For a cmk project, use `cmk new hello --toolchain clang --runtime libcxx` or set the configuration in `cmk.yaml`. cmk resolves the components, records their exact versions and digests in `cmk.lock` and passes the configured compilers to recipes.

### Updating a project toolchain

`cmk.lock` records the host compiler separately from the target runtime and sysroot. Each pin identifies a release by its selector and the SHA-256 digests of its manifest and archive. When you change the target triple, cmk keeps the host compiler pin and resolves the target components again. A linkage change can reuse all three packages.

Regular builds check the installation metadata against the matching pins. If a digest changes for the same release and target, cmk stops before using the component. Check the mirror and package identity before refreshing the lock.

Use `cmk update` to refresh floating selectors while keeping exact versions in `cmk.yaml`. Use `cmk update toolchain` to upgrade all selected components together. The latter updates exact selectors in the active platform entry and the corresponding lock entries after checking the LLVM versions. A shared `default` or OS entry also applies to other hosts that inherit it. Review the resulting configuration and commit both files.

### GCC linkage

GCC uses its bundled native libstdc++ and libgcc. The default `shared` setting keeps the driver defaults. Set `linkage: static` to link libstdc++ and libgcc statically. The C driver receives only `-static-libgcc`. The system C library keeps its normal linkage.

```yaml
version: 1
toolchain:
  linux: {compiler: gcc, linkage: static}
```

```sh
cmk new hello --toolchain gcc --linkage static
prefix=$(cmk toolchain gcc --linkage static)
"$prefix/bin/g++" -std=c++20 main.cc -o app
```

Use one C++ ABI runtime when exchanging exceptions or C++ objects across shared libraries. For GCC, keep the default shared linkage for that use case.

### Host requirements

Linux hosts need glibc 2.17 or later on x86-64 and 2.28 or later on AArch64. Native builds using the system SDK need the corresponding development files. Apple Silicon requires macOS 11 or later for Clang and 14 or later for GCC, plus the Xcode command line tools. The macOS runtime uses static LLVM libc++ with system libc++abi for exception handling and RTTI. Set `SDKROOT=$(xcrun --show-sdk-path)` in the environment for direct driver invocations.

### Linux cross compilation

Clang ships all backends in LLVM’s `LLVM_ALL_TARGETS` on Linux and macOS. Use `clang --print-targets` to list code generators. Linking a hosted application also requires startup objects, libraries and a sysroot for the target. On either Linux host, `clangup config` supports the following combinations. Select the full target triple when changing architecture or libc.

A selector such as `el7@2026.12.1-1` pins a sysroot snapshot and its packaging revision. To choose a deployment baseline, read `sdk.abi` from the target manifest or run `clangup resolve el7@2026.12.1-1 --format json` on x86-64 Linux. Each SDK release records the distribution, C library, Linux userspace headers (UAPI), CPU baseline and dynamic loader separately.

| Target | Sysroot | C library | Linux UAPI | CPU |
| --- | --- | --- | --- | --- |
| `x86_64-unknown-linux-gnu` | `el7` | glibc 2.17 | 3.10.0-1160.el7 | x86-64 |
| `x86_64-unknown-linux-gnu` | `el8` | glibc 2.28 | 4.18.0-348.el8 | x86-64 |
| `aarch64-unknown-linux-gnu` | `el8` | glibc 2.28 | 4.18.0-348.el8 | armv8-a |
| `x86_64-unknown-linux-musl` | `musl` | musl 1.2.5 | 6.12.1 | x86-64 |
| `aarch64-unknown-linux-musl` | `musl` | musl 1.2.5 | 6.12.1 | armv8-a |

For x86-64 GNU targets, choose `el7` when the program must run on glibc
2.17. Choose `el8` for the glibc 2.28 API and EL8 kernel headers. Both
use the same libc++ package built on EL7. Omitting `--sysroot` on a native
build leaves the system headers and C library to the host.

```sh
cmk toolchain clang --runtime libcxx --target x86_64-unknown-linux-gnu --sysroot el8
```

To cross-compile for AArch64, select its EL8 archive with the target triple.

```sh
target=aarch64-unknown-linux-gnu
prefix=$(cmk toolchain clang --runtime libcxx --target "$target" --sysroot el8)
"$prefix/bin/$target-clang++" -std=c++20 main.cc -o app
cmake -S . -B build-arm64 -DCMAKE_TOOLCHAIN_FILE="$prefix/toolchain.cmake"
```

The equivalent `cmk.yaml` selection uses a host key and an explicit target.

```yaml
version: 1
toolchain:
  linux:
    compiler: clang
    target: aarch64-unknown-linux-gnu
    runtime: libcxx
    sysroot: el8
    linkage: static
```

The compiler can see a system call declaration even when an older deployment kernel lacks that call. Check at run time for optional kernel facilities. A UAPI version alone cannot establish the minimum supported kernel.

Linux uses LLD for these configurations. The default `static` linkage embeds the C++ runtime. A glibc build still loads glibc dynamically. A static musl build links the complete program statically. With `--linkage shared`, deploy the matching shared libraries from `runtime/lib/<target>` and arrange the loader search path. A shared musl executable requires the target musl loader. Use one C++ ABI runtime across shared libraries that exchange C++ objects or exceptions.

### Audit Linux artifacts

A successful link tells you which symbols the build machine could resolve. To check the requirements that reach users, inspect the linked ELF executable and shared libraries before shipping them. The audit reads ELF data directly, so an x86-64 machine can also check an ARM64 package.

```sh
target=aarch64-unknown-linux-gnu
clangup audit --target "$target" --sysroot el8@2026.12.1-1 ./app
clangup audit --format json ./app > requirements.json
clangup audit --diff ./previous/app --deny-absolute-rpath ./app
clangup audit --target "$target" --sysroot el8@2026.12.1-1 \
  --rootfs ./image --library-dir /opt/app/lib ./image/opt/app/bin/app
```

The default report shows the machine, interpreter, direct dependencies, RPATH and RUNPATH, declared x86 ISA and the highest required versions of GLIBC, GLIBCXX, CXXABI and GCC. JSON (`clangup.audit/v1`) also lists the provider and imported symbols for each version. A policy violation returns status 1 and preserves the report. Invalid input returns a separate diagnostic.

- `--sysroot` resolves metadata only. It checks the target architecture, interpreter, libc family, glibc version ceiling and declared ISA. An explicit `--target` selects the cross target. To use a locked manifest offline, pass its `sdk.abi` object as `--abi-file file.json` or `--abi-file -` along with the triple.
- `--rootfs` follows the interpreter and recursive dependencies inside a staged deployment tree, including absolute symlinks. It checks that each required version is defined by its provider. Use repeated `--library-dir` paths relative to the target filesystem root. The search uses those paths, each object's RUNPATH or RPATH, then common Linux library directories. Stage the main executable inside the tree for `$ORIGIN` expansion. Supply directories normally selected through `ld.so.cache` explicitly.
- `--diff` compares one current ELF with its predecessor. Raising a version requirement or declared x86 ISA, changing architecture or changing the interpreter fails the check. Added and removed direct dependencies appear as changes. Use `--deny-absolute-rpath` to reject absolute entries in either runtime search path.

Static archives acquire most of their version requirements at final link. Audit a linked consumer, including code paths that pull in the relevant archive members. A host-built static libstdc++ can itself reference newer glibc functions. Pair the C++ runtime with the target SDK. The ELF check covers version requirements and declared dependencies. Test on the target for CPU instructions missing from ELF notes, system calls, plugins loaded with `dlopen` and behavior across shared-library boundaries.

### Build a Linux runtime from source

Use the binary runtime for ordinary builds. MemorySanitizer (MSan) tracks which bytes have been initialized. When an uninstrumented libc++ function writes to a buffer, MSan can miss the write and report a false positive in the caller. Build libc++ and libc++abi with matching instrumentation for these programs.

Each libcxx release includes a target-independent source package. Use `source` as the package selector with `ensure` or `path`. Keep `build-linux.sh`, its `linux/` CMake files, `version` and the `llvm/` tree together when staging the package in a build sandbox. Pass a Linux target triple to the build script and to `clangup config`. To build for x86-64 glibc, install CMake, Ninja and Python, then run the following commands from a writable directory.

```sh
target=x86_64-unknown-linux-gnu
export CLANGUP_PREFIX=$(clangup ensure clang@23.1.8-1)
src=$(clangup ensure libcxx@23.1.8-2 --target source)
root=$(clangup ensure el7@2026.12.1-1 --target "$target")
base=$(clangup ensure libcxx@23.1.8-2 --target "$target")
bash "$src/build-linux.sh" "$target" "$root" "$PWD/msan" "$PWD/build-msan" --msan "$base"
```

The script checks that the compiler, source tree and MSan seed use the same upstream LLVM version. Use a fresh output and build directory for each configuration. Set `CLANGUP_JOBS` to change the default of four Ninja jobs. To build the complete base runtime for a supported glibc or musl target, omit `--msan "$base"`. The MSan step requires glibc. By default it builds static C++ libraries and omits FatLTO. Use `--msan "$base" shared` to build shared libraries as well. It reuses the base compiler-rt and OpenMP, instruments libc++ and libc++abi with origin tracking, and builds libunwind with instrumentation disabled so the sanitizer can print stack traces.

Point the compiler at the resulting prefix for all translation units, including standard library modules. Use the target and generic C++ headers in that order, `-B$prefix/lib/$target` during compilation and linking, and `-L$prefix/lib/$target` and `-resource-dir=$prefix/resource` for linking. See [manifest selection](internals/linux-libcxx-module-manifest.md) for the driver query. Enable `-fsanitize=memory` for compilation and linking, and instrument other libraries that exchange memory with the application.

### OpenMP and instrumentation

With `--runtime libcxx`, Linux builds use the selected target’s compiler-rt even when using system headers. This keeps builtins, sanitizers and profiling libraries consistent with the target libc. A bare Clang installation has its own native compiler-rt. On macOS, Clang uses its Darwin resources and the Apple SDK.

- Use `-fopenmp` for CPU OpenMP. Linux includes both `libomp.so` and `libomp.a`. Add `-static-openmp` to embed libomp independently of the C++ linkage setting. macOS supplies static libomp.
- Use `-fprofile-instr-generate -fcoverage-mapping` to collect coverage. Process the resulting profile with the compiler's `llvm-profdata` and `llvm-cov`.
- Linux supplies ASan, UBSan, TSan, libFuzzer and other runtimes supported by the target architecture. Their platform and linkage limits still apply. Use a dynamically linked executable for ASan. For libFuzzer on musl, select `--linkage shared` so the signal interceptors can resolve libc functions.
- For `-shared-libasan` with `--runtime libcxx`, select `--linkage shared` so the program and ASan share libc++abi and libunwind. Add both `runtime/resource/lib/<target>` and `runtime/lib/<target>` to the loader search path.

### Recipe target selection

A recipe that compiles and links sources directly can inherit `CC` and `CXX`. Clang loads a configuration next to the driver so module scanning sees the same target and headers. A CMake recipe that needs target platform detection or target-only package discovery should also pass `-DCMAKE_TOOLCHAIN_FILE="$CMK_TOOLCHAIN_FILE"` when set. The toolchain file configures the target system and sysroot search rules. Build host generators separately and run target executables on the destination or under an emulator.

Some build tools supply a second `--target` after reading the driver configuration. For example, Boost.Build can derive `x86_64-pc-linux` from the architecture and OS, losing the selected libc. This changes where Clang looks for compiler-rt. When using the Clang toolset, pass the configured triple through both steps. Keep the B2 architecture and address model consistent with that triple.

```sh
target=$("$CXX" -print-target-triple)
./b2 toolset=clang cflags="--target=$target" linkflags="--target=$target"
```

Configure the B2 toolset to use `$CXX`. For a fully static musl executable, also pass `link=static runtime-link=static`.

### Configuration identity

The configuration ID covers the component identities and digests, target and linkage. `cmk` also keys its local adapter directory by installation path under `$CMK_CACHE_DIR/toolchains/`. Changing linkage gives CMake and recipes separate compiler paths and invalidates the corresponding build and dependency state.

Projects and standalone recipes share the prefix printed by `cmk toolchain` for as long as the configuration and installation paths match. After removing a compiler, runtime or sysroot, run `cmk clean --prune` to reclaim prefixes with broken links. It also removes prefixes missing `bin/` or `toolchain.cmake`. This check runs offline and keeps working prefixes even when the current project uses a different configuration. `cmk clean --all` clears all generated prefixes along with the dependency store and downloaded archives. The next `cmk toolchain` or project configuration recreates the prefix from the installed components.

For Clang with libc++, `cmk` writes driver configuration files next to hard links to the compiler. Clang and `clang-scan-deps` both read these files. When hard links are unavailable, `cmk` copies the executable. For GCC static linkage, small shell scripts invoke the real drivers with their link options and forward all arguments. Configurations that use the compiler defaults can invoke the original drivers directly.

## Clang package revisions and module caches

In `clang@23.1.8-1`, `23.1.8` is the upstream version and `1` is the package revision. A revision can change how Clang serializes module declarations even if `clang++ --version` stays the same. Rebuild BMIs and precompiled headers after changing compilers, runtime headers or targets. Use a separate build tree for each target.

## Everyday commands

```sh
clangup update
clangup list --remote
clangup install clang
clangup default clang
eval "$(clangup env)"
clangup list
clangup doctor --full
clangup gc
```

Only an installed host compiler can become the shell default. The first host compiler becomes the default automatically. Use `clangup uninstall` with an exact selector, full ID (`component@version-release#target`) or managed installation path to remove a component. Only canonical paths under `CLANGUP_HOME` participate in local discovery and removal. Keep each component installed for as long as a configuration uses it.

## Installing host build tools

Use `clangup tool install <name>@<version>` to install versioned copies of `cmake`, `ninja`, or `cmk` without altering tools already on your `PATH`. The command prints the absolute path to the installed executable.

```sh
clangup tool install cmk@0.10.0
clangup tool install cmake@4.5.1
clangup tool install cmake@4.5.2-clangup.1
clangup tool install ninja@1.13.2

clangup tool list
"$(clangup tool path cmake@4.5.2-clangup.1)" --version
clangup tool resolve ninja@1.13.2 --format json
clangup tool uninstall cmake@4.5.1
```

Each selector must name an exact published package. For `cmk`, pass a numeric release version (without a leading `v`); download [prerelease binaries](releases.md#try-a-prerelease) directly from GitHub Releases. A package version can differ from the binary's `--version` output (for example, `4.5.2-clangup.1` reports `4.5.2`).

| Tool | Example selector | Distribution |
| --- | --- | --- |
| `cmake` | `cmake@4.5.1` | Upstream Kitware release (includes `ctest`) |
| `cmake` | `cmake@4.5.2-clangup.1` | [Patched CMake](cmake/cxx-modules.md#pair-interfaces-with-implementation-partitions) and `ctest` from clangup R2 (skips unused partition BMIs) |
| `ninja` | `ninja@1.13.2` | Ninja from clangup R2 with statically linked libc++ on Linux |
| `cmk` | `cmk@0.10.0` | `cmk` binary from the corresponding GitHub Release |

Before publishing a tool under `$CLANGUP_HOME/tools/<name>/<version>/<os>-<arch>` (override with `CLANGUP_TOOLS_DIR`), `clangup` verifies its SHA-256 digest and required executables. Concurrent requests share a file lock and download. Completed installations write a `.clangup-tool.json` receipt so the same version can be reused offline.

Projects declaring `cmake.version` or `cmake.ninja` in `cmk.yaml` share this exact installer and store, verifying the cached receipt against the digest pinned in `cmk.lock`.

## Component storage and offline use

`clangup` resolves new installations through the [component index](https://dl.clangup.dev/index.json). Set `CLANGUP_INDEX_URL` to use an HTTPS mirror with the same index, release descriptors, manifests and archives. The client verifies the manifest and archive against the sizes and SHA-256 digests in the release descriptor. Concurrent installs share downloads by digest. `clangup gc` skips active downloads and waits for component installation to finish before removing staging directories.

Set `CLANGUP_HOME` to choose the installation root. Each component, release and target has one location under that root. For example, an x86-64 Linux installation can contain these directories.

```text
toolchains/clang/23.1.8-1/x86_64-unknown-linux-gnu/
runtimes/libcxx/23.1.8-2/aarch64-unknown-linux-musl/
runtimes/libcxx/23.1.8-2/source/
sysroots/musl/2026.12.1-1/aarch64-unknown-linux-musl/
```

For offline builds, install every required component in advance. An exact selector such as `clang@23.1.8-1` reuses the installed release after checking its record and required files. A floating selector such as `clang` refreshes the index. Use `clangup install --force` to replace an installation from a published release.

## When an upstream release is removed

A project can keep using a pinned toolchain even after the publisher removes that release from the server. Local installations belong to the host; neither `clangup update` nor `clangup gc` deletes an installed toolchain or changes the host default.

Run `clangup update` followed by `clangup list` to compare local installations against the current index (`*` marks the host default):

| Label | Meaning |
| --- | --- |
| `current` | Current head of the component for new installs. |
| `available` | Still downloadable by its exact selector. |
| `deleted upstream` | Removed by the publisher; local copy stays usable. |
| `unknown` | The cached index is missing or has no entry for this release. |

`clangup doctor` and `cmk doctor` warn when an installed or pinned release is marked deleted upstream. Before onboarding a new machine, run `cmk update toolchain` to move the project onto the current release of its component.

## Related documentation

- [Daily CMake workflow](cmake/workflow.md) — Pin toolchains and build tools per platform in `cmk.yaml` and `cmk.lock`.
- [Reference manual](reference.md#clangup-commands-and-consumer-json-interface) — Complete `clangup` CLI flags, exit/JSON error codes, index refresh rules, and environment variables.
- [Linux libc++ module manifest](internals/linux-libcxx-module-manifest.md) — How configured Clang drivers locate `libc++.modules.json`.
- [Building toolchain components](../distribution/README.md) — Upstream versions, patches, and the component release pipeline.
