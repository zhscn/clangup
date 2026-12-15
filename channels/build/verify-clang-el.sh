#!/usr/bin/env bash
set -euo pipefail

# Run inside the release workflow's disposable CentOS container.
profile="${1:?missing EL profile}"
shift
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
case "$profile:$(uname -m)" in
  el7:x86_64|el8:aarch64) ;;
  *) echo "unexpected verification platform: $profile on $(uname -m)" >&2; exit 2 ;;
esac

BASE_PROFILE="$profile" bash "$script_dir/../../docker/scripts/fix-el-repos.sh"
package_manager="$(command -v dnf || command -v yum)"
"$package_manager" install -y gcc gcc-c++ glibc-devel binutils
exec bash "$script_dir/verify-linux-clang.sh" "$@"
