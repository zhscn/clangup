# CMake source registry for rules_cpp

Use `cpp-deps sync` to prepare a Buck2 project's CMake dependencies before
analysis. The registry pins source releases and supplies CMake options. The
upstream projects define their targets, compile requirements and transitive
links. The [CMake bridge](../rules_cpp/README.md#import-modules-from-a-cmake-project)
builds those targets with the consuming configuration.

Build the CLI from the clangup checkout with `go install ./cmd/cpp-deps`.
Put the Go install directory on PATH. The executable embeds the registry, so
use the same revision on developer machines and in CI.

## Select dependencies

Pin CMake and Ninja alongside Buck2 in `clangup.yaml` and run `clangup sync`.
The [sample pins](../rules_cpp/clangup.yaml) include both tools. Create
`cpp.yaml` in the consumer root with the packages you need.

```yaml
dependencies:
  fmt: "12.2.1"
  boost: "1.91.0"
  abseil: "20260107.0"
```

Run `cpp-deps sync` from that directory. Use exact versions from
[packages.yaml](packages.yaml). Each name selects one release for the whole
workspace. Use `dependencies: {}` for a project with only custom targets.

Commit `cpp.yaml` and `cpp.lock`. The lock records archive URLs, SHA-256
digests, source directories and the digest of the generated CMake and Buck2
files. Tool pins remain in `cmk.lock`. Ignore these generated paths in Git.

```gitignore
/vendor/BUCK
/vendor/CMakeLists.txt
/vendor/registry/
```

Use `cpp-deps sync --locked` in CI to reject a missing or stale lock before
fetching. Add `--offline` to use only the shared source cache under
`CMK_CACHE_DIR` or the default XDG cmk cache. Sync verifies every selected
archive and copies it into the workspace so Buck2 can track it. Previous
archives can remain under `vendor/registry` after a change. The generated
BUCK file selects only the current inputs.

## Consume targets

Keep the default project label `root//vendor:deps`. For a workspace that
overrides `[rules_cpp] cmake_project`, point it at that label.

```python
load("@rules_cpp//:defs.bzl", "cpp_binary")

cpp_binary(
    name = "app",
    deps = ["fmt::fmt-module", "Boost::pfr", "absl::flat_hash_map"],
)
```

```cpp
#include <absl/container/flat_hash_map.h>
import fmt;
import boost.pfr;

struct Point { int x, y; };

int main() {
    absl::flat_hash_map<int, int> values{{1, 42}};
    Point p{0, values.at(1)};
    fmt::print("{}\n", boost::pfr::get<1>(p));
}
```

Sync downloads all declared packages. During the build, CMake verifies and
extracts the requested namespaces into its private build directory. Boost
selects components from the target names and resolves their dependencies.
The registry uses the upstream CMake archive because the b2 distribution
has a different layout. Request `fmt::fmt` for the ordinary library or
`fmt::fmt-module` to enable the interface with libc++'s standard module.
The bridge still accepts `fmt::fmt-header-only`, `Boost::asio` and other
root-visible targets supported by the selected upstream projects.

For project-specific dependencies, commit `vendor/local.cmake` and the
sources it uses under `vendor/`. The generated root includes it after the
requested registry packages. Keep those inputs in the same Buck package.
For example, a project can expose a system package with this file.

```cmake
if("ZLIB::ZLIB" IN_LIST RULES_CPP_TARGETS)
  find_package(ZLIB REQUIRED)
endif()
```

Sync refuses to replace handwritten entry points. Move existing setup into
`local.cmake` before adopting the generated root. The bridge sets
`FETCHCONTENT_FULLY_DISCONNECTED`. Custom CMake code is trusted and can
still run its own commands. Keep custom sources available locally.

## Maintain the registry

Add a verified archive with a single top-level directory, its target
namespace and boolean cache options to `packages.yaml`. For packages needing
component selection or target adjustments, add a matching `<name>.cmake`.
The adapter receives `requested`, `source` and `binary` in function scope
and calls `add_subdirectory`. The default path handles ordinary projects.

To exercise the releases, warm the cache with the manifest above. Run
the following from the clangup repository with Buck2 available and
`rules_cpp/.clangup/tools.buckconfig` populated by clangup.

```sh
go test ./registry
CPP_DEPS="$(command -v cpp-deps)" python3 rules_cpp/tests/integration.py Project.test_registry
```
