"""Translate P1689 results into per-translation-unit Clang actions."""

load("@prelude//utils:graph_utils.bzl", "post_order_traversal")
load(":package.bzl", "install", "package_entry")
load(":cmake.bzl", "CMakeModules", "compile_args", "link_args")

_Usage = provider(fields = ["flags", "link", "inputs", "tag", "modules"])
_Reports = transitive_set(json_projections = {
    "commands": lambda item: item.commands,
    "plans": lambda item: item.plans,
})
_Index = provider(fields = ["packages", "runtime", "reports", "primaries", "objects", "owners", "link_flags"])

def _clang_action(actions, spec, usage, path, category, cmd, filter_bmis = False):
    # Macros can change imports, and a value change can leave P1689 identical.
    # Give the scanner and the compiler independent header dependencies.
    tag = usage.tag
    # A cross-configuration hit for an identical command can otherwise reuse
    # an object without recording the new configuration's dep-file filters.
    base = ("deps/direct/" if filter_bmis else "deps/") + category + "/" + path
    depfile = actions.declare_output(base + ".d", has_content_based_path = True)
    actions.run(
        cmd_args(
            spec.tc.dep_processor,
            tag.tag_artifacts(depfile.as_output()),
            cmd,
            hidden = usage.inputs,
        ),
        category = category,
        identifier = spec.label + " " + path,
        dep_files = {"headers": tag},
        metadata_env_var = "CPP_INPUTS",
        metadata_path = base + ".json",
        local_only = True,
    )

def _usage(actions, spec, manifests, bundle):
    # Resolving the CMake usage requirements before scanning is important for
    # imports controlled by macros or generated headers.
    flags = list(spec.flags)
    options = []
    link = []
    modules = []
    includes = [("-I", directory) for directory in spec.include_dirs]
    if manifests:
        data = manifests[0].read_json()
        if spec.names:
            group = data["requests"].index(spec.names)
            dirs, options = compile_args(bundle, data, group)
            includes.extend(dirs)
            modules = data["compile"][group]["modules"]
        link = link_args(bundle, data)

    # A newly available file can satisfy __has_include or shadow another header.
    # Track membership independently of the contents filtered by each dep file.
    tag = actions.artifact_tag()
    inputs = list(spec.inputs)
    if spec.headers:
        inputs.append(actions.write(
            "deps/headers",
            spec.headers,
            use_dep_files_placeholder_for_content_based_paths = True,
        ))
        inputs.append(tag.tag_inputs(cmd_args(spec.headers)))
    if includes:
        names = actions.declare_output("deps/include-dirs.json", has_content_based_path = True)
        actions.run(
            cmd_args(spec.tc.dep_processor, "--list", names.as_output(), [d for _, d in includes]),
            category = "cpp_header_names",
            local_only = True,
        )
        inputs.append(names)
        for option, directory in includes:
            flags.extend([option, tag.tag_inputs(directory)])
    return _Usage(flags = flags + options, link = link, inputs = inputs, tag = tag, modules = modules)

def _scan(actions, spec, manifests, bundle, outputs, ordinary):
    usage = _usage(actions, spec, manifests, bundle)
    for path, src in spec.sources.items():
        cmd = cmd_args(
            spec.tc.scanner, "-format=p1689", "-o", outputs[path], "--",
            spec.tc.cxx, spec.tc.module_flags, usage.flags, "-x", "c++", "-c", src, "-o", path + ".o",
        )
        _clang_action(actions, spec, usage, path, "cpp_scan", cmd)
        if ordinary:
            cmd = cmd_args(
                spec.tc.scanner, "-format=p1689", "-o", ordinary[path], "--",
                spec.tc.cxx, spec.tc.cxxflags, usage.flags, "-x", "c++", "-c", src, "-o", path + ".o",
            )
            _clang_action(actions, spec, usage, path, "cpp_scan_object", cmd)
    return [usage]

_scan_actions = dynamic_actions(
    impl = _scan,
    attrs = {
        "spec": dynattrs.value(typing.Any),
        "manifests": dynattrs.list(dynattrs.artifact_value()),
        "bundle": dynattrs.value(typing.Any),
        "outputs": dynattrs.dict(str, dynattrs.output()),
        "ordinary": dynattrs.dict(str, dynattrs.output()),
    },
)

