# Workspace setup

A project keeps its own copy of the rules. Put the [starter project](README.md#start-a-project)
outside other Buck2 workspaces so that `./buck2` selects the new root.
If a target appears to be missing, run `./buck2 root --kind project` and
check the reported directory before changing any labels.

| File | Responsibility |
| --- | --- |
| [buck2](../../templates/buck2/common/buck2) | DotSlash pin for Buck2 and its bundled Prelude |
| [.buckconfig](../../templates/buck2/common/.buckconfig) | Cells, aliases, execution platform and target platform selection |
| [PACKAGE](../../templates/buck2/common/PACKAGE) | Default modifiers, project presets and inline test policy |
| [buck/config/](../../templates/buck2/common/buck/config/) | Project constraints, modifier aliases and configuration constructor |
| [buck/platforms/](../../templates/buck2/common/buck/platforms/) | Remote execution platform selected by the [remote flag file](../../templates/buck2/common/remote) |
| [buck/toolchains/](../../templates/buck2/common/buck/toolchains/) | Shared toolchain support with a [Clang](../../templates/buck2/clang/buck/toolchains/) or [GCC](../../templates/buck2/gcc/buck/toolchains/) registration |
| [buck/testing/](../../templates/buck2/common/buck/testing/) | `mtest_module` and GoogleTest entry point selection |
| [math/BUCK](../../templates/buck2/common/math/BUCK) | Example module with inline and integration tests |
| [vendor/mtest/](../../templates/common/vendor/mtest/) | Shared C++20 module, macro header and runner with [Buck2 targets](../../templates/buck2/common/vendor/mtest/BUCK) |
| [vendor/gtest/BUCK](../../templates/buck2/common/vendor/gtest/BUCK) | Pinned GoogleTest archive and main for integration tests |
| [buck/rules_cppm/](https://github.com/zhscn/rules_cppm/tree/main/rules/) | Named module rules, build tools and the generated `VERSION` file |
| `app/BUCK` | Application and its module dependency |
| `.buckconfig.local` | Local installation paths, ignored by Git |

## Set up local tools

Install [DotSlash](https://dotslash-cli.com/), Python 3.11+ and the system C
library development files. The launcher selects a native binary for Linux
(x86-64 or ARM64) or macOS (Apple silicon). Use one LLVM installation for
`clang++`, `clang-scan-deps`, `llvm-ar`, `llvm-ranlib` and `llvm-nm`.
On Linux, include LLD, compiler-rt and libc++. Include the standard library module sources and manifest for
`import std;`. The [Linux workflow](../../.github/workflows/cmk-buck2.yml) lists
the archives, checksums and extraction layout for Clang 23.1.8.
The [launcher](../../templates/buck2/common/buck2) uses the Buck2 release dated 2026-12-15.
Run `./buck2 --version` once online to populate the DotSlash cache.

The sample toolchain uses `/usr/bin/clang++` by default. To use another LLVM
installation, set its absolute prefix in the consuming workspace's ignored
`.buckconfig.local`.

```ini
[rules_cppm]
llvm_prefix = /opt/llvm
```

The starter includes `.clang-format` and `.clang-tidy` at the project root.
Use the matching `clang-format` and `clang-tidy` binaries for
[format and lint checks](tools.md#optional-developer-tools) via `cmk`.

### Using LLVM on macOS

Install Xcode or the Command Line Tools and check that `xcrun --show-sdk-path`
returns the active macOS SDK. Set `llvm_prefix` to a complete LLVM installation
with the matching scanner and compiler-rt. The template uses the system linker.
For `import std;`, set `llvm_prefix` to the installation directory of
`clangup`'s `libcxx` channel starting with `23.1.8-3`. Its driver selects
static LLVM libc++ with the system libc++abi. The `default` channel uses
the SDK's libc++.

Before using `import std;` or `import std.compat;`, run
`<llvm_prefix>/bin/clang++ -std=c++23 -stdlib=libc++ -print-library-module-manifest-path`.
If it prints `<NOT PRESENT>`, the driver cannot locate the standard library
module sources through a manifest. Use standard headers in the global module
fragment until a matching manifest and sources are available. The starter's
own named modules work with the SDK headers alone.

### Using clangup on Linux

One way to supply LLVM on x86-64 or ARM64 Linux is to install the
[clangup default channel](../toolchains.md#choosing-a-channel).
The starter selects libc++, LLD, compiler-rt and the libgcc unwinder through
[project configuration](configuration.md#runtime-selection), so the driver
can keep its system defaults.

```sh
clangup list --remote default
clangup install default
clangup list
```

Copy the absolute installation directory from the matching `clangup list`
row into the consuming workspace's `.buckconfig.local`. For example, a
machine with `default@23.1.8-2` installed under `/data/clangup` uses

```ini
[rules_cppm]
llvm_prefix = /data/clangup/toolchains/default/23.1.8-2/x86_64-unknown-linux-gnu
```

[Check the selected tools](#check-a-configured-toolchain) with a release build.
The starter reads the prefix directly, so you can leave the host default
and `PATH` unchanged. If the project passes `prefix` to `default_toolchains`,
that argument takes precedence over the local setting.

For a team build, install the agreed revision with an exact selector such
as `clangup install default@23.1.8-2`. A [package revision](../toolchains.md#clang-package-revisions-and-module-caches)
can change how Clang writes BMIs even when `clang++ --version` stays the
same. [Update the prefix](#updating-llvm) to the new versioned directory
before rebuilding.

### Let Buck2 supply LLVM

To pin the compiler with the project, declare an installation directory
in `buck/toolchains/BUCK` and pass its label to `default_toolchains`. The
following replaces the default Clang registration in a new starter.
The archive contains `bin/`, `lib/` and `include/` at its root. Install
`tar` and `unzstd` on the execution host for this archive format.

```python
load(":defs.bzl", "default_toolchains")

http_archive(
    name = "llvm",
    urls = ["https://dl.clangup.dev/releases/default/23.1.8-2/targets/x86_64-unknown-linux-gnu/toolchain.tar.zst"],
    sha256 = "37615282f35e67c6d9c40d1162468702b21f7dbb21529aa78d327f186b811275",
    type = "tar.zst",
)

default_toolchains(distribution = ":llvm")
```

Any target with one default output directory containing a relocatable LLVM
installation works. For an archive with an enclosing directory, set
`strip_prefix` on `http_archive`. The distribution must run on the execution
platform. Choose either `prefix` or `distribution`. An explicit
distribution ignores `[rules_cppm] llvm_prefix`.

Buck2 fetches the archive on demand and verifies its digest. The driver
reads configuration, headers and libraries beside its executable, so
the entire directory is an input to the actions that use it. This also
means changing an unrelated file in that directory can invalidate those
actions. Update the URL and SHA-256 together and use
`./buck2 log what-ran` after a rebuild to inspect the selected tools.

The example uses the host's system headers, C runtime, GCC support files
and Python. Keep system binutils available for auxiliary tools that
Prelude looks up on `PATH`. Custom scripts that change directories should
make paths from `$(exe ...)` absolute before doing so, preserving the
driver name (for example, `clang++`).

## Add the rules to an existing workspace

Copy [rules/](https://github.com/zhscn/rules_cppm/tree/main/rules/) to `buck/rules_cppm/` in the workspace. Register
its cell and the toolchain cell in `.buckconfig`. Keep the bundled
Prelude aliases and include both cells in the platform detector as in
[the starter](../../templates/buck2/common/.buckconfig).

```ini
[cells]
rules_cppm = buck/rules_cppm
toolchains = buck/toolchains
```

### Use an existing Clang toolchain

Module targets take their compiler, archiver and flags from Prelude's
`toolchains//:cxx`. Set the C++ standard, runtime and compiler arguments
there. Check that the compiler is Clang with makefile header depfiles.
In the same toolchain BUCK file, register the matching LLVM utilities
and depfile processor. Use the same LLVM prefix as the C++ compiler.

```python
load("@rules_cppm//:toolchain.bzl", "module_toolchain")

module_toolchain(name = "modules", prefix = "/opt/llvm", visibility = ["PUBLIC"])
```

If the existing C++ toolchain consumes a directory artifact, pass the
same label as `distribution` in place of `prefix`. The scanner and any [optional developer tools](tools.md#optional-developer-tools)
then use the LLVM installation from that directory.

The depfile processor and standard library modules also require
[`toolchains//:python_bootstrap`](#python-bootstrap). Reuse the existing
registration or add it to the same toolchain cell.
For `cxx_test` and `sh_test`, register the two Prelude
test toolchains if the workspace does not already supply them. The Clang
and GCC templates do this in [common.bzl](../../templates/buck2/common/buck/toolchains/common.bzl).

```python
load("@prelude//tests:test_toolchain.bzl", "noop_test_toolchain")
load("@prelude//toolchains:remote_test_execution.bzl", "remote_test_execution_toolchain")

noop_test_toolchain(name = "test", visibility = ["PUBLIC"])
remote_test_execution_toolchain(name = "remote_test_execution", visibility = ["PUBLIC"])
```

Associate a test with a module using `tests` on `cxx_module`.
To adopt the starter's [module tests](modules.md#module-tests), copy
`buck/testing/`, `vendor/mtest/` and `vendor/gtest/`. Include the `mtest`
and `gtest` cell entries and target platform settings from
[.buckconfig](../../templates/buck2/common/.buckconfig).

### Use the starter's build policy

Copy `buck/config/`, `buck/toolchains/` and the root `PACKAGE` from a project
created by `cmk new demo --buck2`. The starter's toolchain BUCK
file loads the local [registration macro](../../templates/buck2/clang/buck/toolchains/defs.bzl).

```python
load(":defs.bzl", "default_toolchains")

default_toolchains()
```

This registers `cxx`, `modules`, `genrule`, `python_bootstrap`, `test`,
and `remote_test_execution`. Merge
existing registrations so each label is defined once. If the workspace
already has a configuration constructor, use the [project aliases](../../templates/buck2/common/buck/config/defs.bzl)
in that constructor. Customize [presets and flags](configuration.md)
in the project directories.

When a starter project is [used as a library](dependencies.md#import-a-library),
Buck2 still evaluates its `PACKAGE`. The `cpp_config()` call registers
presets and defaults only at the consuming
workspace root. The library's `@rules_cppm` loads and toolchain
dependencies use the cells selected there. Keep the consumer's rule API
compatible with all library BUCK files.

## Python bootstrap

The module rules, standard library build and cmk
checks use Prelude's `toolchains//:python_bootstrap`. The starter
uses `python3` on the execution platform's `PATH`. To select a specific
installation, edit the existing registration in `buck/toolchains/common.bzl`.

```python
system_python_bootstrap_toolchain(
    name = "python_bootstrap",
    interpreter = "/opt/python/bin/python3",
    visibility = ["PUBLIC"],
)
```

For a Buck2-managed interpreter, use Prelude's `python_bootstrap_toolchain`
with an `interpreter` target providing `RunInfo`. Its arguments and artifacts
travel with the command.

## Check a configured toolchain

Build a consumer with the modifiers you want to verify. The starter's
application exercises module scanning, compilation, archiving and linking.

```sh
./buck2 --version
./buck2 build //app:app -m release
./buck2 log what-ran
./buck2 build '//app:app[compilation-database]' -m release --show-output
```

The log shows actions executed by the last build. If Buck2 reused the
outputs, inspect the [compile commands](tools.md#index-a-configured-project)
for the selected compiler, runtime and target flags. For Clang, check
that `clang-scan-deps` comes from the same LLVM installation. For GCC,
check the [module mapper](extensions.md#gcc-backend). To verify standard
module support, build a target that imports `std` or `std.compat`.

## Update the local rule cell

Commit the launcher, configuration, root `PACKAGE`, rule cell and toolchain
registration with the project. Check `buck/rules_cppm/VERSION` for the
original tag and commit. To update the rules, generate a temporary
project with `cmk new demo --buck2=<tag>` outside the workspace. Review
any local edits and replace `buck/rules_cppm/` with the generated cell,
including `VERSION`. Keep project configuration, toolchains and test
policy separate. To update those as well, compare the launcher, root
`PACKAGE` and the rest of `buck/` against the new project.
Review the compiler preset in `buck/config/backend.bzl`
together with the [toolchain registrations](#use-an-existing-clang-toolchain).
Run the project's builds and tests.

When changing the [Buck2 release](https://github.com/meta/buck2/releases),
update the archive size, SHA-256 and URL in the launcher together. Check
compatibility with the bundled Prelude using the
[integration suite](development.md#run-the-test-suite).

## Updating LLVM

For a [Buck2-managed installation](#let-buck2-supply-llvm), update the
archive pin in the project. For local installations, use a separate
versioned directory for each release.
Change `[rules_cppm] llvm_prefix` when switching installations. The new
paths appear in the native and module build commands, so Buck2 can
invalidate the corresponding actions.

When a host compiler, symlink target or system header changes in place,
its path can stay the same. Save any [diagnostic logs](tools.md#explain-a-rebuild)
you need and run `./buck2 clean` before rebuilding.

## Execution and target platforms

The sample registers the bundled local execution platform. A generator
referenced by `$(exe :generator)` runs in that configuration. The generated
C++ sources follow the consuming configuration. Set `target_triple` and
`sysroot` together in `default_toolchains` when selecting a target for the
scanner, compiler and linker. Choose a compiler with the
corresponding backend and a compatible runtime.

Buck2 schedules module scans (`cpp_scan`), translation unit compilation
(`cpp_compile`) and standard library BMI generation (`cpp_std`) on the
selected execution platform. The starter runs these actions locally.
Choosing an LLVM distribution does not enable remote execution.

### Remote execution and shared caching

The starter uses Prelude's local platform by default. From the project
root, add `@remote` to a build, run or test command to share a trusted
REAPI worker pool across worktrees. The flag file selects the project's
limited hybrid executor and sets `--prefer-remote` for that invocation.
Eligible actions, including compilation, archiving and linking, prefer
the worker. Local-only actions such as preparing editor response files
can still run locally. Buck2 does not race both executors in this mode.

```sh
./buck2 build @remote //app:app -m release
./buck2 build @remote '//app:app[compilation-database]'
./buck2 test @remote //math:math
./buck2 log what-ran
```

The test command builds the runner with the selected platform. The
[test process](modules.md#run-tests-on-a-worker) runs locally by default.
Check the `test.run` entry separately from build actions. Run `cmk check`,
`cmk prepare`, `cmk compdb` and `cmk impact` as usual. Each command uses its own invocation.

The [remote flag file](../../templates/buck2/common/remote) resolves
`//buck/platforms:remote` from the workspace root. The platform detector
also uses `//...`, so renaming the root cell preserves both settings.

`cquery` does not accept `--prefer-remote`. To inspect platform selection,
pass the configuration key directly and use the action log to verify
where commands actually ran.

```sh
./buck2 cquery -c build.execution_platforms=//buck/platforms:remote \
  //app:app -m release --output-attribute buck.execution_platform
```

Set the endpoint once in `~/.buckconfig.d/remote` for all worktrees, or
override it in a checkout's `.buckconfig.local`. For a plaintext service
on the same machine, one address covers execution, action cache and CAS.

```ini
[buck2_re_client]
address = grpc://127.0.0.1:50051
tls = false
```

For network services, use the provider's [TLS and authentication settings](https://buck2.build/docs/users/remote_execution/).
Set `instance_name` if required. Explicit `engine_address`,
`action_cache_address` and `cas_address` override the common address
for their respective services.

Keep platform selection in the flag file. If the scheduler needs worker
properties, provide a JSON object of strings in the same user or checkout
configuration file.

```ini
[remote]
properties = {"OSFamily": "linux"}
```

The remote platform inherits the host CPU and OS constraints. To adopt
it in an existing starter, copy `buck/platforms/` and the root `remote` file.

When enabling remote execution, supply compatible Python, system headers
and runtimes on every worker. A [directory artifact](#let-buck2-supply-llvm)
makes LLVM available to each action. A local prefix must point to the
same installation on every execution host.

A Clang PCM can refer to files in the producing action's working directory.
For example, a worker compiling `math/square.cc` may try to reopen the
`mtest` interface after that directory has disappeared. The Clang template
adds `-Xclang -fmodules-embed-all-files` when the `@remote` flag file selects
`//buck/platforms:remote`. This increases PCM size. For a custom remote
platform, configure the same flags in the project's C++ toolchain.

Use `./buck2 log what-ran --format json` after a build to check where
each action ran.

### Cache local builds

An execution platform can use an action cache and content-addressed
storage while keeping all execution local. Configure the cache endpoints
in `[buck2_re_client]` and set these fields on its `CommandExecutorConfig`:

```python
local_enabled = True,
remote_enabled = False,
remote_cache_enabled = True,
allow_cache_uploads = True,
```

The platform permits uploads. To also enable uploads for actions that
leave the decision to Buck2, set the workspace default in
`.buckconfig.local`:

```ini
[buck2]
default_allow_cache_upload = true
```

This default affects other rules in the workspace too. Use a trusted
cache and distinguish incompatible host environments in the execution
platform properties. Check the [policy for each module action](linking.md#cache-local-archives-and-executable-links)
before changing the workspace default. Generated files follow the policy
of the producing rule, such as Prelude's `genrule`.

To verify reuse, build a target, change a module it imports, rebuild,
then restore the source and build again. In `./buck2 log what-ran --format json`,
look for `Cache` in `reproducer.executor` for the restored actions.
An unchanged build can skip the actions altogether.
