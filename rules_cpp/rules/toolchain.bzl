"""Resolve Clang action flags and build the matching standard library modules."""

load("@prelude//utils:source_listing.bzl", "SourceListingInfo")
load(":features.bzl", "ArgsInfo", "FeatureInfo", "action_flags")

ClangInfo = provider(fields = [
    "target_triple", "sysroot", "archiver", "remote_archive",
    "prefix", "cxx", "scanner", "standard", "compilation_mode", "enable_tests", "cflags", "cxxflags", "module_flags",
    "ldflags", "action_groups", "extra_link_flags", "stdlib", "inputs", "dep_processor",
    "experimental_non_cascading", "dep_tools",
])

def clang_dep():
    return attrs.toolchain_dep(default = "toolchains//:clang", providers = [ClangInfo])

def _stdlib(ctx, cxx, flags, inputs):
    # Each module has a separate action. Only actual imports pull them into the build.
    result = {}
    for name in ["std", "std.compat"]:
        obj = ctx.actions.declare_output(name + ".o", has_content_based_path = True)
        pcm = ctx.actions.declare_output(name + ".pcm", has_content_based_path = True)
        imports = {}
        objects = [obj]
        cmd = cmd_args("/usr/bin/python3", ctx.attrs._stdlib, name, cxx, flags, "--", hidden = inputs)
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
        fail("Select a Clang toolchain in clangup.yaml and run 'clangup sync' to set [clangup] prefix")
    cxx = prefix + "/bin/clang++"
    inputs = list(ctx.attrs.inputs)
    if ctx.attrs.identity:
        inputs.append(ctx.actions.write("llvm.identity", ctx.attrs.identity))
    options = action_flags(ctx)
    target = []
    if ctx.attrs.target_triple:
        target.append("--target=" + ctx.attrs.target_triple)
    if ctx.attrs.sysroot:
        target.append("--sysroot=" + ctx.attrs.sysroot)
    if ctx.attrs.remote_archive and not ctx.attrs.archiver:
        fail("Remote archives require a declared execution-platform archiver")
    debug_dir = []
    if ctx.attrs.remote_archive:
        # DW_AT_comp_dir otherwise changes object digests across checkouts.
        debug_dir = ["-fdebug-compilation-dir=."]
    standard = target + debug_dir + ["-std=c++" + ctx.attrs.standard]
    extra = ctx.attrs.compile_flags + ctx.attrs.cxx_flags
    module_flags = standard + options.module + extra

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
            prefix = prefix,
            cxx = cxx,
            scanner = prefix + "/bin/clang-scan-deps",
            dep_tools = processor,
            dep_processor = cmd_args("/usr/bin/python3", "-B", processor.project("depfile.py"), hidden = processor),
            standard = ctx.attrs.standard,
            compilation_mode = ctx.attrs.compilation_mode,
            enable_tests = ctx.attrs.enable_tests,
            experimental_non_cascading = ctx.attrs.experimental_non_cascading,
            target_triple = ctx.attrs.target_triple,
            sysroot = ctx.attrs.sysroot,
            archiver = ctx.attrs.archiver[RunInfo] if ctx.attrs.archiver else prefix + "/bin/llvm-ar",
            remote_archive = ctx.attrs.remote_archive,
            cflags = target + debug_dir + options.c + ctx.attrs.compile_flags + ctx.attrs.c_flags,
            cxxflags = standard + options.cxx + extra,
            module_flags = module_flags,
            ldflags = target + options.link + ctx.attrs.link_flags,
            action_groups = options.groups,
            extra_link_flags = ctx.attrs.link_flags,
            stdlib = _stdlib(ctx, cxx, module_flags, inputs),
            inputs = inputs,
        ),
    ]

cc_toolchain = rule(
    impl = _toolchain,
    attrs = {
        "prefix": attrs.string(),
        "target_triple": attrs.string(default = ""),
        "sysroot": attrs.string(default = ""),
        "archiver": attrs.option(attrs.exec_dep(providers = [RunInfo]), default = None),
        "remote_archive": attrs.bool(default = False),
        "identity": attrs.string(default = ""),
        "standard": attrs.enum(["23", "26"], default = "23"),
        "compilation_mode": attrs.string(default = ""),
        "enable_tests": attrs.bool(default = False),
        "experimental_non_cascading": attrs.bool(default = False),
        "args": attrs.list(attrs.dep(providers = [ArgsInfo]), default = []),
        "known_features": attrs.list(attrs.dep(providers = [FeatureInfo]), default = []),
        "enabled_features": attrs.list(attrs.dep(providers = [FeatureInfo]), default = []),
        "compile_flags": attrs.list(attrs.string(), default = []),
        "c_flags": attrs.list(attrs.string(), default = []),
        "cxx_flags": attrs.list(attrs.string(), default = []),
        "link_flags": attrs.list(attrs.string(), default = []),
        "inputs": attrs.list(attrs.source(), default = []),
        "_cxx_tools": attrs.dep(default = "prelude//cxx/tools:source_listing"),
        "_depfile": attrs.source(default = "rules_cpp//:depfile.py"),
        "_stdlib": attrs.source(default = "rules_cpp//:stdlib.py"),
    },
    is_toolchain_rule = True,
)
