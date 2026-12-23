"""Share one configured target's checks across BXL requests."""

load("@prelude//cxx:comp_db.bzl", "CxxCompilationDbInfo")
load("@rules_cppm//:providers.bzl", "ModuleCommands", "ModuleCompilationInfo")
load("@rules_cppm//:toolchain.bzl", "ModuleTools")

def _lint(actions, settings, command, output):
    depfile = actions.declare_output(settings.base + ".d", has_content_based_path = True)
    actions.run(
        cmd_args(settings.driver, "lint", settings.tidy, output,
                 settings.tag.tag_artifacts(depfile.as_output()), settings.processor, "--", command),
        env = {"CMK_CLANG_CONFIG": settings.config},
        category = "cpp_tidy",
        identifier = settings.identifier,
        dep_files = {"headers": settings.tag},
        metadata_env_var = "CPP_INPUTS",
        metadata_path = settings.base + ".json",
        local_only = True,
    )

def _module_lint(actions, commands, settings, outputs):
    for path, output in outputs.items():
        _lint(actions, settings[path], commands.providers[ModuleCommands].arguments[path], output)
    return []

_module_checks = dynamic_actions(
    impl = _module_lint,
    attrs = {
        "commands": dynattrs.dynamic_value(),
        "settings": dynattrs.value(dict),
        "outputs": dynattrs.dict(str, dynattrs.output()),
    },
)

def _check(ctx):
    target = ctx.attrs.target
    tools = ctx.attrs.tools[ModuleTools]
    driver = ctx.attrs.tools[RunInfo]
    database = target[CxxCompilationDbInfo]
    module = target.get(ModuleCompilationInfo)
    files = {src: True for src in database.info if src.is_source}
    if module:
        files.update({src: True for src in module.headers if src.is_source})
    units = []
    if ctx.attrs.kind == "fmt":
        formatter = cmd_args(tools.root, format = "{}/bin/clang-format")
        # Source identity stays stable when a glob inserts another file earlier in the list.
        for src in files:
            key = sha256(str(src))
            report = ctx.actions.declare_output("fmt/{}.json".format(key), has_content_based_path = True)
            ctx.actions.run(
                cmd_args(driver, "fmt", formatter, src, report.as_output()),
                env = {"CMK_CLANG_CONFIG": ctx.attrs.config},
                category = "cpp_fmt",
                identifier = key[:12] + " " + src.short_path,
                local_only = True,
            )
            units.append(report)
    else:
        settings = {}
        outputs = {}
        for entry in database.info.values():
            if entry.is_header or not entry.src.is_source:
                continue
            cc = entry.cxx_compile_cmd
            if cc.compiler_type != "clang":
                fail("{}: clang-tidy requires a Clang configuration".format(target.label))
            if not cc.headers_dep_files:
                fail("{}: clang-tidy needs header dependency tracking".format(target.label))
            path = entry.src.short_path
            prefix = "lint/" + sha256(str(entry.src))
            report = ctx.actions.declare_output(prefix + ".report", has_content_based_path = True)
            opts = struct(
                base = prefix, driver = driver, tidy = cmd_args(tools.root, format = "{}/bin/clang-tidy"),
                config = ctx.attrs.config,
                tag = cc.headers_dep_files.tag, processor = tools.dep_processor,
                identifier = str(target.label.raw_target()) + " " + path,
            )
            if module:
                settings[path] = opts
                outputs[path] = report.as_output()
            else:
                command = cmd_args(cc.base_compile_cmd, cc.argsfile.args_without_file_prefix_args, entry.args)
                _lint(ctx.actions, opts, command, report.as_output())
            units.append(report)
        if outputs:
            ctx.actions.dynamic_output_new(_module_checks(commands = module.commands, settings = settings, outputs = outputs))
    manifest = ctx.actions.write_json("inputs.json", {"files": files.keys(), "reports": units})
    report = ctx.actions.declare_output("report.json")
    ctx.actions.run(
        cmd_args(driver, "merge", manifest, report.as_output(), hidden = units),
        category = "cpp_check_report",
        local_only = True,
    )
    return [DefaultInfo(default_output = report)]

source_check = anon_rule(
    impl = _check,
    artifact_promise_mappings = {},
    attrs = {
        "target": attrs.dep(),
        "tools": attrs.dep(),
        "kind": attrs.string(),
        "config": attrs.string(),
    },
)
