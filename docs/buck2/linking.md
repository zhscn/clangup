# Linking and deployment

The module rules declare object files before the compiler reports the import
graph. Prelude can therefore plan the same archive and link strategies
as it does for ordinary C++ targets. Buck2 builds the BMIs and objects
when those links need them.

## Static libraries

Run these commands in the [starter](README.md#start-a-project).

```sh
./buck2 build '//math:math[static]' --show-output
./buck2 build '//math:math[static-pic]' --show-output
```

An archive contains the target's own objects. Depend on the target label
to retain its link dependencies and module information. Use a file
subtarget when a tool specifically expects the archive.

## Cache local archives and executable links

A cached object lets Buck2 skip compilation when a source change is reverted.
Reusing the archive or executable also saves the final archive or link step.
Each action needs permission to upload its own output.

| Local action | Upload policy |
| --- | --- |
| Module scan and compilation, including BMI output | Target `allow_cache_upload`, then the C++ compiler policy, then the Buck2 default |
| `std` and `std.compat` compilation | C++ compiler policy, then the Buck2 default |
| Module library archive | `archive_allow_cache_upload`, default `False` |
| `std` and `std.compat` archives | Enabled on both standard library targets |
| Module executable link | `allow_cache_upload`, default `False` |

An explicit `False` overrides an enabled default. For example, to allow
the following library and program to upload their local results, set

```python
load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")

cxx_module(
    name = "math",
    srcs = ["math.cppm"],
    allow_cache_upload = True,
    archive_allow_cache_upload = True,
)

cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = [":math"],
    allow_cache_upload = True,
)
```

Each switch applies only to that target. For example, enabling archive
uploads for `math` leaves the archive policy of `rules_cppm//:std` unchanged.
The workspace also needs an [execution platform with cache
uploads enabled](workspace.md#cache-local-builds).

## Link strategies and modules

The executable's `link_style` selects `static`, `static_pic` or `shared`.
The project default is `static`. Set `preferred_linkage` on a library
to require a particular form, or leave it at the Prelude default to let
the consumer choose. For example, in `app/BUCK` of the starter use

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = ["//math:math"],
    link_style = "shared",
)
```

Use `executable_name` to change the binary filename while retaining the
target label. Prelude handles `link_execution_preference` on both rules.
The binary also accepts `link_preference` and `prefer_stripped_objects`.
The library accepts `supports_stripping`. Prelude adds module objects via
`extra_link_input` after processing its own objects. As a result,
`[static][stripped]` and `[static-pic][stripped]` retain debug information
in module objects. For deployment, strip the final linked ELF file with
the appropriate toolchain utility. Both rules pass
`separate_debug_info` and `extra_dwp_flags` to Prelude. The selected
toolchain and link mode determine which debug outputs are available.

PIC can affect preprocessing, so a second scan with different PIC
flags can discover a different interface. Each `cxx_module` compiles
its units with `-fPIC` once per configuration. Static and shared links
reuse those objects and the same BMI. Prelude decides which variants
of ordinary C and C++ dependencies each link needs. Switching the link
strategy on a sibling executable leaves the module's compile flags alone.

Use `linker_flags` for a target's own link and `exported_linker_flags`
for consumer requirements. Prefer a dependency on a library target when
one exists. The [zlib example](../../internal/cmk/buckproject/example/vendor/BUCK) publishes `-lz`
for a library on the system search path.

Both module rules accept `link_ordering`, `post_linker_flags` and
`prefer_stripped_objects`. Use `post_linker_flags` for arguments that
must follow link inputs. On a library, `exported_post_linker_flags`
also reaches consumers and `local_linker_flags` applies to its own
shared link. `binary_linker_flags` applies to the executable.
`preferred_linkage`, `soname`, `link_whole` and exported link flags
belong on libraries. Use `use_archive` and `archive_contents` on the
library to select Prelude's object or archive handling.

Prelude consumers can request `ThirdPartyBuildInfo` or build
`//math:math[third-party-build]` for the library's native build tree.
`UnixEnvInfo` exposes the program by target name to Unix environments.
A consumer importing a named module still needs the module target in
`deps` to obtain its compiler-specific BMI.

## Linking re-exported modules

Suppose `types` exports `lookup()` and `net.cppm` contains
`export import types;`. After `import net;`, `main.cc` can call `lookup()`.
The compiled call references a symbol in `types` directly. A static link
can resolve it through the private dependencies of `net`. With shared libraries, Prelude
can leave a private dependency off the application's link line, resulting
in an undefined symbol.

Pair the [C++ re-export](modules.md#module-visibility-and-dependency-forwarding)
with `exported_deps` on the target that re-exports the module. Use the
same declaration for static and shared links.

```python
load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")

cxx_module(name = "types", srcs = ["types.cppm", "lookup.cc"])
cxx_module(name = "net", srcs = ["net.cppm"], exported_deps = [":types"])
cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = [":net"],
    link_style = "shared",
)
```

Use `deps` when only the implementation of `net` calls `lookup()`.
If the application independently imports `types`, it can declare its
own direct dependency. Check the link with a call to an out-of-line
function. A test using only constants can succeed without referencing
any library symbol.

## Linux shared libraries

Build `//math:math[shared]` to inspect the library. Use `./buck2 run //app:app`
to launch with the runtime files selected by Prelude. The Clang and GCC templates
set `runtime_dependency_handling = "symlink"` on the Prelude C++ toolchain.
This gives `cxx_binary`, `cxx_module_binary` and `cxx_test` the same default.
Pass `None` to `default_toolchains` or `gcc_toolchains` to keep the base
toolchain policy. A target can override the setting with its own
`runtime_dependency_handling` attribute. For inline tests, set it in
`test_kwargs`.

For deployment, inspect
`readelf -d` on the executable and each shared library. Preserve the
needed names, search paths and actual libraries behind symlinks.
An executable's RUNPATH only covers its direct dependencies. When a
shared module loads a sibling library from Prelude's symlink tree, give
the module its own `linker_flags = ["-Wl,-rpath,$ORIGIN"]`. This assumes
the two shared libraries will also be installed together.

Linking one static archive into multiple dynamic libraries can create
separate copies of global state. Choose a single shared owner when
those libraries must observe one process-wide instance.

## Stage a library for delivery

Use Prelude's `filegroup` to define the files a consumer receives. For
example, a package in `sdk/` can expose a C ABI from `api.cppm` with
`extern "C"` functions declared in `api.h`. Keep both libraries in the
same directory so the shared library can find its private dependency.

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_library(name = "core", srcs = ["core.cc"], archive_contents = "normal")
cxx_module(
    name = "api",
    srcs = ["api.cppm"],
    deps = [":core"],
    archive_contents = "normal",
    link_style = "shared",
    linker_flags = ["-Wl,-rpath,$ORIGIN"],
)

filegroup(
    name = "deliver",
    copy = True,
    srcs = {
        "include/sdk/api.h": "api.h",
        "lib/libapi.a": ":api[static]",
        "lib/libcore.a": ":core[static]",
        "lib/libsdk_api.so": ":api[shared]",
        "lib/libsdk_core.so": ":core[shared]",
    },
)
```

Build with `./buck2 build //sdk:deliver -m release -m no_lto --show-output`.
A normal archive carries its members. Disabling LTO keeps compiler-specific
intermediate code out of the shipped archives. Link static consumers with
`-lapi -lcore` in that order. Link dynamic consumers with `-lsdk_api` and
provide a search path from the executable to the installed library directory.
Test the result outside the workspace.

For larger header trees, `cxx_headers_bundle` collects transitive exported
headers. Its directory contains symlinks, so dereference them when staging
a portable package. For applications, Prelude's `DistInfo` exposes runtime
files and shared dependencies. The project decides which files to install,
strip or publish. A C++ consumer that imports a named module also needs
[the interface sources](dependencies.md#external-module-sources) built
with compatible settings.

## Binary compatibility

A module can load successfully even when its objects disagree with the
application about a type's layout. Keep the standard library, ABI macros
and layout options consistent across code that exchanges C++ types.
Use the [project toolchain](configuration.md#toolchain-arguments-and-features)
for shared settings. Publish any extra macros required by a textual
interface on the header library.

Clang diagnoses incompatible BMIs as it reads them. For a dependency
used only at link time, check its actual build settings and exercise
calls across the library boundary. Supply a real PIC archive in `static_pic_lib`
if a prebuilt library can enter a shared link.

## GNU BFD and indirect shared libraries

With `app → net → base → native` and shared linkage, BFD may need to
locate `libnative.so` while linking the executable, before the runtime
symlink tree is available. If BFD reports a missing indirect library,
list `:native` in the `exported_deps` of `base` when it belongs on the
consumer's link line. Use `exported_deps` on `net` for the re-export of
`base`. This also forwards public usage requirements. To keep a private
leaf internal, consider linking it statically into its owning library.
