"""Linux GCC toolchain for Prelude and C++ named modules."""

load("@prelude//toolchains:cxx.bzl", "system_cxx_toolchain")
load("@toolchains//:common.bzl", "common_toolchains", "configured_toolchain", "project_flags", _select = "config_value")
load("@rules_cppm//:toolchain.bzl", "module_toolchain")

def gcc_toolchains(
        prefix = "/usr",
        standard = "23",
        compile_flags = [],
        cxx_flags = [],
        link_flags = [],
        c_flags = [],
        post_link_flags = [],
        link_style = "static",
        runtime_dependency_handling = "symlink",
        # BFD needs consumers before their archives, including diamonds.
        link_ordering = "topological",
        supports_content_based_paths = False):
    """Use one GCC installation and configuration across the target graph."""
    if not prefix.startswith("/"):
        fail("Expected an absolute GCC prefix")
    flags = project_flags(standard)
    tools = prefix + "/bin/"
    common = flags.driver + _select("lto", {"full": ["-flto"]}) + _select("coverage", {"on": ["--coverage"]})
    compile = common + flags.compile
    common_toolchains()
    config = get_root_cell_name() + "//buck/config:"
    system_cxx_toolchain(
        name = "cxx_base",
        target_compatible_with = [
            config + "stdlib[libstdc++]",
            config + "linker[system]",
            config + "rtlib[libgcc]",
            config + "unwindlib[libgcc]",
        ],
        link_style = link_style,
        link_ordering = link_ordering,
        post_link_flags = post_link_flags,
        supports_content_based_paths = supports_content_based_paths,
        compiler_type = "gcc",
        compiler = tools + "gcc",
        cxx_compiler = tools + "g++",
        linker = tools + "g++",
        archiver = tools + "gcc-ar",
        ranlib = tools + "gcc-ranlib",
        nm = tools + "gcc-nm",
        c_flags = compile + compile_flags + c_flags,
        cxx_flags = compile + flags.cxx + compile_flags + cxx_flags,
        # Override Prelude's Linux LLD default for GCC's LTO plugin.
        link_flags = ["-fuse-ld=bfd"] + common + link_flags,
        visibility = ["PUBLIC"],
    )
    configured_toolchain(gcc = True, runtime_dependency_handling = runtime_dependency_handling)
    module_toolchain(
        name = "modules",
        prefix = prefix,
        visibility = ["PUBLIC"],
    )
