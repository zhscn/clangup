# External dependencies

Use a library's own BUCK targets when it publishes them. For other
projects, keep the build definition and patches in a package such as
`vendor/fmt/BUCK`. Consumers use a Buck2 label in both cases.

| Input | Build | Expose to consumers |
| --- | --- | --- |
| rules_cppm repository | [Git or local cell](#import-a-library) | Its public targets |
| Git sources with a local build definition | [`git_fetch`](#adapt-a-library-in-a-local-cell) | A project-owned target |
| Source archive | [`http_archive`](#build-fmt-from-source) or [`extract_archive`](#use-a-local-archive) | Groups of sources and headers |
| Local patches | [`genrule`](#apply-a-patch) | Patched files or a directory |
| System headers and libraries | Use the toolchain search paths | [`cxx_library`](#system-libraries) with `exported_linker_flags` |
| Existing SDK | Use the directory directly | [`prebuilt_cxx_library`](#prebuilt-sdks) |
| Module interface sources | [`cxx_module`](#external-module-sources) | Depend on the module target |

## Use a rules_cppm library from another repository

Publish the sources and their BUCK files together. Give the library a
stable public target and load the rules from `@rules_cppm//:defs.bzl`. The
[starter](README.md#start-a-project) already does this for `//math:math`.
The same repository can run its own tests and serve as a dependency.

### Import a library

Suppose a Git repository contains the starter's `math/BUCK`. In the consuming
project, merge these entries into the root `.buckconfig`. Keep the existing
cells and bundled Prelude. Replace the URL and commit with the library's Git
origin and full commit ID. A local repository can use a `file:///absolute/path`
origin.

```ini
[cells]
calc = vendor/calc

[external_cells]
calc = git

[external_cell_calc]
git_origin = https://example.org/team/calc.git
commit_hash = <full-commit-id>
```

An ordinary dependency inherits the application's target platform.
When you test or build `calc` directly, Buck2 also needs a platform for
that cell. Add `target:calc//...->prelude//platforms:default` to the
existing `[parser] target_platform_detector_spec` list or pass
`--target-platforms prelude//platforms:default` for that invocation.
Choose your project's platform if it differs from the starter.

Use the cell name to qualify the library's original target. In the
consumer's `app/BUCK`, change the dependency to `calc//math:math`.

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(name = "app", srcs = ["main.cc"], deps = ["calc//math:math"])
```

Keep `import math;` in `main.cc`. When the starter is a dependency,
its [math package](../../templates/buck2/common/math/BUCK) exposes the
library and the integration test. The consumer supplies the configuration
and toolchains. The library's root `cpp_config()` disables inline tests
when another workspace loads it as a cell. Its regular dependencies and
flags still apply. Run inline tests in the library's own workspace.
If a monorepo shares the Debug configuration and the `gtest` cell,
[call `set_inline_tests(True)`](modules.md#compile-test-only-code) in the
library package's `PACKAGE` to run them there too.

```sh
./buck2 run //app:app -m release
./buck2 test calc//math:math -m debug
```

Buck2 loads the library's BUCK files from the pinned revision, so package
globs and generated sources work as they do locally. For a checkout you
edit in place, keep the `[cells]` entry and place the checkout there.
Omit its Git entries in `[external_cells]` and `[external_cell_calc]`.

### Share a transitive dependency

Suppose `a//lib:a` and `b//lib:b` both import a native module named `fmt`.
Each library lists the same target in its own BUCK file.

```python
# In repository a, lib/BUCK
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_module(name = "a", srcs = ["a.cppm"], deps = ["fmt//:fmt"], visibility = ["PUBLIC"])
```

In repository b, use the same dependency for `cxx_module(name = "b", ...)`.
The application can now use `deps = ["a//lib:a", "b//lib:b"]`. If it also
writes `import fmt;`, add `"fmt//:fmt"` to its direct dependencies unless a
library deliberately [forwards the target](modules.md#module-visibility-and-dependency-forwarding).

Register `a`, `b` and `fmt` once each in the application's root
`.buckconfig`, following the `calc` example above. Buck2 resolves
[external cells](https://buck2.build/docs/users/advanced/external_cells/)
at the project root. Each library can pin fmt for standalone development.
The application chooses one revision compatible with both libraries and
provides the rule cell and toolchain for the whole build. If the libraries
require incompatible APIs, update or patch one of them before changing the pin.

When b calls the same target `formatting//:fmt`, give it a second name in
the root configuration. Keep just the `fmt` cell and its Git pin.

```ini
[cell_aliases]
formatting = fmt
```

A cell alias preserves the package path and target name. Two distinct cells
at the same Git commit still define different targets. If both provide
`fmt`, the module planner reports both labels even when the imports are
private. Check the configured target and its paths from the application.

```sh
./buck2 cquery 'filter("^fmt//", deps(//app:app))' -m release
./buck2 cquery 'allpaths(//app:app, fmt//:fmt)' -m release
```

Both paths share the BMI and link inputs for the same configuration and
link variant. Debug and Release can build separately. For process-wide
state shared by multiple dynamic libraries, see [shared libraries](linking.md#linux-shared-libraries).

## Adapt a library in a local cell

An upstream project can publish C++ sources without a compatible BUCK
target. Keep the adaptation in `vendor/api/BUCK`. Within one application,
refer to it as `//vendor/api:api`. If several libraries already depend on
`api//:api`, add `api = vendor/api` under `[cells]` in the root
`.buckconfig` and use that label throughout the graph. To build or check
that target directly, register its platform just as for a
[Git cell](#import-a-library), for example
`target:api//...->prelude//platforms:default`.

Suppose the upstream Git tree contains `src/api.cppm` and headers at
its root. Pin a full Git commit and list the files needed by the
module in `git_fetch.sub_targets`. Replace the URL and revision below
with the actual values.

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

git_fetch(
    name = "source",
    repo = "https://example.org/team/api.git",
    rev = "<full-commit-id>",
    sub_targets = ["src/api.cppm"],
)

prebuilt_cxx_library(name = "headers", header_only = True, header_dirs = [":source"])

cxx_module(
    name = "api",
    srcs = [":source[src/api.cppm]"],
    deps = [":headers"],
    visibility = ["PUBLIC"],
)
```

`:source` supplies the whole checkout. Each entry in `sub_targets`
also exposes one path. A library with public headers under `include/` can
add `"include"` to the list and set `header_dirs = [":source[include]"]`.

## Build fmt from source

Save the following as `vendor/fmt/BUCK`. Prelude's `http_archive` downloads
the archive on demand, checks its SHA-256 and strips the top directory.
Its `sub_targets` dictionary groups files by purpose. The two source files
get separate compile actions. Publishing the `include` directory lets
consumers write `#include <fmt/format.h>`.

```python
http_archive(
    name = "source",
    urls = ["https://codeload.github.com/fmtlib/fmt/tar.gz/refs/tags/12.2.1"],
    sha256 = "449374d74f31b67796dece454d59b93e6f1538efcce0e9ac78000c98142c139e",
    strip_prefix = "fmt-12.2.1",
    sub_targets = {
        "srcs": ["src/format.cc", "src/os.cc"],
        "headers": ["include"],
    },
)

prebuilt_cxx_library(
    name = "headers",
    header_only = True,
    header_dirs = [":source[headers]"],
)

cxx_library(
    name = "fmt",
    srcs = [":source[srcs]"],
    exported_deps = [":headers"],
    visibility = ["PUBLIC"],
)
```

### Link the application

For a quick check, replace `app/BUCK` and `app/main.cc` in a disposable
[starter project](README.md#start-a-project) with the following files.

```python
# app/BUCK
cxx_binary(name = "app", srcs = ["main.cc"], deps = ["//vendor/fmt:fmt"])
```

```cpp
// app/main.cc
#include <fmt/format.h>

int main() { return fmt::format("{}", 42) != "42"; }
```

Run `./buck2 run //app:app -m release` from the project root.
The program exits successfully when the formatted string matches.

## Apply a patch

To patch the [fmt example](#build-fmt-from-source), rename the
`http_archive` target to `upstream` and move its output groups to the
following `genrule`. Keep the `cxx_library` unchanged. Commit `fix.patch`
next to `vendor/fmt/BUCK` with paths relative to the extracted tree,
such as `a/include/fmt/base.h` and `b/include/fmt/base.h`.

```python
genrule(
    name = "source",
    srcs = ["fix.patch"],
    cmd = """
        cp -R "$(location :upstream)/." "$OUT/" &&
        patch --batch --forward -s -d "$OUT" -p1 < "$SRCDIR/fix.patch"
    """,
    outs = {
        "srcs": ["src/format.cc", "src/os.cc"],
        "headers": ["include"],
    },
)
```

Install GNU `patch` on the execution host. The genrule patches its own
copy. Editing `fix.patch` leaves the archive action unchanged. To verify
which actions ran, repeat the build with the same configuration and
inspect `./buck2 log what-ran --skip-cache-hits`.

## Use a local archive

For an archive already in the package, replace the `http_archive` in the
fmt example with Prelude's `extract_archive`. Buck2 tracks the local file
as a source input. Verify its provenance when bringing it into the project.

```python
extract_archive(
    name = "source",
    src = "fmt-12.2.1.tar.gz",
    strip_prefix = "fmt-12.2.1",
    sub_targets = {
        "srcs": ["src/format.cc", "src/os.cc"],
        "headers": ["include"],
    },
)
```

## Choose the files to compile

Buck2 evaluates `glob()` while reading the package. Files from
`http_archive`, `extract_archive`, `git_fetch` and `genrule` become
available during execution. Use the declared subtargets even when a
previous build already downloaded the sources. For large file lists,
keep the paths in a local `.bzl` file next to the BUCK file.

A checkout or Git submodule in the workspace is available to `glob()`.
A nested BUCK file starts another package. If upstream ships its own
incompatible BUCK files, use a generated source tree to select the
files from your local package.

## System libraries

If the toolchain searches the system header and library directories,
a native library can publish the link requirement.

```python
cxx_library(
    name = "zlib",
    exported_linker_flags = ["-lz"],
    visibility = ["PUBLIC"],
)
```

## Prebuilt SDKs

For a prebuilt archive, use Prelude's `prebuilt_cxx_library`. Declare
its include directory and any macros the headers require.

```python
prebuilt_cxx_library(
    name = "sdk",
    static_lib = "lib/libsdk.a",
    preferred_linkage = "static",
    header_dirs = ["include"],
    exported_preprocessor_flags = ["-DSDK_ABI=2"],
    visibility = ["PUBLIC"],
)
```

Select inputs with `select()` when the vendor supplies different builds.
If a dependency requires its own build system, prepare the SDK in the
project and expose its files through the same Prelude target. For a
project-owned `genrule`, group the library and include directory with
`outs` and pass those subtargets to `static_lib` and `header_dirs`.
Check [binary compatibility](linking.md#binary-compatibility)
before adding a prebuilt dependency.

## External module sources

Compile interface sources with `cxx_module` under the consumer's
configuration. Select interface files from an archive with `sub_targets`
or list them directly from a local source tree. Provide their
generated headers as a native header dependency. A prebuilt library
can supply the implementation if the archive and local build agree
on ABI and each object has exactly one owner. Check for duplicate
interface objects before linking.
