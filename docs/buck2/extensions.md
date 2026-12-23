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
the library target in `deps`. The [FFI example](../../buck2/tests/ffi/BUCK.in)
links a Rust executable to a C++ module with a C entry point and a
C++ executable to a Rust library. Match the runtime libraries to the
final link driver. For example, the Rust link in the fixture receives
`-lc++` from the module's `exported_linker_flags`.

### Advanced Rust linking

When several C++ libraries consume Rust crates that share dependencies,
each Rust `staticlib` can bundle another copy of those dependencies.
For a single Rust delivery unit, [Cargo aggregation](../cmake/rust.md#aggregate-rust-dependencies-for-each-final-link)
works well. If executables and tests need different subsets of the graph,
Prelude can supply individual Rust libraries to the native linker. This
keeps each component's dependencies on its own target.

In `buck/toolchains/BUCK`, register the Rust toolchain alongside the
starter's existing toolchains. If a Rust toolchain is already registered,
edit that declaration and remove any `nightly_features = False` setting.

```python
load("@prelude//toolchains:rust.bzl", "system_rust_toolchain")
load(":defs.bzl", "default_toolchains")

default_toolchains()

system_rust_toolchain(
    name = "rust",
    default_edition = "2021",
    advanced_unstable_linking = True,
    visibility = ["PUBLIC"],
)
```

The [pinned launcher](../../templates/buck2/common/buck2) bundles a Prelude that
can use a stable rustc with its matching target standard library. Prelude
sets [`RUSTC_BOOTSTRAP=1`](https://doc.rust-lang.org/unstable-book/compiler-environment-variables/RUSTC_BOOTSTRAP.html)
on compiler actions to enable unstable options and internal attributes.
It copies the system sysroot, supplies standard library crates explicitly
and links an allocator shim. These interfaces can change across Rust
releases. Test Rust and Buck2 upgrades together and run `./buck2 clean`
when replacing the system toolchain in place so the copied sysroot is
refreshed.

### Share a CXX bridge between entry points

In the `rust-cpp-demo` layout, the application uses the same
[bidirectional CXX declarations](../cmake/rust.md#bidirectional-cxx-calls)
for both backends. The Buck2 project declares these dependencies.

| Target | Rule and inputs |
| --- | --- |
| `:rust_rpc` | `rust_library` consuming generated protobuf bindings, tonic, Tokio and CXX |
| `:rust_cli` | `rust_library` depending on `:rust_rpc`, clap and CXX |
| `:generate` | `genrule` running a host `rust_binary` built with `cxx-gen` over both bridge declarations |
| `:bridge` | `cxx_library` compiling the generated `bridge.cc`, exporting the header directory and depending on `:rust_cli` |
| `:cpp_core` | `cxx_module` depending on `:bridge` and implementing the callbacks |

[Reindeer](https://github.com/facebookincubator/reindeer) can generate
third-party crate targets from the Cargo workspace ahead of time. Keep
first-party targets in the project. Compile the CXX runtime (`cxx.cc`)
with the same C++ toolchain as the bridge. Declare the generated header
directory as a build input so module scans can read it before compilation.

With these libraries in place, the entry point is a top-level target choice.
The example uses `static_pic` for a Linux PIE and LLD to resolve backward
archive references from the bridge into the module.

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(
    name = "demo",
    srcs = ["main.cpp"],
    link_style = "static_pic",
    deps = [":cpp_core"],
)

rust_binary(
    name = "demo_rust",
    srcs = ["main.rs"],
    crate_root = "main.rs",
    link_style = "static_pic",
    deps = [":rust_cli", ":cpp_core"],
)
```

The C++ main imports the module and calls its entry point. The Rust main
calls `rust_cli::rust_main()` directly and needs `:cpp_core` to resolve
the handlers called through CXX. Keep target dependencies acyclic. Advanced
linking controls how Rust dependencies reach the link. Archive extraction
still depends on the [native linker](../cmake/rust.md#resolve-callbacks-in-static-archives).

Run the same integration test against both binaries using `sh_test` with
`$(location :demo)` or `$(location :demo_rust)`. Exercise error propagation,
disconnects and shutdown during streaming in both debug and release builds.
Inspect the final link arguments for separate CLI and RPC rlibs and a
single copy of each shared crate for the selected configuration.

## Starlark module producers and consumers

Use a macro over `cxx_module` to adapt an upstream source layout. Select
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

On x86-64 or ARM64 Linux, install GCC 16.2 with the matching libstdc++ development
files, GNU binutils and the GCC archive tools. Create a project with
`cmk new demo --buck2 --gcc`. The starter selects GCC for both
Prelude and named modules. Run these commands in the generated project.

```sh
./buck2 run //app:app
./buck2 test //math:math
./buck2 build //app:app -m asan
```

For an existing starter, merge the [GCC preset](../../templates/buck2/gcc/buck/)
into `buck/`. Keep the runtime defaults in `config/backend.bzl` together with
the matching registration in `toolchains/BUCK` and `toolchains/defs.bzl`.
For a machine-specific installation, set the absolute prefix in the
workspace's ignored `.buckconfig.local`.

```ini
[rules_cppm]
gcc_prefix = /opt/gcc
```

The default prefix is `/usr`. An explicit `gcc_toolchains(prefix = "...")`
in `buck/toolchains/BUCK` takes precedence over the local setting. Use the
same prefix for the compiler and the GCC archive tools.

Use the same `cxx_module`, `cxx_module_binary` and Prelude `cxx_library`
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

The GCC preset honors compilation mode, sanitizers, exceptions and RTTI.
Use `-m full_lto` for GCC `-flto`. The release preset enables it by default.
LLVM runtime and libc++ hardening selections apply only to Clang.

GCC resolves `import std;` and `import std.compat;` automatically. Check that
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
path with `g++ -print-prog-name=g++-mapper-server` using the selected driver.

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
`buck2` to test the GCC template.

```sh
RULES_CPPM_GCC=1 BUCK2="$PWD/../templates/buck2/common/buck2" python3 tests/integration.py -k test_gcc
```
