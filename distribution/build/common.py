"""Shared file and process operations for release builds."""

from __future__ import annotations

import hashlib
import json
import shlex
import subprocess
from collections.abc import Sequence
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parents[1]


def fail(message: str) -> None:
    raise SystemExit(f"clangup component build: {message}")


def load_json(path: Path) -> dict[str, Any]:
    def reject_duplicates(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
        result: dict[str, Any] = {}
        for key, value in pairs:
            if key in result:
                fail(f"{path}: duplicate JSON key {key!r}")
            result[key] = value
        return result

    with path.open("r", encoding="utf-8") as file:
        value = json.load(file, object_pairs_hook=reject_duplicates)
    if not isinstance(value, dict):
        fail(f"{path}: expected a JSON object")
    return value


def canonical_json(value: Any) -> bytes:
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as file:
        for chunk in iter(lambda: file.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def write_json(path: Path, value: Any) -> None:
    path.write_bytes(canonical_json(value) + b"\n")


def run(arguments: Sequence[str | Path], *, env: dict[str, str] | None = None) -> None:
    print("+", shlex.join(map(str, arguments)), flush=True)
    subprocess.run(arguments, check=True, env=env)


def builder_digest(recipe: Path) -> dict[str, str]:
    paths = [
        ROOT / "__main__.py",
        *(ROOT / "build").glob("*.py"),
        *recipe.glob("*.cmake"),
        *recipe.glob("*.sh"),
    ]
    return {path.relative_to(ROOT).as_posix(): sha256_file(path) for path in paths}


def prepare_source(source: dict, archive: Path, work: Path) -> Path:
    actual = sha256_file(archive)
    if actual != source["sha256"]:
        fail(f"source sha256 mismatch: expected {source['sha256']}, got {actual}")
    source_root = work / "source"
    source_root.mkdir(parents=True)
    run(["tar", "-xf", str(archive), "-C", str(source_root)])
    children = [path for path in source_root.iterdir() if path.is_dir()]
    if len(children) != 1:
        fail(f"source archive must contain one top-level directory, got {len(children)}")
    tree = children[0]

    patches = source.get("patches", [])
    if patches:
        # Keep git apply rooted at the unpacked tree even inside a project checkout.
        run(["git", "-C", tree, "init", "-q"])
        for patch in patches:
            path = ROOT / "patches" / patch["name"]
            if sha256_file(path) != patch["sha256"]:
                fail(f"patch changed during preparation: {path}")
            run(["git", "-C", tree, "apply", "-p1", path])
    return tree


def download(source: dict, destination: Path) -> None:
    from tempfile import NamedTemporaryFile

    destination.parent.mkdir(parents=True, exist_ok=True)
    with NamedTemporaryFile(dir=destination.parent, delete=False) as tmp:
        path = Path(tmp.name)
    try:
        run(["curl", "-fsSL", "--retry", "3", "-o", str(path), source["url"]])
        if sha256_file(path) != source["sha256"]:
            fail(f"source sha256 mismatch: {destination}")
        path.replace(destination)
    finally:
        path.unlink(missing_ok=True)
