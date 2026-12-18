"""Public entry points for clangup-backed C++ libraries and executables."""

load(":cmake.bzl", "CMakeProject", "resolve_cmake", _cmake = "cmake", _cmake_project = "cmake_project")
load(":features.bzl", _cc_args = "cc_args", _cc_feature = "cc_feature")
load(":package.bzl", "package_abi")
load(":modules.bzl", "compile_units")
load(":toolchain.bzl", "ClangInfo", "clang_dep", _cc_toolchain = "cc_toolchain")

cc_toolchain = _cc_toolchain
clang_toolchain = _cc_toolchain
cc_args = _cc_args
cc_feature = _cc_feature
cmake = _cmake
cmake_project = _cmake_project

_Library = provider(fields = ["spec", "children", "project", "groups", "index", "graph"])
_Variant = provider(fields = ["index"])

def clangup_llvm():
    """Read the workspace's machine-local compiler selection."""
    return {
        "prefix": read_root_config("clangup", "prefix", ""),
        "identity": read_root_config("clangup", "identity", ""),
    }

def _specialize(ctx):
    library = ctx.attrs.library[_Library]

    def resolved(bundle):
        def finish(indices):
            index = compile_units(ctx, library.spec, bundle, indices, {})
            return [DefaultInfo(), _Variant(index = index)]

        return _bind(ctx, library.children, ctx.attrs.groups, finish)

    return resolve_cmake(ctx, library.project, ctx.attrs.groups, resolved)

_variant = rule(
    impl = _specialize,
    attrs = {
        "library": attrs.dep(providers = [_Library]),
        "groups": attrs.list(attrs.list(attrs.string())),
    },
)

def _bind(ctx, children, groups, finish):
    # A final link can request a larger CMake build than a standalone library.
    # Bind that library to the selected artifacts once, including in diamonds.
    indices = {}
    tasks = []
    for dep in children:
        library = dep[_Library]
        if not library.groups or library.groups == groups:
            indices[dep.label] = library.index
        else:
            tasks.append((_variant, {
                "library": dep,
                "groups": groups,
            }))

    def ready(results):
        for task, result in zip(tasks, results):
            indices[task[1]["library"].label] = result[_Variant].index
        return finish([indices[dep.label] for dep in children])

    if not tasks:
        return ready([])
    return ctx.actions.anon_targets(tasks).promise.map(ready)

