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
if [[ $target == *-musl && ${linkage:-} == static ]]; then
    loader=""
    interpreter=()
else
    interpreter=("-Wl,--dynamic-linker=$loader")
fi

verify_elf=(bash "$checks/verify-elf.sh")
if [[ -n ${sysroot_name:-} ]]; then verify_elf+=(--sysroot "$sysroot_name"); fi
verify_elf+=("$target")

run_target() {
    local actual
    actual=$(LC_ALL=C readelf -lW "$1" | sed -n 's/.*\[Requesting program interpreter: \(.*\)\]/\1/p') || return 1
    if [[ $actual != "$loader" ]]; then
        echo "$1 uses interpreter ${actual:-<none>}, expected ${loader:-<none>}" >&2
        return 1
    fi
    "${verify_elf[@]}" "$1" || return 1
    LD_LIBRARY_PATH="${lib:+$lib:}$paths" "$@"
}
