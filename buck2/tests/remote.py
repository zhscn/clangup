"""Exercise the starter against an isolated loopback REAPI worker."""

import json
import os
import socket
import subprocess
import tempfile
import time
import unittest
import urllib.request
from pathlib import Path

from workspace import Workspace


class Remote(Workspace):
    def start_worker(self):
        state = tempfile.TemporaryDirectory(prefix="cmk-worker-")
        self.addCleanup(state.cleanup)
        with socket.socket() as public, socket.socket() as private:
            public.bind(("127.0.0.1", 0))
            private.bind(("127.0.0.1", 0))
            frontend = public.getsockname()[1]
            worker = private.getsockname()[1]

        service = subprocess.Popen(
            ["nativelink", Path(__file__).with_name("nativelink.json5").resolve()],
            cwd=state.name,
            env=dict(
                os.environ,
                STATE=state.name,
                FRONTEND=str(frontend),
                WORKER=str(worker),
                RUST_LOG="error",
            ),
        )
        self.addCleanup(service.wait)
        self.addCleanup(service.terminate)
        for _ in range(100):
            self.assertIsNone(service.poll(), "NativeLink exited during startup")
            try:
                with urllib.request.urlopen(
                    f"http://127.0.0.1:{worker}/status", timeout=1
                ) as response:
                    if any(
                        item["namespace"].endswith("/WorkerRegistration")
                        and "Ok" in item["status"]
                        for item in json.load(response)
                    ):
                        break
            except OSError:
                pass
            time.sleep(0.1)
        else:
            self.fail("NativeLink worker did not register")
        with (self.work / ".buckconfig.local").open("a") as config:
            config.write(
                f"\n[buck2_re_client]\naddress = grpc://127.0.0.1:{frontend}\ntls = false\n"
            )

    def executors(self, *args):
        self.buck2(*args)
        log = self.buck2(
            "log", "what-ran", "--format", "json", "--trace-id", self.trace_id
        )
        actions = {}
        for line in log.splitlines():
            entry = json.loads(line)
            category = entry["reason"]
            if category == "build":
                category = entry["identity"].rsplit("(", 1)[-1].split()[0].rstrip(")")
            actions.setdefault(category, set()).add(entry["reproducer"]["executor"])
        return actions

    def test_remote(self):
        self.start_worker()
        build = ("build", "@remote", "//app:app", "-m", "release")
        for expected in ("Re", "Cache"):
            if expected == "Cache":
                self.use_starter()
            self.replace("app/main.cc", "import math;", "import math;\nimport std.compat;")
            actions = self.executors(*build)
            for category in (
                "cpp_scan",
                "cpp_std",
                "cpp_compile",
                "archive",
                "cxx_link_executable",
            ):
                self.assertEqual(actions.get(category), {expected}, actions)

        actions = self.executors("build", "@remote", "//app:app[compilation-database]")
        self.assertEqual(actions.get("cpp_module_flags"), {"Local"}, actions)
        self.assertEqual(actions.get("cpp_compile"), {"Re"}, actions)

        self.assertEqual(
            self.executors("test", "@remote", "//math:math")["test.run"], {"Local"}
        )
        self.replace(
            "math/BUCK",
            'name = "math",',
            """name = "math",
    test_kwargs = {
        "remote_execution": {
            "capabilities": json.decode(read_root_config("remote", "properties", "{}")),
            "use_case": "buck2-default",
        },
    } if read_root_config("build", "execution_platforms") == "root//buck/platforms:remote" else {},""",
        )
        self.assertEqual(
            self.executors("test", "@remote", "//math:math")["test.run"], {"Re"}
        )

        actions = self.executors("build", "//app:app")
        self.assertEqual(actions.get("cpp_compile"), {"Local"}, actions)
        self.assertEqual(self.executors("test", "//math:math")["test.run"], {"Local"})
        for command in ("check", "impact"):
            subprocess.run(
                ["cmk", command, "//app:app"],
                cwd=self.work,
                check=True,
                stdout=subprocess.DEVNULL,
                env=dict(os.environ, BUCK2=str(self.buck)),
            )


if __name__ == "__main__":
    unittest.main(verbosity=2)
