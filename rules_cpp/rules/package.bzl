"""Stage a configured native library closure as a relocatable Buck package."""

def package_abi(tc):
    return repr([tc.standard, tc.cxxflags, tc.module_flags, tc.ldflags])

def package_entry(spec, archive, units, exposed):
    # Only interfaces participate in reconstruction. The archive supplies
    # implementation units, test-free code and module initialization.
    files = {"library.a": archive}
    sources = []
    for path, unit in units.items():
        if unit.interface:
            files["src/" + path] = spec.sources[path]
            sources.append("src/" + path)
    for header in spec.package.headers:
        files["src/" + header.short_path] = header
    for i, directory in enumerate(spec.package.dirs):
        files["include/" + str(i)] = directory
    return struct(
        files = files,
        sources = sources,
        imports = {u.name: u.imports for u in units.values() if u.interface},
        exports = exposed,
        meta = spec.package,
        forward = spec.forward,
        link_flags = spec.link_flags,
        unsupported = bool(spec.names or spec.shared or spec.section_flag or spec.package.inputs),
    )

def install(actions, spec, packages, output):
    names = {key: "dep" + str(i) for i, key in enumerate(packages)}
    names[spec.label] = "library"
    files = {}
    nodes = []
    abi = package_abi(spec.tc)
    for label, package in packages.items():
        if package.unsupported:
            actions.run(
                cmd_args("/bin/sh", "-c", 'echo "$1 requires a static native package with inline tests disabled and self-contained inputs" >&2; exit 1', "install", label, output),
                category = "cpp_install_unsupported",
                local_only = True,
            )
            return
        meta = package.meta
        name = names[label]
        prefix = name + "/"
        files.update({prefix + path: file for path, file in package.files.items()})
        dirs = [prefix + "include/" + str(i) for i in range(len(meta.dirs))]
        args = {
            "name": name,
            "srcs": [prefix + path for path in package.sources],
            "headers": [prefix + "src/" + h.short_path for h in meta.headers],
            "exported_headers": [prefix + "src/" + h.short_path for h in meta.exported_headers],
            "static_lib": prefix + "library.a",
            "link_style": "static",
            "package_abi": abi,
            "defines": meta.defines,
            "exported_defines": meta.public,
            "compiler_flags": meta.flags,
            "exported_preprocessor_flags": meta.public_flags,
            "link_flags": package.link_flags,
            "include_dirs": dirs[:meta.private_count],
            "exported_include_dirs": dirs[meta.private_count:],
            "exported_modules": package.exports,
            "deps": [":" + names[d] for d, public in zip(meta.deps, package.forward) if not public],
            "exported_deps": [":" + names[d] for d, public in zip(meta.deps, package.forward) if public],
        }
        if label == spec.label:
            args["visibility"] = ["PUBLIC"]
        nodes.append({"target": args, "imports": package.imports})
    files["package.json"] = actions.write_json("package.json", {"version": 1, "libraries": nodes}, pretty = True)
    lines = ['load("@rules_cpp//:defs.bzl", "cpp_library")']
    for node in nodes:
        lines.append("cpp_library(**" + repr(node["target"]) + ")")
    files["BUCK"] = actions.write("package.BUCK", "\n".join(lines))
    actions.copied_dir(output, files)
