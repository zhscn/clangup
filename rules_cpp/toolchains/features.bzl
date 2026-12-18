"""Declare the flags each Clang feature contributes to the action graph."""

load("@rules_cpp//:defs.bzl", "cc_args", "cc_feature")

def optimization(name, flags):
    cc_args(name = name + "_flags", actions = ["source_compile_actions"], args = flags)
    cc_feature(name = name, feature_name = name, args = [":" + name + "_flags"])

def instrumentation(name, flag, extra = []):
    cc_args(
        name = name + "_compile",
        actions = ["source_compile_actions"],
        args = ["-fno-omit-frame-pointer", "-fno-sanitize-recover=all"] + extra,
    )
    cc_args(name = name + "_driver", actions = ["source_compile_actions", "link_actions"], args = [flag])
    cc_feature(
        name = name,
        feature_name = name,
        args = [":" + name + "_compile", ":" + name + "_driver"],
    )
