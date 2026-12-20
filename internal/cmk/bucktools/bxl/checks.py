"""Produce read-only source reports and replay diagnostics on cache hits."""

import base64
import difflib
import hashlib
import json
import os
import subprocess
import sys
from pathlib import Path


def digest(data):
    return hashlib.sha256(data).hexdigest()


def write_report(output, files, findings):
    message = "".join(dict.fromkeys(f["message"] for f in findings))
    status = "failure" if findings else "success"
    Path(output).write_text(
        json.dumps(
            {
                "version": 1,
                "data": {"status": status, "message": message},
                "files": files,
                "findings": findings,
            }
        )
        + "\n"
    )


def format_file(tool, src, output):
    original = Path(src).read_bytes()
    formatted = subprocess.check_output(
        [
            tool,
            "--Werror",
            "--fail-on-incomplete-format",
            "--assume-filename=" + src,
        ],
        input=original,
    )
    # Clang 22 emits empty stdout for ignored stdin. Never apply that as a fix.
    if (
        original
        and not formatted
        and subprocess.check_output([tool, "--list-ignored", str(Path(src).absolute())])
    ):
        formatted = original
    findings = []
    if original != formatted:
        diff = difflib.unified_diff(
            original.decode(errors="replace").splitlines(True),
            formatted.decode(errors="replace").splitlines(True),
            "a/" + src,
            "b/" + src,
        )
        findings.append(
            {
                "source": src,
                "kind": "fmt",
                "message": f"{src} needs formatting\n",
                "diff": "".join(diff),
                "digests": {src: digest(original)},
                "formatted": base64.b64encode(formatted).decode(),
            }
        )
    write_report(output, [src], findings)


def lint(tool, output, depfile, *args):
    split = args.index("--")
    processor, command = args[:split], args[split + 1 :]

    src = command[-1]
    scratch = Path(os.environ["BUCK_SCRATCH_PATH"])
    database = [{"directory": os.getcwd(), "arguments": command, "file": src}]
    (scratch / "compile_commands.json").write_text(json.dumps(database))
    fixes = scratch / "fixes.yaml"
    fixes.unlink(missing_ok=True)
    # The tooling driver strips -MD and -MF. Forward the dependency option
    # through the preprocessor so it observes tidy-only defines and ExtraArgs.
    raw = scratch / "headers.d"
    raw.unlink(missing_ok=True)
    result = subprocess.run(
        [
            tool,
            "-p",
            str(scratch),
            "--quiet",
            "--use-color=false",
            "--export-fixes=" + str(fixes),
            "--extra-arg=-Wp,-MD," + str(raw),
            src,
        ],
        check=False,
        capture_output=True,
        text=True,
    )
    diagnostics = result.stdout + result.stderr
    if result.returncode and (result.returncode != 1 or not fixes.exists()):
        sys.exit(diagnostics or f"{tool} failed with status {result.returncode}")
    if not raw.is_file() or ": " not in raw.read_text():
        sys.exit(diagnostics + f"{tool} did not produce dependencies for {src}")
    subprocess.run([*processor, "validate", raw, depfile], check=True)
    findings = []
    if fixes.exists():
        dependencies = Path(depfile).read_text().splitlines()
        findings.append(
            {
                "source": src,
                "kind": "lint",
                "message": diagnostics,
                "fixes": fixes.read_text(),
                "digests": {
                    name: digest(Path(name).read_bytes())
                    for name in dependencies
                    if not name.startswith("buck-out/")
                },
            }
        )
    elif diagnostics:
        print(diagnostics, file=sys.stderr, end="")
    write_report(output, [src], findings)


def impact(manifest, output):
    groups = json.loads(Path(manifest).read_text())
    entries = {
        group["label"]: json.loads(Path(group["plan"]).read_text()) for group in groups
    }
    importers = {}
    for label, units in entries.items():
        for path, unit in units.items():
            for name in unit["imports"]:
                importers.setdefault(name, []).append([label, path])
    data = {"units": entries, "importers": importers}
    Path(output).write_text(json.dumps(data, indent=2) + "\n")


def merge(manifest, output):
    group = json.loads(Path(manifest).read_text())
    findings = []
    for path in group["reports"]:
        findings.extend(json.loads(Path(path).read_text())["findings"])
    write_report(output, group["files"], findings)


def combine(fmt, lint, output):
    formatted = json.loads(Path(fmt).read_text())
    checked = json.loads(Path(lint).read_text())
    write_report(
        output, formatted["files"], formatted["findings"] + checked["findings"]
    )


if __name__ == "__main__":
    sys.exit(
        {
            "impact": impact,
            "fmt": format_file,
            "lint": lint,
            "merge": merge,
            "combine": combine,
        }[sys.argv[1]](*sys.argv[2:])
    )