def _emit(ctx, spec, children, project, groups, bundle, indices):
    impact = ctx.actions.declare_output("impact.json")
    plan = ctx.actions.declare_output("graph.json")
    db = ctx.actions.declare_output("compile_commands.json", has_content_based_path = False)
    out = ctx.actions.declare_output(ctx.label.name if spec.binary else "objects", dir = not spec.binary, has_content_based_path = False)
    outputs = {"impact": impact.as_output(), "plan": plan.as_output(), "default": out.as_output(), "database": db.as_output()}
    graph = {}
    for child in children:
        graph.update(child[_Library].graph)
    graph[spec.label] = {
        "module": spec.owner,
        "sources": spec.sources,
        "exports": spec.exported_modules,
        "deps": [child[_Library].spec.label for child in children],
        "forward": [child[_Library].spec.label for child, export in zip(children, spec.forward) if export],
        "external": spec.names,
    }
    sources = ctx.actions.write_json("module-sources.json", {
        "version": 1,
        "target": spec.label,
        "configuration": str(ctx.label),
        "graph": graph,
        "module": spec.owner,
        "sources": spec.sources,
    }, absolute = True)
    sub = {
        "impact": [DefaultInfo(default_output = impact)],
        "plan": [DefaultInfo(default_output = plan)],
        "module-sources": [DefaultInfo(default_output = sources, other_outputs = [f for node in graph.values() for f in node["sources"].values()])],
        "compilation-database": [DefaultInfo(default_output = db)],
    }
    for kind, suffix in [("object", ".o"), ("bmi", ".pcm"), ("prepare", "/compile_commands.json")]:
        units = {}
        for path in spec.sources:
            file = ctx.actions.declare_output("units/" + path + suffix)
            outputs[kind + "/" + path] = file.as_output()
            units[path] = [DefaultInfo(default_output = file)]
        sub[kind] = [DefaultInfo(sub_targets = units)]
    if bundle:
        sub["cmake"] = [DefaultInfo(default_output = bundle.manifest)]
    if not spec.binary and not spec.shared_lib:
        install = ctx.actions.declare_output("install", dir = True)
        outputs["install"] = install.as_output()
        sub["install"] = [DefaultInfo(default_output = install)]
        archive = ctx.actions.declare_output("lib" + ctx.label.name + ".a")
        outputs["archive"] = archive.as_output()
        sub["archive"] = [DefaultInfo(default_output = archive)]
    if spec.shared:
        shared = ctx.actions.declare_output("shared", dir = True)
        outputs["shared"] = shared.as_output()
        sub["shared"] = [DefaultInfo(default_output = shared)]
    runtime = []
    if spec.runtime and (spec.binary or spec.section_flag):
        libs = ctx.actions.declare_output("runtime", dir = True, has_content_based_path = False)
        outputs["runtime"] = libs.as_output()
        runtime.append(libs)
    infos = []
    if spec.section_flag:
        test = ctx.actions.declare_output("check", has_content_based_path = not runtime)
        outputs["test"] = test.as_output()
        infos.append(ExternalRunnerTestInfo(type = "custom", command = [cmd_args(test, hidden = runtime)]))
        sub["test"] = [DefaultInfo(default_output = test, other_outputs = runtime), RunInfo(args = cmd_args(test, hidden = runtime))]
    index = compile_units(ctx, spec, bundle, indices, outputs)
    infos.append(DefaultInfo(default_output = out, sub_targets = sub, other_outputs = runtime if spec.binary else []))
    if spec.binary:
        infos.append(RunInfo(args = cmd_args(out, hidden = runtime)))
    else:
        infos.append(_Library(spec = spec, graph = graph, children = children, project = project, groups = groups, index = index))
    return infos

def _definitions(label, definitions):
    values = {}
    for definition in definitions:
        key = definition.split("=", 1)[0].split("(", 1)[0]
        if key in values and values[key] != definition:
            fail("{}: conflicting definitions {} and {}".format(label, values[key], definition))
        values[key] = definition
    return values.values()