def _parse(scans, ordinary, spec, available, owners):
    local = {}
    primaries = {spec.owner: True} if spec.owner else {}
    units = {}
    needed = {}
    for path, scan in scans.items():
        rules = scan.read_json()["rules"]
        if len(rules) != 1 or len(rules[0].get("provides", [])) > 1:
            fail("{}: expected one P1689 rule with at most one provider".format(path))
        rule = rules[0]
        name = None
        interface = False
        for entry in rule.get("provides", []):
            name = entry["logical-name"]
            primary = name.split(":")[0]
            if spec.owner and primary != spec.owner:
                fail("{}: unexpected provider {} in {}".format(path, name, spec.label))
            if name in local or name in available or primary in owners:
                fail("{}: duplicate provider of {} at {}".format(spec.label, name, path))
            primaries[primary] = True
            local[name] = path
            interface = entry.get("is-interface", True)
        if ordinary:
            (obj,) = ordinary[path].read_json()["rules"]
            if obj.get("provides", []) != rule.get("provides", []):
                fail("{}: action flags change module identity. Use source_compile_actions".format(path))
            if name and not interface and obj.get("requires", []) != rule.get("requires", []):
                fail("{}: partition imports differ between actions. Use source_compile_actions".format(path))
            if not name:
                rule = obj
        imports = [r["logical-name"] for r in rule.get("requires", [])]
        for dep in imports:
            needed[dep] = True
        units[path] = struct(name = name, interface = interface, imports = imports)
    for primary in primaries:
        if primary not in local or not units[local[primary]].interface:
            fail("{}: missing primary interface for {}".format(spec.label, primary))

    edges = {}
    for path, unit in units.items():
        edges[path] = []
        for name in unit.imports:
            if name in local:
                if unit.interface and not units[local[name]].interface:
                    fail("{}: interface imports implementation partition {}".format(path, name))
                edges[path].append(local[name])
            elif name not in available:
                if name in owners:
                    fail("{}: {} is provided by {} but not visible to {}. Check deps, exported_deps and exported_modules".format(path, name, owners[name], spec.label))
                fail("{}: missing direct dependency for {} in {}".format(path, name, spec.label))
    return units, needed, post_order_traversal(edges), primaries.keys()

def _compile(actions, spec, usage, modules, path, unit, emit):
    # Only the primary name is visible across a module boundary. Clang still
    # needs the transitive closure of PCM artifacts for each imported name.
    inputs = {}
    for name in unit.imports:
        inputs.update(modules[name].inputs)
        inputs[name] = modules[name].pcm

    src = spec.sources[path]
    obj = actions.declare_output(path + ".o", has_content_based_path = True)
    flags = spec.tc.module_flags if emit else spec.tc.cxxflags
    args = cmd_args(spec.tc.cxx, flags, usage.flags, "-x", "c++-module" if emit else "c++")
    direct = {name: True for name in unit.imports}
    filter_bmis = spec.tc.experimental_non_cascading and len(inputs) > len(direct)
    for name, pcm in inputs.items():
        arg = cmd_args(pcm, format = "-fmodule-file=" + name + "={}")
        # Clang needs the full closure to load a direct BMI. In experimental
        # mode its signature covers contributing imports, so Buck can filter
        # indirect PCMs through the same dep file as optional headers.
        if filter_bmis and name not in direct:
            arg = usage.tag.tag_inputs(arg)
        args.add(arg)
    args.add("-c", src)
    cmd = cmd_args(args, "-o", obj.as_output())
    if emit:
        pcm = actions.declare_output(path + ".pcm", has_content_based_path = True)
        cmd.add(cmd_args(pcm.as_output(), format = "-fmodule-output={}"))
        modules[unit.name] = struct(pcm = pcm, inputs = inputs)
    _clang_action(actions, spec, usage, path, "cpp_compile", cmd, filter_bmis)
    entry = {
        "file": src,
        "directory": cmd_args(spec.root, delimiter = ""),
        "arguments": cmd_args(args, hidden = usage.inputs),
    }
    plan = {"provides": unit.name, "bmi": emit, "imports": unit.imports, "inputs": inputs.keys()}
    return obj, entry, plan

