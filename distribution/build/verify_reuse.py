"""Verify Linux packages imported from an earlier Clang workflow run."""

import sys
from pathlib import Path

from release import TARGETS, resolve, verify_package


def verify(component: str, root: Path, commit: str) -> None:
    for triple, (os_name, _) in TARGETS.items():
        if os_name == "linux":
            verify_package(root / triple, resolve(component, triple), commit)
            print(f"Verified {triple} from {commit}")


if __name__ == "__main__":
    verify(sys.argv[1], Path(sys.argv[2]), sys.argv[3])
