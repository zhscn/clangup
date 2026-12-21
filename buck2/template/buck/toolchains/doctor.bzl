"""Inspect the selected C++ toolchain without analyzing an application."""

load("@prelude//cxx:cxx_context.bzl", "get_cxx_toolchain_info")
load("@prelude//decls:toolchains_common.bzl", "toolchains_common")
load("@prelude//python_bootstrap:toolchain.bzl", "PythonBootstrapToolchainInfo")
load("@rules_cppm//:toolchain.bzl", "ModuleTools", "clang_scanner", "compiler_flags", "module_tools_dep")

def _doctor(ctx):
    python = ctx.attrs._python[PythonBootstrapToolchainInfo].interpreter
    tc = ctx.attrs._tools[ModuleTools]
    cxx = get_cxx_toolchain_info(ctx)
    compiler = cxx.cxx_compiler_info
    linker = cxx.linker_info
    configuration = ctx.actions.write_json("doctor.json", {
        "configuration": str(ctx.label),
        "mode": ctx.attrs.compilation_mode,
        "pic_behavior": "module-pic",
        "compiler": cmd_args(compiler.compiler),
        "backend": compiler.compiler_type,
        "scanner": None if compiler.compiler_type == "gcc" else cmd_args(clang_scanner(tc), delimiter = ""),
        "sysroot": ctx.attrs.sysroot,
        "module_flags": compiler_flags(compiler),
        "linker": cmd_args(linker.linker),
        "link_flags": cmd_args(linker.linker_flags or [], linker.post_linker_flags or []),
        "tools": {"archiver": cmd_args(linker.archiver)},
    }, with_inputs = True)
    scripts = ctx.actions.copied_dir("diagnostics", {
        "doctor.py": ctx.attrs.src,
        "stdlib.py": ctx.attrs._stdlib,
    })
    return [
        DefaultInfo(),
        RunInfo(args = cmd_args(python, "-B", scripts.project("doctor.py"), configuration, hidden = scripts)),
    ]

_toolchain_doctor = rule(
    impl = _doctor,
    attrs = {
        "compilation_mode": attrs.string(default = ""),
        "sysroot": attrs.string(default = ""),
        "_cxx_toolchain": toolchains_common.cxx(),
        "_tools": module_tools_dep(),
        "src": attrs.source(),
        "_python": toolchains_common.python_bootstrap(),
        "_stdlib": attrs.source(default = "rules_cppm//:stdlib.py"),
    },
)

def toolchain_doctor(name = "doctor", **kwargs):
    _toolchain_doctor(name = name, src = "doctor.py", **kwargs)