def _link(actions, spec, inputs, output, test):
    tc = spec.tc
    cmd = cmd_args(tc.cxx, tc.ldflags, hidden = tc.inputs)
    if spec.runtime:
        cmd.add("-Wl,-rpath,$ORIGIN/runtime")
    if test:
        runner = actions.declare_output("test_main.o", has_content_based_path = True)
        actions.run(
            cmd_args(tc.cxx, tc.cxxflags, spec.section_flag, "-c", spec.runner, "-o", runner.as_output(), hidden = tc.inputs),
            category = "cpp_test_main",
            local_only = True,
        )
        # LLD otherwise collects the test section even with __start/__stop references.
        cmd.add("-Wl,-z,nostart-stop-gc", runner)
    cmd.add(inputs, "-o", output)
    actions.run(cmd, category = "cpp_test_link" if test else "cpp_link", local_only = True)

def _graph(actions, spec, scan_info, scans, ordinary, deps, external, outputs):
    usage = scan_info.providers[_Usage]
    modules = dict(spec.tc.stdlib)
    published = {}
    owners = {}
    link = []
    link_flags = {spec.label: spec.link_flags}
    packages = {}
    runtime = {}
    children = []
    commands = {}
    if external:
        cmake = external[0].providers[CMakeModules]
        commands.update(cmake.commands)
        for name, entry in cmake.entries.items():
            if ":" not in name:
                owners[name] = "CMake target " + entry.target
        for name in usage.modules:
            modules[name] = cmake.entries[name]
    for dep, forward in zip(deps, spec.forward):
        index = dep.providers[_Index]
        for name, origin in index.owners.items():
            if name in owners and owners[name] != origin:
                fail("Two providers of {}: {} and {}".format(name, owners[name], origin))
            owners[name] = origin
        modules.update(index.primaries)
        if forward:
            published.update(index.primaries)
        for soname, lib in index.runtime.items():
            if soname in runtime and runtime[soname] != lib:
                fail("Conflicting shared libraries named " + soname)
            runtime[soname] = lib
        packages.update(index.packages)
        link.extend(index.objects)
        link_flags.update(index.link_flags)
        children.append(index.reports)

    units, needed, order, primaries = _parse(scans, ordinary, spec, modules, owners)
    exposed = primaries if spec.exported_modules == None else spec.exported_modules
    for name in exposed:
        if name not in primaries:
            fail("{}: exported_modules must name a local primary interface, got {}".format(spec.label, name))
    for name in spec.tc.stdlib.keys() + usage.modules:
        if name in needed:
            link.extend(modules[name].objects)
    objects = {}
    plan = {}
    for path in order:
        unit = units[path]
        emit = unit.interface or unit.name in needed
        obj, entry, decision = _compile(actions, spec, usage, modules, path, unit, emit)
        objects[path + ".o"] = obj
        commands[spec.label + "/" + path] = entry
        reason = "no-provider"
        if unit.interface:
            reason = "interface"
        elif unit.name:
            reason = "imported-partition" if emit else "unused-partition"
        decision["reason"] = reason
        decision["indirect"] = [name for name in decision["inputs"] if name not in unit.imports]
        plan[path] = decision
        if outputs:
            actions.run(cmd_args("/bin/cp", obj, outputs["object/" + path]), category = "cpp_object_output", identifier = path, local_only = True)
            prepared = actions.write_json("editor/" + path + ".json", [entry], absolute = True, with_inputs = True)
            actions.run(cmd_args("/bin/cp", prepared, outputs["prepare/" + path]), category = "cpp_prepare", identifier = path, local_only = True)
            bmi = outputs["bmi/" + path]
            if emit:
                cmd = cmd_args("/bin/cp", modules[unit.name].pcm, bmi)
            else:
                # Only a request for this subtarget should fail.
                cmd = cmd_args("/bin/sh", "-c", 'echo "$1 does not emit a BMI. See the plan subtarget." >&2; exit 1', "bmi", path, bmi)
            actions.run(cmd, category = "cpp_bmi_output", identifier = path, local_only = True)
    # The last occurrence of a shared dependency follows every dependent.
    link = list(reversed(dedupe(list(reversed(link)))))
    all_objs = objects.values() + link
    if not spec.binary and not spec.shared_lib:
        archive = spec.prebuilt
        if not archive:
            archive = actions.declare_output("static/library.a", has_content_based_path = True)
            actions.run(
                cmd_args(spec.tc.archiver, "rcsD", archive.as_output(), objects.values(), hidden = [] if spec.tc.remote_archive else spec.tc.inputs),
                category = "cpp_archive",
                local_only = not spec.tc.remote_archive,
                allow_cache_upload = spec.tc.remote_archive,
            )
        if outputs:
            actions.run(cmd_args("/bin/cp", archive, outputs["archive"]), category = "cpp_archive_output", local_only = True)
    if not spec.binary:
        packages[spec.label] = package_entry(spec, None if spec.shared_lib else archive, units, exposed)
        if "install" in outputs:
            install(actions, spec, packages, outputs["install"])
    if "runtime" in outputs:
        actions.copied_dir(outputs["runtime"], runtime)
    selected = all_objs
    if spec.shared:
        lib = spec.shared_lib
        if not lib:
            lib = actions.declare_output("dynamic/" + spec.soname, has_content_based_path = True)
            actions.run(
                cmd_args(spec.tc.cxx, spec.tc.ldflags, "-shared", "-Wl,-soname," + spec.soname,
                         "-Wl,-rpath,$ORIGIN", all_objs, usage.link, link_flags.values(),
                         "-o", lib.as_output(), hidden = spec.tc.inputs),
                category = "cpp_shared_link",
                local_only = True,
            )
        if spec.soname in runtime:
            fail("Conflicting shared libraries named " + spec.soname)
        runtime[spec.soname] = lib
        selected = [lib]
        if outputs:
            actions.copied_dir(outputs["shared"], runtime)
    elif spec.archive:
        selected = [archive] + link
    reports = actions.tset(
        _Reports,
        value = struct(commands = commands, plans = {spec.label: plan}),
        children = children,
    )
    if outputs:
        actions.write_json(outputs["plan"], plan, pretty = True)
        # Project reports only for explicit requests. Compilation database
        # consumers also need the referenced sources and BMIs materialized.
        for kind, key in [("plans", "impact"), ("commands", "database")]:
            chunks = actions.write_json(
                kind + ".json", reports.project_as_json(kind, ordering = "postorder"),
                absolute = True, with_inputs = kind == "commands",
            )
            actions.run(
                cmd_args(spec.tc.dep_processor, "--report", kind, chunks, outputs[key]),
                category = "cpp_compilation_database" if kind == "commands" else "cpp_impact",
                local_only = True,
            )
        link_inputs = all_objs + usage.link + link_flags.values()
        if spec.binary:
            _link(actions, spec, link_inputs, outputs["default"], False)
        else:
            actions.symlinked_dir(outputs["default"], objects)
        if "test" in outputs:
            _link(actions, spec, link_inputs, outputs["test"], True)
    if spec.binary:
        return []
    owners.update({name: spec.label for name in primaries})
    published.update({name: modules[name] for name in exposed})
    return [_Index(
        reports = reports,
        primaries = published,
        owners = owners,
        objects = selected,
        packages = packages,
        runtime = runtime,
        link_flags = link_flags,
    )]

