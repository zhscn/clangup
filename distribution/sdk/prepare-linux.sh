#!/usr/bin/env bash
# Extract only target headers, startup objects and libraries. No RPM scripts run.
set -euo pipefail
target=${1:?target triple}
root=$(realpath -m "${2:?sysroot}")
work=$(realpath -m "${3:?build directory}")
cache=$(realpath -m "${4:?download cache}")
inputs=${5:?verified source list}
if [[ $target == *-musl ]]; then export PATH="${CLANGUP_PREFIX:?}/bin:$PATH"; fi
arch=${target%%-*}
version=${6:-}
case "$version" in
    7.*) base="https://vault.centos.org/$version/os/$arch/Packages" ;;
    8.*) base="https://vault.centos.org/$version/BaseOS/$arch/os/Packages" ;;
    "") ;; # musl uses upstream source archives.
    *) echo "Unsupported CentOS release: $version" >&2; exit 1 ;;
esac
mkdir -p "$cache" "$work"
mkdir "$root"
valid() {
    echo "$sha  $1" | sha256sum --status -c -
}
while read -r sha file; do
    case "$file" in
        *.rpm) : "${version:?distribution version}"; url="$base/$file" ;;
        linux-*)
            [[ $file =~ ^linux-([0-9]+)\. ]] || exit 1
            url="https://cdn.kernel.org/pub/linux/kernel/v${BASH_REMATCH[1]}.x/$file" ;;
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
done < "$inputs"
# Absolute links from the distribution must stay inside the relocated sysroot.
while IFS= read -r -d '' item; do
    dest=$(readlink "$item")
    if [[ $dest == /* ]]; then
        ln -sfn "$(realpath -ms --relative-to="$(dirname "$item")" "$root$dest")" "$item"
    fi
done < <(find "$root" -type l -print0)
test -f "$root/usr/include/stdio.h"
test -f "$root/usr/include/linux/types.h"
