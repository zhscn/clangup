"""Bind ordered CMake usage requirements to configured Buck2 targets."""

load("@prelude//utils:graph_utils.bzl", "post_order_traversal")
load(":toolchain.bzl", "ClangInfo", "clang_dep")

CMakeProject = provider(fields = ["src", "tc", "driver", "probe", "cmake", "ninja", "offline"])
_Outputs = provider(fields = ["manifest", "headers", "libs", "modules"])
CMakeModules = provider(fields = ["entries", "commands"])

def cmake(name, project = None):
    """Reference a CMake target, including unqualified names like zlibstatic."""
    return (project or read_root_config("rules_cpp", "cmake_project", "root//vendor:deps"), name)

def _project(ctx):
    paths = {s.short_path: s for s in ctx.attrs.srcs}
    if "CMakeLists.txt" not in paths or len(paths) != len(ctx.attrs.srcs):
        fail("{}: expected unique inputs including a top-level CMakeLists.txt".format(ctx.label))
    return [
        DefaultInfo(),
        CMakeProject(
            src = ctx.actions.copied_dir("src", paths),
            tc = ctx.attrs._tc[ClangInfo],
            driver = ctx.attrs._driver,
            probe = ctx.attrs._probe,
            cmake = ctx.attrs.cmake,
            ninja = ctx.attrs.ninja,
            offline = ctx.attrs.offline,
        ),
    ]

def cmake_project(name, srcs = None, **kwargs):
    """Declare a vendor tree, including placeholders for empty include directories."""
    _cmake_project(
        name = name,
        srcs = srcs if srcs != None else glob(["**", "**/.gitkeep"], exclude = ["BUCK"]),
        **kwargs
    )

_cmake_project = rule(
    impl = _project,
    attrs = {
        "srcs": attrs.list(attrs.source()),
        "offline": attrs.bool(default = False),
        "cmake": attrs.string(default = read_root_config("clangup", "cmake", "cmake")),
        "ninja": attrs.string(default = read_root_config("clangup", "ninja", "ninja")),
        "_tc": clang_dep(),
        "_driver": attrs.source(default = "rules_cpp//cmake:bridge.py"),
        "_probe": attrs.source(default = "rules_cpp//cmake:probe.cmake"),
    },
)

def _build_interfaces(actions, tc, manifest, headers, root):
    # The anonymous resolver owns one BMI graph for the whole configured
    # project. Consumers in different branches share the same PCM artifacts.
    modules = manifest.read_json()["modules"]
    edges = {}
    for name, unit in modules.items():
        if name in tc.stdlib:
            fail("CMake target {} redefines {}".format(unit["target"], name))
        edges[name] = []
        for dep in unit["requires"]:
            if dep not in tc.stdlib:
                if dep not in modules:
                    fail("CMake module {} requires unavailable module {}".format(name, dep))
                edges[name].append(dep)
    entries = dict(tc.stdlib)
    commands = {}
    for name in post_order_traversal(edges):
        unit = modules[name]
        inputs = {}
        objects = []
        for dep in unit["requires"]:
            entry = entries[dep]
            inputs.update(entry.inputs)
            inputs[dep] = entry.pcm
            objects.extend(entry.objects)
        directory = headers.project(unit["root"])
        source = directory.project(unit["source"])
        args = cmd_args(tc.cxx, tc.module_flags, hidden = [tc.inputs, directory])
        args.add(["-D" + d for d in unit["defines"]])
        for inc in unit["includes"]:
            args.add("-isystem" if inc["system"] else "-I", cmd_args(directory, format = "{}/" + inc["dir"]))
        args.add(unit["options"])
        for dep, f in inputs.items():
            args.add(cmd_args(f, format = "-fmodule-file=" + dep + "={}"))
        # CMake's archive already contains the module's object code.
        args.add("-x", "c++-module", "--precompile", source)
        pcm = actions.declare_output(unit["root"] + ".pcm", has_content_based_path = True)
        actions.run(
            cmd_args(args, "-o", pcm.as_output()),
            category = "cpp_external_bmi",
            identifier = name,
            local_only = True,
        )
        entries[name] = struct(pcm = pcm, inputs = inputs, objects = dedupe(objects), target = unit["target"])
        commands["cmake/" + name] = {"file": source, "directory": cmd_args(root, delimiter = ""), "arguments": args}
    return [CMakeModules(entries = {name: entries[name] for name in modules}, commands = commands)]

