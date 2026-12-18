"""Ordered argument groups and selectable features for the Clang toolchain."""

ArgsInfo = provider(fields = ["actions", "args"])
FeatureInfo = provider(fields = ["feature_name", "args"])

# The scanner processes every translation unit. Clang emits an object and
# a BMI together for module providers, so there is no separate codegen step.
_ACTIONS = {
    "c_compile_actions": ["c"],
    "cpp_compile_actions": ["cxx"],
    "compile_actions": ["c", "cxx"],
    "cpp20_module_actions": ["module"],
    "source_compile_actions": ["c", "cxx", "module"],
    "link_actions": ["link"],
}

def _cc_args(ctx):
    actions = dedupe([action for group in ctx.attrs.actions for action in _ACTIONS[group]])
    if not actions:
        fail("{}: specify at least one action group".format(ctx.label))
    return [DefaultInfo(), ArgsInfo(actions = actions, args = ctx.attrs.args)]

cc_args = rule(
    impl = _cc_args,
    attrs = {
        "actions": attrs.list(attrs.enum(_ACTIONS.keys())),
        "args": attrs.list(attrs.string()),
    },
)

def _cc_feature(ctx):
    if not ctx.attrs.feature_name:
        fail("{}: feature_name cannot be empty".format(ctx.label))
    return [
        DefaultInfo(),
        FeatureInfo(
            feature_name = ctx.attrs.feature_name,
            args = [dep[ArgsInfo] for dep in ctx.attrs.args],
        ),
    ]

cc_feature = rule(
    impl = _cc_feature,
    attrs = {
        "feature_name": attrs.string(),
        "args": attrs.list(attrs.dep(providers = [ArgsInfo]), default = []),
    },
)

def action_flags(ctx):
    groups = [dep[ArgsInfo] for dep in ctx.attrs.args]
    known = {}
    for dep in ctx.attrs.known_features:
        name = dep[FeatureInfo].feature_name
        if name in known:
            fail("{}: duplicate feature name '{}'".format(ctx.label, name))
        known[name] = dep
    enabled = {}
    for dep in ctx.attrs.enabled_features:
        name = dep[FeatureInfo].feature_name
        if name not in known or known[name].label != dep.label:
            fail("{}: {} must be in known_features".format(ctx.label, dep.label))
        enabled[name] = True
    for name, dep in known.items():
        if name in enabled:
            groups.extend(dep[FeatureInfo].args)

    flags = {key: [] for key in ["c", "cxx", "module", "link", "link_only"]}
    for group in groups:
        for action in group.actions:
            flags[action].extend(group.args)
        # CMake passes language flags on its own links. Adding -stdlib to
        # its global linker flags would also send that C++ option to C links.
        if "link" in group.actions and "c" not in group.actions and "cxx" not in group.actions:
            flags["link_only"].extend(group.args)
    return struct(**flags)
