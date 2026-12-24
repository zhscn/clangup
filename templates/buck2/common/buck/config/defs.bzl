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

load(":backend.bzl", "backend_aliases")

def _expand(entries, presets):
    return [label for entry in entries for label in resolve_alias(entry, presets)]

def cpp_aliases(aliases = {}):
    """Return default modifiers and optional project presets for a configuration constructor."""
    config = get_root_cell_name() + "//buck/config:"
    defaults = {
        "dbg": config + "compilation_mode[dbg]",
        "opt": config + "compilation_mode[opt]",
        "fastbuild": config + "compilation_mode[fastbuild]",
        "asan": config + "sanitizer[address]",
        "lsan": config + "sanitizer[leak]",
        "tsan": config + "sanitizer[thread]",
        "ubsan": config + "sanitizer[undefined]",
        "no_sanitize": config + "sanitizer[none]",
        "exceptions": config + "exceptions[on]",
        "no_exceptions": config + "exceptions[off]",
        "rtti": config + "rtti[on]",
        "no_rtti": config + "rtti[off]",
        "full_lto": config + "lto[full]",
        "no_lto": config + "lto[none]",
        "coverage": config + "coverage[on]",
        "no_coverage": config + "coverage[off]",
    }
    defaults.update(backend_aliases(config))
    # Overrides can extend a built-in preset. New aliases see the replacements
    # regardless of the order in which the project declares them.
    builtins = struct(**defaults)
    overrides = {k: _expand(v, builtins) for k, v in aliases.items() if k in defaults}
    presets = struct(**(defaults | overrides))
    custom = {k: _expand(v, presets) for k, v in aliases.items() if k not in defaults}
    return struct(**(defaults | overrides | custom))

def set_inline_tests(enabled):
    """Override the inherited inline test policy for this package tree."""
    write_package_value("cpp.inline_tests", enabled, overwrite = True)

def cpp_config(aliases = {}, defaults = [], inline_tests = True):
    """Set the cell's test policy and register workspace presets at the root."""
    set_inline_tests(inline_tests and get_cell_name() == get_root_cell_name())
    # Buck2 also evaluates the PACKAGE of a library loaded as a source cell.
    # Only the workspace root can register a configuration constructor.
    if get_cell_name() != get_root_cell_name() or get_base_path():
        return
    presets = cpp_aliases(aliases)
    if defaults:
        # Package modifiers must contain fully qualified labels. Tag them at
        # the root so child packages and command-line modifiers can override them.
        modifiers = _expand(defaults, presets)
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
