"""Public entry points for clangup-backed C++ libraries and executables."""

load(":features.bzl", _cc_args = "cc_args", _cc_feature = "cc_feature")
load(":modules.bzl", "compile_units")
load(":toolchain.bzl", "ClangInfo", "clang_dep", _cc_toolchain = "cc_toolchain")

cc_toolchain = _cc_toolchain
clang_toolchain = _cc_toolchain
cc_args = _cc_args
cc_feature = _cc_feature

_Library = provider(fields = ["exported_include_dirs", "index"])

def _emit(ctx, spec, indices):
    plan = ctx.actions.declare_output("graph.json")
    db = ctx.actions.declare_output("compile_commands.json", has_content_based_path = False)
    out = ctx.actions.declare_output(ctx.label.name if spec.binary else "objects", dir = not spec.binary)
    outputs = {"plan": plan.as_output(), "default": out.as_output(), "database": db.as_output()}
    sources = ctx.actions.write_json("module-sources.json", {
        "version": 1,
        "target": spec.label,
        "module": spec.owner,
        "sources": spec.sources,
    }, absolute = True)
    sub = {
        "plan": [DefaultInfo(default_output = plan)],
        "module-sources": [DefaultInfo(default_output = sources, other_outputs = spec.sources.values())],
        "compilation-database": [DefaultInfo(default_output = db)],
    }
    infos = []
    if spec.section_flag:
        test = ctx.actions.declare_output("check", has_content_based_path = True)
        outputs["test"] = test.as_output()
        infos.append(ExternalRunnerTestInfo(type = "custom", command = [cmd_args(test)]))
        sub["test"] = [DefaultInfo(default_output = test), RunInfo(args = cmd_args(test))]
    index = compile_units(ctx, spec, indices, outputs)
    infos.append(DefaultInfo(default_output = out, sub_targets = sub))
    if spec.binary:
        infos.append(RunInfo(args = cmd_args(out)))
    else:
        infos.append(_Library(exported_include_dirs = spec.exported_include_dirs, index = index))
    return infos

def _impl(ctx):
    tc = ctx.attrs._tc[ClangInfo]
    owner = ctx.attrs.module
    flags = list(ctx.attrs.compiler_flags)
    section_flag = None
    if ctx.attrs.inline_tests and tc.enable_tests:
        section = "rules_cpp_" + owner.replace("_", "_u").replace(".", "_d")
        section_flag = '-DRULES_CPP_SECTION="' + section + '"'
        flags += ["-DCPP_TEST=1", section_flag, "-include", ctx.attrs._test_header]

    if ctx.attrs.binary and ctx.attrs.exported_deps:
        fail("{}: only libraries can publish exported_deps".format(ctx.label))
    if ctx.attrs.exported_modules != None and (ctx.attrs.binary or owner):
        fail("{}: exported_modules applies to cpp_library".format(ctx.label))
    children = ctx.attrs.deps + ctx.attrs.exported_deps
    forwarded = {dep.label: True for dep in ctx.attrs.exported_deps}
    exported = list(ctx.attrs.exported_include_dirs)
    includes = ctx.attrs.include_dirs + exported
    for child in children:
        dirs = child[_Library].exported_include_dirs
        includes.extend(dirs)
        if child.label in forwarded:
            exported.extend(dirs)
    sources = {s.short_path: s for s in ctx.attrs.srcs}
    if not sources and (ctx.attrs.binary or owner):
        fail("{}: expected non-empty srcs".format(ctx.label))
    if len(sources) != len(ctx.attrs.srcs):
        fail("{}: expected unique source paths".format(ctx.label))
    spec = struct(
        tc = tc,
        owner = owner,
        binary = ctx.attrs.binary,
        forward = [child.label in forwarded for child in children],
        exported_modules = ctx.attrs.exported_modules,
        exported_include_dirs = dedupe(exported),
        root = ctx.label.project_root,
        label = str(ctx.label.raw_target()),
        section_flag = section_flag,
        runner = ctx.attrs._test_main,
        flags = flags,
        sources = sources,
        inputs = tc.inputs + ctx.attrs.inputs,
        headers = ctx.attrs.headers,
        include_dirs = dedupe(includes),
        link_flags = ctx.attrs.link_flags,
    )

    return _emit(ctx, spec, [dep[_Library].index for dep in children])

_target = rule(
    impl = _impl,
    attrs = {
        "srcs": attrs.list(attrs.source()),
        "headers": attrs.list(attrs.source()),
        "include_dirs": attrs.list(attrs.source(allow_directory = True), default = []),
        "exported_include_dirs": attrs.list(attrs.source(allow_directory = True), default = []),
        "exported_deps": attrs.list(attrs.dep(providers = [_Library]), default = []),
        "exported_modules": attrs.option(attrs.list(attrs.string()), default = None),
        "inputs": attrs.list(attrs.source(), default = []),
        "module": attrs.string(),
        "binary": attrs.bool(),
        "inline_tests": attrs.bool(default = False),
        "compiler_flags": attrs.list(attrs.string(), default = []),
        "link_flags": attrs.list(attrs.string(), default = []),
        "deps": attrs.list(attrs.dep(providers = [_Library])),
        "_tc": clang_dep(),
        "_test_header": attrs.source(default = "rules_cpp//test:test.h"),
        "_test_main": attrs.source(default = "rules_cpp//test:main.cc"),
    },
)

_SOURCES = ["cc", "cpp", "cxx", "c++", "cppm", "ixx", "ccm", "cxxm", "c++m", "mpp", "mxx"]
_HEADERS = ["h", "hh", "hpp", "hxx", "h++", "inc", "inl", "ipp", "tpp", "tcc"]

def _declare(name, module, deps, srcs, headers, binary = False, **kwargs):
    _target(
        name = name,
        module = module,
        binary = binary,
        srcs = srcs if srcs != None else glob(["**/*." + ext for ext in _SOURCES]),
        headers = headers if headers != None else glob(["**/*." + ext for ext in _HEADERS]),
        deps = deps,
        **kwargs
    )

def cpp_module(name, module = None, deps = [], srcs = None, headers = None, inline_tests = False, exported_deps = [], **kwargs):
    """Compile one named module, including all of its partitions and implementations."""
    _declare(name, module or name, deps, srcs, headers, exported_deps = exported_deps, inline_tests = inline_tests, **kwargs)

def cpp_library(name, deps = [], srcs = None, headers = None, exported_deps = [], exported_modules = None, **kwargs):
    """Expose the selected local primary interfaces and forwarded libraries."""
    _declare(
        name, "", deps, srcs, headers,
        exported_deps = exported_deps,
        exported_modules = exported_modules,
        inline_tests = False,
        **kwargs
    )

def cpp_binary(name, deps = [], srcs = None, headers = None, **kwargs):
    """Link local sources and modules with their libraries."""
    _declare(name, "", deps, srcs, headers, binary = True, inline_tests = False, **kwargs)
