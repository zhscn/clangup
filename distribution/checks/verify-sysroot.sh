#!/usr/bin/env bash
set -euo pipefail
target=${1:?target triple}
root=${2:?installed sysroot}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
lib=""
source "$(dirname "$0")/run-linux.sh"
flags=("${interpreter[@]}")
if [[ $target == *-musl ]]; then
    flags+=(-DTEST_MUSL -resource-dir="${CLANGUP_RUNTIME:?}/resource" -isystem "$("$CLANGUP_PREFIX/bin/clang" -print-resource-dir)/include")
fi
"${CLANGUP_PREFIX:?}/bin/clang" --no-default-config --target="$target" --sysroot="$root" \
    --rtlib=compiler-rt --unwindlib=none -fuse-ld=lld "${flags[@]}" -x c - -o "$work/test" <<'C'
#include <stdio.h>
#ifdef TEST_MUSL
#include <linux/stat.h>
#include <linux/io_uring.h>
_Static_assert(sizeof(struct statx) >= 256, "missing statx");
#endif
int main(void) { return puts("sysroot") < 0; }
C
run_target "$work/test"
