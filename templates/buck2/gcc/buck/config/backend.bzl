"""GCC uses the system linker, libstdc++ and libgcc even in release builds."""

CONSTRAINTS = {
    "stdlib": ["libstdc++", "libc++", "driver"],
    "linker": ["system", "lld"],
    "rtlib": ["libgcc", "compiler-rt"],
    "unwindlib": ["libgcc", "libunwind"],
    "lto": ["none", "full"],
}

def backend_aliases(config):
    return {
        "debug": [config + "compilation_mode[dbg]", config + "lto[none]", config + "tests[on]"],
        "release": [config + "compilation_mode[opt]", config + "lto[full]", config + "tests[off]"],
    }
