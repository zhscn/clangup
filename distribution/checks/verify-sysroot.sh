#!/usr/bin/env bash
set -euo pipefail
target=${1:?target triple}
root=${2:?installed sysroot}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
lib=""
sysroot_name=${3:?sysroot component}
source "$(dirname "$0")/run-linux.sh"
read -r libc version loader_path kernel cpu < <(bash "$checks/baseline.sh" "$target" "$sysroot_name")
test -x "$root$loader_path"
flags=("${interpreter[@]}" "-march=$cpu" "-DEXPECT_UAPI=KERNEL_VERSION(${kernel//./,})" "-DEXPECT_GLIBC=\"$version\"")
if [[ $libc == musl ]]; then
    banner=$("$root$loader_path" 2>&1 || true)
    grep -Fx "Version $version" <<<"$banner"
    flags+=(-DTEST_MUSL -resource-dir="${CLANGUP_RUNTIME:?}/resource" -isystem "$("$CLANGUP_PREFIX/bin/clang" -print-resource-dir)/include")
fi
"${CLANGUP_PREFIX:?}/bin/clang" --no-default-config --target="$target" --sysroot="$root" \
    --rtlib=compiler-rt --unwindlib=none -fuse-ld=lld "${flags[@]}" -x c - -o "$work/test" <<'C'
#include <stdio.h>
#include <linux/version.h>
_Static_assert(LINUX_VERSION_CODE == EXPECT_UAPI, "unexpected Linux headers");
#ifdef TEST_MUSL
#include <linux/stat.h>
#include <linux/io_uring.h>
_Static_assert(sizeof(struct statx) >= 256, "missing statx");
#else
#include <gnu/libc-version.h>
#include <string.h>
#define STRING2(x) #x
#define STRING(x) STRING2(x)
_Static_assert(__builtin_strcmp(STRING(__GLIBC__) "." STRING(__GLIBC_MINOR__), EXPECT_GLIBC) == 0,
               "unexpected glibc headers");
#endif
int main(void) {
#ifndef TEST_MUSL
    if (strcmp(gnu_get_libc_version(), EXPECT_GLIBC)) return 1;
#endif
    return puts("sysroot") < 0;
}
C
run_target "$work/test"
