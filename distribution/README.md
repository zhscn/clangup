# Building and publishing toolchains

Use `python3 distribution` from the repository root to inspect, build and
package a release. Start with the offline plan. Each row identifies a host
compiler, a target sysroot, a runtime or the runtime sources.

```sh
python3 distribution plan
python3 distribution plan libcxx x86_64-unknown-linux-gnu --json
```

The same [catalog](build/catalog.py) supplies the build inputs, the CI job
matrix and the checks before publication. A target triple identifies the machine
that runs a compiler or the ABI that consumes a library. Binary release jobs
run on the matching OS and architecture.

| Task | Start here |
| --- | --- |
| Change a version, source checksum or patch set | [Release pins](releases.json) and [sysroot archives](sdk/sources.sha256) |
| Add a target or change its requirements | [Target catalog](build/catalog.py) and [runner selection](build/ci_matrix.py) |
| Change compiler stages | [Clang](build/clang.py) and its [LLVM recipes](llvm/), or [GCC](build/gcc.py) and its [bootstrap recipes](gcc/) |
| Change a sysroot or runtime | [SDK build](build/sdk.py) and [native recipes](sdk/) |
| Check driver defaults, installed paths and linked programs | [Layout checks](build/layout.py) and [executable probes](checks/) |
| Change the archive, manifest or release descriptor | [Packaging](build/package.py) and [upload protocol](build/publish.py) |

Update the affected component revision when rebuilding a version. List compiler
patches in `llvm.patches` or `gcc.patches` and runtime patches in `runtime_patches`.
Each list applies common patches first, followed by platform patches. The Linux
source archive, Linux runtime builds and musl builtins use the same Linux
runtime patch set.

## Build one target

