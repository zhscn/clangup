"""Prelude support tools shared by the Clang and GCC templates."""

load("@prelude//cxx:cxx_toolchain_types.bzl", "BinaryUtilitiesInfo", "CxxPlatformInfo", "CxxToolchainInfo", "LinkerInfo", "RuntimeDependencyHandling")
load("@prelude//cxx:debug.bzl", "SplitDebugMode")
load("@prelude//tests:test_toolchain.bzl", "noop_test_toolchain")
load("@prelude//toolchains:genrule.bzl", "system_genrule_toolchain")
load("@prelude//toolchains:python.bzl", "system_python_bootstrap_toolchain")
load("@prelude//toolchains:remote_test_execution.bzl", "remote_test_execution_toolchain")
load("@rules_cppm//:toolchain.bzl", "toolchain_root")

def config_value(axis, settings, default = []):
    config = get_root_cell_name() + "//buck/config:"
    values = {config + "{}[{}]".format(axis, key): value for key, value in settings.items()}
    values["DEFAULT"] = default
    return select(values)

def project_flags(standard):
    """Shared driver, compile and C++ defaults for the project templates."""
    if standard not in ["20", "23", "26"]:
        fail("Expected C++ standard 20, 23 or 26")
    return struct(
        mode = config_value("compilation_mode", {"opt": "opt", "dbg": "dbg"}, "fastbuild"),
        driver = ["-pthread"] + config_value("sanitizer", {
            name: ["-fsanitize=" + name] for name in ["address", "thread", "undefined", "leak"]
        }),
        compile = config_value("compilation_mode", {
            "dbg": ["-g"],
            "opt": ["-O2", "-g0", "-DNDEBUG"],
        }) + config_value("sanitizer", {"none": []}, ["-fno-omit-frame-pointer", "-fno-sanitize-recover=all"]),
        cxx = ["-std=c++" + standard] + config_value("exceptions", {"off": ["-fno-exceptions"]}) + config_value("rtti", {"off": ["-fno-rtti"]}),
    )

def common_toolchains():
    system_genrule_toolchain(name = "genrule", visibility = ["PUBLIC"])
    system_python_bootstrap_toolchain(name = "python_bootstrap", visibility = ["PUBLIC"])
    noop_test_toolchain(name = "test", visibility = ["PUBLIC"])
    remote_test_execution_toolchain(name = "remote_test_execution", visibility = ["PUBLIC"])

def _fields(info, **overrides):
    # Preserve all fields supplied by Prelude's system and archive toolchains.
    return {k: getattr(info, k) for k in dir(info)} | overrides

def _configured_cxx(ctx):
    base = ctx.attrs.base[CxxToolchainInfo]
    platform = ctx.attrs.base[CxxPlatformInfo]
    if ctx.attrs.runtime_dependency_handling:
        base = CxxToolchainInfo(**_fields(
            base,
            runtime_dependency_handling = RuntimeDependencyHandling(ctx.attrs.runtime_dependency_handling),
        ))
    if ctx.attrs.split:
        if base.cxx_compiler_info.compiler_type != "clang":
            fail("The split_dwarf preset requires Clang")
        if ctx.attrs.lto or base.cxx_compiler_info.supports_content_based_paths:
            fail("split_dwarf requires no_lto and fixed object paths")
        root = toolchain_root(ctx.attrs.prefix, ctx.attrs.distribution)
        dwp = RunInfo(args = cmd_args(root, format = "{}/bin/llvm-dwp"))
        # Prelude tracks original native objects as debug inputs for thin archives.
        base = CxxToolchainInfo(**_fields(
            base,
            split_debug_mode = SplitDebugMode("single"),
            binary_utilities_info = BinaryUtilitiesInfo(**_fields(base.binary_utilities_info, dwp = dwp)),
            linker_info = LinkerInfo(**_fields(base.linker_info, archive_contents = "thin")),
        ))
    if ctx.attrs.gcno:
        base = CxxToolchainInfo(**_fields(base, gcno_files = True))
    return [DefaultInfo(), base, platform]

_configured_toolchain = rule(
    impl = _configured_cxx,
    is_toolchain_rule = True,
    attrs = {
        "base": attrs.toolchain_dep(providers = [CxxToolchainInfo, CxxPlatformInfo]),
        "prefix": attrs.option(attrs.string(), default = None),
        "distribution": attrs.option(attrs.exec_dep(), default = None),
        "runtime_dependency_handling": attrs.option(attrs.enum(RuntimeDependencyHandling.values()), default = None),
        "split": attrs.bool(),
        "lto": attrs.bool(),
        "gcno": attrs.bool(),
    },
)

def configured_toolchain(prefix = None, distribution = None, gcc = False, runtime_dependency_handling = None):
    _configured_toolchain(
        name = "cxx",
        base = ":cxx_base",
        runtime_dependency_handling = runtime_dependency_handling,
        prefix = prefix,
        distribution = distribution,
        split = config_value("split_dwarf", {"on": True}, False),
        lto = config_value("lto", {"none": False}, True),
        gcno = config_value("coverage", {"on": gcc}, False),
        visibility = ["PUBLIC"],
    )
