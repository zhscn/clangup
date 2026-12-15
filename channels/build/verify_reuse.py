"""Verify Linux packages imported from an earlier libcxx workflow run."""

import sys
from pathlib import Path

from release import TARGETS, resolve, verify_package


def verify(root: Path, commit: str) -> None:
    for triple, (os_name, _) in TARGETS.items():
        if os_name == "linux":
            verify_package(root / triple, resolve("libcxx", triple), commit)
            print(f"Verified {triple} from {commit}")


if __name__ == "__main__":
    verify(Path(sys.argv[1]), sys.argv[2])
