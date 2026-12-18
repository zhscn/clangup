"""Local clangup toolchain and lazily built libc++ modules for a target configuration."""

load("@prelude//utils:source_listing.bzl", "SourceListingInfo")

ClangInfo = provider(fields = [
    "cxx", "scanner", "mode", "cxxflags",
    "ldflags", "stdlib", "inputs", "dep_processor",
])

def clang_dep():
    return attrs.toolchain_dep(default = "toolchains//:clang", providers = [ClangInfo])

def _stdlib(ctx, cxx, flags):
    # Each module has a separate action. Only actual imports pull them into the build.
    result = {}
    for name in ["std", "std.compat"]:
        src = ctx.attrs.prefix + "/share/libc++/v1/" + name + ".cppm"
        obj = ctx.actions.declare_output(name + ".o", has_content_based_path = True)
        pcm = ctx.actions.declare_output(name + ".pcm", has_content_based_path = True)
        imports = {}
        objects = [obj]
        cmd = cmd_args(cxx, flags, "-x", "c++-module", "-c", src, hidden = ctx.attrs.inputs)
        if name == "std.compat":
            imports["std"] = result["std"].pcm
            objects.extend(result["std"].objects)
            cmd.add(cmd_args(imports["std"], format = "-fmodule-file=std={}"))
        cmd.add("-o", obj.as_output(), cmd_args(pcm.as_output(), format = "-fmodule-output={}"))
        ctx.actions.run(cmd, category = "cpp_std", identifier = name, local_only = True)
        result[name] = struct(pcm = pcm, inputs = imports, objects = objects)
    return result

def _toolchain(ctx):
    prefix = ctx.attrs.prefix
    if not prefix.startswith("/"):
        fail("Select libcxx in clangup.yaml and run 'clangup sync' to set [clangup] prefix")
    cxx = prefix + "/bin/clang++"
    common = ["-ffunction-sections", "-fdata-sections"]
    common += ["-O0", "-g"] if ctx.attrs.mode == "debug" else ["-O2", "-DNDEBUG"]
    link = []
    if ctx.attrs.sanitizer != "none":
        link.append("-fsanitize=" + ctx.attrs.sanitizer)
        common += link + ["-fno-omit-frame-pointer"]
    common += ctx.attrs.compile_flags
    flags = ["-std=c++" + ctx.attrs.standard] + common + ctx.attrs.cxx_flags

    # Keep the prelude's Make escaping and path normalization, and check the
    # resulting paths against the local action's inputs in the same process.
    tools = ctx.attrs._cxx_tools[SourceListingInfo].sources
    processor = ctx.actions.copied_dir("dep_processor", {
        "depfile.py": ctx.attrs._depfile,
        "makefile_to_dep_file.py": tools["makefile_to_dep_file.py"],
        "dep_file_utils.py": tools["dep_file_utils.py"],
    })
    return [
        DefaultInfo(),
        ClangInfo(
            cxx = cxx,
            scanner = prefix + "/bin/clang-scan-deps",
            dep_processor = cmd_args("/usr/bin/python3", "-B", processor.project("depfile.py"), hidden = processor),
            mode = "Debug" if ctx.attrs.mode == "debug" else "Release",
            cxxflags = flags,
            ldflags = link + ctx.attrs.link_flags,
            stdlib = _stdlib(ctx, cxx, flags),
            inputs = ctx.attrs.inputs,
        ),
    ]

clang_toolchain = rule(
    impl = _toolchain,
    attrs = {
        "prefix": attrs.string(),
        "standard": attrs.enum(["23", "26"], default = "23"),
        "mode": attrs.enum(["debug", "release"], default = select({
            "rules_cpp//:optimized": "release",
            "DEFAULT": "debug",
        })),
        "sanitizer": attrs.enum(["none", "address", "thread", "undefined"], default = select({
            "rules_cpp//:address": "address",
            "DEFAULT": "none",
        })),
        "compile_flags": attrs.list(attrs.string(), default = []),
        "cxx_flags": attrs.list(attrs.string(), default = []),
        "link_flags": attrs.list(attrs.string(), default = []),
        "inputs": attrs.list(attrs.source(), default = []),
        "_cxx_tools": attrs.dep(default = "prelude//cxx/tools:source_listing"),
        "_depfile": attrs.source(default = "rules_cpp//:depfile.py"),
    },
    is_toolchain_rule = True,
)
