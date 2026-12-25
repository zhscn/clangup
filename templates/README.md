# Project templates

`cmk new` combines the backend defaults with one preset. The module
starter also includes the [mtest sources](common/vendor/mtest/).
The project owns the resulting files. Later template updates affect only
new projects.

| Command | Shared files | Preset |
| --- | --- | --- |
| `cmk new demo` | [CMake](cmake/common/) | [Executable](cmake/default/) |
| `cmk new demo --modules` | [CMake](cmake/common/) | [Module library, app, unit and API tests](cmake/modules/) |

Edit mtest headers, module sources and the runner in `common/vendor/mtest/`.
Keep the [CMake adapter](cmake/modules/vendor/mtest/) in the module preset.
Each module project receives a self-contained `vendor/mtest/` with its own
build files. The plain CMake executable omits mtest.

Keep each file in one layer. Use regular files and directories. The CMake
renderer substitutes `{name}` with the project name and `{mod}` with the
sanitized module identifier. cmk generates `cmk.yaml` from the selected
settings and supplies `CmkModules.cmake` for module projects.

## Test local changes

Point `CMK_TEMPLATE_DIR` at the directory containing `common/` and `cmake/`.

```sh
work=$(mktemp -d)
go build -o "$work/cmk" ./cmd/cmk
export CMK_TEMPLATE_DIR="$PWD/templates"
"$work/cmk" new "$work/app" -y
"$work/cmk" new "$work/lib" --modules -y
go test ./internal/clangup/templates ./internal/cmk
```

The override bypasses template downloads and caching. Unset it to use
published templates.

## Distribution

The [publication workflow](../.github/workflows/templates.yml) runs when
templates change on main and supports manual dispatch. It copies the shared files into
`cmake/modules/` and includes the Buck2 layer from the v0.10.2 release.
Older v1 clients check for both layers before creating any project.
Tine maintains the current Buck2 starter separately. The workflow tests the
extracted files and publishes one archive for all hosts. The upload Worker verifies the digest and writes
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
