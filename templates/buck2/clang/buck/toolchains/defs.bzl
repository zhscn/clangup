"""Select one set of driver flags for Prelude, the scanner and libc++."""

load("@prelude//cxx:cxx_toolchain_types.bzl", "LinkerType")
load("@prelude//toolchains:cxx.bzl", "CxxToolsInfo", "cxx_tools_info_toolchain", "system_cxx_toolchain")
load("@toolchains//:common.bzl", "common_toolchains", "configured_toolchain", "project_flags", _select = "config_value")
load("@rules_cppm//:toolchain.bzl", "module_toolchain", "toolchain_root")

def _llvm_tools_impl(ctx):
    root = toolchain_root(None, ctx.attrs.distribution)

    def tool(name):
        return cmd_args(root, format = "{}/bin/" + name)

    return [
        DefaultInfo(),
        CxxToolsInfo(
            compiler = tool("clang"),
            compiler_type = "clang",
            cxx_compiler = tool("clang++"),
            asm_compiler = tool("clang"),
            asm_compiler_type = "clang",
            archiver = tool("llvm-ar"),
            archiver_type = "gnu",
            linker = tool("clang++"),
            linker_type = LinkerType("darwin" if host_info().os.is_macos else "gnu"),
        ),
    ]

# Prelude configures this target and its distribution for the execution platform.
_llvm_tools = rule(impl = _llvm_tools_impl, attrs = {"distribution": attrs.dep()})

def default_toolchains(
        prefix = None,
        standard = "23",
        compile_flags = [],
        c_flags = [],
        cxx_flags = [],
        link_flags = [],
        sysroot = "",
        target_triple = "",
        link_style = "static",
        runtime_dependency_handling = "symlink",
        distribution = None,
        post_link_flags = [],
        link_ordering = None,
        supports_content_based_paths = False,
        gc_sections = True,
        sanitizer_flags = None):
    """Register the project C++ toolchain and matching named-module tools."""
    common_toolchains()
    flags = project_flags(standard, sanitizer_flags)
    if distribution != None:
        if prefix != None:
            fail("Specify either prefix or distribution, not both")
        _llvm_tools(name = "llvm_tools", distribution = distribution)
        register = cxx_tools_info_toolchain
        tools = {"cxx_tools_info": ":llvm_tools"}
    else:
        if prefix == None:
            prefix = read_root_config("rules_cppm", "llvm_prefix", "/usr")
        if not prefix.startswith("/"):
            fail("Expected an absolute LLVM prefix")
        llvm = prefix + "/bin/"
        register = system_cxx_toolchain
        tools = {
            "compiler_type": "clang",
            "compiler": llvm + "clang",
            "cxx_compiler": llvm + "clang++",
            "linker": llvm + "clang++",
            "archiver": llvm + "llvm-ar",
            "ranlib": llvm + "llvm-ranlib",
            "nm": llvm + "llvm-nm",
        }
    target = (["--target=" + target_triple] if target_triple else []) + (["--sysroot=" + sysroot] if sysroot else [])
    runtime = _select("stdlib", {"libc++": ["-stdlib=libc++"], "libstdc++": ["-stdlib=libstdc++"]})
    common = target + flags.driver + _select("lto", {
        "thin": ["-flto=thin"],
        "full": ["-flto=full"],
    })
    common = common + _select("coverage", {"on": ["-fprofile-instr-generate=.coverage/%m-%p.profraw"]})
    compile = common + flags.compile
    if gc_sections:
        compile = compile + ["-ffunction-sections", "-fdata-sections"]
        strip_flag = "-Wl,-dead_strip" if host_info().os.is_macos else "-Wl,--gc-sections"
        link_flags = [strip_flag] + link_flags
    compile = compile + _select("coverage", {"on": ["-fcoverage-mapping"]})
    compile = compile + _select("split_dwarf", {"on": ["-g", "-gsplit-dwarf=single"]})
    hardening = _select("hardening", {
        mode: ["-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_" + mode.upper()]
        for mode in ["none", "fast", "extensive", "debug"]
    })
    cxx = compile + flags.cxx + runtime + _select("stdlib", {"libc++": hardening})
    # Remote actions read PCMs after the producer's workspace has disappeared.
    if read_root_config("build", "execution_platforms") == "//buck/platforms:remote":
        cxx = cxx + ["-Xclang", "-fmodules-embed-all-files"]
    if host_info().os.is_macos:
        config = get_root_cell_name() + "//buck/config:"
        tools["target_compatible_with"] = [
            config + "linker[system]",
            config + "rtlib[compiler-rt]",
            config + "unwindlib[libunwind]",
            config + "split_dwarf[off]",
        ]
        link = common + runtime + link_flags
    else:
        unwind_dir = read_root_config("rules_cppm", "libunwind_dir", "")
        # Prelude selects LLD for Clang on Linux.
        link = _select("linker", {"system": ["-fuse-ld=ld"]}) + common + runtime + _select("rtlib", {
            "compiler-rt": ["--rtlib=compiler-rt"],
            "libgcc": ["--rtlib=libgcc"],
        }) + _select("unwindlib", {
            "libgcc": ["--unwindlib=libgcc"],
            "libunwind": ["--unwindlib=libunwind"] + (["-L" + unwind_dir] if unwind_dir else []),
        }) + link_flags
    register(
        name = "cxx_base",
        c_flags = compile + compile_flags + c_flags,
        cxx_flags = cxx + compile_flags + cxx_flags,
        link_flags = link,
        link_style = link_style,
        link_ordering = link_ordering,
        post_link_flags = post_link_flags,
        supports_content_based_paths = supports_content_based_paths,
        visibility = ["PUBLIC"],
        **tools
    )
    configured_toolchain(
        prefix = prefix,
        distribution = distribution,
        runtime_dependency_handling = runtime_dependency_handling,
    )
    module_toolchain(
        name = "modules",
        prefix = prefix,
        distribution = distribution,
        experimental_non_cascading = _select("non_cascading", {"on": True}, False),
        visibility = ["PUBLIC"],
    )