_interfaces = dynamic_actions(
    impl = _build_interfaces,
    attrs = {
        "tc": dynattrs.value(typing.Any),
        "manifest": dynattrs.artifact_value(),
        "headers": dynattrs.value(typing.Any),
        "root": dynattrs.value(typing.Any),
    },
)

def _link_flags(tc):
    # CMake passes language flags to the driver on links. Avoid adding them
    # twice and keep C++ runtime selection off C-only links.
    flags = []
    for group in tc.action_groups:
        if "link" in group.actions and "c" not in group.actions and "cxx" not in group.actions:
            flags.extend(group.args)
    return flags + tc.extra_link_flags

def _resolve(ctx):
    project = ctx.attrs.project[CMakeProject]
    tc = project.tc
    if tc.target_triple and not tc.sysroot:
        fail("CMake dependencies with an explicit target triple require a matching sysroot")
    # Separate outputs allow changes to archive contents to stop at the final link.
    headers = ctx.actions.declare_output("include", dir = True, has_content_based_path = True)
    libs = ctx.actions.declare_output("lib", dir = True, has_content_based_path = True)
    manifest = ctx.actions.declare_output("usage.json", has_content_based_path = True)
    request = ctx.actions.write_json("request.json", {
        "cmake": project.cmake,
        "ninja": project.ninja,
        "prefix": tc.prefix,
        "standard": tc.standard,
        "target": tc.target_triple,
        "sysroot": tc.sysroot,
        "mode": {"dbg": "Debug", "opt": "Release"}.get(tc.compilation_mode, ""),
        "cflags": tc.cflags,
        "cxxflags": tc.cxxflags,
        "module_flags": tc.module_flags,
        "ldflags": _link_flags(tc),
        "groups": ctx.attrs.groups,
        "offline": project.offline,
    })
    ctx.actions.run(
        cmd_args(
            "/usr/bin/python3", "-B", project.driver, request, project.probe, project.src,
            manifest.as_output(), headers.as_output(), libs.as_output(), tc.dep_tools,
            hidden = tc.inputs,
        ),
        category = "cmake_deps",
        local_only = True,
    )
    modules = ctx.actions.dynamic_output_new(_interfaces(
        tc = tc,
        manifest = manifest,
        headers = headers,
        root = ctx.attrs.project.label.project_root,
    ))
    return [
        DefaultInfo(default_output = manifest, other_outputs = [headers, libs]),
        _Outputs(manifest = manifest, headers = headers, libs = libs, modules = modules),
    ]

_resolver = rule(
    impl = _resolve,
    attrs = {
        "project": attrs.dep(providers = [CMakeProject]),
        "groups": attrs.list(attrs.list(attrs.string())),
    },
)

def resolve_cmake(ctx, project, groups, callback):
    if not project:
        return callback(None)
    task = ctx.actions.anon_target(_resolver, {"project": project, "groups": groups})
    return task.promise.map(lambda providers: callback(providers[_Outputs]))

def compile_args(outputs, data, group):
    usage = data["compile"][group]
    includes = [
        ("-isystem" if item["system"] else "-I", outputs.headers.project(item["dir"]))
        for item in usage["includes"]
    ]
    return includes, ["-D" + d for d in usage["defines"]] + usage["options"]

def link_args(outputs, data):
    # Repeated libraries and option/value pairs are meaningful to the linker.
    result = []
    for item in data["link"]:
        if "archive" in item:
            result.append(outputs.libs.project(item["archive"]))
        elif "system" in item:
            result.append(item["system"])
        else:
            result.append(item["flag"])
    return result
