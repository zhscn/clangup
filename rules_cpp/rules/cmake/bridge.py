"""Read the usage requirements of a C++ executable on Linux with CMake and Ninja."""

import json
import os
import re
import shlex
import shutil
import subprocess
import sys
from pathlib import Path


def require(ok, message):
    if not ok:
        raise ValueError(message)


def load(file):
    return json.loads(file.read_text())


def read_model(build, mode):
    reply = build / ".cmake/api/v1/reply"
    indexes = sorted(reply.glob("index-*.json"))
    require(indexes, "Missing CMake File API index")
    index = load(indexes[-1])
    model = load(reply / index["reply"]["codemodel-v2"]["jsonFile"])
    (cfg,) = [c for c in model["configurations"] if c["name"] == mode]
    # Interface libraries and imported targets can sit between a consumer and
    # the static library providing a module. Both kinds of target have IDs.
    targets = {
        r["id"]: reply / r["jsonFile"]
        for r in cfg["targets"] + cfg.get("abstractTargets", [])
    }
    probes = {
        r["name"]: load(targets[r["id"]])
        for r in cfg["targets"]
        if r["name"].startswith("_buck2_")
    }
    return probes, targets


def compile_dependencies(consumer, targets, loaded):
    """Follow CMake's evaluated usage requirements, excluding LINK_ONLY."""
    pending = list(consumer.get("compileDependencies", []))
    seen = {}
    for edge in pending:
        key = edge["id"]
        if key in seen or key not in targets:
            continue
        if key not in loaded:
            loaded[key] = load(targets[key])
        target = loaded[key]
        seen[key] = target
        pending.extend(target.get("interfaceCompileDependencies", []))
    return seen


def suffix(base, actual, kind):
    """Remove the shared driver flags only if their order and values agree."""
    require(
        actual[: len(base)] == base, f"Unsupported change to {kind}: {base} -> {actual}"
    )
    return actual[len(base) :]


def compile_data(target):
    require(len(target.get("compileGroups", ())) == 1, "Expected one C++ compile group")
    (group,) = target["compileGroups"]
    require(
        len(group["sourceIndexes"]) == 1,
        "Interface sources need additional compile actions",
    )
    return group_data(group)


def group_data(group):
    require(
        group["language"] == "CXX" and not group.get("precompileHeaders"),
        "Unexpected compile group",
    )
    return {
        "includes": [
            (i["path"], i.get("isSystem", False)) for i in group.get("includes", [])
        ],
        "defines": [d["define"] for d in group.get("defines", [])],
        "options": [
            a
            for f in group.get("compileCommandFragments", [])
            for a in shlex.split(f["fragment"])
        ],
    }


def link_data(target):
    return [
        (f["role"], arg)
        for f in target["link"].get("commandFragments", [])
        for arg in shlex.split(f["fragment"])
    ]


def extra_options(common, actual):
    options = suffix(common, actual, "compile options")
    require(
        all(
            s.startswith(("-D", "-U", "-W", "-f", "-m", "-pthread"))
            and "/" not in s
            and "@" not in s
            for s in options
        ),
        f"Unsupported compile options: {options}",
    )
    return options


def compile_usage(src, build, base, consumer, headers, roots):
    common = compile_data(base)
    actual = compile_data(consumer)
    require(
        not common["defines"] and not common["includes"],
        "Keep the dependency root free of global includes and definitions",
    )
    options = extra_options(common["options"], actual["options"])
    result = {"includes": [], "defines": actual["defines"], "options": options}
    headers.mkdir(parents=True, exist_ok=True)
    for path, system in actual["includes"]:
        directory = Path(path).resolve()
        require(
            directory.is_relative_to(src) or directory.is_relative_to(build),
            f"Unmodelled include directory: {path}",
        )
        require(directory.is_dir(), f"Missing exported include directory: {path}")
        if directory not in roots:
            roots[directory] = str(len(roots))
            shutil.copytree(directory, headers / roots[directory])
        result["includes"].append({"dir": roots[directory], "system": system})
    return result


def module_sources(target):
    # CMake may synthesize targets for the toolchain's std modules. Buck2
    # already provides them, including their initialization objects.
    if target["name"].startswith("@cmake_cxx_std"):
        return
    sets = target.get("fileSets", [])
    for source in target.get("sources", []):
        for index in source.get("fileSetIndexes", []):
            group = sets[index]
            if group["type"] == "CXX_MODULES" and group["visibility"] == "PUBLIC":
                yield source
                break


def relative_input(path, src, build):
    for root, prefix in [(src, "src"), (build, "build")]:
        if path.is_relative_to(root):
            return Path(prefix) / path.relative_to(root)
    raise ValueError(f"Unmodelled CMake module input: {path}")


