#!/usr/bin/env python3
"""Probe isolation and verdict regressions; fixtures never claim live evidence."""

import json
import os
from pathlib import Path
import signal
import subprocess
import tempfile
import time
import unittest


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
import json, os, pathlib, subprocess, time
root = pathlib.Path(os.environ['SMOKE_TEST_ROOT'])
for name in ('HERMES_RUNTIME_DIR', 'HERMES_INSTALL_ROOT', '__HERMES_ACTIVATED'):
    inherited = os.environ.get(name)
    if inherited:
        # Simulate a runtime writing to inherited installation state. This is
        # always a fixture directory, never the user's real Hermes installation.
        assert pathlib.Path(inherited).resolve().is_relative_to(root.resolve())
        (pathlib.Path(inherited).parent / 'escaped-write').touch()
child = subprocess.Popen(['sleep', '120'])
(root / 'runtime.json').write_text(json.dumps({
    'home': os.environ['HERMES_HOME'], 'cwd': os.getcwd(),
    'profile': os.environ.get('HERMES_PROFILE'), 'child': child.pid,
    'model_key': os.environ.get('OPENAI_API_KEY')}))
print('HERMES_BACKEND_READY', flush=True)
while True: time.sleep(1)
''')
        (self.root / "roostd").write_text('''#!/usr/bin/env python3
import os, pathlib, sys, time
mode = os.environ.get('SMOKE_TEST_MODE', '')
cmd = sys.argv[1]
if cmd == 'connect':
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
        self.assertEqual(home.exists(), keep)
        self.assertEqual([p.name for p in self.original.iterdir()], ["sentinel"])
        self.assertEqual((self.original / "sentinel").read_text(), "unchanged")
        # Linux may briefly retain an orphan zombie; it is no longer executing.
        status = Path(f'/proc/{state["child"]}/stat')
        if status.exists():
            self.assertEqual(status.read_text().split(") ", 1)[1][0], "Z")
        if keep:
            import shutil
            shutil.rmtree(home.parent)

    def test_empty_home_without_model_is_valid(self):
        result = self.run_probe("--skip-turn")
        self.assertIn("empty isolated home", result.stdout)
        self.assertIn("0 failed", result.stdout)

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
                finally:
                    self.env.pop(name)
                    (self.original / "escaped-write").unlink(missing_ok=True)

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
