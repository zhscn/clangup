# Buck2 project template

Edit [template/buck/config/defs.bzl](template/buck/config/defs.bzl) to change
presets such as `debug` and `release`. The [constraints](template/buck/config/BUCK)
define the available choices and their defaults. The project toolchains turn
those choices into compiler and linker flags.

- [template/](template/) supplies the workspace, Clang toolchain and inline tests.
- [template/buck/platforms/](template/buck/platforms/) supplies the optional
  [remote execution platform](../docs/buck2/workspace.md#remote-execution-and-shared-caching).
- [gcc/](gcc/) replaces the toolchain registration and adds GCC support.
- [example/](example/) demonstrates a module with a native zlib dependency.
- [tests/](tests/) builds temporary workspaces with a local rules_cppm checkout.

Run the [template tests](../docs/buck2/development.md#run-the-test-suite)
from this checkout. To try the generated project, run `go build -o /tmp/cmk ./cmd/cmk`
from the repository root and use that binary to [create a workspace](../docs/buck2/README.md#start-a-project).

[embed.go](embed.go) includes the base workspace and GCC overlay in cmk.
At project creation, cmk copies the selected files and adds the requested
rules_cppm release. Each generated project owns its presets and toolchains.
