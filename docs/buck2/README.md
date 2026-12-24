# C++ modules with Buck2

Use `cxx_module` for a named C++ module and `cxx_module_binary` for
an executable that imports modules. These rules extend the bundled
Buck2 Prelude on Linux (x86-64 and ARM64) and macOS (Apple silicon). The compiler discovers imports, and Buck2
schedules compilation of binary module interfaces (BMIs) and objects.
Prelude handles ordinary C and C++ sources, header propagation, archives,
shared libraries and executable links.

Clang is the default. The [GCC 16 starter](extensions.md#gcc-backend) uses the same target declarations.

For an existing project, see [workspace setup](workspace.md#add-the-rules-to-an-existing-workspace).
For individual tasks, jump to the [guides](#guides).

## Start a project

Run cmk outside any existing Buck2 workspace and choose a new directory.
cmk copies the launcher, configuration, toolchains and example sources from
the [shared template cache](../../templates/README.md#distribution). It
fetches the latest stable `rules_cppm` release (`v0.5.0+`) via Git
into `buck/rules_cppm/` and initializes a Git repository. To pin the rules,
use `--buck2=v0.7.0`. For GCC 16 add `--gcc`. Check `buck/rules_cppm/VERSION`
for the selected tag and full commit ID. Buck2 builds from the local copy.

```sh
cmk new demo --buck2
cd demo
```

Commit the generated files together. The workspace builds with Buck2 alone.
With Clang and `rules_cppm` v0.7.0 or newer, run
[`cmk check --syntax`](tools.md#clang-syntax-and-semantic-checks) for quick
compiler feedback. Use [cmk](tools.md#optional-developer-tools) for incremental
formatting, lint and IDE queries.

Build actions use Prelude's [Python bootstrap toolchain](workspace.md#python-bootstrap),
which defaults to `python3` on the execution platform. You also need the system C library
development files, [DotSlash](https://dotslash-cli.com/) on `PATH` and a
matching LLVM installation. Use a local installation or
[let Buck2 supply LLVM](workspace.md#let-buck2-supply-llvm) from a
pinned archive. The [launcher](../../templates/buck2/common/buck2) downloads Buck2 and its
bundled Prelude on first use. The [Linux workflow](../../.github/workflows/cmk-buck2.yml)
pins a complete toolchain with Clang, clang-scan-deps, LLVM archive tools,
LLD, compiler-rt and libc++ with its standard module sources.

On macOS, use [LLVM with the Apple SDK](workspace.md#using-llvm-on-macos).

If your local LLVM is outside `/usr`, create `.buckconfig.local` in `demo/` with its
installation prefix. Replace `/opt/llvm` with the directory containing `bin/`.

```ini
[rules_cppm]
llvm_prefix = /opt/llvm
```

For a versioned LLVM installation on Linux, see [using clangup](workspace.md#using-clangup-on-linux).

Run the following commands in `demo/`.

```sh
./buck2 --version
./buck2 test //math:math
./buck2 run //app:app -m release
```

The default Debug configuration runs two [tests](modules.md#module-tests).
The application and both tests share one Debug build of `math`.

- `./buck2 test //math:unit` runs a private helper's inline case using
  [mtest](../../templates/buck2/common/vendor/mtest/), included in the
  template. The application and unit runner can build before GoogleTest
  has been downloaded.
- `./buck2 test //math:integration` runs a separate importer that checks
  `square(-3)`. Its first build fetches
  [GoogleTest 1.17.0](../../templates/buck2/common/vendor/gtest/BUCK).

Release and fastbuild omit inline cases. Run
`./buck2 test //math:math -m release` to check the public API in Release.
The application checks `square(4)` and exits silently on success. If the
build fails, see [workspace setup](workspace.md#check-a-configured-toolchain).

## How the targets fit together

The [math package](../../templates/buck2/common/math/BUCK) defines
the module with [`mtest_module`](modules.md#module-tests) and a separate
consumer for integration testing. For a library with no inline cases,
use `cxx_module` directly. Exclude program entry points from its source list.

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_module(
    name = "math",
    srcs = glob(["**/*.cppm", "**/*.cc"], exclude = ["test.cc"]),
    headers = glob(["**/*.h", "**/*.hpp"]),
    visibility = ["PUBLIC"],
)
```

In `app/BUCK` the dependency lets `main.cc` write `import math;` and
brings the compiled implementation into the link.

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(
    name = "app",
    srcs = glob(["**/*.cc"]),
    headers = glob(["**/*.h", "**/*.hpp"]),
    deps = ["//math:math"],
)
```

Write `import std;` or `import std.compat;` directly in sources when the
standard library supports the [selected C++ standard](configuration.md).
The [module planner](modules.md#imports-and-bmi-generation) resolves them
from the configured toolchain. If your workspace still contains rules_cppm
v0.5.0, its module rules require the corresponding `rules_cppm//:std` or
`rules_cppm//:std.compat` entry in `deps`.
Keep ordinary libraries in `cxx_library` and binaries that use only
headers in `cxx_binary`. They share the project's C++ toolchain.

When a module re-exports a module from another target, pair its C++
`export import` with [`exported_deps`](linking.md#linking-re-exported-modules).
This lets consumers link calls to library functions through shared as
well as static libraries. Partitions stay within their owning target.

Choose [ABI and runtime settings](configuration.md) once for the
project. Publish macros that clients need on the native header target
with `exported_preprocessor_flags`. For [optional headers](modules.md#optional-public-headers),
make availability an explicit build input so adding a header updates
both the import scan and the compiled code.

Add files under either package to extend its target. A nested `BUCK`
starts a new package. The starter keeps presets and constraints in
[buck/config/](../../templates/buck2/common/buck/config/) and maps them to flags in
[buck/toolchains/](../../templates/buck2/common/buck/toolchains/). Updating the [rule cell](workspace.md#update-the-local-rule-cell)
leaves those project choices intact. Both presets support integration tests.
Release uses ThinLTO with Clang and
[`-flto` with GCC](extensions.md#gcc-backend).

```sh
./buck2 test //math:math -m debug -m asan
./buck2 test //math:math -m release
./buck2 build '//math:math[plan]' --show-output
cmk compdb //app:app -m release
```

See [editor setup](tools.md#index-a-configured-project) for clangd, clice and the
Prelude-only command.

## Use a library across projects

Commit the module sources and their BUCK files together. Another project
can [load the repository as a Git cell](dependencies.md#import-a-library)
named `calc` and depend on `calc//math:math`. Its C++ code still imports
`math`. The consuming project selects the compiler and pins each
[shared dependency](dependencies.md#share-a-transitive-dependency) once.

## Build third-party sources

For libraries that need a local build definition, keep a BUCK file and any
patches in `vendor/<library>/`. Use Prelude's [`http_archive`](dependencies.md#build-fmt-from-source)
or [`git_fetch`](dependencies.md#adapt-a-library-in-a-local-cell) to
pin the source and [`genrule`](dependencies.md#apply-a-patch) to apply
patches. Feed the selected files to Prelude’s `cxx_library` for ordinary sources or `cxx_module` for a named module.

## Try the repository example

Copy the [example directory](../../buck2/example/) from the clangup checkout into
your generated project as `example/`. The CRC-32 application uses
`import std;` and the system zlib development headers and library. Set
`llvm_prefix` in the project's `.buckconfig.local` if needed.

```sh
./buck2 test //example/net:net
./buck2 run //example/app:app -m release
```

The [application](../../buck2/example/app/main.cc) prints `cbf43926` for `123456789`.
The [primary interface](../../buck2/example/net/net.cppm) re-exports an
[interface partition](../../buck2/example/net/checksum.cppm). The
[implementation partition](../../buck2/example/net/checksum.cc) uses
[zlib](../../buck2/example/vendor/BUCK) through a Buck2 label. The test
runs the application and checks its exit status.

## Guides

| Task | Guide |
| --- | --- |
| Add the rules to an existing project, select LLVM or update the local cell | [Workspace setup](workspace.md) |
| Choose a rule, control imports, track headers or write module tests | [Modules and targets](modules.md) |
| Select a preset, sanitizer, standard library or custom toolchain | [Build configurations](configuration.md) |
| Build third-party sources, use a system library or link an SDK | [External dependencies](dependencies.md) |
| Debug with Split DWARF or collect Clang and GCC coverage | [Debug information and coverage](instrumentation.md) |
| Choose a link style or deploy shared libraries | [Linking and deployment](linking.md) |
| Build a single file, set up an editor, run checks or investigate a rebuild | [Developer tools](tools.md) |
| Integrate Prelude, Rust or custom Starlark rules, or try GCC | [Interoperability and extensions](extensions.md) (`cmk new demo --buck2 --gcc` for GCC) |
| Decide what belongs in the project, Prelude or the module rules | [Architecture and design principles](https://github.com/zhscn/rules_cppm/blob/main/docs/architecture.md) |
| Run the test suite, verify a compiler or measure planning costs | [Developing the template](development.md) |
