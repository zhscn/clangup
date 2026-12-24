"""Attach a section-based unit runner to a named module in Debug."""

load("@rules_cppm//:defs.bzl", "cxx_module")

# A source cell can still run its API tests in a workspace with no gtest cell.
GTEST_MAIN = "gtest//:gtest_main" if read_root_config("cells", "gtest") else "//vendor/gtest:gtest_main"

def mtest_module(
        name,
        srcs,
        module = None,
        *,
        unit = "unit",
        deps = [],
        exported_deps = [],
        preprocessor_flags = [],
        tests = [],
        target_compatible_with = [],
        **kwargs):
    """Share the module build with the application and isolate its inline cases."""
    if read_package_value("cpp.inline_tests"):
        debug = get_root_cell_name() + "//buck/config:compilation_mode[dbg]"
        compatible = target_compatible_with + [debug]
        runtime = ["mtest//:mtest", "mtest//:macros"]
        # Mach-O section names are limited to 16 bytes.
        section = "t" + sha256(module or name)[:15]
        flag = '-DMTEST_SECTION="' + section + '"'

        # Only the runner needs objects that contain nothing but registrations.
        archive = ":" + name + "[static-pic]"
        native.prebuilt_cxx_library(
            name = unit + "-archive",
            static_lib = archive,
            static_pic_lib = archive,
            preferred_linkage = "static",
            link_whole = True,
            exported_linker_flags = kwargs.get("exported_linker_flags", []),
            exported_post_linker_flags = kwargs.get("exported_post_linker_flags", []),
            target_compatible_with = compatible,
        )
        native.cxx_test(
            name = unit,
            srcs = ["mtest//:main.cc"],
            deps = [":" + unit + "-archive"] + deps + exported_deps + runtime,
            compiler_flags = [flag],
            labels = ["unit", "buck2_run_from_project_root"],
            linker_flags = select({"config//os:macos": [], "DEFAULT": ["-Wl,-z,nostart-stop-gc"]}),
            target_compatible_with = compatible,
            **{key: kwargs[key] for key in ["modifiers", "resources", "link_style"] if key in kwargs}
        )
        deps = deps + select({debug: runtime, "DEFAULT": []})
        preprocessor_flags = preprocessor_flags + select({debug: ["-DENABLE_TEST=1", flag], "DEFAULT": []})
        tests = tests + select({debug: [":" + unit], "DEFAULT": []})

    cxx_module(
        name = name,
        srcs = srcs,
        module = module,
        deps = deps,
        exported_deps = exported_deps,
        preprocessor_flags = preprocessor_flags,
        tests = tests,
        target_compatible_with = target_compatible_with,
        **kwargs
    )