Follow the [Clang](llvm/README.md#local-build) and [GCC](gcc/README.md#local-build)
instructions for compiler bootstraps. For an SDK build, put the repository's
`clangup` and `cmk` binaries on `PATH`. Use the [SDK job](../.github/workflows/component.yml)
as the reference for host tools. Choose a fresh work directory and a separate
output directory for each target.

```sh
go build -o out/bin/ ./cmd/...
export PATH="$PWD/out/bin:$PATH"
python3 distribution build libcxx x86_64-unknown-linux-gnu \
  --work out/work/libcxx-x86 --output out/targets/libcxx-x86
```

The job installs the selected compiler and sysroot under `<work>/home`, builds
the runtime and packs its installation tree. It then installs the package from
a temporary HTTPS server and runs the probes. Pass `--source <archive>` to use
a local copy of the pinned LLVM archive for `libcxx` or `musl`.

To exercise planning, checkpoint transfers, CMake settings and package checks
locally, run `(cd distribution && python3 -m unittest discover -s tests)`.
The tests use the host C and C++ tools, CMake, GNU tar and Zstandard.

## Building from an empty bucket

Deploy the uploader with the component workflows authorized for their own release paths. Run the manual workflows on `main` in dependency order.

1. Publish the [seed image](../docker/clangup-seed/README.md) for the revision in `docker/clangup-seed/version.env`. Build [Clang](llvm/README.md) with `clang-component.yml` using that image. [GCC](gcc/README.md) can publish independently with `gcc-component.yml`. Either initializes the index, which prefers Clang.
2. Run `el7-component.yml`, `el8-component.yml` and `musl-component.yml`. The [Linux preparation script](sdk/prepare-linux.sh) verifies [source digests](sdk/sources.sha256) before unpacking target headers and libraries. The EL8 release contains x86-64 and AArch64 archives. EL7 targets x86-64. Both musl targets install UAPI headers from the same Linux release with `make headers_install`, then use the published Clang to bootstrap target builtins. Each job links a C probe against the installed sysroot and runs it with that sysroot's loader.
3. Run `libcxx-component.yml`. The [SDK build](build/sdk.py) installs the pinned compiler and sysroots. The [Linux build](sdk/build-linux.sh) produces static and shared C++ libraries, compiler-rt and CPU OpenMP for four targets. The [configuration checks](checks/verify-config.sh) exercise both linkages on each architecture. The [Apple Silicon build](sdk/build-macos.sh) uses the runner SDK and builds static libc++ and libomp. Both include standard module sources.
4. Build [Ninja and patched CMake](../tools/README.md) with `cmk toolchain clang --runtime libcxx`. The Linux Ninja workflow selects the EL7 sysroot for x86-64 and EL8 for AArch64. It bootstraps on Ubuntu and runs the packaged binaries in CentOS containers.

### Linux runtime build order

The libcxx matrix also publishes a single `source` target for the same release.
[prepare-source.sh](sdk/prepare-source.sh) copies the required LLVM subtrees,
the LLVM license, `build-linux.sh` and its [CMake initial caches](sdk/linux/).
Each Linux binary job runs the script from that prepared tree. Pin the source
and binary revisions together when [building an instrumented runtime](../docs/toolchains.md#build-a-linux-runtime-from-source).

The script selects the build order and runs CMake and Ninja. The caches
define the compiler, target and link options for each step.

| Step | Initial cache | Inputs and outputs |
| --- | --- | --- |
| Bootstrap | [builtins](sdk/linux/builtins.cmake) | Target headers suffice to build compiler-rt builtins. The musl sysroot job uses them to link libc and stops here. |
| C++ libraries | [runtimes](sdk/linux/runtimes.cmake) | Build libunwind, libc++abi, libc++ and standard module sources. MSan builds reuse the matching base runtime's compiler-rt and OpenMP and stop here. |
| Compiler support | [compiler-rt](sdk/linux/compiler-rt.cmake) | Build the remaining compiler-rt libraries against the installed target C++ libraries. |
| CPU OpenMP | [openmp](sdk/linux/openmp.cmake) | Build static and shared libomp in separate CMake trees. |

[common.cmake](sdk/linux/common.cmake) selects host programs and the target
sysroot. [libraries.cmake](sdk/linux/libraries.cmake) sets the header and
linker search order before and after libc++ is available. The release
catalog hashes the full set of caches for Linux runtime and source packages.
Only the common and builtins caches affect the musl sysroot build.

The target C++ include paths are explicit. Keep `-stdlib=libc++` in the
link flags because Clang can flag it as unused with `-nostdinc++`, causing
compiler-rt feature checks under `-Werror` to fail. Sanitizers link with
`-nodefaultlibs`, so the compiler-rt cache also sets `SANITIZER_CXX_ABI`
to `libc++`. This lets a C program link shared ASan with the target C++ ABI.

### Verify the target baseline

The Linux build looks for host programs on the runner and restricts CMake
library, header and package searches to the sysroot. The [ELF checks](checks/verify-elf.sh)
validate shared library dependencies and symbol versions. Most static archive
members leave the glibc version unresolved until the final link. The checks
therefore inspect explicit versions in archives and the resolved requirements
of executables built with each linkage. Before running a probe, the job checks
that the ELF interpreter points to the selected sysroot's loader. Static musl
programs must have no interpreter. All probes use the runner kernel.

Each glibc job builds static and shared C++ libraries in one MemorySanitizer
build for verification only. The [MSan probe](checks/verify-msan.sh) runs
once per linkage. It checks the linked libc++, verifies that libc++ updates
shadow memory and confirms that a deliberate uninitialized read produces a
diagnostic and the expected exit status. It disables symbolization because
the host symbolizer would inherit the sysroot's library search path.

### Check the published distribution

Run `gh workflow run clangup.yml --ref main` after publishing Ninja to
verify the complete distribution. The [CLI workflow](../.github/workflows/clangup.yml)
always tests local component installation and GCC linkage with the runner's
compiler. On pushes and pull requests, a missing Ninja release manifest
(HTTP 404) defers the download matrix until the distribution is available.
Manual runs and CLI release tags always require the full matrix.

The [integration workflow](../.github/workflows/cmk-integration.yml) tests
Clang with the matching libc++ on Linux x86-64, Linux ARM64 and macOS ARM64.
The x86-64 runner also builds ARM64 modules with the EL8 and musl sysroots.
Each Linux GCC release runs the linkage test against its staged archive
before publication.

## Release workflow

Each component has its own dispatch workflow and permission to publish under
its own name. The shared [component workflow](../.github/workflows/component.yml)
selects the runners and resolves the Linux seed image once per full build.
When reusing verified Linux packages, only the macOS target runs.

A slow training job on one platform can hold up faster platforms if all
targets share a single stage boundary. Each target therefore runs its own
[Clang](../.github/workflows/llvm-target.yml) or
[GCC](../.github/workflows/gcc-target.yml) jobs in dependency order.
For example, a GCC target starts training as soon as its profile job
finishes. Other targets can finish even if one fails.

The publish job requires a successful build of the selected component.
It downloads only `<component>-target-*` artifacts and verifies the complete
target set before uploading anything. To inspect the SDK jobs or assemble the
downloaded artifacts locally, run the following commands with a separate,
empty release directory.

```sh
python3 distribution matrix libcxx
python3 distribution assemble libcxx --targets out/targets --output out/release
```

## Removing a superseded release

Keep the newest release of each major version in each component. After
verifying a replacement, run [Delete component release](../.github/workflows/delete-component-release.yml)
on `main`. Select the component and enter the full version and revision.
For example, once `libcxx@23.1.8-1` is available, remove `libcxx@23.1.7-1`
with the following command.

```sh
gh workflow run delete-component-release.yml --ref main -f component=libcxx -f release=23.1.7-1
```

Each run removes one release across all platforms. The uploader protects
the component's current release and the newest release of each major version.
For example, publishing 24.1.0-1 leaves the newest 23.x release protected.
For the same upstream version, the higher packaging revision takes precedence.

The uploader accepts deletion requests only from this manual workflow.
It removes the release from the index and reserves its exact version in
the same conditional write. It then deletes the files under
`releases/<component>/<version>-<revision>/`. If cleanup fails, repeat the
same request to remove any remaining files. To publish another build of
a deleted version, use a new revision.

## Package files

Each target produces three files.

| File | Purpose |
| --- | --- |
| `component.tar.zst` | Relocatable installation tree |
| `manifest.json` | Release identity, archive integrity, SDK compatibility, platform requirements and driver settings |
| `build-info.json` | CI record of the build commit, source and patch hashes, bootstrap compiler, build environment and optimization settings |

### SDK compatibility

A resolver reads `release.json` to find the target, then verifies the size
and SHA-256 of its `manifest.json` before selecting a payload. The
[catalog](build/catalog.py) writes a target-specific `sdk` object into
`clangup.artifact/v2`. The release descriptor covers that object through
the manifest digest. Compatibility can differ across targets of one release.

| `sdk.role` | Fields used by a resolver |
| --- | --- |
| `compiler` | `driver` identifies the driver family on the execution host. |
| `runtime` | `compiler` and `compiler_version` select a compatible compiler. `linkages` lists the supported C++ runtime linkages. On Linux, `sysroot` and `sysroot_version` identify the build sysroot. `compatible_sysroots` lists additional tested snapshots by component name. |
| `runtime_source` | `compiler` and `compiler_version` identify the compiler for the source recipe. The artifact target is `source`. |
| `sysroot` | The component, snapshot version and target identify the headers, libraries and startup files. |

The compiler contract uses its upstream version. The sysroot uses
`year.month.sequence-revision`, for example `el7@2026.12.1-1`. Advance the
snapshot for a change to the target inputs. Reserve the final revision for
repackaging the same snapshot. Pin the exact revision and both digests in
the consuming workspace.

A Linux runtime and its build sysroot share the same `sdk.abi`. This object records
`libc`, `libc_version`, `linux_uapi`, `cpu_isa` and `interpreter`. Distribution
packages also specify `distribution` and `distribution_version`. The catalog
uses these values for the target's `runtime_requirements`. A compiler's
requirements describe the execution host.

For each Linux triple, the [catalog](build/catalog.py) lists the runtime
build sysroot first. The x86-64 GNU runtime builds on EL7 and also supports
EL8. The release job links and runs static and shared C++ probes with both
sysroots. Each entry in `sdk.compatible_sysroots` records the additional
sysroot's `version` and `abi`. The resolver checks both against the selected
sysroot. Audit the executable against that sysroot, since its use of newer
libc functions can raise its deployment requirement.

To update Linux headers, pin the matching kernel-headers RPM or a Linux
source archive in [sources.sha256](sdk/sources.sha256) and set `linux_uapi`
in [releases.json](releases.json). A source pin runs `make headers_install`
in a separate staging directory. The glibc RPM selection follows
`libc_version` and the distribution snapshot. Rebuild the runtime against
the new sysroot and advance the runtime release so existing pins remain
immutable.

Release checks compare the installed UAPI version and glibc headers with
the catalog, run the target libc and audit a linked C++ probe with its
deployment interpreter. A second link selects the staged loader for
execution on the build worker. The probe checks global initialization,
thread-local destruction, cross-translation-unit exception unwinding and
OpenMP. Use [the ELF audit](../docs/toolchains.md#audit-linux-artifacts)
to compare a packaged application with its previous release.

For SDK builds, `inputs_sha256` covers the target specification, hashes of
the scripts used to build the component, and the selected compiler and
sysroot manifest and archive hashes. Sysroot builds record only the source
archives used by their target. Assembly checks the build commit and the
component versions and targets against the release inputs.

The GCC and SDK jobs serve the staged archive and manifest through a
[temporary HTTPS repository](../internal/clangup/stage_test.go). The jobs
use the regular component resolver to install the release in an isolated
`CLANGUP_HOME` before running the compiler and recipe checks.

The [assembly step](build/package.py) checks that each target appears once,
verifies the archive and metadata against the current checkout, and writes
`release.json` with the object keys, sizes and hashes. Only the release
descriptor, archives and installation manifests go to the download bucket.
The build records remain in the workflow artifacts for diagnosis and reuse.
