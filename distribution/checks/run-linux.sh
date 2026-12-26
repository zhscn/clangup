# Source this file after setting target, root and lib. The kernel must start
# the probe with its own interpreter so /proc/self/exe names the probe.
checks=$(realpath "$(dirname "${BASH_SOURCE[0]}")")
case "$target" in
    *-musl) loader="$root/usr/lib/libc.so"; paths="$root/usr/lib" ;;
    *-gnu)
        loader="$root/lib64/ld-linux-x86-64.so.2"
        if [[ $target == aarch64-* ]]; then loader="$root/lib64/ld-linux-aarch64.so.1"; fi
        paths="$root/lib64:$root/usr/lib64" ;;
    *) exit 1 ;;
esac
test -x "$loader"
interpreter=("-Wl,--dynamic-linker=$loader")
if [[ $target == *-musl && ${linkage:-} == static ]]; then interpreter=(); fi

run_target() {
    bash "$checks/verify-elf.sh" "$target" "$1"
    LD_LIBRARY_PATH="${lib:+$lib:}$paths" "$@"
}
