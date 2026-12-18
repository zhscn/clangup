# cmk dependency recipes

Use recipes when they fit the project's dependency strategy. See the
[dependency guide](https://github.com/zhscn/clangup/blob/main/docs/dependencies.md) for working examples
and the [reference](https://github.com/zhscn/clangup/blob/main/docs/reference.md) for the recipe contract.
Use `cmk add --help` for scaffolding options.

## Declaration and resolution

- Each `dependencies.<name>` entry names a Bash `script`. `cmake-name`
  defaults to the dependency name and controls the exported CMake package root.
- For archives, set `source.url` and optionally a 64-hex `source.sha256`
  to verify the expected digest. For Git sources, set `source.git` and
  `source.ref`. `cmk.lock` pins archive digests and resolved Git commits.
- Declare prerequisites in `needs`, build settings in `env`, patches in
  `patches`, and additional recipe input files in `extra-inputs`.
  Patch and extra-input paths are project-relative globs; their contents
  participate in the dependency identity. Patches apply with `patch -p1`.
- `cmk sync [name...]` builds dependencies; `--force` rebuilds them.
  `cmk update [dependency...]` refreshes dependency pins.

## Recipe contract

Recipes run as Bash in `$CMK_WORK` with a filtered environment and resolved
compiler tools. Ambient build flags such as shell `CFLAGS` are omitted.
Declare build settings in `env` and additional file inputs in `extra-inputs`
so changes participate in cache invalidation.

| Variable | Meaning |
| --- | --- |
| `CMK_SRC` | Materialized source, when declared |
| `CMK_PREFIX` | Installation destination |
| `CMK_WORK` | Build and recipe working directory |
| `CMK_JOBS` | Build parallelism |
| `CMK_PROJECT_ROOT` | Project root |
| `CC`, `CXX`, `AR`, `RANLIB`, `NM` | Resolved compiler tools; availability depends on the toolchain |
| `CMK_TOOLCHAIN_FILE` | clangup CMake toolchain file, when available |
| `CMK_DEP_<NAME>_PREFIX` | Direct need's prefix; uppercase name with non-alphanumeric characters replaced by `_` |
| `CMAKE_PREFIX_PATH`, `PKG_CONFIG_PATH` | Search paths for transitive needs |

The default export is `-D<cmake-name>_ROOT=$CMK_PREFIX`. To replace it, write
one CMake argument per line to `$CMK_PREFIX/.cmk-exports`. This also supports
build-tree consumption, for example exporting a package path in `$CMK_WORK`.

## Cache and shared dependencies

Pinned builds use immutable store entries keyed by the recipe, source,
toolchain, managed CMake and Ninja versions and digests, installed outputs of `needs`, `env`, patches, and extra inputs.
Identical inputs share entries across checkouts; dependent rebuilds track
changes to prerequisites' installed outputs. `$CMK_STORE_DIR` overrides the
store location.

Each completed entry records its installed-prefix output hash in
`.cmk-complete.json`. Pinned entries also record `stamp`; local development
entries record `input` and `toolchain` so unchanged inputs can be reused and a
compiler change rebuilds the mutable work tree from scratch. Missing or invalid
completion records cause a rebuild. The YAML `cmk.lock` uses `version: 1` and
stores dependency identities in `dependencies.<name>.stamps` by platform;
overlay-affected identities stay in `cmk.dev.yaml`.

`cmk clean` lists entries. `--prune` removes entries unreferenced by the current
project's lock, skipping locked entries and local development overlays;
other projects may need to rebuild those entries. `--all` removes the store
and download cache.

When the project and a recipe need the same library version, declare it once
and connect recipes through `needs`. Enable each dependency's external-library
option so it consumes the shared prefix; vendored copies require their own
configuration or patch.
