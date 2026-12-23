# Buck2 examples and tests

The [project templates](../templates/README.md) supply a
[shared workspace](../templates/buck2/common/) and the
[Clang](../templates/buck2/clang/) or [GCC](../templates/buck2/gcc/) preset.
Each preset adds `buck/config/backend.bzl` for its defaults and modifiers,
plus `buck/toolchains/BUCK` and `buck/toolchains/defs.bzl` to register its tools.

The [example](example/) demonstrates a module with a native zlib dependency.
The [tests](tests/) build temporary workspaces from the templates and a
local rules_cppm checkout. See the [development guide](../docs/buck2/development.md)
for the test commands and the [Buck2 quickstart](../docs/buck2/README.md#start-a-project)
to create a workspace.
