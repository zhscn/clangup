"""Project policy for inline tests in named modules."""

load("@rules_cppm//:defs.bzl", "cxx_module")

_ENABLED = get_root_cell_name() + "//buck/config:tests[on]"

def tested_cxx_module(name, srcs, module = None, deps = [], exported_deps = [], tests = [], preprocessor_flags = [], test_kwargs = {}, **kwargs):
    """Register a Prelude test that exercises the same objects as the library."""
    # Mach-O limits section names to 16 bytes. Isolate registrations from
    # other tested modules linked into the same runner.
    section = "t" + sha256(module or name)[:15]
    flag = '-DRULES_CPPM_SECTION="' + section + '"'
    runner = name + "-test"
    header = get_root_cell_name() + "//buck/testing:test.h"
    cxx_module(
        name = name,
        module = module,
        srcs = srcs,
        deps = deps,
        exported_deps = exported_deps,
        tests = tests + select({_ENABLED: [":" + runner], "DEFAULT": []}),
        preprocessor_flags = preprocessor_flags + select({
            _ENABLED: ["-DCPP_TEST=1", flag, "-include", "$(location " + header + ")"],
            "DEFAULT": [],
        }),
        **kwargs
    )

    # Archive extraction would skip members referenced only by the registration section.
    archive = ":" + name + "[static-pic]"
    compatible = kwargs.get("target_compatible_with", []) + [_ENABLED]
    native.prebuilt_cxx_library(
        name = runner + "-lib",
        static_lib = archive,
        static_pic_lib = archive,
        preferred_linkage = "static",
        link_whole = True,
        exported_linker_flags = kwargs.get("exported_linker_flags", []),
        exported_post_linker_flags = kwargs.get("exported_post_linker_flags", []),
        target_compatible_with = compatible,
    )
    # Give Prelude the direct dependencies so it stages shared libraries for the runner.
    options = {key: kwargs[key] for key in ["labels", "modifiers", "resources", "link_style"] if key in kwargs}
    options.update(test_kwargs)
    options["deps"] = [":" + runner + "-lib"] + deps + exported_deps + options.get("deps", [])
    options["compiler_flags"] = [flag] + options.get("compiler_flags", [])
    options["labels"] = options.get("labels", []) + ["buck2_run_from_project_root"]
    options["linker_flags"] = select({
        "config//os:macos": [],
        "DEFAULT": ["-Wl,-z,nostart-stop-gc"],
    }) + options.get("linker_flags", [])
    native.cxx_test(
        name = runner,
        srcs = [get_root_cell_name() + "//buck/testing:main.cc"],
        target_compatible_with = compatible,
        **options
    )
