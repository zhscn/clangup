"""Check imported Linux packages against the current release plan."""

from pathlib import Path
import sys

from run import load_json, make_manifest, sha256_file, source_identity


def verify(plan_path: Path, root: Path, commit: str) -> None:
    plan = load_json(plan_path)
    for target in plan["targets"]:
        if target["os"] != "linux":
            continue
        triple = target["triple"]
        directory = root / triple
        files = {path.name for path in directory.iterdir()}
        if files != {"manifest.json", "target.json", "toolchain.tar.zst"}:
            raise SystemExit(f"{triple}: unexpected package contents")
        descriptor = {
            "schema": "clangup.channel-target/v1",
            "release": plan["release"],
            "target": triple,
            "artifact": "toolchain.tar.zst",
            "manifest": "manifest.json",
        }
        if load_json(directory / "target.json") != descriptor:
            raise SystemExit(f"{triple}: unexpected target descriptor")
        manifest = load_json(directory / "manifest.json")
        source = target.get("source", plan["source"])
        build = {
            **manifest["build"],
            "commit": commit,
            "plan_sha256": sha256_file(plan_path),
            "source_identity_sha256": source_identity(source),
        }
        expected = make_manifest(
            {**plan, "source": source}, target, directory / descriptor["artifact"], build
        )
        if manifest != expected:
            raise SystemExit(f"{triple}: package or manifest differs from the expected build")
        print(f"Verified {triple} from {commit}")


if __name__ == "__main__":
    verify(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3])
