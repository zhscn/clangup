"""Project policy for GoogleTest cases in implementation partitions."""

load("@rules_cppm//:defs.bzl", "cxx_module")

def tested_cxx_module(
        name,
        srcs,
        module = None,
        *,
        unit = "unit",
        suite = None,
        deps = [],
        preprocessor_flags = [],
        link_whole = False,
        tests = [],
        target_compatible_with = [],
        **kwargs):
    """Build the module once and run its own GoogleTest suite in Debug."""
    if read_package_value("cpp.inline_tests"):
        debug = get_root_cell_name() + "//buck/config:compilation_mode[dbg]"

        def in_debug(value, default = []):
            return select({debug: value, "DEFAULT": default})

        suite = suite or (module or name).replace(".", "_")
        native.cxx_test(
            name = unit,
            srcs = ["//buck/testing:unit.cc"],
            preprocessor_flags = ['-DUNIT_SUITE="{}"'.format(suite)],
            deps = [":" + name, "gtest//:gtest"],
            labels = ["unit", "buck2_run_from_project_root"],
            target_compatible_with = target_compatible_with + [debug],
        )
        deps = deps + in_debug(["gtest//:gtest"])
        preprocessor_flags = preprocessor_flags + in_debug(["-DENABLE_TEST=1"])
        link_whole = in_debug(True, link_whole)
        tests = tests + in_debug([":" + unit])

    cxx_module(
        name = name,
        srcs = srcs,
        module = module,
        deps = deps,
        preprocessor_flags = preprocessor_flags,
        link_whole = link_whole,
        tests = tests,
        target_compatible_with = target_compatible_with,
        **kwargs
    )