def module_options(common, group, path):
    require(
        group is not None,
        f"Missing CMake compile group for {path}. Export a CXX_MODULES file set with its compile requirements",
    )
    actual = group_data(group)
    # A provider can add local diagnostics or generated definitions. Changing
    # the language mode or ABI would make the rebuilt BMI unsafe to consume.
    options = actual["options"]
    require(
        options[: len(common)] == common,
        f"Incompatible CMake module flags for {path}. Match the consumer language standard and toolchain",
    )
    for flag in options[len(common) :]:
        if flag.startswith(
            (
                "-std=",
                "-stdlib=",
                "-fexceptions",
                "-fno-exceptions",
                "-frtti",
                "-fno-rtti",
                "-fshort-",
                "-fpack-struct",
                "-march=",
                "-mabi=",
            )
        ):
            raise ValueError(
                f"Incompatible CMake module option {flag} for {path}. Select ABI flags on the consuming toolchain"
            )
    return actual, extra_options(common, options)


def scan_module(request, src, build, headers, common, target, source, index):
    from makefile_to_dep_file import rewrite_dep_file

    path = (src / source["path"]).resolve()
    require(
        path.is_file(),
        f"Missing published CMake module source {path}. Install interface sources with the archive",
    )
    relative = relative_input(path, src, build)
    groups = target.get("compileGroups", [])
    idx = source.get("compileGroupIndex", -1)
    actual, options = module_options(
        common, groups[idx] if 0 <= idx < len(groups) else None, path
    )
    includes = []
    flags = ["-D" + value for value in actual["defines"]]
    for folder, system in actual["includes"]:
        directory = relative_input(Path(folder).resolve(), src, build)
        includes.append({"dir": str(directory), "system": system})
        flags.extend(["-isystem" if system else "-I", folder])

    # Scan with the provider's private definitions and generated headers.
    # Preserve relative includes (including .cc files included by fmt) without
    # publishing the whole build tree, object files or CMake's scratch PCMs.
    compiler = Path(request["prefix"]) / "bin"
    depfile = build / "_buck2_module.d"
    scan = subprocess.check_output(
        [
            compiler / "clang-scan-deps",
            "-format=p1689",
            "--",
            compiler / "clang++",
            *request["module_flags"],
            *flags,
            *options,
            "-x",
            "c++",
            "-c",
            path,
            "-o",
            "module.o",
            "-MD",
            "-MF",
            depfile,
            "-MT",
            "deps",
        ]
    )
    (unit,) = json.loads(scan)["rules"]
    provides = unit.get("provides", [])
    require(len(provides) == 1, f"Expected a CMake module provider in {path}")
    provider = provides[0]
    if not provider.get("is-interface", True):
        return None
    name = provider["logical-name"]
    rewrite_dep_file(depfile, depfile)
    root = Path("modules") / str(index)
    for entry in depfile.read_text().splitlines():
        dependency = Path(entry).resolve()
        dest = headers / root / relative_input(dependency, src, build)
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(dependency, dest)
    require((headers / root / relative).is_file(), f"Missing module source: {path}")
    return {
        "name": name,
        "target": target["name"],
        "root": str(root),
        "source": str(relative),
        "requires": [r["logical-name"] for r in unit.get("requires", [])],
        "includes": includes,
        "defines": actual["defines"],
        "options": options,
    }


def collect_modules(request, src, build, headers, base, consumers, targets, usages):
    loaded = {}
    visible = [compile_dependencies(c, targets, loaded) for c in consumers]
    pending = [key for group in visible for key in group]
    modules = {}
    primaries = {}
    common = compile_data(base)["options"]
    for key in pending:
        if key in primaries:
            continue
        target = loaded[key]
        primaries[key] = []
        for source in module_sources(target):
            module = scan_module(
                request, src, build, headers, common, target, source, len(modules)
            )
            if not module:
                continue
            name = module["name"]
            require(name not in modules, f"Duplicate CMake provider of {name}")
            modules[name] = module
            if ":" not in name:
                primaries[key].append(name)
        # A public interface can itself import a private dependency. Its BMI
        # must travel with the interface, without enlarging a consumer's scope.
        if primaries[key]:
            pending.extend(compile_dependencies(target, targets, loaded))
    for group, usage in zip(visible, usages):
        usage["modules"] = [name for key in group for name in primaries[key]]
    return modules


def link_usage(src, build, base, consumer, libs):
    libs.mkdir(parents=True, exist_ok=True)
    result = []

    # The order and multiplicity of link items are significant.
    paths = {}
    as_linker_arg = False
    for role, arg in suffix(link_data(base), link_data(consumer), "link fragments"):
        if role == "flags" and (
            arg == "-Xlinker" or as_linker_arg or arg.startswith(("-Wl,", "-pthread"))
        ):
            require("/" not in arg and "@" not in arg, f"Unmodelled link option: {arg}")
            result.append({"flag": arg})
            as_linker_arg = arg == "-Xlinker"
        elif role == "libraries" and arg.startswith("-l"):
            result.append({"flag": arg})
        elif role == "libraries":
            path = (build / arg).resolve()
            require(path.is_file(), f"Unmodelled library: {arg}")
            if path.is_relative_to(build) or path.is_relative_to(src):
                require(
                    path.suffix == ".a",
                    f"Local shared libraries need runtime staging: {arg}",
                )
                if path not in paths:
                    paths[path] = str(len(paths)) + "/" + path.name
                    dest = libs / paths[path]
                    dest.parent.mkdir(exist_ok=True)
                    shutil.copyfile(path, dest)
                result.append({"archive": paths[path]})
            else:
                require(
                    path.is_relative_to("/usr/lib64")
                    or path.is_relative_to("/usr/lib")
                    or path.is_relative_to("/usr/local/lib"),
                    f"Unexpected host library: {arg}",
                )
                result.append({"system": arg if Path(arg).is_absolute() else str(path)})
        else:
            raise ValueError(f"Unsupported link fragment: {role} {arg}")
    return result


