"""Build disposable consumers of the rules_cppm cell using a local Buck2 daemon."""

import json
import os
import re
import shlex
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RELEASE = ("-m", "release")
ASAN = ("-m", "asan")
APP = "//example/app:app"
NET = "//example/net:net"
LOCAL_ACTION = re.compile(
    r"\((cpp_.*?|cxx_compile .*?|cxx_link_executable)\)\tlocal\t(.*)"
)


class Workspace(unittest.TestCase):
    def setUp(self):
        self.buck = shutil.which(os.environ.get("BUCK2", "buck2"))
        if not self.buck:
            self.fail("Set BUCK2 to a Buck2 executable")
        self.buck = Path(self.buck).resolve()
        temp = tempfile.TemporaryDirectory(prefix="rules-cppm-")
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)
        self.install_template(self.work)
        shutil.copytree(ROOT / "example", self.work / "example")
        self.prefix = os.environ.get("LLVM_PREFIX", "/usr")
        self.write(
            ".buckconfig.local",
            f"""[rules_cppm]
llvm_prefix = {self.prefix}""",
        )
        self.addCleanup(
            subprocess.run, [self.buck, "kill"], cwd=self.work, capture_output=True
        )

    def write(self, path, content):
        dest = self.work / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(textwrap.dedent(content).strip() + "\n")

    def replace(self, path, old, new):
        file = self.work / path
        text = file.read_text()
        self.assertIn(old, text)
        file.write_text(text.replace(old, new))

    def buck2(self, *args, error=None):
        if args == ("log", "what-ran") and getattr(self, "trace_id", None):
            args = (*args, "--trace-id", self.trace_id)
        run = subprocess.run(
            [self.buck, *args],
            check=False,
            cwd=self.work,
            text=True,
            capture_output=True,
        )
        log = run.stdout + run.stderr
        if args[0] in ("build", "run", "test", "bxl"):
            trace = re.search(r"Build ID: ([\da-f-]+)", run.stderr)
            self.trace_id = trace[1] if trace else None
        if error is None:
            self.assertEqual(run.returncode, 0, log)
            if args[0] == "test":
                self.assertRegex(log, r"Tests finished: Pass [1-9]\d*\.", log)
        else:
            self.assertNotEqual(run.returncode, 0, log)
            self.assertIn(error, log)
        return run.stdout

    def actions(self):
        return [m[1] for m in LOCAL_ACTION.finditer(self.buck2("log", "what-ran"))]

    def commands(self):
        for match in LOCAL_ACTION.finditer(self.buck2("log", "what-ran")):
            yield match[1], shlex.split(match[2])

    def output(self, target, *flags):
        line = self.buck2("build", target, "--show-output", *flags)
        return self.work / line.split()[1]

    def read(self, target, *flags):
        return json.loads(self.output(target, *flags).read_text())

    def assert_units(self, scans, compilations):
        actions = self.actions()
        for kind, expected in [("cpp_scan", scans), ("cpp_compile", compilations)]:
            actual = [a.split(" ", 2)[2] for a in actions if a.startswith(kind + " ")]
            self.assertCountEqual(actual, expected, actions)

    def assert_program(self, target, expected, *flags):
        exe = self.output(target, *flags)
        self.assertEqual(subprocess.run([exe], check=False).returncode, expected)

    @staticmethod
    def tarball(files):
        import io
        import tarfile

        stream = io.BytesIO()
        with tarfile.open(fileobj=stream, mode="w:gz") as archive:
            for path, content in files.items():
                entry = tarfile.TarInfo(path)
                data = content.encode()
                entry.size = len(data)
                archive.addfile(entry, io.BytesIO(data))
        return stream.getvalue()

    def serve_archive(self, payload):
        import http.server
        import threading

        requests = []

        class Server(http.server.BaseHTTPRequestHandler):
            def do_HEAD(self):
                requests.append((self.command, self.path))
                self.send_response(200)
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()

            def do_GET(self):
                self.do_HEAD()
                self.wfile.write(payload)

            def log_message(self, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Server)
        self.addCleanup(server.server_close)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)
        return f"http://127.0.0.1:{server.server_port}", requests

    @staticmethod
    def git_commit(repo, message):
        git = ["git", "-C", str(repo)]
        if not (repo / ".git").exists():
            subprocess.run([*git, "init", "-q"], check=True)
        subprocess.run([*git, "add", "."], check=True)
        subprocess.run(
            [
                *git,
                "-c",
                "user.name=Test",
                "-c",
                "user.email=test@example.org",
                "-c",
                "commit.gpgsign=false",
                "commit",
                "-qm",
                message,
            ],
            check=True,
        )
        return subprocess.check_output([*git, "rev-parse", "HEAD"], text=True).strip()

    def git_cell(self, name, repo, rev):
        self.replace(".buckconfig", "[cells]", f"[cells]\n{name} = vendor/{name}")
        self.replace(
            ".buckconfig", "[external_cells]", f"[external_cells]\n{name} = git"
        )
        with (self.work / ".buckconfig").open("a") as config:
            config.write(
                f"\n[external_cell_{name}]\ngit_origin = {repo.as_uri()}\ncommit_hash = {rev}\n"
            )

    def compdb(self, target, *flags):
        output = self.buck2(
            "bxl",
            "prelude//cxx/tools/compilation_database.bxl:generate",
            *flags,
            "--",
            "--targets",
            "root" + target,
            "--recursive",
            "true",
            "--include-headers",
            "false",
        )
        return json.loads((self.work / output.strip()).read_text())

    def arguments(self, entry):
        def expand(args):
            for arg in args:
                if arg.startswith("@"):
                    path = self.work / entry["directory"] / arg[1:]
                    yield from expand(shlex.split(path.read_text()))
                else:
                    yield arg

        return list(expand(entry["arguments"]))

    def install_template(self, project, gcc=False):
        templates = ROOT.parent / "templates/buck2"
        shutil.copytree(templates / "common", project, dirs_exist_ok=True)
        shutil.copytree(templates / ("gcc" if gcc else "clang"), project, dirs_exist_ok=True)
        shutil.copytree(
            Path(os.environ["CMK_RULES_CPPM"]) / "rules",
            project / "buck/rules_cppm",
            ignore=shutil.ignore_patterns("__pycache__", "*.pyc"),
        )

    def use_starter(self, *options):

        temp = tempfile.TemporaryDirectory(prefix="rules-consumer-")
        self.addCleanup(temp.cleanup)
        project = Path(temp.name)
        self.install_template(project, gcc="--gcc" in options)
        shutil.copy(self.work / ".buckconfig.local", project)
        self.work = project
        self.addCleanup(
            subprocess.run, [self.buck, "kill"], cwd=project, capture_output=True
        )