def _impl(ctx):
    tc = ctx.attrs._tc[ClangInfo]
    owner = ctx.attrs.module
    flags = list(ctx.attrs.compiler_flags)
    shared = ctx.attrs.link_style == "shared"
    if shared or ctx.attrs.pic:
        flags.append("-fPIC")
    section_flag = None
    if ctx.attrs.inline_tests and tc.enable_tests:
        section = "rules_cpp_" + owner.replace("_", "_u").replace(".", "_d")
        section_flag = '-DRULES_CPP_SECTION="' + section + '"'
        flags += ["-DCPP_TEST=1", section_flag, "-include", ctx.attrs._test_header]

    if ctx.attrs.binary and ctx.attrs.link_style != "objects":
        fail("Set link_style on the library supplying the archive")
    if ctx.attrs.binary and ctx.attrs.exported_deps:
        fail("{}: only libraries can publish exported_deps".format(ctx.label))
    if ctx.attrs.exported_modules != None and (ctx.attrs.binary or owner):
        fail("{}: exported_modules applies to cpp_library".format(ctx.label))
    children = []
    forwarded = {dep.label: True for dep in ctx.attrs.exported_deps if type(dep) != "tuple"}
    exported_names = [dep[1] for dep in ctx.attrs.exported_deps if type(dep) == "tuple"]
    projects = {}
    names = []
    for dep in ctx.attrs.deps + ctx.attrs.exported_deps:
        if type(dep) == "tuple":
            project, name = dep
            projects[project.label] = project
            names.append(name)
        else:
            children.append(dep)
            project = dep[_Library].project
            if project:
                projects[project.label] = project
    if len(projects) > 1:
        fail("{}: use one CMake dependency project per link, got {}".format(ctx.label, projects.keys()))
    project = projects.values()[0] if projects else None
    groups = []
    exported = list(ctx.attrs.exported_include_dirs)
    public_headers = list(ctx.attrs.exported_headers)
    headers = ctx.attrs.headers + public_headers
    public = list(ctx.attrs.exported_defines)
    definitions = ctx.attrs.defines + public
    # Retain ordered flag groups intact, even when two options share an operand.
    public_flags = {str(ctx.label): ctx.attrs.exported_preprocessor_flags}
    preprocessor = dict(public_flags)
    includes = ctx.attrs.include_dirs + exported
    for child in children:
        child_spec = child[_Library].spec
        dirs = child_spec.exported_include_dirs
        includes.extend(dirs)
        headers.extend(child_spec.public_headers)
        definitions.extend(child_spec.public)
        preprocessor.update(child_spec.public_flags)
        names.extend(child_spec.exported_names)
        if child.label in forwarded:
            exported.extend(dirs)
            public_headers.extend(child_spec.public_headers)
            public.extend(child_spec.public)
            public_flags.update(child_spec.public_flags)
            exported_names.extend(child_spec.exported_names)
        for group in child[_Library].groups:
            if group not in groups:
                groups.append(group)
    if names:
        groups = [names] + [group for group in groups if group != names]
    sources = {s.short_path: s for s in ctx.attrs.srcs}
    if ctx.attrs.package_abi and ctx.attrs.package_abi != package_abi(tc):
        fail("{}: incompatible module package. Match producer standard, runtime and configuration".format(ctx.label))
    if ctx.attrs.static_lib and ((sources and not ctx.attrs.package_abi) or ctx.attrs.binary):
        fail("A prebuilt archive requires a source-free library")
    if not sources and (ctx.attrs.binary or owner):
        fail("{}: expected non-empty srcs".format(ctx.label))
    if len(sources) != len(ctx.attrs.srcs):
        fail("{}: expected unique source paths".format(ctx.label))
    flags.extend(["-D" + value for value in _definitions(ctx.label, definitions)])
    for group in preprocessor.values():
        flags.extend(group)
    spec = struct(
        public = _definitions(ctx.label, public),
        public_flags = public_flags,
        tc = tc,
        owner = owner,
        binary = ctx.attrs.binary,
        archive = ctx.attrs.link_style == "static",
        shared = shared,
        soname = ctx.attrs.shared_lib.basename if ctx.attrs.shared_lib else "lib" + ctx.label.name + ".so",
        shared_lib = ctx.attrs.shared_lib,
        runtime = any([c[_Library].spec.runtime or c[_Library].spec.shared for c in children]),
        forward = [child.label in forwarded for child in children],
        exported_modules = ctx.attrs.exported_modules,
        exported_include_dirs = dedupe(exported),
        exported_names = exported_names,
        root = ctx.label.project_root,
        label = str(ctx.label.raw_target()),
        names = names,
        section_flag = section_flag,
        runner = ctx.attrs._test_main,
        flags = flags,
        sources = sources,
        inputs = tc.inputs + ctx.attrs.inputs,
        headers = dedupe(headers),
        public_headers = dedupe(public_headers),
        prebuilt = ctx.attrs.static_lib,
        package = struct(
            headers = ctx.attrs.headers + ctx.attrs.exported_headers,
            exported_headers = ctx.attrs.exported_headers,
            dirs = ctx.attrs.include_dirs + ctx.attrs.exported_include_dirs,
            private_count = len(ctx.attrs.include_dirs),
            deps = [c[_Library].spec.label for c in children],
            defines = ctx.attrs.defines,
            public = ctx.attrs.exported_defines,
            flags = ctx.attrs.compiler_flags,
            public_flags = ctx.attrs.exported_preprocessor_flags,
            inputs = ctx.attrs.inputs,
        ),
        include_dirs = dedupe(includes),
        link_flags = ctx.attrs.link_flags,
    )

    def resolved(bundle):
        def finish(indices):
            return _emit(ctx, spec, children, project, groups, bundle, indices)

        return _bind(ctx, children, groups, finish)

    return resolve_cmake(ctx, project, groups, resolved)

