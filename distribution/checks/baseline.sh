#!/usr/bin/env bash
# Read the same target facts as the artifact manifest, including for standalone checks.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 - "$1" "${2:-}" <<'PYTHON'
import sys
from build.catalog import linux_abi
from build.common import ROOT, load_json

abi = linux_abi(sys.argv[1], load_json(ROOT / "releases.json"), sys.argv[2])
print(abi["libc"], abi["libc_version"],
      abi["interpreter"], abi["linux_uapi"].split("-")[0], abi["cpu_isa"])
PYTHON
