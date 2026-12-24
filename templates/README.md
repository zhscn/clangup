# Project templates

`cmk new` copies one shared directory and one preset into a new project.
The project owns the resulting files. Later template updates affect only
new projects.

| Command | Shared files | Preset |
| --- | --- | --- |
| `cmk new demo` | [CMake](cmake/common/) | [Executable](cmake/default/) |
| `cmk new demo --modules` | [CMake](cmake/common/) | [Module library, app and test](cmake/modules/) |
| `cmk new demo --buck2` | [Buck2](buck2/common/) | [Clang](buck2/clang/) |
| `cmk new demo --buck2 --gcc` | [Buck2](buck2/common/) | [GCC](buck2/gcc/) |

Keep each file in one layer. Use regular files and directories. The CMake
renderer substitutes `{name}` with the project name and `{mod}` with the
sanitized module identifier. cmk generates `cmk.yaml` from the selected
settings and supplies `CmkModules.cmake` for module projects. Buck2 files
are copied literally. cmk fetches the selected `rules_cppm` tag separately
and copies its rules into `buck/rules_cppm/`. The generated
`buck/rules_cppm/VERSION` records the tag and full commit ID on separate lines.

## Test local changes

Point `CMK_TEMPLATE_DIR` at the directory containing both backend trees.
From the repository root, use a temporary directory outside any existing
Buck2 workspace.

```sh
work=$(mktemp -d)
go build -o "$work/cmk" ./cmd/cmk
export CMK_TEMPLATE_DIR="$PWD/templates"
"$work/cmk" new "$work/app" -y
"$work/cmk" new "$work/lib" --modules -y
"$work/cmk" new "$work/llvm" --buck2
"$work/cmk" new "$work/gnu" --buck2 --gcc
go test ./internal/clangup/templates ./internal/cmk
```

The override bypasses template downloads and caching. Unset it to use
published templates. See the [Buck2 test suite](../docs/buck2/development.md)
for compiler and workspace checks.

## Distribution

The [publication workflow](../.github/workflows/templates.yml) runs when
templates change on main and supports manual dispatch. It packages the Git
tree, tests the extracted files, then publishes a single archive for all
hosts. The upload Worker verifies the digest and writes
`templates/v1/<sha256>.tar.zst` before replacing the
[public index](https://dl.clangup.dev/templates/v1/latest.json). The index
records the archive SHA-256 and source commit. Keep the layout and
placeholders compatible with existing v1 clients.

The [clangup installer](../internal/clangup/templates/templates.go) stores
the index and verified trees under `$CLANGUP_HOME/templates/v1/`.
By default, the first `cmk new` after 24 hours refreshes the index.
Set `CMK_TEMPLATE_TTL` to a non-negative Go duration such as `30m` or `48h`
to change this interval. Use `CMK_TEMPLATE_TTL=0 cmk new demo` to check
R2 immediately. An unchanged digest reuses the installed tree.
If the service is unreachable, cmk warns and uses the previous installation
when available. A failed refresh leaves the index timestamp unchanged.
A checksum mismatch stops creation.
