"""Run the check driver with the workspace's execution-platform Python."""

load("@prelude//decls:toolchains_common.bzl", "toolchains_common")
load("@prelude//python_bootstrap:toolchain.bzl", "PythonBootstrapToolchainInfo")
load("@rules_cppm//:toolchain.bzl", "ModuleTools", "module_tools_dep")

def _impl(ctx):
    python = ctx.attrs._python[PythonBootstrapToolchainInfo].interpreter
    return [DefaultInfo(), ctx.attrs.tools[ModuleTools], RunInfo(args = cmd_args(python, "-B", ctx.attrs.driver))]

developer_tools = rule(
    impl = _impl,
    attrs = {
        "tools": module_tools_dep(),
        "_python": toolchains_common.python_bootstrap(),
        "driver": attrs.source(),
    },
)
