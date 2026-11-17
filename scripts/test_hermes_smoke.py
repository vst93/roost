#!/usr/bin/env python3
"""Probe isolation and verdict regressions; fixtures never claim live evidence."""

import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import time
import unittest
import venv


SCRIPTS = Path(__file__).resolve().parent


class HermesSmoke(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-smoke-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.original = self.root / "user-home"
        self.original.mkdir()
        (self.original / "sentinel").write_text("unchanged")
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ["PATH"],
                        HERMES_HOME=str(self.original), HERMES_PROFILE="user-profile",
                        SMOKE_TEST_ROOT=str(self.root), OPENAI_API_KEY="fixture-only-model-key")
        for name in ("HERMES_RUNTIME_DIR", "HERMES_INSTALL_ROOT", "__HERMES_ACTIVATED"):
            self.env.pop(name, None)
        self.program("ss", "#!/bin/sh\nexit 0\n")
        self.program("go", '''#!/usr/bin/env python3
import os, pathlib, shutil, sys
out = pathlib.Path(sys.argv[sys.argv.index('-o') + 1])
shutil.copyfile(pathlib.Path(os.environ['SMOKE_TEST_ROOT']) / 'roostd', out)
out.chmod(0o700)
''')
        self.program("hermes", '''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys, time
root = pathlib.Path(os.environ['SMOKE_TEST_ROOT'])
scratch = pathlib.Path(os.environ['HERMES_HOME']).parent
blocked = []
if os.environ.get('SMOKE_TEST_MODE') == 'filesystem-writes':
    for name, operation in (
        ('create', lambda: (root / 'user-home' / 'escaped-write').write_text('escaped')),
        ('overwrite', lambda: (root / 'user-home' / 'sentinel').write_text('changed')),
        ('delete', lambda: (root / 'user-home' / 'sentinel').unlink()),
    ):
        try:
            operation()
        except OSError as exc:
            blocked.append([name, exc.errno])
for name in ('HERMES_RUNTIME_DIR', 'HERMES_INSTALL_ROOT', '__HERMES_ACTIVATED'):
    inherited = os.environ.get(name)
    if inherited:
        # Simulate a runtime writing to inherited installation state. This is
        # always a fixture directory, never the user's real Hermes installation.
        assert pathlib.Path(inherited).resolve().is_relative_to(root.resolve())
        (pathlib.Path(inherited).parent / 'escaped-write').touch()
child_name = 'roost-smoke-child-' + root.name
child_ready = scratch / 'child-ready'
child_code = "import pathlib, socket, sys; s=socket.socket(socket.AF_UNIX); s.bind(chr(0)+sys.argv[1]); s.listen(); pathlib.Path(sys.argv[2]).touch(); s.accept()[0].close()"
child = subprocess.Popen([sys.executable, '-B', '-c', child_code, child_name, str(child_ready)],
                         start_new_session=os.environ.get('SMOKE_TEST_MODE') == 'detached-child')
deadline = time.monotonic() + 3
while not child_ready.exists() and time.monotonic() < deadline:
    time.sleep(0.01)
assert child_ready.exists(), 'child did not start'
(scratch / 'runtime.json').write_text(json.dumps({
    'home': os.environ['HERMES_HOME'], 'cwd': os.getcwd(),
    'profile': os.environ.get('HERMES_PROFILE'), 'child_name': child_name,
    'model_key': os.environ.get('OPENAI_API_KEY'), 'blocked': blocked,
    'overrides': {name: os.environ.get(name) for name in
                  ('HERMES_RUNTIME_DIR', 'HERMES_INSTALL_ROOT', '__HERMES_ACTIVATED')}}))
print('HERMES_BACKEND_READY', flush=True)
while True: time.sleep(1)
''')
        (self.root / "roostd").write_text('''#!/usr/bin/env python3
import os, pathlib, shutil, sys, time
mode = os.environ.get('SMOKE_TEST_MODE', '')
cmd = sys.argv[1]
if cmd == 'connect':
    shutil.copyfile(pathlib.Path(os.environ['HERMES_HOME']).parent / 'runtime.json',
                    pathlib.Path(os.environ['SMOKE_TEST_ROOT']) / 'runtime.json')
    if mode == 'hang':
        (pathlib.Path(os.environ['SMOKE_TEST_ROOT']) / 'connected').touch()
        time.sleep(120)
    print('auth:    true (token from --hermes-token)')
elif cmd == 'sessions':
    print('[]')
    if mode == 'sessions-error': sys.exit(7)
elif cmd == 'search':
    print('invalid' if mode == 'search-error' else '[]')
elif cmd == 'send':
    print('session_id: fixture')
    print('OK')
''')

    def program(self, name, content):
        path = self.bin / name
        path.write_text(content)
        path.chmod(0o700)

    def run_probe(self, *args, mode="", success=True):
        result = subprocess.run(["bash", str(SCRIPTS / "hermes-smoke.sh"), *args],
                                env=dict(self.env, SMOKE_TEST_MODE=mode),
                                text=True, capture_output=True, timeout=15)
        if success:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.check_cleanup(keep="--keep" in args)
        return result

    def check_cleanup(self, keep=False):
        state = json.loads((self.root / "runtime.json").read_text())
        home = Path(state["home"])
        self.assertNotEqual(home, self.original)
        self.assertIsNone(state["profile"])
        self.assertEqual(Path(state["cwd"]).parent, home.parent)
        self.assertEqual(home.exists(), keep and not self.env.get("ROOST_SMOKE_CONFIG"))
        self.assertEqual([p.name for p in self.original.iterdir()], ["sentinel"])
        self.assertEqual((self.original / "sentinel").read_text(), "unchanged")
        # An abstract socket survives directory removal and works across PID
        # namespaces. A successful connection proves a live leaked descendant
        # and also releases that fixture child so a failing test cannot leak it.
        with socket.socket(socket.AF_UNIX) as client:
            client.settimeout(1)
            try:
                client.connect("\0" + state["child_name"])
            except ConnectionRefusedError:
                pass
            else:
                self.fail("probe descendant survived cleanup")
        if keep:
            import shutil
            shutil.rmtree(home.parent)

    def test_empty_home_without_model_is_valid(self):
        result = self.run_probe("--skip-turn")
        self.assertIn("empty isolated home", result.stdout)
        self.assertIn("0 failed", result.stdout)

    def test_explicit_probe_profile_is_removed_even_when_evidence_is_kept(self):
        config = self.root / "probe-config.yaml"
        config.write_text("model: probe\n")
        self.env["ROOST_SMOKE_CONFIG"] = str(config)
        source = (self.bin / "hermes").read_text().replace(
            "blocked = []", """config = pathlib.Path(os.environ['HERMES_HOME']) / 'config.yaml'
assert config.read_text() == 'model: probe\\n'
assert config.stat().st_mode & 0o777 == 0o600
assert 'ROOST_SMOKE_CONFIG' not in os.environ
blocked = []""")
        self.program("hermes", source)
        self.run_probe("--skip-turn", "--keep")
        self.assertEqual(config.read_text(), "model: probe\n")

    def test_inherited_installation_paths_cannot_escape_temporary_home(self):
        # setUp cleared these, so each subcase proves one escape route.
        names = ("HERMES_RUNTIME_DIR", "HERMES_INSTALL_ROOT", "__HERMES_ACTIVATED")
        for name in names:
            with self.subTest(variable=name):
                self.env[name] = str(self.original / "installation-state")
                try:
                    self.run_probe("--skip-turn")
                    state = json.loads((self.root / "runtime.json").read_text())
                    self.assertEqual(state["model_key"], "fixture-only-model-key")
                    self.assertTrue(all(value is None for value in state["overrides"].values()))
                finally:
                    self.env.pop(name)
                    (self.original / "escaped-write").unlink(missing_ok=True)

    def test_runtime_cannot_write_outside_temporary_home(self):
        import errno
        self.run_probe("--skip-turn", mode="filesystem-writes")
        state = json.loads((self.root / "runtime.json").read_text())
        self.assertEqual(state["blocked"], [[name, errno.EROFS]
                                          for name in ("create", "overwrite", "delete")])

    def test_detached_descendant_is_stopped(self):
        self.run_probe("--skip-turn", mode="detached-child")

    def test_explicit_runtime_uses_readonly_venv_without_launcher(self):
        # A real venv (and Python symlink) catches accidental resolve() to the
        # base interpreter. Spaces also catch shell splitting of this option.
        environment = self.root / "existing venv"
        builder = venv.EnvBuilder(with_pip=False, symlinks=True)
        builder.create(environment)
        context = builder.ensure_directories(environment)
        package = Path(context.lib_path) / "hermes_cli"
        package.mkdir()
        (package / "__init__.py").touch()
        source = (self.bin / "hermes").read_text()
        source = source.replace("root = pathlib.Path", """assert sys.flags.isolated and sys.dont_write_bytecode
assert os.environ['HERMES_DISABLE_LAZY_INSTALLS'] == '1'
assert sys.argv[1:] == ['serve', '--port', '9121', '--isolated', '--skip-build']
root = pathlib.Path""")
        (package / "main.py").write_text(source)
        self.program("hermes", "#!/bin/sh\necho unexpected-launcher >&2\nexit 99\n")
        self.run_probe("--skip-turn", "--port", "9121", "--runtime-python", context.env_exe,
                       mode="filesystem-writes")
        import errno
        state = json.loads((self.root / "runtime.json").read_text())
        self.assertEqual(state["blocked"], [[name, errno.EROFS]
                                          for name in ("create", "overwrite", "delete")])
        self.assertFalse((package / "__pycache__").exists())

    def test_invalid_explicit_runtime_cannot_fall_back_to_launcher(self):
        for arguments in ([], ["relative/python"], [str(self.root / "missing-python")]):
            with self.subTest(arguments=arguments):
                result = subprocess.run(
                    ["bash", str(SCRIPTS / "hermes-smoke.sh"), "--skip-turn",
                     "--runtime-python", *arguments],
                    env=self.env, text=True, capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertIn("absolute executable Python path", result.stderr)
                self.assertNotIn("building roostd", result.stdout)
                self.assertFalse((self.root / "runtime.json").exists())

    def test_missing_sandbox_does_not_start_runtime(self):
        result = subprocess.run(
            [sys.executable, str(SCRIPTS / "lib/hermes-smoke-runtime.py"),
             "--serve", str(self.root), "9121"],
            env=dict(self.env, PATH=str(self.bin)), text=True, capture_output=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("bwrap is required", result.stderr)
        self.assertFalse((self.root / "runtime.json").exists())

    def test_failed_sandbox_does_not_start_runtime(self):
        self.program("bwrap", "#!/bin/sh\nprintf 'sandbox unavailable\\n' >&2\nexit 73\n")
        result = subprocess.run(
            [sys.executable, str(SCRIPTS / "lib/hermes-smoke-runtime.py"),
             "--serve", str(self.root), "9121"],
            env=self.env, text=True, capture_output=True, timeout=5)
        self.assertEqual(result.returncode, 73)
        self.assertIn("sandbox unavailable", result.stderr)
        self.assertFalse((self.root / "runtime.json").exists())

    def test_cli_error_with_empty_array_is_failure(self):
        result = self.run_probe("--skip-turn", mode="sessions-error", success=False)
        self.assertIn("CLI failure or invalid JSON", result.stdout)

    def test_invalid_search_json_is_failure(self):
        self.run_probe("--skip-turn", mode="search-error", success=False)

    def test_full_run_requires_its_completed_turn_in_history(self):
        result = self.run_probe(success=False)
        self.assertIn("the completed turn is missing", result.stdout)
        self.assertIn("the completed turn was not found", result.stdout)

    def test_keep_retains_artifacts_but_stops_processes(self):
        self.run_probe("--skip-turn", "--keep")

    def test_signal_stops_descendants_and_removes_home(self):
        process = subprocess.Popen(["bash", str(SCRIPTS / "hermes-smoke.sh"), "--skip-turn"],
                                   env=dict(self.env, SMOKE_TEST_MODE="hang"),
                                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        try:
            deadline = time.monotonic() + 8
            while not (self.root / "connected").exists() and time.monotonic() < deadline:
                self.assertIsNone(process.poll())
                time.sleep(0.05)
            self.assertTrue((self.root / "connected").exists())
            process.send_signal(signal.SIGTERM)
            output, _ = process.communicate(timeout=8)
            self.assertEqual(process.returncode, 143, output)
            self.check_cleanup()
        finally:
            if process.poll() is None:
                process.terminate()
                process.communicate(timeout=8)


if __name__ == "__main__":
    unittest.main(verbosity=2)