_compile_actions = dynamic_actions(
    impl = _graph,
    attrs = {
        "spec": dynattrs.value(typing.Any),
        "scan_info": dynattrs.dynamic_value(),
        "ordinary": dynattrs.dict(str, dynattrs.artifact_value()),
        "scans": dynattrs.dict(str, dynattrs.artifact_value()),
        "deps": dynattrs.list(dynattrs.dynamic_value()),
        "external": dynattrs.list(dynattrs.dynamic_value()),
        "outputs": dynattrs.dict(str, dynattrs.output()),
    },
)

def compile_units(ctx, spec, bundle, indices, outputs):
    scans = {p: ctx.actions.declare_output(p + ".ddi", has_content_based_path = True) for p in spec.sources}
    ordinary = {}
    if spec.tc.module_flags != spec.tc.cxxflags:
        ordinary = {p: ctx.actions.declare_output(p + ".object.ddi", has_content_based_path = True) for p in spec.sources}
    scan_info = ctx.actions.dynamic_output_new(_scan_actions(
        spec = spec,
        manifests = [bundle.manifest] if bundle else [],
        bundle = bundle,
        ordinary = {path: f.as_output() for path, f in ordinary.items()},
        outputs = {path: f.as_output() for path, f in scans.items()},
    ))
    return ctx.actions.dynamic_output_new(_compile_actions(
        spec = spec,
        scan_info = scan_info,
        scans = scans,
        ordinary = ordinary,
        deps = indices,
        external = [bundle.modules] if bundle else [],
        outputs = outputs,
    ))
