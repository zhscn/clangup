#!/usr/bin/env bash
# Extract only target headers, startup objects and libraries. No RPM scripts run.
set -euo pipefail
target=${1:?target triple}
root=$(realpath -m "${2:?sysroot}")
work=$(realpath -m "${3:?build directory}")
cache=$(realpath -m "${4:?download cache}")
build_tools=$(realpath "$(dirname "$0")/../build")
if [[ $target == *-musl ]]; then export PATH="${CLANGUP_PREFIX:?}/bin:$PATH"; fi
arch=${target%%-*}
case "$arch" in
    x86_64) base=https://vault.centos.org/7.9.2009/os/x86_64/Packages ;;
    aarch64) base=https://vault.centos.org/8.5.2111/BaseOS/aarch64/os/Packages ;;
    *) exit 1 ;;
esac
mkdir -p "$cache" "$work"
mkdir "$root"
PYTHONPATH="$build_tools" python3 -c '
import release, sys
for name, sha in release.sysroot_inputs(sys.argv[1]).items():
    print(sha, name)
' "$target" > "$work/inputs"
valid() {
    echo "$sha  $1" | sha256sum --status -c -
}
while read -r sha file; do
    case "$file" in
        *.rpm) url="$base/$file" ;;
        linux-*) url="https://cdn.kernel.org/pub/linux/kernel/v6.x/$file" ;;
        musl-*) url="https://musl.libc.org/releases/$file" ;;
        *) exit 1 ;;
    esac
    if [[ ! -f "$cache/$file" ]] || ! valid "$cache/$file"; then
        tmp=$(mktemp "$cache/$file.XXXXXXXX")
        trap 'rm -f "$tmp"' EXIT
        curl --fail --location --retry 3 -o "$tmp" "$url"
        valid "$tmp" || { echo "SHA-256 mismatch for $file" >&2; exit 1; }
        mv "$tmp" "$cache/$file"
        trap - EXIT
    fi
    if [[ $file == *.rpm ]]; then
        rpm2cpio "$cache/$file" | (cd "$root" && cpio -idm --quiet --no-absolute-filenames './lib/*' './lib64/*' './usr/include/*' './usr/lib64/*')
    elif [[ $file == linux-* ]]; then
        mkdir "$work/kernel"
        tar -xf "$cache/$file" --strip-components=1 -C "$work/kernel"
        kernel_arch=x86
        if [[ $arch == aarch64 ]]; then kernel_arch=arm64; fi
        make -C "$work/kernel" -j "${CLANGUP_JOBS:-4}" ARCH="$kernel_arch" \
            INSTALL_HDR_PATH="$work/uapi" headers_install
        # headers_install synchronizes its destination and can remove libc headers.
        mkdir -p "$root/usr/include"
        cp -R "$work/uapi/include/." "$root/usr/include/"
    else
        mkdir "$work/musl"
        tar -xzf "$cache/$file" --strip-components=1 -C "$work/musl"
        (
            cd "$work/musl"
            CC="$CLANGUP_PREFIX/bin/clang --no-default-config --target=$target -fuse-ld=lld" \
                AR=llvm-ar RANLIB=llvm-ranlib \
                ./configure --target="$arch-linux-musl" --prefix=/usr --syslibdir=/lib --disable-wrapper
            make DESTDIR="$root" install-headers
        )
    fi
done < "$work/inputs"
# Absolute links from the distribution must stay inside the relocated sysroot.
while IFS= read -r -d '' item; do
    dest=$(readlink "$item")
    if [[ $dest == /* ]]; then
        ln -sfn "$(realpath -ms --relative-to="$(dirname "$item")" "$root$dest")" "$item"
    fi
done < <(find "$root" -type l -print0)
test -f "$root/usr/include/stdio.h"
test -f "$root/usr/include/linux/types.h"
