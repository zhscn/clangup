load(
    "@prelude//cfg/modifier:cfg_constructor.bzl",
    "cfg_constructor_post_constraint_analysis",
    "cfg_constructor_pre_constraint_analysis",
)
load(
    "@prelude//cfg/modifier:common.bzl",
    "MODIFIER_METADATA_KEY",
    "get_tagged_modifiers",
    "resolve_alias",
    "tagged_modifiers_to_json",
)
load("@prelude//cfg/modifier:types.bzl", "ModifierPackageLocation")

def cpp_aliases(aliases = {}):
    """Return default modifiers and optional project presets for a configuration constructor."""
    config = get_root_cell_name() + "//buck/config:"
    defaults = {
        "dbg": config + "compilation_mode[dbg]",
        "opt": config + "compilation_mode[opt]",
        "fastbuild": config + "compilation_mode[fastbuild]",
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
        "asan": config + "sanitizer[address]",
        "lsan": config + "sanitizer[leak]",
        "tsan": config + "sanitizer[thread]",
        "ubsan": config + "sanitizer[undefined]",
        "no_sanitize": config + "sanitizer[none]",
        "hardening_none": config + "hardening[none]",
        "hardening_fast": config + "hardening[fast]",
        "hardening_extensive": config + "hardening[extensive]",
        "hardening_debug": config + "hardening[debug]",
        "exceptions": config + "exceptions[on]",
        "no_exceptions": config + "exceptions[off]",
        "rtti": config + "rtti[on]",
        "no_rtti": config + "rtti[off]",
        "thin_lto": config + "lto[thin]",
        "full_lto": config + "lto[full]",
        "no_lto": config + "lto[none]",
        "coverage": config + "coverage[on]",
        "no_coverage": config + "coverage[off]",
        "split_dwarf": config + "split_dwarf[on]",
        "no_split_dwarf": config + "split_dwarf[off]",
        "tests": config + "tests[on]",
        "no_tests": config + "tests[off]",
        "experimental_non_cascading": config + "non_cascading[on]",
        "cascading": config + "non_cascading[off]",
        "stdlib_driver": config + "stdlib[driver]",
        "libcxx": config + "stdlib[libc++]",
        "libstdcxx": config + "stdlib[libstdc++]",
        "lld": config + "linker[lld]",
        "system_ld": config + "linker[system]",
        "compiler_rt": config + "rtlib[compiler-rt]",
        "rt_libgcc": config + "rtlib[libgcc]",
        "unwind_libgcc": config + "unwindlib[libgcc]",
        "libunwind": config + "unwindlib[libunwind]",
    }
    result = dict(defaults)
    for name, entries in aliases.items():
        if name in defaults:
            fail("Duplicate C++ modifier " + name)
        result[name] = []
        for entry in entries:
            value = defaults.get(entry, entry)
            result[name].extend(value if type(value) == "list" else [value])
    return struct(**result)

def cpp_config(aliases = {}, defaults = []):
    """Register presets and defaults only in the consuming workspace."""
    # Buck2 also evaluates the PACKAGE of a library loaded as a source cell.
    # Only the workspace root can register a configuration constructor.
    if get_cell_name() != get_root_cell_name() or get_base_path():
        return
    presets = cpp_aliases(aliases)
    if defaults:
        # Package modifiers must contain fully qualified labels. Tag them at
        # the root so child packages and command-line modifiers can override them.
        modifiers = [label for entry in defaults for label in resolve_alias(entry, presets)]
        location = ModifierPackageLocation(package_path = get_cell_name() + "//PACKAGE")
        groups = get_tagged_modifiers(modifiers, {}, location)
        set_modifiers([tagged_modifiers_to_json(group) for group in groups])

    native.set_cfg_constructor(
        stage0 = cfg_constructor_pre_constraint_analysis,
        stage1 = cfg_constructor_post_constraint_analysis,
        key = MODIFIER_METADATA_KEY,
        aliases = presets,
        extra_data = struct(),
    )