_dep = attrs.one_of(
    attrs.tuple(attrs.dep(providers = [CMakeProject]), attrs.string()),
    attrs.dep(providers = [_Library]),
)

_target = rule(
    impl = _impl,
    attrs = {
        "srcs": attrs.list(attrs.source()),
        "shared_lib": attrs.option(attrs.source(), default = None),
        "package_abi": attrs.string(default = ""),
        "static_lib": attrs.option(attrs.source(), default = None),
        "exported_headers": attrs.list(attrs.source(), default = []),
        "headers": attrs.list(attrs.source()),
        "include_dirs": attrs.list(attrs.source(allow_directory = True), default = []),
        "exported_include_dirs": attrs.list(attrs.source(allow_directory = True), default = []),
        "exported_deps": attrs.list(_dep, default = []),
        "exported_modules": attrs.option(attrs.list(attrs.string()), default = None),
        "inputs": attrs.list(attrs.source(), default = []),
        "module": attrs.string(),
        "binary": attrs.bool(),
        "link_style": attrs.enum(["objects", "static", "shared"], default = "objects"),
        "pic": attrs.bool(default = False),
        "inline_tests": attrs.bool(default = False),
        "defines": attrs.list(attrs.string(), default = []),
        "exported_defines": attrs.list(attrs.string(), default = []),
        "exported_preprocessor_flags": attrs.list(attrs.string(), default = []),
        "compiler_flags": attrs.list(attrs.string(), default = []),
        "link_flags": attrs.list(attrs.string(), default = []),
        "deps": attrs.list(_dep),
        "_tc": clang_dep(),
        "_test_header": attrs.source(default = "rules_cpp//test:test.h"),
        "_test_main": attrs.source(default = "rules_cpp//test:main.cc"),
    },
)

def _normalize(dep):
    if type(dep) == "string" and "::" in dep and "/" not in dep and not dep.startswith(":"):
        return cmake(dep)
    return dep

_SOURCES = ["cc", "cpp", "cxx", "c++", "cppm", "ixx", "ccm", "cxxm", "c++m", "mpp", "mxx"]
_HEADERS = ["h", "hh", "hpp", "hxx", "h++", "inc", "inl", "ipp", "tpp", "tcc"]

def _declare(name, module, deps, srcs, headers, binary = False, exported_deps = [], **kwargs):
    _target(
        name = name,
        module = module,
        binary = binary,
        srcs = srcs if srcs != None else glob(["**/*." + ext for ext in _SOURCES]),
        headers = headers if headers != None else glob(["**/*." + ext for ext in _HEADERS]),
        deps = select_map(deps, lambda items: [_normalize(d) for d in items]),
        exported_deps = select_map(exported_deps, lambda items: [_normalize(d) for d in items]),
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

def cpp_prebuilt_library(name, static_lib = None, shared_lib = None, deps = [], headers = [], include_dirs = [], **kwargs):
    """Publish an SDK library and its consumer requirements."""
    if (shared_lib == None) == (static_lib == None):
        fail("Supply exactly one of static_lib and shared_lib")
    _declare(
        name, "", deps, [], [],
        static_lib = static_lib,
        shared_lib = shared_lib,
        link_style = "shared" if shared_lib != None else "static",
        exported_headers = headers,
        exported_include_dirs = include_dirs,
        **kwargs
    )

def cpp_binary(name, deps = [], srcs = None, headers = None, **kwargs):
    """Link local sources and modules with native and CMake dependencies."""
    _declare(name, "", deps, srcs, headers, binary = True, inline_tests = False, **kwargs)
