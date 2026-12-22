# Buck2 project template

The [shared workspace](template/) defines the cell layout, common
[constraints](template/buck/config/BUCK), [aliases](template/buck/config/defs.bzl)
and inline tests. Each compiler preset adds `buck/config/backend.bzl`
for its defaults and modifiers, plus `buck/toolchains/BUCK` and
`buck/toolchains/defs.bzl` to register the matching tools.

- [clang/](clang/) supplies the default LLVM preset.
- [gcc/](gcc/) supplies the GCC preset selected by `--gcc`.
- [template/buck/platforms/](template/buck/platforms/) supplies the optional
  [remote execution platform](../docs/buck2/workspace.md#remote-execution-and-shared-caching).
- [example/](example/) demonstrates a module with a native zlib dependency.
- [tests/](tests/) builds temporary workspaces with a local rules_cppm checkout.

Run the [template tests](../docs/buck2/development.md#run-the-test-suite)
from this checkout. To try the generated project, run `go build -o /tmp/cmk ./cmd/cmk`
from the repository root and use that binary to [create a workspace](../docs/buck2/README.md#start-a-project).

[embed.go](embed.go) includes the workspace and both presets in cmk.
At project creation, cmk copies the selected files and adds the requested
rules_cppm release. Each generated project owns its presets and toolchains.