def program(name):
    path = shutil.which(name)
    require(
        path, f"Cannot locate {name!r}, set an absolute tool path under [rules_cpp]"
    )
    return str(Path(path).absolute())


def configure(request, probe, src, build):
    groups = request["groups"]
    require(groups and all(groups), "Missing CMake request")
    for group in groups:
        for name in group:
            require(
                re.fullmatch(r"[A-Za-z0-9_.+:-]+", name),
                f"Unsupported CMake target: {name!r}",
            )
    prefix = request["prefix"]
    mode = request["mode"]
    query = build / ".cmake/api/v1/query"
    query.mkdir(parents=True, exist_ok=True)
    (query / "codemodel-v2").touch()
    cmake = program(request["cmake"])
    ninja = program(request["ninja"])
    flags = []
    if request["target"]:
        flags.extend(
            [
                "-DCMAKE_SYSTEM_NAME=Linux",
                "-DCMAKE_SYSTEM_PROCESSOR=" + request["target"].split("-")[0],
            ]
        )
        flags.extend(
            f"-DCMAKE_{lang}_COMPILER_TARGET=" + request["target"]
            for lang in ("C", "CXX")
        )
    if request["sysroot"]:
        flags.append("-DCMAKE_SYSROOT=" + request["sysroot"])
    # Replace CMake's per-configuration defaults. Otherwise its trailing -O3
    # could override the optimization level selected by the Buck2 toolchain.
    for var, key in [
        ("C", "cflags"),
        ("CXX", "cxxflags"),
        ("EXE_LINKER", "ldflags"),
        ("SHARED_LINKER", "ldflags"),
        ("MODULE_LINKER", "ldflags"),
    ]:
        flags.append(f"-DCMAKE_{var}_FLAGS=" + shlex.join(request[key]))
        if mode:
            flags.append(f"-DCMAKE_{var}_FLAGS_{mode.upper()}=")
    subprocess.run(
        [
            cmake,
            "-S",
            src,
            "-B",
            build,
            "-G",
            "Ninja",
            "-DCMAKE_MAKE_PROGRAM=" + ninja,
            "-DCMAKE_TOOLCHAIN_FILE=" + prefix + "/toolchain.cmake",
            "-DCMAKE_BUILD_TYPE=" + mode,
            "-DCMAKE_CXX_STANDARD=" + request["standard"],
            "-DCMAKE_CXX_STANDARD_REQUIRED=ON",
            "-DCMAKE_CXX_EXTENSIONS=OFF",
            *flags,
            "-DCMAKE_PROJECT_TOP_LEVEL_INCLUDES=" + str(probe.resolve()),
            "-DFETCHCONTENT_FULLY_DISCONNECTED="
            + ("ON" if request["offline"] else "OFF"),
            "-DBUCK2_COUNT=" + str(len(groups)),
            "-DRULES_CPP_TARGETS="
            + ";".join(dict.fromkeys(name for g in groups for name in g)),
            *[f"-DBUCK2_USE_{i}=" + ";".join(group) for i, group in enumerate(groups)],
        ],
        check=True,
    )
    link_target = "_buck2_link" if len(groups) > 1 else "_buck2_use_0"
    subprocess.run(
        [cmake, "--build", build, "--target", link_target, "--parallel", "2"],
        check=True,
    )
    probes, targets = read_model(build, mode)
    consumers = [probes[f"_buck2_use_{i}"] for i in range(len(groups))]
    return probes["_buck2_base"], consumers, probes[link_target], targets


def main():
    request_file, probe, source, manifest, headers, libs, tools = map(
        Path, sys.argv[1:]
    )
    sys.path.insert(0, str(tools))
    request = load(request_file)
    src = source.resolve()
    build = Path(os.environ["BUCK_SCRATCH_PATH"]).resolve() / "build"
    prefix = request["prefix"]
    os.environ.update(
        PATH=prefix + "/bin:/usr/local/bin:/usr/bin:/bin",
        CC=prefix + "/bin/clang",
        CXX=prefix + "/bin/clang++",
    )
    base, consumers, linked, targets = configure(request, probe, src, build)
    roots = {}
    data = {
        "requests": request["groups"],
        "compile": [
            compile_usage(src, build, base, c, headers, roots) for c in consumers
        ],
        "link": link_usage(src, build, base, linked, libs),
    }
    data["modules"] = collect_modules(
        request, src, build, headers, base, consumers, targets, data["compile"]
    )
    manifest.write_text(json.dumps(data, indent=2) + "\n")


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as error:
        sys.exit(error.returncode)
    except (OSError, ValueError, KeyError) as error:
        sys.exit(f"rules_cpp CMake bridge: {error}")
