"""Clang runtime and optimization choices. The first value is the default."""

CONSTRAINTS = {
    "hardening": ["debug", "none", "fast", "extensive"],
    "stdlib": ["libc++", "driver", "libstdc++"],
    "linker": ["system", "lld"] if host_info().os.is_macos else ["lld", "system"],
    "rtlib": ["compiler-rt", "libgcc"],
    "unwindlib": ["libunwind", "libgcc"] if host_info().os.is_macos else ["libgcc", "libunwind"],
    "lto": ["none", "thin", "full"],
    "split_dwarf": ["off", "on"],
    "non_cascading": ["off", "on"],
}

def backend_aliases(config):
    aliases = {
        "debug": [
            config + "compilation_mode[dbg]",
            config + "hardening[debug]",
            config + "lto[none]",
            config + "tests[on]",
        ],
        "release": [
            config + "compilation_mode[opt]",
            config + "hardening[fast]",
            config + "lto[thin]",
            config + "tests[off]",
        ],
        "hardening_none": config + "hardening[none]",
        "hardening_fast": config + "hardening[fast]",
        "hardening_extensive": config + "hardening[extensive]",
        "hardening_debug": config + "hardening[debug]",
        "thin_lto": config + "lto[thin]",
        "experimental_non_cascading": config + "non_cascading[on]",
        "cascading": config + "non_cascading[off]",
        "stdlib_driver": config + "stdlib[driver]",
        "libcxx": config + "stdlib[libc++]",
        "system_ld": config + "linker[system]",
        "compiler_rt": config + "rtlib[compiler-rt]",
        "libunwind": config + "unwindlib[libunwind]",
    }
    if host_info().os.is_macos:
        return aliases
    return aliases | {
        "llvm_runtime": [
            config + "stdlib[libc++]",
            config + "linker[lld]",
            config + "rtlib[compiler-rt]",
            config + "unwindlib[libgcc]",
        ],
        "system_runtime": [
            config + "stdlib[libstdc++]",
            config + "linker[system]",
            config + "rtlib[libgcc]",
            config + "unwindlib[libgcc]",
        ],
        "split_dwarf": config + "split_dwarf[on]",
        "no_split_dwarf": config + "split_dwarf[off]",
        "libstdcxx": config + "stdlib[libstdc++]",
        "lld": config + "linker[lld]",
        "rt_libgcc": config + "rtlib[libgcc]",
        "unwind_libgcc": config + "unwindlib[libgcc]",
    }
