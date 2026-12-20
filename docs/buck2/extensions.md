# Interoperability and extensions

## Prelude consumers

Use `cxx_library` and `prebuilt_cxx_library` directly in module `deps`.
Their native preprocessor information feeds module scanning and compilation.
The resulting objects enter Prelude's ordinary library or executable
constructor. This lets a `cxx_binary` link a module's implementation
through a header or a C ABI. If a source needs to write `import`, use
[the module rules](modules.md#choosing-a-target) for that source.

## Rust FFI

Register Prelude's `system_rust_toolchain` alongside `default_toolchains()`.
Expose a C ABI, give the two languages matching declarations and put
the library target in `deps`. The [FFI example](../../internal/cmk/buckproject/tests/ffi/BUCK.in)
links a Rust executable to a C++ module with a C entry point and a
C++ executable to a Rust library. Match the runtime libraries to the
final link driver. For example, the Rust link in the fixture receives
`-lc++` from the module's `exported_linker_flags`.

## Starlark module producers and consumers

Use a macro over `cpp_module` to adapt an upstream source layout. Select
sources with Buck2 output groups and pass dependencies through as labels.
A provider carrying only an archive cannot describe legal import names
or the private BMIs Clang needs to read a public interface.

[The module provider](https://github.com/zhscn/rules_cppm/blob/main/rules/providers.bzl) carries a dynamic
index and the source graph for tooling. Analysis declares object outputs
and passes them to the [Prelude constructors](https://github.com/zhscn/rules_cppm/blob/main/rules/native.bzl).
The [dynamic action](https://github.com/zhscn/rules_cppm/blob/main/rules/modules.bzl) reads P1689 scans
and the indices of direct module dependencies. It resolves imports and binds the object outputs to
compile actions in topological order. Changes to the internal providers
or Prelude constructors should be tested together with the pinned launcher.

## GCC backend

On x86-64 Linux, install GCC 16.2 with the matching libstdc++ development
files, GNU binutils and the GCC archive tools. Create a project with
`cmk new demo --buck2 --gcc`. The starter selects GCC for both
Prelude and named modules. Run these commands in the generated project.

```sh
./buck2 run toolchains//:doctor
./buck2 run //app:app
./buck2 test //math:math
./buck2 build //app:app -m asan
```

For an existing starter, copy [buck/gcc_modules/](../../internal/cmk/buckproject/gcc/buck/gcc_modules/)
and replace the toolchain registrations in `buck/toolchains/BUCK` with
the following. Replace `root` with the project cell name.

```python
load("@root//buck/gcc_modules:defs.bzl", "gcc_toolchains")

gcc_toolchains(prefix = "/usr", standard = "23")
```

Use the same `cpp_module`, `cpp_module_binary` and Prelude `cxx_library`
targets as in a Clang project. For example, a module can include a
generated header from a native dependency in its global module fragment.
Declare the header in the library's `exported_headers` and list the library
in the module's `deps`. Prelude also supplies its public macros and link
inputs. Use `exported_deps` for dependencies that consumers need directly.

Put C and C++ compile options in `compile_flags`, C++ ABI choices such as
`-D_GLIBCXX_USE_CXX11_ABI=0` in `cxx_flags`, and additional driver link
options in `link_flags` on `gcc_toolchains`. Individual targets can still
override flags. Keep ABI settings consistent across native sources, module
interfaces and installed libraries.

The GCC preset uses libstdc++ and BFD. BFD searches a static archive at
its position on the link line. The preset asks Prelude for topological
link order so both branches of a diamond precede their common archive.
When updating an existing project, copy the preset or set
`link_ordering = "topological"` on its `system_cxx_toolchain`.

The GCC preset honors compilation mode, sanitizers, exceptions, RTTI and inline tests.
Both LTO selections use GCC `-flto`, including the release preset.
LLVM runtime and libc++ hardening selections apply only to Clang.

Declare `rules_cppm//:std` for `import std;` or `rules_cppm//:std.compat` for
`import std.compat;`. The latter re-exports the former. Check that
`g++ -print-file-name=libstdc++.modules.json` resolves to a manifest
containing the required sources. The driver builds them with the project's
C++ flags. Clean after replacing a compiler or system headers in place.

GCC reports module edges through P1689R5 and textual includes through
makefile depfiles. The scan runs before the planner knows which modules
to map. GCC's default mapper can silently turn a textual include into a
header unit import if a previous build left a matching CMI in `gcm.cache`.
This can change conditional imports even when the source tree is unchanged.

During scanning GCC starts its own `g++-mapper-server` with `/dev/null`
as the repository root so it cannot load cached header units. The child
exits with the compiler. Install the helper alongside GCC and check its
path with `./buck2 run toolchains//:doctor`.

Each compile has a private mapper for the imported and
produced compiled module interfaces (CMIs). Keep GCC and Clang module
artifacts in separate graphs. The `[plan]` report marks an unimported
implementation partition as `gcc-partition` because GCC still writes its
`.gcm`. Clang-based lint requires Clang.
For [format checks](tools.md#optional-developer-tools), install `clang-format` under the configured prefix.

For a missing CMI, add `-flang-info-module-cmi` to the target's
`compiler_flags` and compare GCC's loaded paths with the target's
`[plan]` inputs. For link failures see [shared libraries](linking.md#gnu-bfd-and-indirect-shared-libraries).

Use the [integration environment](development.md#run-the-test-suite) in
`internal/cmk/buckproject` to test the GCC template.

```sh
RULES_CPPM_GCC=1 BUCK2="$PWD/template/buck2" python3 tests/integration.py -k test_gcc
```
