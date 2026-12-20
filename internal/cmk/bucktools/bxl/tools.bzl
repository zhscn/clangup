"""Select the project's LLVM installation only when tooling is requested."""

load("@rules_cpp//:toolchain.bzl", "ModuleTools", "module_tools_dep")

def _impl(ctx):
    return [DefaultInfo(), ctx.attrs.tools[ModuleTools]]

developer_tools = rule(impl = _impl, attrs = {"tools": module_tools_dep()})
