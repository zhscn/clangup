"""Test platform for a private NativeLink worker image containing GNU ar."""

def _platform(ctx):
    platform = ExecutionPlatformInfo(
        label = ctx.label.raw_target(),
        configuration = ConfigurationInfo(constraints = {}, values = {}),
        executor_config = CommandExecutorConfig(
            local_enabled = True,
            remote_enabled = True,
            remote_cache_enabled = True,
            allow_cache_uploads = False,
            use_limited_hybrid = True,
            remote_execution_properties = {"cpu_arch": "x86_64"},
            remote_execution_use_case = "buck2-default",
            remote_output_paths = "output_paths",
        ),
    )
    return [DefaultInfo(), ExecutionPlatformRegistrationInfo(platforms = [platform])]

platforms = rule(impl = _platform, attrs = {})

def _ar(ctx):
    return [DefaultInfo(), RunInfo(args = cmd_args("/bin/sh", ctx.attrs.script))]

archiver = rule(impl = _ar, attrs = {"script": attrs.source()})
