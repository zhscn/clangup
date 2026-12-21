"""Inspect a configured C++ installation for the selected project configuration."""

import json
import platform
import re
import shlex
import shutil
import subprocess
import sys
from pathlib import Path

from stdlib import MANIFEST_QUERY, module_args


def probe(command):
    result = subprocess.run(
        command, check=False, text=True, input="", capture_output=True, timeout=15
    )
    if result.returncode:
        raise ValueError(result.stderr.strip() or f"exit status {result.returncode}")
    return (result.stdout or result.stderr).strip()


def version(command):
    output = probe([*command, "--version"])
    match = re.search(r"(?:clang|LLVM) version ([\d.]+)", output)
    return match[1] if match else output.splitlines()[0]


def launcher():
    descriptor = Path("buck2")
    if not descriptor.is_file():
        return None
    with descriptor.open("rb") as stream:
        if b"dotslash" not in stream.readline(256):
            return None
        data = json.load(stream)
    pin = data["platforms"]["linux-x86_64"]
    return {"url": pin["providers"][0]["url"], "digest": pin["digest"]}


def mapper(command):
    name = probe([*command, "-print-prog-name=g++-mapper-server"])
    path = shutil.which(name)
    if not path:
        raise ValueError(f"cannot find GCC module mapper {name}")
    return path


def manifest(command, backend):
    path = Path(probe([*command, MANIFEST_QUERY[backend]]))
    for name in ("std", "std.compat"):
        module_args(path, name, backend)
    return str(path)


def link(command, backend):
    trace = probe([*command, "-###", "-x", "c++", "-"])
    if "error:" in trace:
        raise ValueError(trace)
    if backend == "gcc":
        line = next(
            shlex.split(row)
            for row in reversed(trace.splitlines())
            if "collect2 " in row or "ld.bfd " in row
        )
    else:
        line = shlex.split(trace.splitlines()[-1])
    if not shutil.which(line[0]):
        raise ValueError(f"cannot find linker {line[0]}")
    return {
        "linker": line[0],
        "runtime": [arg for arg in line if arg.startswith("-l") or "clang_rt" in arg],
    }


def main(config):
    config["prefix"] = str(Path(config["compiler"][0]).parent.parent)
    errors = []
    report = dict(
        config, python=[sys.executable, platform.python_version()], errors=errors
    )

    def check(key, hint, function, *args):
        try:
            report[key] = function(*args)
        except (
            StopIteration,
            OSError,
            ValueError,
            KeyError,
            IndexError,
            TypeError,
            subprocess.TimeoutExpired,
        ) as error:
            errors.append(f"{key}: {error}. {hint}")

    check("buck2_pin", "Restore the project DotSlash launcher", launcher)
    backend = config["backend"]
    fix = (
        "Check the configured GCC prefix"
        if backend == "gcc"
        else "Set llvm_prefix or distribution to one complete LLVM installation"
    )
    check("compiler_version", fix, version, config["compiler"])
    if backend == "gcc":
        report["scanner"] = config["compiler"]
        check("mapper", fix, mapper, config["compiler"])
    else:
        check("scanner_version", fix, version, [config["scanner"]])
    if (
        "compiler_version" in report
        and "scanner_version" in report
        and report["compiler_version"] != report["scanner_version"]
    ):
        errors.append(f"Compiler and scanner versions differ. {fix}")
    for name, command in config["tools"].items():
        check(name + "_version", fix, version, command)
    if config["sysroot"] and not Path(config["sysroot"]).is_dir():
        errors.append("Set sysroot to an existing directory")
    if "compiler_version" in report:
        driver = [*config["compiler"], *config["module_flags"]]
        check("target", fix, probe, [*driver, "-dumpmachine"])
        check(
            "manifest",
            "Install matching standard library module sources for import std and std.compat",
            manifest,
            driver,
            backend,
        )
        check(
            "link",
            "Check the configured linker and runtime flags",
            link,
            [*config["linker"], *config["link_flags"]],
            backend,
        )
    print(json.dumps(report, indent=2, sort_keys=True))
    return bool(errors)


if __name__ == "__main__":
    sys.exit(main(json.loads(Path(sys.argv[1]).read_text())))
