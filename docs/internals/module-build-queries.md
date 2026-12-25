# A query model for C++ module builds

**Start with an independent package tool and stock Buck2.** The proposed
tool prepares a locked workspace when dependencies change. Developers
then use ordinary Buck2 targets for builds, tests and editor queries.
Prelude and rules_cppm already handle native linking and module compilation.
Consider a [dedicated C++ planner](#what-a-dedicated-c-planner-buys)
when distribution needs a single view of the configured toolchain or
when a compiler scan can eliminate significant planning work.

The key question is **when a dependency becomes known**. A package author
can declare that `net` may use `tls`. Only a compiler scan with the right
generated headers and flags can tell whether a particular translation
unit imports it. A link may still need TLS symbols even if no unit imports
a TLS module.

| Reader | Start here |
| --- | --- |
| Package author | [Proposed manifest](#what-should-a-project-declare), [products and configuration](#products-and-configuration) and [project layouts](#recommended-project-layouts) |
| Workspace maintainer | [Configuration schema and constraints](#configuration-schema-and-constraints), [workspace layout](#workspaces) and [dependency preparation](#candidate-dependency-workflows-for-buck2) |
| Frontend developer | [Independent package tool](#an-independent-package-tool), [registry and lockfile](#candidate-registry-snapshots-and-lockfile) and [archive cell experiment](#http-archive-cell-experiment) |
| Rule or tool author | [Ordinary rules](#where-buck2-draws-the-boundary) and [late analysis in BXL](#selecting-a-target-after-reading-an-artifact-in-bxl) |
| Library distributor | [Candidate distribution policy and ABI ownership](#candidate-distribution-policy-and-abi-ownership) and [native providers](#a-common-native-build-model) |
| Engine developer | [Workspace queries](#candidate-workspace-extension-on-dice), [module planning on DICE](#a-directly-queryable-module-planner-on-dice) and [evaluation criteria](#choosing-an-implementation) |

The proposed frontend defines the manifest, layout conventions and
the `cpp.*` and `native.*` rules used in the examples.
The [current Buck2 workflow](../buck2/README.md) uses `BUCK` files, Prelude
and rules_cppm. The [Buck2 Extension Language (BXL) example](#selecting-a-target-after-reading-an-artifact-in-bxl)
runs on Buck2 independently of the proposed frontend.

## What should a project declare?

A **package** is versioned and distributed as a unit. A **component** groups
sources and their requirements. A **product** is what a consumer selects.
A library component can supply a product directly, and a product can group
several components. A **named module** is what a C++ source imports. Each
translation unit (TU) has its own compile inputs. A project can use one
target per module when that gives a useful visibility or configuration
boundary. A binary module interface (BMI) is the compiler's representation
of an importable unit. A provider is a typed result that one rule makes
available to another.

### A library author

Consider a hypothetical release of `mbytes` with one public module, two
implementation partitions and a dependency on `merror`. The standard rules
can infer a single library from this layout.

```text
mbytes/
├── package.toml
├── src/
│   ├── mbytes.cppm
│   ├── buffer.cc
│   └── storage.cc
└── tests/
    └── buffer_test.cc
```

The author writes one manifest.

```toml
[package]
name = "mbytes"
version = "0.1.0"
standard = "c++20"

[dependencies]
merror = "0.1.0"
```

The default library product has the package name. Its primary interface
declares `export module mbytes;`. The proposed scanner associates the
implementation partitions with that module. The standard rules build `buffer_test.cc` as
a separate executable that consumes the library.

The manifest declares the minimum language level. The root project chooses
a compatible configuration for the graph, including the toolchain, C++
runtime, instrumentation and link strategy. If a requirement cannot be met,
the diagnostic should name both the package and the conflicting setting.

### A consumer

An application adds the package to its own manifest.

```toml
[dependencies]
mbytes = "0.1.0"
```

Its `src/main.cc` can then use the library.

```cpp
import mbytes;

int main() {
    auto buffer = mbytes::bytes_mut::allocate(4096);
    return buffer.empty() && buffer.capacity() == 4096 ? 0 : 1;
}
```

The resolver selects a release and records it in the [workspace lockfile](#replaying-a-locked-graph).
The default rules connect the application to the library product. If
`mbytes` needs `merror` internally, the build supplies the files needed to
load `mbytes`. Directly writing `import merror;` in the application requires
a direct dependency or an explicitly forwarded module. A C++ `export import`
controls which declarations an importer sees.

## Products and configuration

**Consumers choose products. The root project chooses how to build them.**
Use a product when adding a dependency gives the caller another library or
interface and leaves existing producers unchanged. Use configuration when
the choice changes how an existing producer or its consumers interpret the
same source. The proposed manifest has no separate feature switches.

### Selecting formats in reflect-cpp

Suppose library A reads JSON and library B reads YAML. Both use reflect-cpp.
The proposed registry adapter exposes each format as a product. A requests
only the JSON product in its own `package.toml`.

```toml
[dependencies]
reflectcpp = { version = "0.27.1", products = ["json"] }
```

B requests `products = ["yaml"]` on its dependency. An explicit list
replaces the default selection. Omitting it selects the package's default
product, as in the [mbytes example](#a-consumer). A package that needs
both formats can request `products = ["json", "yaml"]`.

```text
application
├── A → deps//reflectcpp:json
│       ├── :core
│       └── bundled yyjson
└── B → deps//reflectcpp:yaml
        ├── :core
        └── yaml-cpp
```

The resolver selects one compatible release and adapter revision. It
prepares the union of the requested products and their dependencies.
Each consumer keeps its own edges. A still depends only on
`deps//reflectcpp:json` when B joins the application. Both formats reuse the
same configured `:core`. A workspace that requests only JSON can omit
yaml-cpp entirely.

The adapter splits the upstream library into Prelude `cxx_library`
targets. Both format targets list `:core` in `exported_deps`. That target
compiles `src/reflectcpp.cpp` and supplies the common headers. The adapter
assigns the upstream [JSON sources](https://github.com/getml/reflect-cpp/blob/7dd57e71f2dc9b9f6554461aa6c2c6d8afc16019/CMakeLists.txt#L276-L294)
(`src/reflectcpp_json.cpp` and bundled `src/yyjson.c`) to `:json`.
It assigns [`src/reflectcpp_yaml.cpp` and yaml-cpp](https://github.com/getml/reflect-cpp/blob/7dd57e71f2dc9b9f6554461aa6c2c6d8afc16019/CMakeLists.txt#L451-L458)
to `:yaml`. If the adapter also offers Avro, CBOR or UBJSON, factor the
[shared JSON implementation](https://github.com/getml/reflect-cpp/blob/7dd57e71f2dc9b9f6554461aa6c2c6d8afc16019/CMakeLists.txt#L96-L100)
into one internal target. A dependency on that implementation need not
expose the JSON product to the consumer.

### Keeping public types consistent

The same library illustrates where product selection falls short.
Defining `REFLECTCPP_USE_STD_EXPECTED` changes
[`rfl::Result<T>`](https://github.com/getml/reflect-cpp/blob/7dd57e71f2dc9b9f6554461aa6c2c6d8afc16019/include/rfl/Result.hpp#L20-L38)
from the library's own type to `std::expected<T, rfl::Error>`. Two
consumers that disagree can compile incompatible declarations for the
same library. Adding B must never switch A to a different result type.

The root chooses one result type for all targets sharing that interface
in a program. To make that decision, the maintainer needs to know which
settings a transitive dependency exposes and which values its callers
require.

## Configuration schema and constraints

**A package publishes its choices, consumers declare requirements and
the project selects values.** The proposed `pkg resolve` command collects
these declarations from the resolved product graph. A maintainer can
inspect the available settings before editing the project configuration,
even when the application has no direct dependency on reflect-cpp.

### Exporting a setting

The package author or registry adapter lists public settings in
`package.toml`. Each enum has a finite set of values and a default from
that set. The following example also gives the minimum language mode for
each alternative that needs a newer standard.

```toml
[configuration.result]
type = "enum"
values = ["builtin", "std_expected"]
default = "builtin"
min_standard = { std_expected = "c++23" }

[configuration.reflection]
type = "enum"
values = ["builtin", "cpp26"]
default = "builtin"
min_standard = { cpp26 = "c++26" }
```

The package owns the names and defaults. The adapter keeps compiler flags,
private implementation choices and the mapping to upstream macros in
Starlark. Only choices that the root may need to coordinate across targets
belong in the schema.

### Declaring a requirement

Suppose A uses an operation that requires the `std::expected` version of
`rfl::Result`. A records the requirement next to its product selection.

```toml
[dependencies.reflectcpp]
version = "0.27"
products = ["json"]

[dependencies.reflectcpp.requires]
result = "std_expected"
```

The requirement applies when the consuming product participates in the
build. A consumer that supports either representation omits `requires`.
The frontend checks each key and value against the selected package's
schema and keeps the requesting dependency path for diagnostics.

### Discovering and selecting values

After resolving versions and products, `pkg resolve` emits the merged
schema and the requirements on each dependency edge as workspace metadata.
It also prints a summary for the maintainer. A setting appears once per
resolved package even if several products use it.

```text
reflectcpp.result       builtin (default) | std_expected (C++23)
  application → A → reflectcpp:json requires std_expected
reflectcpp.reflection   builtin (default) | cpp26 (C++26)
```

The maintainer can set just the required override in the workspace's
`toolchain.toml`. The frontend leaves this file under project control.

```toml
[build]
standard = "c++23"

[packages.reflectcpp]
result = "std_expected"
```

For each requested program and [build configuration](#configuration-and-reuse),
the frontend and build rules apply the following checks before compilation.

1. Use the project's explicit value or the package default. Report unknown
   settings and invalid values, including stale overrides after an upgrade.
2. Check the value against every active requirement on the shared package.
   A requirement validates the choice. It never overrides the default or
   edits the project. With the default above, A's requirement fails until
   the project selects `std_expected`.
3. Check the language mode and have the adapter verify the relevant
   toolchain capability. For example, `cpp26` also requires a compiler
   that implements the reflection facilities the library uses.

If B requires the built-in result type in the same program, changing the
project value cannot satisfy both callers. Report the two paths together.

```text
Incompatible requirements for reflectcpp.result
  application → A → reflectcpp:json requires std_expected
  application → B → reflectcpp:yaml requires builtin
```

Independent programs can choose different values using the same lockfile.
Configuration may select implementation files or targets already available
in the workspace. Adding an external package such as yaml-cpp requires a
product dependency, so the resolver can finish before the project chooses
settings.

## Recommended project layouts

Choose the layout by the interface consumers use. Put importable C++
interfaces alongside their implementation in `src/`. Put headers that
consumers include under `include/`. A package can offer both through one
library. The standard Starlark rules interpret these paths relative to
the directory containing `package.toml`. A package can use an
[explicit BUILD file](#when-a-project-needs-a-build-file) to keep an
existing source tree or split sources across products.

| Path | Default role |
| --- | --- |
| `src/<name>.cppm` | Conventional location of a named module's primary interface |
| `src/**/*.cppm` | Module units, including interface partitions |
| `src/**/*.cc`, `src/**/*.cpp`, `src/**/*.c` | C++ or C sources, including C++ implementation units and partitions |
| `src/main.cc`, `src/main.cpp` or `src/main.c` | Application entry point, excluded from library sources |
| Headers under `src/` | Private inputs for this package |
| `include/` | Public include root, with package-qualified header paths |
| `tests/*_test.cc` | One integration test executable per matching file |
| `examples/*.cc`, `benches/*.cc` | One example or benchmark executable per file |

The examples use `.cc` for C++ entry points. The same conventions apply
to `.cpp`. Recursive discovery stops at nested package roots. Generated
files enter through declared generator outputs. Changes to directory membership
invalidate the affected source listing, so adding a file can change the
inferred targets even when the manifest stays unchanged.

### Module-native libraries

The [candidate distribution policy](#candidate-distribution-policy-and-abi-ownership)
defaults to [one named module](#a-library-author) for a cohesive library.
Use partitions to split the implementation across translation units.
When consumers need separate import names, one library can still provide
several modules. For example, a `network` library could use this tree.

```text
network/
├── package.toml
└── src/
    ├── net.cppm
    ├── net.http.cppm
    ├── net.tls.cppm
    ├── http/
    │   ├── parser.cc
    │   └── connection.cc
    └── tls/
        └── context.cc
```

The directories group related files for readers. The declaration
`module net.http:parser;` assigns `parser.cc` to the `net.http` module.
Moving it within `src/` preserves that ownership. A scanner also checks
ordinary C++ sources for imports, including the application entry point.

By default the library exposes its primary modules. Partitions stay
within their owning module. To expose only selected names, list them in
`package.toml`.

```toml
[library]
modules = ["net", "net.http"]
```

Here `net.tls` remains available inside the library. A consumer can
load its BMI if required by a public interface, but cannot directly
import it through this dependency. The list also lets the build advertise
names before scanning. The scanner verifies the advertised names. When
the list is omitted, discovering all names can require scanning the
package's candidate units before answering the first lookup.

### Traditional and header-only libraries

For a traditional library, preserve the include spelling consumers
already use. A consumer of this package writes `#include <codec/frame.h>`.

```text
codec/
├── package.toml
├── include/
│   └── codec/
│       └── frame.h
├── src/
│   ├── frame.cc
│   └── detail.h
└── tests/
    └── frame_test.cc
```

The library compiles `frame.cc` with access to `detail.h` and exports
only `include/` as a header search path. A public header that
includes another header must make it reachable through the public include
root or an explicitly forwarded dependency. In particular, naming a
directory `include/codec/detail/` does not make its contents private.

A header-only library can omit `src/` entirely. It contributes the public
header tree and any required dependencies. There is no local object to
archive. A wrapper that calls a system library can still have a
[native link requirement](#adapting-a-traditional-dependency).

### Hybrid libraries

Some libraries expose both modules and headers. For example, a logging
library can export its functions from `src/logging.cppm` and define
call-site macros in `include/logging/macros.h`. A consumer selects one
library and can use both interfaces.

```cpp
import logging;
#include <logging/macros.h>
```

The import makes exported declarations available. The header supplies
the macros. Headers used only in the global module fragment can stay
under `src/`. If a binary SDK rebuilds that
interface downstream, the SDK must supply those inputs to the interface
build while keeping them out of the application's public search path.

### Applications and companion programs

The rules reserve the application entry point first, then group the
remaining sources according to the package's public interfaces.

| Entry point | Public headers or primary module | Inferred products |
| --- | --- | --- |
| None | Yes | One library, possibly header-only |
| One | No | One executable containing the package's sources |
| One | Yes | A library and an executable that links it |

A `server` package can keep its entry point in `src/main.cc`, its API in
`src/server.cppm` and its implementation in `src/listener.cc`. Another
package depending on
`server` receives the library. Running `server` selects the executable.

Tests, examples and benchmarks each supply their own entry point and
depend on the package library when one exists. Moving reusable
logic into that library lets them exercise the same implementation as
the application. Use explicit targets when discovery finds multiple
application entry points, finds neither an entry point nor a public
interface, or when a companion program needs its own group of sources.

### Workspaces

Use a workspace to build several packages together. The root owns the
lockfile and shared configuration. Each member keeps its manifest and
can choose a module-native, traditional or hybrid layout independently.

```text
storage/
├── package.toml
├── package.lock
├── toolchain.toml
├── libs/
│   ├── mbytes/package.toml
│   └── network/package.toml
├── apps/
│   └── server/package.toml
└── vendor/
    └── rocksdb/BUILD
```

The root manifest chooses the member paths and can set shared dependency
versions. Here `libs/` and `apps/` are project choices. The RocksDB
overlay is separate from the workspace members.

```toml
[workspace]
members = ["libs/*", "apps/*"]

[workspace.dependencies]
fmt = "12.2.1"
```

The server opts into the local members and the shared version of fmt in
`apps/server/package.toml`.

```toml
[package]
name = "server"
version = "0.1.0"

[dependencies]
mbytes = { workspace = true }
network = { workspace = true }
fmt = { workspace = true }
```

The resolver looks up member packages by manifest name and external
dependencies in the root's shared declarations. It reports ambiguous
names at the root. Members share the resolved graph and can reuse build
results for matching configurations.

### When a project needs a BUILD file

The standard Starlark library implements these conventions. A package can
supply a `BUILD` file to declare targets explicitly in place of the inferred
ones. The manifest still owns dependency versions. Both paths produce the
same rule inputs, so an author can add a generator or split a library while
keeping the public product and import names stable.

Consider an application that imports `net`. One of the implementation
partitions of `net` conditionally imports `tls`. A generator supplies its
configuration header. A Rust crate supplies some native symbols through CXX.
Reading the source tree at project load time cannot determine the active
imports, and even a perfect import scanner cannot discover the Rust link
requirement.

Here the project keeps its entry point at the package root and defines a
library component and an executable. The generator and Rust bridge are
separate targets in the same package.

```python
cpp.library(
    name = "network",
    modules = ["net", "net.http"],
    srcs = glob(["src/**/*.cppm", "src/**/*.cc"]),
    headers = [":generated_config"],
    deps = ["//crypto:tls", ":rust_bridge"],
)

cpp.binary(
    name = "server",
    srcs = ["main.cc"],
    deps = [":network"],
)
```

The `modules` list advertises the two public names before the scanner
checks their declarations. An application that imports both selects
`network` once. In the proposed frontend, `@transport` selects the
default product of a manifest dependency and `@transport:network`
selects its named product. A handwritten `BUCK` file can reference the
same product directly as `deps//transport:network` under the
[single-cell layout](#one-cell-for-third-party-products).

### Adapting a traditional dependency

A registry can supply a versioned overlay for an upstream release that
uses another build system. The adapter author describes the upstream
layout once. For example, a header-only wrapper that calls liburing needs
both a public include path and a native dependency.

```python
cpp.library(
    name = "io_wrapper",
    public_headers = glob(["include/**/*.h"]),
    include_dirs = ["include"],
    deps = [":uring"],
)

native.system_library(name = "uring", libs = ["uring"])
```

The configured target environment supplies liburing. The adapter must
also forward any liburing headers required by the public wrapper. The
application uses the wrapper's ordinary package dependency. An adapter
for a prebuilt SDK can instead publish the supplied headers, libraries
and runtime files for each supported platform.

## Candidate registry snapshots and lockfile

**Resolve against one immutable snapshot per registry. Restore a locked
workspace directly from the pinned source and overlay archives.** This
proposal covers source packages. The [binary SDK policy](#candidate-distribution-policy-and-abi-ownership)
addresses a separate question of which library supplies object code.

Maintainers review package metadata, Buck2 build files and patches in Git.
CI publishes the data clients need to static HTTP storage such as R2.
Clients can resolve a release locally without retrieving Git history.
As with [vcpkg port versions](https://learn.microsoft.com/en-us/vcpkg/users/versioning),
an adapter can change independently of its upstream source. For example,
`fmt@12.2.1#2` can fix a Buck2 dependency while reusing the source archive
from `fmt@12.2.1#1`. Once published, each revision keeps its original inputs.

Start with explicit release selections. If two workspace members pin
different releases of the same library, report both dependency paths.
The maintainer can update the members to share a workspace pin. Only
interpret ranges for packages with a declared version policy. A lockfile
is useful even with exact versions because it also pins transitive edges,
source digests and adapter revisions. A version match alone says little
about [binary compatibility](#three-kinds-of-reuse).

### Publish a consistent index

Suppose `A 1.2` depends on `B >= 1.1`. With independently cached package
entries, a client might see the new A while its copy of B still ends at
1.0. The [Cargo sparse index RFC](https://github.com/rust-lang/rfcs/blob/master/text/2789-sparse-index.md#dealing-with-inconsistent-http-caches)
describes this failure mode. For a small curated registry, start with one
compressed index containing all versions, adapter revisions, dependency
constraints and archive digests. The larger initial transfer buys local
resolution and a consistent view of the available releases.

Each release or adapter lists its products, identifies the default and
declares which packages and products each one requires. The index includes
the [public configuration schema](#configuration-schema-and-constraints)
and the requirements on these edges. The resolver can follow the edges
and report the available settings before evaluating Starlark.
The adapter keeps internal targets such as reflect-cpp's `:core` private.

```text
registry/
├── latest.json
├── snapshots/<sha256>.json.zst
├── sources/<sha256>.tar.zst
└── overlays/<sha256>.tar.zst
```

Only `latest.json` changes in place. It identifies the snapshot by the
SHA-256 digest of its compressed bytes. The example abbreviates digests.

```json
{
  "schema": 1,
  "snapshot": "sha256:8b3e...",
  "published_at": "2026-12-24T12:00:00Z"
}
```

1. Upload the source archives and overlays. Each overlay contains the
   build files, patches and their application order. Name each archive
   by the digest of the exact bytes served to clients.
2. Generate and upload the immutable snapshot. Verify that every referenced
   archive is retrievable and matches its digest.
3. Replace `latest.json` last. Serialize publishers or use a conditional
   write against the previous pointer so concurrent releases cannot silently
   overwrite each other. If publication fails before this step, the previous
   snapshot remains current.

The client reads the pointer once per resolution and verifies the selected
snapshot before using it. A stale pointer selects an older, consistent
snapshot. If an object is missing or corrupt, retry that digest from a
configured mirror or report the failure. Restart resolution explicitly
to change snapshots. Retain older snapshots while cached pointers can
reference them, and retain archives for the lifetime of supported locks.

If full downloads become expensive, the snapshot can instead map package
name ranges to immutable index shards. Fetch only the required shards
and verify each digest against the same snapshot. Unchanged shards remain
reusable across releases. The lockfile and archive paths stay the same.

### Replaying a locked graph

The workspace owns one `package.lock`. It records the resolved graph and
the exact inputs for each external package. The following excerpt shows a
leaf dependency and its adapter revision.

```toml
schema = 1
manifest_digest = "sha256:192c..."

[[package]]
registry = "default"
name = "fmt"
version = "12.2.1"
revision = 2
source = "sha256:a4dc..."
overlay = "sha256:79e1..."
dependencies = []
```

`manifest_digest` covers the workspace membership and the resolution inputs
from the root and member manifests, including version constraints, product
requests and version overrides. Changing a project setting in
`toolchain.toml` revalidates the configuration and leaves the lock valid.

Each dependency edge records the requesting product, the exact locked
entry by registry, package, version and revision, and the requested product
names after expanding defaults. This preserves the [reflect-cpp graph](#selecting-formats-in-reflect-cpp)
on replay. The lock can distinguish A's request for JSON from B's request
for YAML even though they share one package entry.

Reconstruct the schema and requirements from workspace manifests and the
manifests in pinned source or overlay archives. A change to a local
`requires` entry alone refreshes the metadata and diagnostics while
preserving the locked versions.

`registry` is a stable logical identity. The workspace maps it to a trusted
endpoint and optional mirrors, so a mirror change preserves the lock.
Packages that supply their own rules can omit `overlay`.

For a valid lock, look up each archive by digest in the local cache and
download only missing objects. Verify the bytes before extraction and
apply the pinned overlay. Key the prepared tree by both digests and the
extraction and patching policy. An overlay update can reuse the source
archive while producing a different tree. Restoring the graph requires
neither `latest.json` nor a historical index. A missing locked archive
is an error even when a newer revision exists.

### When the frontend contacts the registry

These commands illustrate the proposed frontend. The freshness interval
applies to the cached pointer. Immutable objects can be reused by digest.

| Request | Index access | Resolution |
| --- | --- | --- |
| `pkg resolve` | None with a valid lock. Otherwise apply the pointer freshness policy. | Resolve products and report the exported settings, defaults and dependency requirements. |
| `pkg sync` with a valid lock | None | Restore the locked graph and fetch missing workspace inputs by digest. |
| First sync or changed manifest inputs | Reuse a fresh pointer or revalidate it over HTTP. | Resolve locally and write a new lock after preparing the required inputs. |
| `pkg add fmt@12.2.1` | Apply the same freshness policy. | Resolve the changed requirements, retaining compatible locked entries where possible. |
| `pkg update` | Revalidate the pointer immediately. | Resolve against the selected snapshot and refresh the lock. |
| `pkg sync --offline` | No network access, including archive downloads. | Replay a valid lock or resolve from a cached snapshot. Report any missing inputs. |
| `buck2 build` in a prepared workspace | No registry index lookup | Use the pinned rules and dependency graph. Buck2 can still fetch external cells and action inputs. |

## Candidate dependency workflows for Buck2

**Resolve versions when dependencies change. Give Buck2 enough information
to declare targets before it needs their sources.** A workspace can start
with manually pinned versions and later use a resolver while keeping the
same labels in application code.

| Scope | What belongs there |
| --- | --- |
| Machine | Cached registry snapshots and immutable archives, reusable by digest across workspaces |
| Workspace | One resolved package graph, adapter revisions, selected products, per-consumer edges and exported configuration schema |
| Configured target | The selected toolchain, package settings, compiler inputs, BMIs and native outputs |

For example, a server may need both JSON and YAML while a client only
needs JSON. The workspace prepares both product declarations. A client
build can skip yaml-cpp compilation. Whether it also avoids downloading
yaml-cpp depends on when the adapter needs its source tree.

### An independent package tool

Use the same division of work as [Reindeer](https://github.com/facebookincubator/reindeer/blob/main/docs/MANUAL.md).
A separate command imports third-party dependencies before Buck2 loads the
project. Reindeer's `buckify` translates Cargo metadata into Buck rules,
with fixups for packages that need help. Its vendoring step is optional.
For C++, a library can ship its own `BUCK` files or a registry maintainer
can supply them in an overlay. In both cases the tool can install the
rules directly. Only [convention-based packages](#when-a-project-needs-a-build-file)
need a generated entry point.

The following commands illustrate the proposed workflow. Commit the
manifests and lockfile. A fresh checkout runs `pkg sync` before its first
build. Subsequent edits to local C++ files go straight to Buck2.

```sh
pkg add fmt@12.2.1
pkg sync
buck2 build //app:app
buck2 test //...
```

For a package whose build files use cell-relative labels such as
`//src:core`, give the package its own local cell. The tool can write
the following mappings to [`.buckconfig.d/pkg`](#when-sources-must-exist-before-loading).
The project keeps its root, Prelude and toolchain declarations.

```ini
[cells]
fmt = .pkg/packages/fmt
rules_cppm = .pkg/packages/rules_cppm/rules
```

The application can now load `@rules_cppm//:defs.bzl` and depend on
`fmt//:fmt`. Both branches of a diamond use the same cell for fmt.
For a catalog of adapters designed together, the [single-cell layout](#one-cell-for-third-party-products)
below keeps the cell map fixed and uses labels such as `deps//fmt:fmt`.
Choose the label layout once so that a change of download method preserves
the public names.

Keep the machine cache immutable. For each local cell, prepare a verified
tree, apply patches in lockfile order and install the build files before
exposing it to Buck2. Keep unchanged paths and files stable. Coordinate
updates with active builds so a scan and its compile see the same revision.
Generated trees and cell mappings can stay out of version control. CI can
require a valid lock and fail on a stale manifest before loading targets.

This workflow pays the cost of preparing every tree needed at load time
up front. If an adapter lists its inputs explicitly, it can leave source
downloads to [Prelude actions](#when-sources-must-exist-before-loading).
The tool can then sync only the adapter and its pins. Offline sync covers
the workspace inputs. An offline build also needs any deferred inputs.

### One cell for third-party products

Register a stable cell in the root `.buckconfig`. Each package gets a
directory within it. Adding a library then requires no change to the cell
map.

```ini
[cells]
root = .
deps = third-party
```

The following tree shows the layout with a resolver and local adapters.
The resolver writes a small file for each selected package under `lock/`.
For a manually pinned catalog, a single `packages.bzl` can replace the
manifest, lockfile, generated selections and update target.

```text
project/
├── .buckconfig
├── package.toml
├── package.lock
├── lock/
│   ├── reflectcpp.bzl
│   └── yaml-cpp.bzl
├── buck/pkg/BUCK
├── third-party/
│   ├── config/reflectcpp/BUCK
│   ├── reflectcpp/BUCK
│   └── yaml-cpp/BUCK
└── app/BUCK
```

The two candidates below differ in who records the selections and where
the adapters live. Both expose `deps//reflectcpp:json` to the application.
The public labels stay stable when a project changes how it obtains the
sources.

### Pinned Starlark catalog

For a small curated set of libraries, maintainers can pin the entire
adapter catalog as one [Git external cell](https://buck2.build/docs/users/advanced/external_cells/).
Keep the `deps` mapping above and add the following sections, substituting
the catalog URL and full commit ID. Buck2 supplies the contents of
`third-party` from that commit.

```ini
[external_cells]
deps = git

[external_cell_deps]
git_origin = https://github.com/example/cpp-registry
commit_hash = <full-commit-id>
```

The workspace maintains a data file with exact selections, including
transitive dependencies. For example, a catalog with a versioned
reflect-cpp adapter can look up the source digest from the pinned release.

```python
# packages.bzl
LOCK = {
    "reflectcpp": struct(version = "0.27.1", products = ["json"]),
}
```

The catalog's `reflectcpp/BUCK` loads the selection from the root cell.

```python
load("@root//:packages.bzl", "LOCK")
load("@deps//rules:reflectcpp.bzl", "declare_reflectcpp")

declare_reflectcpp(LOCK.get("reflectcpp"))
```

The macro returns immediately for an unselected package. Otherwise it
declares the selected products and their shared implementation targets.
Buck2 can list these targets before analyzing the C++ toolchain. The
catalog must already know how to build the selected versions.

Ordinary build-file evaluation can read the pinned data and declare
targets. Buck2 itself fetches the external cell. Looking up a registry
over HTTP, writing a lockfile or registering new cells requires a step
outside that evaluation. With manual pins the maintainer supplies the
dependency closure. A pure Starlark function can collect product requests
from an explicit list of members, check their version ranges against each
shared pin and report conflicts during loading. A root `.bzl` can load
that function from the catalog as long as the function's own imports
do not lead back to the root selections.

### Generate and commit the resolved graph

For a larger graph, follow [Reindeer's approach](https://github.com/facebookincubator/reindeer)
to importing Cargo dependencies. [Buck2's own bootstrap](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/docs/about/bootstrapping.md)
runs the generator before building. In the proposed C++ workflow, only
dependency maintainers and CI run the resolver. Everyone builds from the
checked-in graph.

1. A maintainer edits `package.toml` and runs the proposed
   `./buck2 run //buck/pkg:update` target. Its launcher can use a pinned
   executable distributed through DotSlash.
2. The resolver selects releases and products from the [registry snapshot](#publish-a-consistent-index).
   It writes `package.lock` and generates [per-package declarations](#limiting-invalidation-in-stock-buck2),
   configuration targets and local `third-party/*/BUCK` files from the locked inputs.
   Include any Starlark adapters and patch files needed by those rules.
3. Commit the manifest, lock and generated inputs together. CI regenerates
   them from the lock and checks for differences. The lock owns exact
   versions. The generated Starlark is a deterministic view of those choices.
4. Developers run `./buck2 build //app:app` or `./buck2 test //...` directly.
   The project can use native Buck2 platforms and modifiers for settings
   exposed by the [generated configuration targets](#map-package-settings-to-buck2).

This variant uses an ordinary local `deps` cell. A fresh checkout contains
all inputs needed for package loading. The cost is maintaining generated
files in version control. A project can also keep adapters in the pinned
catalog and generate only the workspace selections if that catalog
implements every locked adapter revision.

### Limiting invalidation in stock Buck2

**Keep one workspace lockfile and let each adapter load only its own
selection.** A single `packages.bzl` is convenient for a small catalog.
Every package that loads it depends on the whole Starlark module, even
when it only reads one dictionary entry. With a generated graph, the
adapter can instead use a file such as `lock/reflectcpp.bzl`.

```python
load("@root//lock:reflectcpp.bzl", "SELECTION")
load("@deps//rules:reflectcpp.bzl", "declare_reflectcpp")

declare_reflectcpp(SELECTION)
```

Generate the files deterministically. Keep unrelated entries, timestamps
and the workspace lock digest out of individual files. Preserve unchanged
files on disk and remove obsolete declarations when a package disappears.
Only emit a `load()` for an existing file. A fixed catalog that loads a
selection for every adapter needs a placeholder for unselected entries
or another lookup mechanism.

The granularity matters even when the compiler stays idle. Buck2 treats a
recomputed [Starlark import](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_interpreter_for_build/src/interpreter/calculation.rs#L207-L231)
as changed. After evaluating a `BUCK` file it can
[compare the resulting declarations](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_interpreter_for_build/src/interpreter/calculation.rs#L128-L159)
and stop invalidation before analysis.

The following comparison uses Buck2 `2026-12-19-4aa5b113` with one warm
daemon. Each layout has 32 packages consumed by a `filegroup` and one
unused package. Each package declares one `export_file` whose source
depends on its version. Counts cover the 32 consumed packages only.

| Selection read by each package | Unused pin changed, BUCK loads | Used pin changed, BUCK loads | Analyses and action events for a used pin change |
| --- | ---: | ---: | --- |
| One shared `packages.bzl` | 32 | 32 | 1 analysis, 1 action |
| One `.bzl` per package | 0 | 1 | 1 analysis, 1 action |
| One `read_root_config("pkg", name)` per package | 0 | 1 | 1 analysis, 1 action |

Changing the unused pin caused zero analyses and zero action events in
all three layouts. To reproduce, warm the targets, change the unused
selection, then change one consumed selection. Run the same build after
each edit. In `buck2 log show`, count `SpanStart` events for `Load`,
`Analysis` and `ActionExecution` by package. These counts measure
invalidation scope. The fixture performs no C++ compilation.

The configuration variant benefits from Buck2's
[per-property projection](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_common/src/legacy_configs/dice.rs#L350-L389).
Command-line overrides such as `-c pkg.fmt=...` can change the value, so
the generated workflow keeps exact selections in version-controlled
Starlark. A [workspace extension](#candidate-workspace-extension-on-dice)
could provide the same granularity directly from one resolved graph.

### When sources must exist before loading

If an adapter knows the source paths, declare
[`http_archive`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/http_archive/http_archive.bzl)
or [`git_fetch`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/git/git_fetch.bzl)
with file subtargets. A `genrule` can apply patches and expose the same
paths. For example, a module adapter can give `cxx_module` the sources
`[":src[json.cppm]", ":src[impl.cc]"]`. Buck2 fetches them before scanning.

If loading requires an upstream `BUCK`, a `.bzl` file or a directory
listing for `glob()`, provide the tree through an external cell or stage
it before loading the consuming package. The following entry points
support projects that need this extra step.

| Entry point | Behavior and tradeoff |
| --- | --- |
| `./buck2 run //buck/pkg:sync` followed by a normal build | A self-contained Prelude `sh_binary` can prepare the tree before the project's C++ toolchain exists. Keep its package and any enclosing `PACKAGE` files independent of the inputs it prepares. The next invocation sees the files. |
| `./buck2 build @//deps.py //app:app` | The [client's Python argfile handler](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_client_ctx/src/argfiles.rs#L246-L275) can run a helper that prepares sources and prints a `--config-file` argument. Every command relying on that argument must supply it, including queries. The helper runs outside DICE. |

If a helper must add cells, write complete sections directly to a
project file such as `.buckconfig.d/pkg`. The initial
[cell resolver skips includes](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_common/src/legacy_configs/cells.rs#L309-L320).
An included `[cells]` entry may appear in `buck2 audit config` while the
alias remains unknown to target loading. Check `buck2 audit cell` and
query an actual target in the new cell.

### HTTP archive cell experiment

A local extension to [Buck2's external cells](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/docs/users/advanced/external_cells.md)
tests whether Buck2 can defer fetching even the files needed by the package
loader. The `archive` origin below requires the experimental binary. Stock
Buck2 can use [prepared local cells](#an-independent-package-tool) instead.

```ini
[cells]
deps = vendor/deps

[external_cells]
deps = archive

[external_cell_deps]
url = https://example.org/codec.tar.zst
sha256 = <digest of the downloaded bytes>
strip_prefix = catalog
```

On first access, Buck2 verifies the download and extracts the complete
tar, tar.gz or tar.zst archive. The prototype accepts regular files and
directories. It rejects links, special files and paths outside the tree.
The materializer tracks one tree per digest under the build output
directory. Each cell exposes its selected subdirectory to `load()`,
`glob()`, source actions and `expand-external-cell`. Cells selecting
different prefixes can share one download. A warm tree can survive a
daemon restart. The prototype still requires a predefined cell map and
the archive must already contain the build files.

**The digest in a source path affects compilation.** To measure this,
serve a tar.zst archive over local HTTP. Put a module interface and an
implementation partition under `catalog/codec/`. Have their `BUCK` file
glob both files and load a macro from `@meta//:adapter.bzl`. Point `meta`
at the same archive with prefix `meta`. Build an application that imports
the module. Count HTTP GETs at the server and inspect compiler commands
with `buck2 log what-ran` after each change.

These observations use the archive extension on Buck2 `91a4d6e827`,
Linux x86-64, a warm daemon and GCC 16.2.1. The last row starts from a
warm build with the macro in its own archive. It keeps the source archive
and generated target declarations unchanged.

| Change | Archive GETs | Scan and compile commands |
| --- | ---: | ---: |
| Change the URL while retaining the digest | 0 | 0 |
| Add an unrelated README outside both prefixes in the shared archive | 1 | 5 |
| Add an unrelated text file to the separate macro archive | 1 | 0 |

The five commands were two scans, two module compilations and the
application compilation. Changing the digest changed the compiler's
input paths even though the C++ bytes were identical. Publish the catalog
separately from independently updated source packages. A single immutable
registry snapshot can still pin all of them. Separating downloads and
preserving stable compiler paths address different sources of invalidation.

## Implementing the design on Buck2

A package is a release boundary. A Buck2 package is a directory with a
build file. One release may span several such directories. The frontend
maps the products a user can select to stable labels. The standard rules
decide how many private targets implement each product.

```text
package.toml + package.lock + overlays
                 |
       prepare dependency declarations
                 |
    cell map + build files + configuration schema
                 |
         Buck2 configured targets  ←  project settings + toolchain
          /                     \
    build, run, test           BXL tools
          |                     |
    Prelude + rules_cppm  <-----+  request providers and artifacts
                 |
    DICE, action executor, cache and artifact storage
```

DICE is Buck2's incremental computation engine. It tracks the inputs
observed by configured targets, analysis requests and build actions.
The frontend can call the existing Buck2 CLI for local or remote builds
and leave caching, scheduling and artifact materialization to Buck2.

### Subsystems and implementation status

For a source package, the main work left is to resolve dependencies and
prepare the workspace. The frontend maps each product to a stable label.
Starlark macros and rules then describe the product's modules, native
dependencies and build outputs. The [ecosystem comparison](#what-other-ecosystems-teach-us)
explains the design choices behind this division.

| Subsystem | Design references | Implementation on Buck2 |
| --- | --- | --- |
| Package versions and dependency resolution | Cargo, Go Modules | The [candidate lockfile](#replaying-a-locked-graph) pins the resolved graph and adapter revisions. The frontend resolver remains to be implemented. |
| Registry and source cache | Cargo, Bazel | The [snapshot proposal](#publish-a-consistent-index) uses static HTTP storage. Prelude can fetch declared inputs on demand. [Load-time inputs](#when-sources-must-exist-before-loading) require earlier preparation. |
| Workspace organization | Cargo workspaces, Reindeer | The [package tool](#an-independent-package-tool) can prepare local cells or expose a catalog through [one dependency cell](#one-cell-for-third-party-products). The root registers the cells. |
| Incremental workspace updates | Buck2 configuration, DICE | [Per-package files](#limiting-invalidation-in-stock-buck2) limit re-evaluation today. [Workspace projections](#candidate-workspace-extension-on-dice) would let the engine track the same dependencies directly. |
| Products within a package | SwiftPM | The frontend maps [each consumer's selection](#products-and-configuration) to stable labels. Starlark declares the targets that implement them. |
| Package configuration | Conan options, Buck2 constraints | The frontend collects [exported settings and requirements](#configuration-schema-and-constraints). Project configuration selects values and Starlark maps them to rule attributes. |
| Several named modules in one library | SwiftPM, mcpp | A single `cxx_module` can publish several names and supply one archive or shared library. |
| Source or binary selection | Zig | Prelude source and prebuilt rules support both. The project selects a compatible variant through configuration. |
| Compiler metadata and compilation order | Rust | rules_cppm uses P1689 scans to schedule compilation and pass required BMIs to importers. |
| Interface and implementation separation | Java, Swift | C++ interfaces and partitions define visibility. The compiler determines which BMI changes invalidate importers. |
| Traditional C++ binary dependencies | Conan, CPS | Prelude can consume headers, libraries and runtime files. An adapter must translate external package metadata into rule attributes. |
| Native linking | Buck2 Prelude | Prelude handles archive creation, link ordering, shared libraries and runtime dependencies. |
| Incremental computation | DICE | Buck2 tracks configured targets, analysis results and actions through DICE. |
| Remote caching and execution | REAPI | Buck2 provides the client. The workspace selects execution platforms and the operator supplies the service. |
| Installation and publication | Cargo, mcpp | The [candidate distribution policy](#candidate-distribution-policy-and-abi-ownership) assigns interface objects to a library. The SDK format, installation layout and publication workflow remain open. |
| Developer tools | Cargo, rust-analyzer | [cmk](../buck2/tools.md) uses BXL and rule providers for compilation databases, module checks and editor inputs. |

### Prepare the workspace before loading targets

1. **Resolve releases and products.** Read the workspace members, version
   constraints, product requests and lockfile. [Replay a valid lock](#replaying-a-locked-graph) or
   resolve against a snapshot, selecting one version per dependency by
   default. A body edit in a local member should flow straight to Buck2.
2. **Make products addressable.** Assign each product a stable label.
   The root configures the complete cell map because external cells cannot
   add transitive external cells. Choose [when to fetch each source tree](#when-sources-must-exist-before-loading)
   according to which files Buck2 needs to declare targets.
3. **Expose a build file per Buck2 package.** For a manifest-only project,
   generate a small `BUCK` file that invokes the standard Starlark macros
   with resolved dependency labels. Buck2 also accepts a configured
   [build file name](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/docs/concepts/build_file.md#L78-L84)
   such as `BUILD`. The file still contains Starlark. Give explicit project
   rules precedence and keep generated files under frontend ownership.
   Regenerate only changed content and preserve the original source paths
   so file watching, editors and diagnostics agree.
4. **Load the targets.** Macros use directory listings to declare
   libraries, entry points and tests. The project selects toolchains and
   configurations. Keep generators that produce ordinary compiler inputs
   in the action graph so changing a generator does not rewrite the
   workspace.

A scan runs too late to introduce a new addressable label for `uquery`
or `cquery` in the same build. When names come from source contents, keep
the enclosing product label stable and publish a deferred module index.
If the project needs a target per name, declare those names up front or
index the sources before loading targets. A generated configuration header
can change imports, so the compiler still validates the configured graph.

### Optional dependencies during package loading

Buck2 must recognize every cell alias used in a dependency label while
loading a `BUCK` file. For example, suppose the workspace selected only
JSON and omitted the `yaml_cpp` cell. The following declarations in one
file prevent even `buck2 build //:json` from loading the package.

```python
cxx_library(name = "json")
cxx_library(name = "yaml", deps = ["yaml_cpp//:yaml"])
```

Buck2 [parses dependency labels](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_interpreter_for_build/src/attrs/coerce/attr_type/dep.rs#L23-L33)
as it processes rule attributes. It also processes
[every branch of a selector](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_interpreter_for_build/src/attrs/coerce/coerced_attr.rs#L107-L148)
before configuration chooses a branch. Putting the missing alias in an
inactive `select()` branch still produces `unknown cell alias`. Moving
YAML into a separate Buck2 package lets a direct JSON build skip that
file, but a recursive pattern such as `//...` can load it again.

Generate declarations only for the selected products and their required
targets. A handwritten adapter can instead call a Starlark macro with
the resolved product list and test `if "yaml" in products` before calling
`cxx_library`. Keep the prepared source tree reusable by storing that
selection in workspace-owned files. Use `select()` for configuration
choices among labels whose cells are already known.

### Map package settings to Buck2

The proposed frontend generates one Buck2 `constraint_setting` per
exported setting and a `constraint_value` for each allowed value. The
project's platform selects the validated values, including defaults.
The adapter can then use generated labels in `select()`. For example,
the target that owns reflect-cpp's public headers can set this attribute.

```python
exported_preprocessor_flags = select({
    "deps//config/reflectcpp:result_std_expected": ["-DREFLECTCPP_USE_STD_EXPECTED"],
    "deps//config/reflectcpp:result_builtin": [],
})
```

Both branches name declared values in the same `deps` cell as the library.
Listing both makes a missing platform setting visible instead of silently
selecting a different type. Prelude applies the definition to the header
owner and its header consumers. A module wrapper compiles its interface
and implementation with the same choice. Importers see the exported type
through the BMI. Code that also includes the headers needs the matching
definition.

### Map products to existing rules

| Request | Buck2 implementation | Work the frontend or rules must supply |
| --- | --- | --- |
| Headers, native sources or SDK | Prelude `cxx_library` and `prebuilt_cxx_library` | Map public headers, native requirements and runtime files |
| A named module with partitions | [`cxx_module`](https://github.com/zhscn/rules_cppm/blob/main/rules/defs.bzl) | Assign its units and declare visible dependencies |
| Several names in one library | [`cxx_module` with `modules`](https://github.com/zhscn/rules_cppm/blob/main/tests/network/BUCK) | List all primary names and supply their units together. Use separate targets for distinct visibility or compiler settings. |
| Application or test | `cxx_module_binary` for importers, Prelude for ordinary binaries and test runners | Choose entry points, configurations and test registration |
| Editor or diagnostic request | [cmk's BXL tools](../buck2/tools.md) and rules_cppm subtargets | Preserve the requested configuration and select only the needed outputs |
| Library distribution | Buck2 actions consuming configured artifacts | Define package metadata, interface object ownership and deployment layout |

For the [single-module example](#a-library-author), a macro can expand
the library to the following existing rule. Here the resolver maps
`merror` to a local workspace member. The application maps to a
`cxx_module_binary` with `//libs/mbytes:mbytes` in its `deps`.

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_module(
    name = "mbytes",
    srcs = ["src/mbytes.cppm", "src/buffer.cc", "src/storage.cc"],
    deps = ["//libs/merror:merror"],
    visibility = ["PUBLIC"],
)
```

For `libnetwork.a`, declare `modules = ["net", "net.http"]` and
`archive_contents = "normal"` on one `cxx_module`. Prelude embeds each
owned object once. Both names share compiler settings and a scan plan.
The rule publishes every primary it owns. To implement the
[manifest's public subset](#module-native-libraries), put `net.tls` in a
separate target and add it to `deps` on `network`. Its objects belong to
that dependency. Shipping all three modules in one archive while keeping
`net.tls` private requires a packaging rule to collect their owned objects.

### Integration sequence

Start with a local workspace and explicit module owners. Generate the same
targets that a small handwritten `BUCK` file would declare. Check that
`buck2 build`, `buck2 test` and editor queries agree on the configured
sources. Add locked dependencies and overlays at the workspace boundary.
Use [the native providers](#a-common-native-build-model) to package products
that combine several independently compiled targets.

Use a diamond dependency and a generated header as a recurring test.
Both branches should share one compatible producer. Changing the header
can switch an import. An object request should stop demanding the old
external interface, while a full link still honors declared native
requirements. Adding a shared sibling must preserve an existing producer's
compile flags at the same configuration.

To check the [dependency workflow](#candidate-dependency-workflows-for-buck2),
start with a pinned adapter that fetches a module interface and an
implementation partition. Use `buck2 targets` to inspect the product
before compiling it. Build an importer with Clang and GCC, then add an
unrelated product to the workspace selection. Query both labels, rebuild
the original importer under the same configuration and inspect
`buck2 log what-ran`. The extra product should introduce no compile or
download actions for that request.

## Candidate workspace extension on DICE

**Resolve the workspace as a whole and track what each consumer reads.**
A server can raise the minimum version of a library shared with a client.
The resolver needs both members' requirements to detect that change. The
client should still be able to reuse its build when the server updates a
dependency used only by YAML. One global resolution and several narrow
views of its result support both behaviors.

This proposal extends the engine that supplies inputs to Buck2's package
loader. It leaves C++ compilation and linking with Prelude and rules_cppm.
It can be evaluated independently of the [DICE module planner](#a-directly-queryable-module-planner-on-dice).

### Where the workspace enters DICE

At the start of a command Buck2 [reads the cell map](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_server/src/ctx.rs#L770-L791)
and [injects the resolver](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_interpreter_for_build/src/interpreter/interpreter_setup.rs#L30-L46)
into DICE. [`CellResolverKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_common/src/dice/cells.rs#L61-L82)
is an input to the transaction. Later alias lookups can address existing
cells. Adding a cell requires a new map.

The contents of an external cell can already be computed on demand.
[`GitFileOpsDelegateKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_external_cells/src/git.rs#L408-L466)
prepares a pinned checkout and returns a
[`FileOpsDelegate`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_common/src/file_ops/delegate.rs#L26-L78)
that serves file contents, directory listings and metadata. A candidate
extension would register one `deps` cell up front and route lookups under
`deps//reflectcpp` to a prepared package tree. A direct lookup observes
the entry for that package. A recursive query such as `deps//...` also
observes directory membership so it can discover a newly added package.

### Global resolution and per-package projections

Give each workspace a stable query key. Its computation reads the member
list, manifests, resolution policy and either a valid lock or an immutable
registry snapshot for an update. Track these as inputs to the query.
On a locked build, validate and replay the selected graph. An explicit
update can solve for new versions. The command atomically publishes the
replacement lock after validation, outside the cached computation.
Readers use one consistent snapshot throughout a transaction.

```text
ResolveWorkspace(workspace)
├── PackageSource(codec)  → Fetch(codec)  ← client and server
├── PackageSource(yaml)   → Fetch(yaml)   ← server only
├── ProductSet(codec)     → declare selected targets
├── Dependencies(codec, json) → JSON target edges
└── Dependencies(codec, yaml) → YAML target edges
```

Each branch runs only on demand. Use [`compute_opaque` and `projection`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/computations.rs#L81-L107)
to record a dependency on a particular view of the graph. The following
Rust sketch uses proposed keys.

```rust
let graph = ctx.compute_opaque(&ResolveWorkspace(workspace)).await?;
let source = ctx.projection(&graph, &PackageSource(package))?;
let overlay = ctx.projection(&graph, &PackageOverlay(package))?;
let tree = ctx.compute(&PrepareTree { source, overlay }).await?;
```

A [`ProjectionKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/projection.rs#L28-L78)
extracts a value synchronously. Separate asynchronous keys fetch archives,
extract files and apply patches. If resolution runs again, DICE can
compare the observed views with their previous values and stop propagation
where they agree.

| Proposed projection | What equality must cover | Reader |
| --- | --- | --- |
| `PackageSource(package)` | Pinned source identity and integrity data | Source fetch |
| `PackageOverlay(package)` | Adapter revision, overlay content and ordered patch inputs | Tree preparation |
| `ProductSet(package)` | Names of the products the workspace selected from this package | Adapter declaring targets |
| `Dependencies(package, product)` | Exact dependency identities, selected products and forwarding on this product's edges | Rule declaring direct dependencies |
| `ConfigurationSchema(package)` | Exported keys, allowed values, defaults and capability requirements | Project configuration |
| `Requirements(consumer, dependency)` | Constraints on this edge and their diagnostic origin | Validation of an active dependency |

Use stable package identities within the workspace and represent a missing
entry explicitly. Adding a previously absent package must invalidate a
lookup that returned absence. Normalize unordered sets before comparison
and preserve meaningful order such as patch application order. Including
the digest of the whole lock in every view would invalidate all readers
on every edit.

### What changes reach a build?

Consider a client using `codec:json` and a server using `codec:yaml`.
They share the codec source. Only the server needs a separate YAML library.

| Change | What the next client build observes |
| --- | --- |
| Add the server with a compatible codec requirement | The adapter may declare a new product. The existing JSON target can keep the same inputs and native dependencies. |
| Update only the YAML library | The codec source and JSON edges compare equal. The client does not request the YAML archive. |
| Raise the server's minimum above the locked codec version | Report the conflict on a locked build. If an update selects a new shared pin, both consumers observe it on their next requests. |
| Change only a patch | Reuse the upstream archive, prepare the affected tree again and compare the files the client reads. |
| Change the selected result type | Revalidate [active requirements](#configuration-schema-and-constraints) and configure affected targets again. The source lock stays valid. |

A changed package can trigger loading while the resulting targets stay
equal. A changed target can in turn reuse individual actions. For example,
if a new codec revision changes only an implementation partition, the
build may rescan and compile that partition, rearchive the library and
relink the application while reusing the interface BMI and importer object.
This depends on stable compiler inputs, including paths.

### Source trees and the bootstrap boundary

Workspace Starlark could describe a tree using a pinned download or Git
checkout, extraction, ordered patches and a build-file overlay. The host
would translate these operations into tracked queries. It must supply the
tools needed to prepare the tree. Building an extractor from a package
whose loading requires that extractor would introduce a cycle.

Publish an immutable tree only after verifying and preparing its inputs.
Serve `load()`, `glob()` and file lookups from that same tree for the
transaction. Track directory membership and missing files. The
[artifact path resolver](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_core/src/fs/artifact_path_resolver.rs#L72-L92)
must also give actions access to the exact bytes the loader observed.
The current [external source path](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_core/src/fs/buck_out_path.rs#L326-L351)
uses the cell origin. A multi-package cell needs a mapping that keeps
concurrent revisions separate and avoids changing unrelated source paths
when one package advances. This integration requires engine work.

Keep [ordinary archive actions](#when-sources-must-exist-before-loading)
for inputs needed only after loading. The [archive cell experiment](#http-archive-cell-experiment)
can serve a pinned catalog. The general extension also needs per-package
lookup, overlay composition and a way to expose prepared files to actions.

### Reproducing the projection experiment

Use the [standalone DICE setup](#reproducible-feasibility-check) with one
engine and branch across transactions. Inject integer minimum versions
for the client and server. Use zero for an absent server. For this small
model select the higher codec minimum, then read a separate YAML pin only
when the server is present. This models an update with compatible ranges.
It exercises invalidation independently of a production version solver.

1. Implement a projection returning the optional pin for one package.
   Key source reads by immutable identity and use distinct local files to
   represent the revisions. Log global resolution, projection, source read
   and product computation separately.
2. Request the client twice. Add a server with the same codec minimum,
   then change the YAML pin. Request only the client after each edit.
   Resolution and the codec projection can run again while the client
   product and its source read remain cached.
3. Request the server. It should read the current YAML revision and reuse
   the shared codec. Raise the server's minimum and request the client.
   The changed codec projection must now reach the client.

Use the [stock Buck2 comparison](#limiting-invalidation-in-stock-buck2)
to measure loading and analysis separately. The standalone model tests
the query dependencies. It does not exercise a Buck2 filesystem delegate,
network transfers or compiler actions.

## Choosing an implementation

### What a dedicated C++ planner buys

The main benefit of owning the planner is that package selection, module
lookup and linking can consult the same configured product. A unified
CLI, manifest-only projects and automatic source discovery are also
possible with a frontend that prepares ordinary Buck2 targets. Decide
which layer to own by identifying the decision that needs more information.

| Design | What it can decide | What the project must maintain |
| --- | --- | --- |
| Independent package tool with stock Buck2 | Resolve the workspace once, prepare overlays, and expose the selected products. Buck2 chooses configured targets and builds them. | Registry, lockfile, adapters and the mapping from product requirements to Buck2 settings. |
| Integrated C++ planner with an existing executor | Choose source or binary implementations, interface ownership and scheduling from one configured model. Generate the execution graph and explain the choices. | Compiler integration, native link planning, configuration semantics, SDK compatibility and the contract with the executor. |
| Direct queries on DICE | Discover a dependency after reading a scan during a normal build and decide which changes invalidate each consumer. | The planner plus filesystem tracking, execution, materialization, cache correctness, cancellation and integration with other languages. |

[mcpp](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/src/build/prepare/plan.cpp#L1122-L1141)
illustrates the middle choice. It plans C++ work for Ninja and uses
[xlings to manage installed packages and tools](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/docs/25-home-indices-and-store.md).
Owning the language model and owning the execution engine are separate decisions.

**Distribution and diagnostics.** A lock can pin a library release while
two consumers select different runtimes. An integrated planner can inspect
the actual target, toolchain and ABI requirements before choosing a binary,
falling back to source when available or explaining the mismatch.
[mcpp checks compatibility tags and interface digests](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/src/pack/prebuilt.cppm#L110-L184).
These checks cover the dimensions the producer records. A Buck2 frontend
can expose the alternatives as configured targets and leave selection to
rules that see the toolchain. Both routes need an explicit
[owner for interface objects](#candidate-distribution-policy-and-abi-ownership).

**Time to the first usable BMI.** On a deep import chain, consumers can
sometimes start before their dependencies finish code generation.
[mcpp's optional split schedule](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/modules/buildopt/src/schedule.cppm#L28-L57)
illustrates two costs. Separate Clang actions can repeat frontend work.
Publishing a GCC BMI from a running compilation depends on how the
compiler makes the file visible. Separate completed actions fit Buck2.
Early publication within one action also needs a policy for failed
producers, dependent results and cache publication. Measure critical
path and total compiler CPU time together.

**Work avoided on a partial request.** Suppose a product declares fmt,
Abseil and RocksDB, but one TU imports only fmt. If its preprocessing
environment and module ownership are known independently, a
[direct query](#a-directly-queryable-module-planner-on-dice) can analyze
only the fmt producer after scanning. It may also skip the other downloads
if the workspace has only resolved their metadata. Generated headers or
an incomplete owner index can force earlier work. A full link must still
include every required native implementation. This is the distinction
between permission to use a package, demand for a BMI and a link dependency.

**Incremental planning.** A body edit can leave the import list equal.
A custom query can stop invalidation at that list while the edited TU
still compiles. Buck2 can obtain a similar boundary with a normalized
intermediate artifact. Compare [planning and execution separately](#invalidation-and-caching)
before attributing a speedup to fewer compiler invocations.

For a mixed C++ and Rust workspace, keep Prelude's native linking and
language interop and Buck2's remote execution support while evaluating the
planner. A replacement would also have to preserve the project's Rust
dependency graph, final link ownership and cross-language LTO settings.
Prototype a narrower engine extension when the measured cost comes from
workspace loading alone. A standalone planner becomes compelling if
ordinary builds repeatedly need post-scan analysis or custom invalidation
that the existing rules cannot express economically.

### Choosing an API

Choose the API according to when the input becomes available and who
needs the result.

| If the request needs to… | Use | Boundary |
| --- | --- | --- |
| Select package versions or make a new target visible by name | Workspace frontend and Starlark macros | Resolve versions before loading. Declare targets during package loading. |
| Isolate package changes within a global resolution | [Generated per-package declarations](#limiting-invalidation-in-stock-buck2) or [DICE projections](#global-resolution-and-per-package-projections) | Generated files work with stock Buck2. Querying a resolved graph directly requires an engine integration. |
| Share analysis computed from known rule attributes | [Anonymous targets](https://buck2.build/docs/rule_authors/anon_targets/) | Create them during analysis. An ordinary dynamic callback cannot start an anonymous analysis. |
| Select among declared providers after reading a scan | [Nested dynamic actions](#how-rules_cppm-selects-dependencies) | The ordinary dependencies have already been analyzed. Their deferred indices and build actions can remain unused. |
| Read a generated index and then analyze a selected, existing label | [BXL dynamic actions](#selecting-a-target-after-reading-an-artifact-in-bxl) | The result belongs to the BXL command. Ordinary consumers keep their declared dependencies. |
| Make arbitrary analysis queries inside ordinary rules after execution, or supply custom incremental equality | An engine extension or a separate [DICE prototype](#a-directly-queryable-module-planner-on-dice) | Starlark cannot introduce new DICE key types or change Buck2's equality policy. |

Before extending the engine, measure single-TU and editor requests
separately from a full link. Staged discovery can skip entire branches
or serialize scans along a deep chain. Include cold and warm requests,
a body edit, a changed conditional import and a generated header. Count
analysis and planning evaluations, scans, compiler executions and bytes
materialized locally. Compare critical paths as well as total work.

A direct DICE prototype makes sense when the ordinary build itself needs
these additional queries or when fine-grained equality is the property
under study. Pin the upstream revision and isolate DICE behind a small
Rust API. A standalone builder would also need rule evaluation, artifact
ownership, toolchain resolution, diagnostics, caching and execution.
Running a second engine inside a Buck2 action would hide its internal
dependencies and cache boundaries from Buck2.

## Where Buck2 draws the boundary

Buck2 already runs analysis, dynamic analysis and action execution as
incremental computations in the same engine. Its [architecture guide](https://buck2.build/docs/concepts/architecture/)
describes stages that can overlap. The constraint is local to a particular
request. Before a normal rule can consume a dependency's providers, that
dependency must have finished analysis. A later compiler scan can change the
work behind an artifact but cannot revise the ordinary providers already
handed to that consumer.

The following steps trace an ordinary configured rule.

| Step | Implementation | What becomes known |
| --- | --- | --- |
| Configure | [Configured nodes](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_configured/src/nodes.rs) | Dependency labels, transitions, visibility and configuration constraints |
| Analyze | [AnalysisKey](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_analysis/src/analysis/calculation.rs#L108) and [dependency analysis](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_analysis/src/analysis/calculation.rs#L354-L455) | Buck2 requests the configured dependencies' analysis results and rule queries before invoking the rule. Its providers can carry artifact handles and deferred values. |
| Register | [dynamic_output_new](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_action_impl/src/context/dynamic_output.rs#L253-L300), [output binder](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/output_binder.rs#L34) and [registry finalization](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_build_api/src/actions/registry.rs#L290-L307) | An exposed output gets a producer identity. A dynamic lambda can own that identity while the actual compiler action remains unknown. Each registry checks its declared artifacts for bindings when it closes. |
| Demand an artifact | [BuildKey](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_build_api/src/actions/calculation.rs#L751-L834) and [action evaluation](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_build_api/src/actions/calculation.rs#L97-L153) | Looking up the producer can demand dynamic analysis. Buck2 follows redirects through the underlying action key for deduplication and requests the actual action inputs. |
| Resolve a dynamic action | [DynamicLambdaDiceKey](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/calculation.rs#L85-L124) and [callback preparation](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/deferred.rs#L365-L445) | Buck2 builds the requested artifact values, materializes them for reading and resolves the declared dynamic values before invoking the callback. The callback can register more actions and return its own providers. |

An ordinary rule can hand out an artifact before it knows the producing
command. It can also publish a `DynamicValue` whose providers become
available to a later callback. An [ordinary callback](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/deferred.rs#L205-L257)
can register actions and nest callbacks. Trying to resolve a fresh
`actions.anon_target(...).promise` there leaves an outstanding promise
and fails the [anonymous target check](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_anon_target/src/anon_targets.rs#L813-L820).

### Why keep this contract?

Tools can inspect declared edges before a source generator runs. A linker
can accept stable object handles while scanning determines the producing
commands. Buck2 can deduplicate requests for those handles. A remote
compiler can consume artifacts from storage, while a local callback that
reads an artifact must first materialize it. The more inputs a callback
declares for reading, the more work it waits for.

### How rules_cppm selects dependencies

[outputs.bzl](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/rules/outputs.bzl)
declares stable per-source objects, flags and BMI subtargets. During
[analysis](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/rules/modules.bzl#L109-L158),
the rule checks ownership and builds a map from visible names to deferred
indices. Prelude can already plan the native link using the object handles.

The [planner](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/rules/modules.bzl#L40-L68)
reads **all scans in the current target**. It checks visibility and import
order, finds partitions with importers and requests external indices only
for the names the target's units need. A single-object request can
therefore skip the source generator of an unused external module. It still
shares the local scan work with other units in the target. An explicit
request for the full export index also resolves forwarded interfaces.
A full link independently requests all the objects and libraries selected
by Prelude.

Stable output handles also explain [cpp_no_bmi](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/rules/compile.bzl#L148-L164).
When Clang omits an unimported implementation partition's BMI, the rule
binds the already advertised BMI slot to an action that explains the absence
if requested. An ordinary build need never run that action.

### Passing a candidate map to a dynamic action

[Attribute collection](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/attrs.rs#L236-L255)
distinguishes values the callback must read from ordinary data it can
forward. Given a precomputed map from names to deferred indices, two
interfaces have different behavior.

| Attribute on the first callback | Work required before that callback |
| --- | --- |
| `dynattrs.dict(str, dynattrs.dynamic_value())` | Resolve every entry in the map |
| `dynattrs.value(dict)` | Pass the map as data. A nested callback can request just the chosen handle as `dynattrs.dynamic_value()`. |

For example, let A and B both publish deferred indices. If B fails while
producing its index, the second form can still compile an importer of A.
If B fails during ordinary analysis, neither form reaches the scan.
The [rules_cppm demand test](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/tests/demand.py)
uses a failing source generator to exercise the first distinction. The
following BXL example moves the failure into analysis itself.

## Selecting a target after reading an artifact in BXL

An editor may need to inspect just the provider named in a generated
index. Declaring every candidate as a normal dependency would analyze
all of them before the index could select one. A BXL command can defer
**the analysis request itself**. The target must already be addressable
in the workspace.

```text
Ordinary deps    analyze A and B -> read selection -> request A's index
BXL command      read selection  -> analyze A      -> request A's output
```

An ordinary [dynamic callback](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/deferred.rs#L205-L257)
receives actions and arguments. A [BXL dynamic callback](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_bxl/src/bxl/starlark_defs/context/dynamic.rs#L190-L230)
receives a BXL context. It can [configure a label](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_bxl/src/bxl/starlark_defs/context/methods.rs#L154-L189)
and [request its analysis](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_bxl/src/bxl/starlark_defs/context/methods.rs#L596-L626)
through Buck2's incremental engine. The selected artifact becomes an input
of the BXL action. The choice belongs to that command. It adds no edge to
a library's declared `deps` and cannot change the providers already seen by
an executable rule.

### Reproducing the distinction

Use a scratch Buck2 workspace with a cell named `root`. In `rules.bzl`,
give one candidate a failure in its rule implementation. A compiler or
generator failure would only test whether the action ran.

```python
def _leaf(ctx):
    if ctx.attrs.broken:
        fail("selected a broken provider")
    out = ctx.actions.write("value.txt", ctx.attrs.value)
    return [DefaultInfo(default_output = out)]

leaf = rule(impl = _leaf, attrs = {
    "broken": attrs.bool(default = False),
    "value": attrs.string(default = ""),
    "deps": attrs.list(attrs.dep(), default = []),
})
```

The root `BUCK` file declares two candidates and a target that writes
the selection. The control target has both candidates in its ordinary
dependency list, even though its implementation never reads that list.

```python
load(":rules.bzl", "leaf")

leaf(name = "choice", value = "a")
leaf(name = "a", value = "interface A")
leaf(name = "b", broken = True)
leaf(name = "control", deps = [":choice", ":a", ":b"])
```

In `choose.bxl`, keep candidate labels as plain strings until the callback
reads the generated file. The map bounds the set of legal choices.

```python
def _output(ctx, label):
    target = ctx.configured_targets(label)
    return ctx.analysis(target).providers()[DefaultInfo].default_outputs[0]

def _choose(bxl_ctx, choice, out):
    names = {"a": "root//:a", "b": "root//:b"}
    name = choice.read_string().strip()
    if name not in names:
        fail("unknown provider " + name)
    selected = _output(bxl_ctx, names[name])
    bxl_ctx.bxl_actions().actions.copy_file(out, selected)
    return []

_choose_action = bxl.dynamic_actions(
    impl = _choose,
    attrs = {"choice": dynattrs.artifact_value(), "out": dynattrs.output()},
)

def _main(ctx):
    choice = _output(ctx, "root//:choice")
    actions = ctx.bxl_actions().actions
    out = actions.declare_output("selected.txt", has_content_based_path = False)
    actions.dynamic_output_new(_choose_action(choice = choice, out = out.as_output()))
    ctx.output.print(ctx.output.ensure(out).abs_path())

probe = bxl_main(impl = _main, cli_args = {})
```

| Request | Expected behavior | What it establishes |
| --- | --- | --- |
| `buck2 bxl //choose.bxl:probe` with `choice` set to `a` | The file at the printed path contains `interface A`. | The command can finish even though analyzing B would fail. |
| Change `choice` to `b` and repeat the BXL command | Analysis reports `selected a broken provider`. | The generated content controls which analysis is requested. |
| Restore `a` and run `buck2 build //:control` | The same analysis error occurs. | Declaring B as an ordinary dependency already demands its analysis. |

### Applying the result to modules

Replace the single name with the imports from a configured scan. Resolve
each name against the product's visible owners, preserving configuration
and forwarding rules. The scan must be available independently of the
candidate analyses for this to save work. If the command first analyzes
a consumer whose ordinary `deps` include A and B, that request has already
demanded both. A useful starting point is a standalone scan target with
the source, generated headers and matching preprocessing environment.

The example uses the default target platform.
A project command must carry the intended target platform and modifiers
through the lookup. It can then inspect module providers and request just
the editor inputs. If the provider already carries a deferred index,
[BXL can resolve the dynamic value](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/tests/core/bxl/test_lazy_dynamic_value_data/lazy_dynamic_value.bxl#L10-L32)
directly.

Keep output publication in the root BXL function. The callback inherits
the execution platform and lacks `ctx.output`. The upstream
[dynamic BXL guide](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/docs/bxl/how_tos/how_to_run_actions_based_on_the_content_of_artifact.md#L121-L134)
also lists `build()` as unavailable. In [Buck2 5dfdf1e3](https://github.com/meta/buck2/blob/5dfdf1e344924cf034eeb3ef0352ad3ae6659022/app/buck2_bxl/src/bxl/starlark_defs/context/methods.rs#L664-L695),
a dynamic callback can obtain a built artifact through
`bxl_ctx.build(target).values()[0].artifacts()[0]`. Treat this as
version-specific behavior. The example uses the analyzed provider's
artifact handle and lets the copy action demand its contents.

Use this pattern for a command that owns its final output, such as an
editor preparation request or an import report. Keep normal builds and
tests on ordinary targets so configuration transitions, visibility,
reverse dependency queries and native linking share the declared graph.

## A common native build model

Consider a `network` package that implements `net` with Boost.Asio, a C
parser and a C++ wrapper around OpenSSL. A module unit includes Asio in
its global module fragment and exports a small API. With the io_uring
backend enabled, the implementation also calls functions in liburing.
A consumer can compile `import net;` using the module's BMI and its
serialized dependencies. Linking the same consumer against a static
`network` archive may still require liburing. Following imports alone
would miss that requirement. Forwarding every dependency's headers and
macros to the consumer could change how its own source preprocesses.

### Who makes each decision?

Keep the following decisions independent.

| Question | Authority |
| --- | --- |
| Which sources, tools and generated headers can a rule use? | Workspace snapshot, declared dependencies and configuration |
| Which module names may a TU import directly? | Module ownership, direct dependencies and explicit forwarding |
| Which imports are active? | Compiler scan in the TU's preprocessing environment |
| Which declarations are visible after an import? | Language rules and the compiler, including re-exports |
| Which binary module interfaces (BMIs) must the compiler be able to load? | The selected provider and its serialized dependency closure |
| Which objects resolve symbols and which libraries must be deployed? | Native link and runtime requirements of the selected deliverable |

Adding an unrelated dependency must preserve the compilation semantics of
an existing producer at the same configuration. An application can select
a different configured producer explicitly. A sibling library cannot change
that producer's macros, runtime or PIC mode by joining the final link.

### What a dependency provides

Use four independently queryable providers. A provider describes what a
configured dependency offers. It can carry handles to results that a later
query will request. The names below describe the proposed rule interface.

| Provider | What the producer publishes | Who requests it |
| --- | --- | --- |
| `HeaderInfo` | Public headers, generated header handles, ordered include paths and required preprocessor definitions | A scanner or compiler that uses the header API |
| `ModuleInfo` | Visible module names, their owners and a deferred interface lookup for each name | A binding query that selects an import and obtains the BMI files needed to load it |
| `NativeLinkInfo` | Available object, archive and shared library variants, their link requirements and ordering constraints | An archiver or linker planning a particular product |
| `RuntimeInfo` | Shared libraries, runtime support files, resources and their installation paths | A run, test or deployment request for the selected product |

A dependency can provide any combination. A header-only wrapper can carry
a native link requirement. A module can publish a companion macro header.
The rule keeps private headers and definitions local and explicitly
forwards the requirements of any public header that includes a dependency.
The toolchain and project configuration select ABI and runtime policy.

Prelude illustrates this separation with
[`CPreprocessorInfo`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/cxx/preprocessor.bzl#L222-L265),
[`MergedLinkInfo`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/linking/link_info.bzl#L613-L705)
and [shared library metadata](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/linking/shared_libraries.bzl#L124).
The proposed `ModuleInfo` adds name-based discovery alongside those
native interfaces.

### What a compiled module represents

Treat `CompiledModule` as a view of a configured module that the build
can query in stages. It identifies the owner, exposes a deferred interface
and refers to the component that supplies the implementation. Several
names can refer to the same implementation. An importer can start when
the necessary interfaces are ready, while the remaining implementation
units compile in parallel.

```text
transport package
└── network product
    ├── import net       -> interface for net
    ├── import net.http  -> interface for net.http
    └── link network     -> libnetwork.a or libnetwork.so
```

For a request that imports only `net`, follow the files the compiler needs
to load that interface. Those files may include private partitions. For a
link, follow the selected product's native requirements, including units
with no importers. For deployment, follow the runtime requirements of the
chosen library variants. Header search has its own traversal too, since a
public macro header can remain useful alongside a module. These four
traversals can start at the same dependency and visit different producers.

### Configuration and reuse

Resolve configuration before asking for a configured producer. Represent
the resolved values as immutable inputs. Let each operation depend on the
dimensions it consumes. Start conservatively with the full configuration
and narrow it only when the rule can establish that omitted values have no
effect.

| Operation | Examples of relevant inputs |
| --- | --- |
| Fetch an archive | Source identity, digest and extraction policy |
| Run a generator | Execution platform, generator binary, arguments and any target data it reads |
| Scan and compile | Toolchain, language mode, sysroot, header search, macros, PIC and flags that affect preprocessing or compilation |
| Build a standard library BMI | Configured compiler and standard library, target ABI, hardening and other relevant compile flags |
| Archive and link | Selected objects and libraries, order, tools, output mode, runtime and link settings |

The compiler decides if it can read a BMI. The build must also ensure that
the selected interface and linked implementation agree on ABI-affecting
choices. Successful deserialization alone cannot establish that agreement.

### One compilation path

The proposed C and C++ rules resolve the source, generated headers, toolchain and
preprocessing environment once per configured TU. C and explicitly
non-modular C++ units can go straight to compilation. For a C++ unit that
may import a module, the scanner uses the same preprocessing environment
as the compiler. An ordinary `.cc` file can contain an import. The file
extension alone cannot justify skipping the scan. Both paths track actual
header reads and changes to header lookup.

Expose a typed `CompileResult` per unit. Each consumer requests the fields
it needs. A compiler that emits an object and a BMI together can satisfy
both requests with one action.

| Result field | Use |
| --- | --- |
| Object and format | Archive or link native code or LTO bitcode |
| Optional BMI and its load dependencies | Compile an importer |
| External debug information and coverage notes | Package debug data or collect coverage |
| Diagnostics and compile command | Check a source or configure an editor |

The command is available once the inputs and bindings are known. An editor
can request it before the object exists. A syntax check can request
diagnostics and build just the prerequisite BMIs the compiler needs.

Prelude's [`CxxCompileOutput`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/prelude/cxx/compile_types.bzl#L174-L199)
already records many of these fields internally. The
[rules_cppm adapter](https://github.com/zhscn/rules_cppm/blob/46ff475543ad7f01aef3ed30e938ab888e2e7baa/rules/native.bzl#L35-L92)
passes objects through `extra_link_input` and handles debug information,
coverage and diagnostics separately. A public compile result lets a
third-party compiler rule supply those fields through the same interface
as the built-in compiler.

Developer tools should request the same results as builds. A source listing
feeds formatting. A compile command can include generated headers and import
bindings for an editor. A diagnostic request can stop before object generation
when the compiler permits it. An explanation query should identify which
input changed and which result caused the next computation to run.

### From a source package to a product

The `server` example uses the `network` component directly. The same
sources can also supply independently requested products.

```python
native.static_library(name = "network_static", deps = [":network"])
native.shared_library(name = "network_shared", deps = [":network"])
```

The product selects a link strategy and requests compatible variants
from each producer. A toolchain can use position-independent code (PIC)
for both products or offer separate PIC and non-PIC objects. PIC can
change predefined macros and conditional imports. Select the variant
before scanning and reuse a compilation only when its inputs agree.

* **Static archive.** Pack the selected components' own objects. Carry unresolved
  link requirements such as liburing in the archive's `NativeLinkInfo`
  for the final linker. A consumer outside the build needs equivalent
  link metadata alongside the archive.
* **Shared library.** Resolve private link requirements when building the
  library. Forward the link requirements of its public API. If the build
  selects a shared liburing, record its runtime requirement even when the
  application never links liburing directly.
* **Executable.** Collect the chosen direct objects and libraries in
  linker order. Track object ownership by configured producer so a diamond
  does not inject the same object twice. Preserve intentional archive
  repetitions, groups and whole-archive boundaries. Use the selected
  runtime closure to plan deployment and runtime search paths.

### Integrating other build systems and languages

Use native rules for source dependencies that need per-TU configuration
or incremental builds. A prebuilt SDK can publish the same headers,
libraries and runtime files directly. For a CMake or Autotools project,
an isolated action can take a pinned source tree and the selected toolchain
and publish an installation tree. Map its declared outputs to the relevant
providers. This keeps the external build's internal targets private at the
cost of coarser invalidation. To offer modules, publish interface sources
for local compilation or supply BMIs under an explicit compiler and ABI
compatibility contract.

For a CXX bridge, the generator supplies sources and headers. The Rust
rules resolve crate versions, features and runtime libraries and publish
native link requirements. The C++ rules compile the bridge and can expose
a module API. Both sides feed the same link plan. A call across the
language boundary in each direction can resolve at the final link when
both compilers depend only on the shared declarations.

The test for extensibility is whether a third party can write an alternative
module planner that produces exactly the providers consumed by the bundled
linker, editor and test rules. For example, [mcpp rule packages](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/docs/31-authoring-a-rule-package.md)
can add generated sources and native objects while the engine retains
classification of built-in C++ source types. Replacing a language's scanner
also requires control over input classification, query dependencies and the
resulting module index. Keep those decisions in the language rules.

## Publishing a reusable library

Publish source and its build description when the consumer can build the
whole dependency. For a binary SDK, describe the modules offered by each
product, the files and options needed to reconstruct their interfaces,
the native implementation and its runtime requirements. A header-only
library or a system library may have no module entries. A toolchain-specific
distribution can additionally offer validated BMIs. In a shared build
environment the action cache can serve the same purpose.

### Three kinds of reuse

Each decision has its own identity and lifetime. For example, two applications
can select the same library release, compile its interface in different
language modes and link the same installed archive if its ABI permits.

| Decision | Evidence needed | Result |
| --- | --- | --- |
| Select a source release | Version constraints, locked source digest, patches and build overlay | A reproducible source tree and rules |
| Reuse a build result | Tool identity, configuration, actual inputs and execution environment | A cached scan, BMI, object or other action output |
| Consume a binary release | Target platform, ABI, runtime, interface requirements and producer's compatibility policy | A suitable library and instructions for consuming it |

For a diamond where both branches use `mbytes`, resolve the release once.
Share the configured producer wherever both branches request the same
variant. If they require conflicting ABIs from the same linked library,
report both dependency paths. Distinct cache keys keep build outputs apart,
but cannot isolate C++ types or symbols inside one process.

### Candidate distribution policy and ABI ownership

**Publish source by default and give every named module a library target
that owns its object code.** This is a candidate policy for the package
frontend. The binary SDK described here still needs a producer and a
consumer implementation.

An interface that contains only declarations can still create a link
dependency. For example, [Clang emits a module initializer](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#module-initializers)
even when an importable unit has no dynamic initialization to perform.
An importer can compile successfully with a BMI and then fail to link
if nothing supplies that initializer.

Following [Chuanqi Xu's guidance on module wrappers](https://chuanqixu9.github.io/c++/2025/12/30/C++20-Modules-Best-Practices.html),
the **ABI owner** is the configured library target responsible for
supplying a module's object code to the link. The package author assigns
that responsibility in the build description. The machine that runs the
compiler can change between a source build and an SDK build. The owner
stays the same. Rebuilding BMIs on the consumer's machine is a separate
choice in this proposal.

| Distribution | What the package author supplies | What the consumer builds and links |
| --- | --- | --- |
| Source package | Sources and a build description that assigns each module and its partitions to a library | Build the configured library, use its BMIs for imports and link its native product. Both branches of a diamond share the same compatible producer. |
| Header-only package with an optional named module | A header product and a library target for the module wrapper | Header users keep the textual interface. Module users build and link the wrapper library, which owns the interface object and carries any native dependencies. |
| Binary SDK | A static or shared library containing the interface code, the inputs needed to rebuild the interfaces, and compatibility and runtime metadata | Rebuild the required BMIs with a compatible toolchain and link the supplied library. Leave locally generated copies of its interface objects out of the link. |

For example, the `network` product can own both `net` and `net.http`.
An application that imports only `net` requests the BMI for `net` and
its interface dependencies. It links the same `network` library as an
application that imports both names. A package rule using
[`ModuleObjectsInfo`](https://github.com/zhscn/rules_cppm/blob/main/docs/reference.md#5-providers-and-bxl-interfaces)
can inspect the target's local objects. Packaging them alongside the
original library as additional link inputs would give the consumer two
copies of the same definitions.

#### What a binary SDK must establish

The SDK must distinguish names a consumer may import from the full set of
inputs needed to rebuild those interfaces. Include the relevant interface
partitions, generated headers, private include paths, macro settings and
references to required dependencies. For example, a public interface can
import a private module. Its BMI must be available when compiling the
public interface, but that dependency grants no direct import to the
application. [WG21 P3286R0](https://wg21.org/mailing/2024-05/p3286r0/)
proposes metadata for this reconstruction step.

Before adopting the SDK policy, test a clean consumer with no access to
the producer's build tree. Rebuild the interfaces from the published
inputs, link both static and shared variants, and call an out-of-line
function through two dependency paths. Inspect the link inputs for a
second copy of the interface object. Also test an incompatible target,
C++ runtime or ABI-affecting macro. The frontend should reject the
incompatible binary or select a compatible source build. A BMI cache hit
alone cannot establish ABI compatibility.

### Who supplies the interface object?

Existing tools assign this responsibility differently. The candidate
follows the first strategy for static archives. An adapter for the second
must account for the objects omitted by the publisher.

| Static library strategy | Producer | Consumer |
| --- | --- | --- |
| CMake with Clang's BMI-only compilation | Installs the archive including interface objects and publishes interface sources | Builds the required BMIs and links the installed archive |
| mcpp with interfaces compiled from source | Removes objects for the published source units from the distributed archive | Compiles those units to supply their interfaces and objects, then links the remaining implementation |

For example, a CMake target can install `first.cppm`, `second.cppm` and
`libprobe.a` together. If `first` is independent of `second`, a consumer
can precompile just `first.cppm` and link against `libprobe.a`. CMake's
[`IMPORTED_CXX_MODULES_<CONFIG>`](https://cmake.org/cmake/help/latest/prop_tgt/IMPORTED_CXX_MODULES_CONFIG.html)
records interface sources and can list installed BMIs. CMake 4.5.1 rebuilds
the needed BMIs locally even when the package lists installed copies.
[mcpp's archive step](https://github.com/mcpp-community/mcpp/blob/f6f822a4fee6472af097a4f14832c0a143f5397e/src/pack/library.cppm#L353-L384)
applies its object removal policy specifically to static libraries.

### What other ecosystems teach us

**How large is a package?** [SwiftPM](https://docs.swift.org/package-manager/PackageDescription/PackageDescription.html#target)
lets a library product group several targets. A product called `Analytics`
can link as `libAnalytics.a` while clients import `Math` and `Stats`
separately. [Conan components](https://docs.conan.io/2/reference/conanfile/methods/package_info.html#components)
similarly describe multiple libraries and their relationships within one
package. [Zig's build system](https://ziglang.org/learn/build-system/)
lets a consumer select a source module with `dep.module(name)` or a build
artifact with `dep.artifact(name)`. Give the common case one default
product and expose finer choices when a dependency actually offers them.
In [Zig's compilation model](https://ziglang.org/documentation/0.17.0/#Compilation-Model),
a module can also access the root module. Such a dependency must be part
of the compilation's identity if the build reuses its output.

**Which identity is reusable?** [vcpkg's ABI hash](https://learn.microsoft.com/en-us/vcpkg/reference/binarycaching#abi-hash)
supports reuse of a built port. Conan distinguishes [recipe and package
revisions](https://docs.conan.io/2/tutorial/versioning/revisions.html)
from the [configuration mapped to a package ID](https://docs.conan.io/2/reference/binary_model/package_id.html).
[Swift library evolution](https://www.swift.org/blog/library-evolution/)
distinguishes a compiler's ability to read an interface from binary
compatibility across library releases. A textual `.swiftinterface` can
serve as the input for a local module build. The analogous C++ path must
also account for definitions and macros in the interface source.

**When can the consumer start compiling?** Rust can supply
[`.rmeta` early](https://rustc-dev-guide.rust-lang.org/backend/libs-and-metadata.html)
and put metadata and objects together in an `.rlib` for linking. Information
about [which objects actually entered the archive](https://github.com/rust-lang/rust/issues/138243)
can become available later. When consuming a Rust library, distinguish
[bundled native libraries](https://doc.rust-lang.org/rustc/command-line-arguments.html#linking-modifiers-bundle)
from libraries the final linker still needs to find. The
[Go compiler](https://go.dev/src/cmd/compile/internal/gc/obj.go) can store
export data in `__.PKGDEF` alongside `_go_.o`. The linker still needs the
transitive implementation dependencies. Go's [removal of binary-only
packages](https://go.dev/doc/go1.13#go-command) illustrates why a compiler
cache format and a public distribution contract can evolve independently.

**What can the compiler identify?** [GHC unit IDs](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/packages.html)
participate in type identity and symbol naming. C++ package aliases alone
cannot provide that isolation. [Cargo's `links` key](https://doc.rust-lang.org/cargo/reference/build-scripts.html#the-links-manifest-key)
also constrains packages that link the same native library. Resolve native
ownership even when a language supports multiple versions of a dependency.

**Which metadata belongs beside a library?** [OCaml](https://ocaml.org/manual/5.4/native.html)
pairs a native archive with a `.cmxa` file that can carry additional C
link options. [Fortran submodules](https://fortran-lang.org/learn/best_practices/modules_programs/)
let clients compile against a module interface while implementation units
remain separate. For native packages, the [Common Package Specification](https://cps-org.github.io/cps/schema.html)
distinguishes `requires`, `link_requires` and `dyld_requires`. A library
can require another library at load time even when clients need no headers
or link flags from it.

**What makes Java portable?** The [JVM class file format](https://docs.oracle.com/javase/specs/jvms/se25/html/jvms-2.html)
specifies type information and executable bytecode independently of the
host CPU. A [modular JAR](https://docs.oracle.com/en/java/javase/25/docs/specs/jar/jar.html)
describes module requirements and exports, while [Maven](https://maven.apache.org/guides/introduction/introduction-to-dependency-mechanism.html)
resolves artifact versions. [JNI](https://docs.oracle.com/en/java/javase/25/docs/specs/jni/design.html)
brings back the need to supply a compatible platform library. For C++,
the useful precedent is [Bazel's interface JAR](https://bazel.build/rules/lib/toplevel/java_common#run_ijar).
Consumers can compile against a smaller representation and run with the
full implementation. A C++ compiler must retain any definitions needed for
templates, constant evaluation and other importer semantics.

## A directly queryable module planner on DICE

Buck2 already uses DICE for incremental computation. The following
alternative puts the language planner in Rust so it can define its own
keys, dependency edges and equality policies. A Rust
[Key](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/key.rs) implements an asynchronous computation
with a typed value and an equality policy. Inside one computation,
[compute](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/computations.rs#L68-L105) can await a scan,
inspect the result, construct a new key and await that key. The computation
can use `compute_join` for independent imports. The engine records the
requests that actually ran. The author supplies the legal search scope,
the meaning of the keys and the work behind them.

### A query contract

| Query | Observed inputs | Result |
| --- | --- | --- |
| `Product(package, name, config)` | Locked package, selected product and default or explicit rules | Configured components with handles to their providers |
| `Source(root, path)` | Tracked workspace inputs or a generator result | Immutable source identity and content reference |
| `Environment(unit, config)` | Language, toolchain, variant, local flags and selected header providers | Shared scan and compile environment with generated input handles |
| `Scan(unit, config)` | Source, scanner, environment, relevant headers and directory lookups | Normalized provides and requires, plus tracked file dependencies |
| `Owner(scope, name, config)` | Package declarations or a scoped provider index | Unique eligible provider or a diagnostic |
| `Bindings(unit, config)` | Import names and the requested providers | Name-to-BMI bindings and required transitive files |
| `Compile(unit, config, mode)` | Source, environment, header inputs, optional bindings and requested output mode | Fields of the unit's `CompileResult` |
| `LinkPlan(product, config)` | Product kind, link strategy and configured native providers | Ordered input handles, variant requests and link requirements |
| `Archive(product, config)` | Owned objects from the plan and archiver | Archive and requirements for downstream links |
| `Link(product, config)` | Link plan, selected objects and libraries, linker and flags | Executable or shared library with its runtime requirements |
| `Runtime(product, config)` | Selected runtime providers and deployment layout | Files and destination paths for running or shipping the product |

An illustrative query for one compiler command follows. Each `await`
creates a tracked dependency. The host can batch independent requests
and resume a suspended rule when they complete.

```python
async def bindings(unit, config, env):
    names = await imports(unit, config, env)
    providers = await gather(owner(unit.scope, n, config) for n in names)
    interfaces = await gather(bmi(p, config) for p in providers)
    return make_bindings(names, interfaces)

async def object_file(unit, config):
    source = await source_input(unit)
    env = await environment(unit, config)
    deps = await bindings(unit, config, env) if env.scan_modules else {}
    command = await compile_command(unit, source, env, deps, config)
    return (await execute(command)).object
```

An object request stops here. A full link starts from `LinkPlan`, which
can select producers before their objects exist. The executor can request
independent objects concurrently while each compile discovers its own
imports. An implementation unit that provides symbols but no BMI still
enters the product through its owner.

This pseudocode describes a host API. In Rust, `ctx.compute(&key).await`
already expresses the sequencing. A Starlark frontend would need explicit
continuations, a resumable evaluator or a declarative query description
interpreted by the host. An unrestricted callback that blocks an evaluator
thread while waiting for another rule can exhaust the worker pool.

### Where discovery still needs coordination

A query for `Owner(net)` must not demand `Compile(net)` to discover its
own identity. Prefer declarations or a source manifest, and validate them
against scans. If source contents determine names, build a scoped index
from scans that do not depend on those same BMIs. A request for one name
may need all candidate scans to prove uniqueness. Directory membership
and failed lookups are dependencies too. Adding a second provider must
invalidate a successful lookup, and creating an optional header can change
a conditional import.

A forward traversal alone cannot prove that a partition has no importers.
For a full build, use a reverse index over the configured module's units
when deciding whether to emit a BMI alongside an object. A narrower
request can instead ask for a BMI on demand if the compiler supports that
mode. Account for possible duplicate compiler work if an object was already
built. Model a combined compile as one action with separate result views
when the compiler produces both. A link request still needs implementation
units that nobody imports.

Keep the distinction between **scope** and **demand**. A rule obtains
capabilities for its declared source roots, tools, dependency owners and
configuration transitions. Scanned names select providers within those
capabilities. An arbitrary string from a source file cannot introduce a
new package, select an unauthorized toolchain or trigger network access.

### Invalidation and caching

Use [transactions](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/transaction.rs#L55-L103) to publish
input changes and evaluate a request against one coherent version. Feed
changes through injected keys or explicitly dirty externally read keys.
The [incrementality model](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/docs/incrementality.md) explains
why an unreported filesystem change can invalidate the assumptions behind
reuse. Pin the toolchain, source snapshot and execution environment for the
lifetime of a request.

Separate an import list from the complete scan record. A change to a
function body can require a new scan and object while leaving the import
list equal. A dedicated key with structural equality can stop invalidation
there. Alternatively, `compute_opaque` and a [ProjectionKey](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/projection.rs)
can let one consumer observe only the import list. The compiler must still
depend on the source itself and the actual headers it reads. Equality of
import names says nothing about object or BMI equivalence.

In Buck2, [`AnalysisKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_analysis/src/analysis/calculation.rs#L126-L129)
and [`DynamicLambdaDiceKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_dynamic_actions/src/calculation.rs#L118-L120)
use `AlwaysUnequal` when recomputed. [`BuildKey`](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/app/buck2_build_api/src/actions/calculation.rs#L825-L834)
compares successful output fingerprints. A rule can emit a stable,
normalized list of imports as an intermediate artifact. This gives Buck2
an output to compare while leaving the engine's equality policy intact.
Re-evaluating a planner, invoking an executor and launching a compiler
are three different events. Record them separately.

| Layer | Identity and reuse |
| --- | --- |
| DICE | A typed key and the revisions of the inputs it observed. The equality policy controls whether a recomputation changes its observable result. |
| Action cache | A complete executable operation, including its tool, arguments, input tree and execution properties. A hit supplies output identities. |
| Content-addressable storage (CAS) | Content digests identify bytes. A materializer verifies availability and restores requested paths. |

A cached path alone cannot guarantee that a file still exists. A production
executor must handle eviction, missing blobs and cancelled writes. Publish
results atomically, enforce resource limits and avoid holding compiler slots
while waiting for dependencies. Report import cycles with source locations.
DICE's optional [cycle detector](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/api/cycles.rs) detects
stalled query cycles, while the language layer knows which imports explain
the cycle.

### Reproducible feasibility check

Use an independent Rust crate with path dependencies on the pinned Buck2
checkout's `dice/dice` and `dice/dice_futures`. The checkout also supplies
support crates including `allocative` and `pagable`. Use nightly Rust for
the feature gates in [the DICE crate](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice/src/lib.rs#L10-L28)
and follow its [worked example](https://github.com/meta/buck2/blob/91a4d6e8273bf91c04dba71a43f7f0481adf951a/dice/dice_examples/src/math_computation.rs)
for key registration. This exercises the Rust library directly, outside the
Buck2 daemon.

1. Create two leaf interfaces A and B, each exporting a different constexpr
   value through the same function name. Give every source revision a
   distinct immutable path. Inject the selected paths with `changed_to`.
2. Request only the consumer object. Its binding query first asks for a scan.
   Run `clang-scan-deps -format=p1689 -- clang++ -std=c++20 -c main.cc -o main.o`
   and project the one required logical name from the JSON.
3. Map that name to one of two known providers. Request only that provider's
   BMI with `clang++ -std=c++20 --precompile`. Compile the consumer with
   `-fmodule-file=NAME=PATH`. Log each entry to a key's compute function.
4. Keep one engine and branch alive across transactions. Repeat the request,
   switch the import from A to B, edit A, edit only the consumer body,
   edit B, then switch back to A. Link the returned object and matching PCM
   outside the graph and check the program's exit value after each request.
5. Look for three properties. A warm request can reuse its result. After the
   switch, changes to A alone no longer require this object to be recomputed.
   An unchanged import list lets the binding query survive a body edit even
   though the object changes.

This isolates dynamic dependency selection and early cutoff. The experiment
assumes a fixed compiler, a known two-name index, one import and persistent
local files. It does not exercise package discovery, an incremental linker,
parallel execution, cross-process cache recovery or remote execution.
