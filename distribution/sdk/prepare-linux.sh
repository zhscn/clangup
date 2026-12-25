#!/usr/bin/env bash
# Extract only target headers, startup objects and libraries. No RPM scripts run.
set -euo pipefail
target=${1:?target triple}
root=$(realpath -m "${2:?sysroot}")
work=$(realpath -m "${3:?build directory}")
cache=$(realpath -m "${4:?download cache}")
sources=$(realpath "$(dirname "$0")/sources.sha256")
if [[ $target == *-musl ]]; then export PATH="${CLANGUP_PREFIX:?}/bin:$PATH"; fi
arch=${target%%-*}
case "$arch" in
    x86_64) base=https://vault.centos.org/7.9.2009/os/x86_64/Packages ;;
    aarch64) base=https://vault.centos.org/8.5.2111/BaseOS/aarch64/os/Packages ;;
    *) exit 1 ;;
esac
mkdir -p "$cache" "$work"
mkdir "$root"
while read -r sha file; do
    case "$file" in
        *."$arch".rpm)
            if [[ $target == *-musl && $file != kernel-headers-* ]]; then continue; fi
            url="$base/$file" ;;
        musl-*.tar.gz)
            if [[ $target != *-musl ]]; then continue; fi
            url="https://musl.libc.org/releases/$file" ;;
        *) continue ;;
    esac
    if [[ ! -f "$cache/$file" ]]; then
        curl --fail --location --retry 3 -o "$cache/$file" "$url"
    fi
    echo "$sha  $cache/$file" | sha256sum -c -
    if [[ $file == *.rpm ]]; then
        rpm2cpio "$cache/$file" | (cd "$root" && cpio -idm --quiet --no-absolute-filenames './lib/*' './lib64/*' './usr/include/*' './usr/lib64/*')
    else
        mkdir "$work/musl"
        tar -xzf "$cache/$file" --strip-components=1 -C "$work/musl"
        (
            cd "$work/musl"
            CC="$CLANGUP_PREFIX/bin/clang --no-default-config --target=$target -fuse-ld=lld" \
                AR=llvm-ar RANLIB=llvm-ranlib LIBCC="$work/builtins/libclang_rt.builtins-$arch.a" \
                ./configure --target="$arch-linux-musl" --prefix=/usr --syslibdir=/lib --disable-wrapper
            make DESTDIR="$root" install-headers
        )
    fi
done < "$sources"
# Absolute links from the distribution must stay inside the relocated sysroot.
while IFS= read -r -d '' item; do
    dest=$(readlink "$item")
    if [[ $dest == /* ]]; then
        ln -sfn "$(realpath -ms --relative-to="$(dirname "$item")" "$root$dest")" "$item"
    fi
done < <(find "$root" -type l -print0)
test -f "$root/usr/include/stdio.h"
test -f "$root/usr/include/linux/types.h"
