#!/usr/bin/env python3
"""Exercise the probe with real roostd + fixture sockets, never live agents."""

import json
import os
from pathlib import Path
import socketserver
import subprocess
import sys
import tempfile
import threading
import unittest


ROOT = Path(__file__).resolve().parent.parent


class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        request = json.loads(self.rfile.readline())
        fixture = self.server.fixture
        method = request["method"]
        params = request.get("params", {})
        fixture.calls.append((method, params))
        result = None
        if method == "agent.list":
            fixture.lists += 1
            if fixture.mode == "lost-socket" and fixture.lists > 1:
                return
            agent = fixture.agent()
            if fixture.mode == "moved-before-send" and fixture.lists >= 5:
                agent["workspace_id"] = "user-workspace"
            result = {"type": "agent_list", "agents": [agent]}
            if fixture.mode == "malformed-list":
                result["agents"] = [None]
        elif method == "agent.read":
            fixture.read = True
            result = {"type": "pane_read", "read": {
                "text": "" if fixture.mode == "empty-read" else "fixture screen"}}
        elif method == "agent.prompt":
            if fixture.mode == "lost-prompt-reply":
                return
            if fixture.mode != "stale-completion":
                fixture.completed = True
            result = {"type": "agent_prompted", "agent": fixture.agent()}
        reply = {"id": request["id"], "result": result}
        if result is None or (fixture.mode == "read-error" and method == "agent.read"):
            reply = {"id": request["id"], "error": {
                "code": "invalid_request", "message": "fixture refusal"}}
        self.wfile.write(json.dumps(reply).encode() + b"\n")


class HerdrSmoke(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.build = tempfile.TemporaryDirectory(prefix="roost-herdr-build-")
        cls.addClassCleanup(cls.build.cleanup)
        cls.roostd = str(Path(cls.build.name) / "roostd")
        subprocess.run(["go", "build", "-o", cls.roostd, "./cmd/roostd"],
                       cwd=ROOT, check=True, timeout=120)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="roost-herdr-test-")
        self.addCleanup(self.temp.cleanup)
        self.path = Path(self.temp.name)
        self.socket = str(self.path / "herdr.sock")
        self.calls = []
        self.mode = ""
        self.completed = False
        self.read = False
        self.lists = 0
        self.server = socketserver.UnixStreamServer(self.socket, Handler)
        self.server.fixture = self
        self.thread = threading.Thread(target=self.server.serve_forever,
                                       kwargs={"poll_interval": 0.01}, daemon=True)
        self.thread.start()
        self.addCleanup(self.stop)
        self.fallback_marker = self.path / "fallback-called"
        fake = self.path / "forbidden-herdr"
        fake.write_text(f"#!/bin/sh\ntouch '{self.fallback_marker}'\nexit 9\n")
        fake.chmod(0o700)
        self.env = dict(os.environ, HERDR_SOCKET_PATH="/wrong/socket",
                        HERDR_SOCKET="/wrong/other", HERDR_SESSION="user-session",
                        HERDR_BIN=str(fake))

    def stop(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=3)

    def agent(self):
        entry = {"pane_id": "probe:p1", "workspace_id": "probe", "agent": "pi",
                 "agent_status": "done", "completion_seq": 8 if self.completed else 7,
                 "focused": False, "agent_session": {"kind": "id", "source": "herdr:pi"}}
        if self.mode == "wrong-workspace":
            entry["workspace_id"] = "user-workspace"
        if self.mode == "focused" or (self.mode == "focused-after-read" and self.read):
            entry["focused"] = True
        if self.mode == "unknown-focus":
            del entry["focused"]
        if self.mode == "working":
            entry["agent_status"] = "working"
        return entry

    def run_probe(self, *extra, success=True):
        result = subprocess.run([
            sys.executable, str(ROOT / "scripts/herdr-smoke.py"),
            "--roostd", self.roostd, "--socket", self.socket,
            "--workspace", "probe", "--pane", "probe:p1", "--timeout", "2", *extra],
            env=self.env, text=True, capture_output=True, timeout=20)
        self.assertEqual(result.returncode == 0, success, result.stdout + result.stderr)
        self.assertFalse(self.fallback_marker.exists(), "must never launch inherited herdr")
        self.assertTrue(all(method in ("agent.list", "agent.read", "agent.prompt")
                            for method, _ in self.calls))
        if not success:
            self.assertNotIn("HERDR_PROMPT=PASS", result.stdout)
        return result

    def prompts(self):
        return [params for method, params in self.calls if method == "agent.prompt"]

    def test_read_only_live_shape(self):
        self.mode = "focused"
        result = self.run_probe()
        self.assertIn("HERDR_READ=PASS", result.stdout)
        self.assertIn("HERDR_PROMPT=SKIP", result.stdout)
        self.assertEqual(self.prompts(), [])
        reads = [params for method, params in self.calls if method == "agent.read"]
        self.assertEqual(reads[0], {"target": "probe:p1", "source": "visible", "format": "text"})

    def test_send_exact_text_once(self):
        prompt = "reply with exactly: fixture $literal `text`\nsecond line"
        result = self.run_probe("--prompt", prompt)
        self.assertIn("HERDR_PROMPT=PASS", result.stdout)
        self.assertEqual(len(self.prompts()), 1)
        self.assertEqual(self.prompts()[0], {
            "target": "probe:p1", "text": prompt,
            # All three settled states: pi and claude never report `done`, so
            # waiting on it alone made every real send time out (M145-F4).
            "wait": {"until": ["idle", "done", "blocked"], "timeout_ms": 2000}})
        self.assertNotIn(prompt, result.stdout + result.stderr)

    def test_workspace_mismatch_never_sends(self):
        self.mode = "wrong-workspace"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(self.prompts(), [])

    def test_focused_pane_never_sends(self):
        self.mode = "focused"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(self.prompts(), [])

    def test_unknown_focus_never_sends(self):
        self.mode = "unknown-focus"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(self.prompts(), [])

    def test_working_agent_never_sends(self):
        self.mode = "working"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(self.prompts(), [])

    def test_focus_rechecked_after_reads(self):
        self.mode = "focused-after-read"
        result = self.run_probe("--prompt", "test", success=False)
        self.assertIn("HERDR_READ=PASS", result.stdout)
        self.assertEqual(self.prompts(), [])

    def test_roostd_rechecks_workspace(self):
        self.mode = "moved-before-send"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(self.prompts(), [])

    def test_empty_transcript_cannot_pass(self):
        self.mode = "empty-read"
        self.run_probe(success=False)

    def test_rpc_error_cannot_pass(self):
        self.mode = "read-error"
        self.run_probe(success=False)

    def test_malformed_list_cannot_pass(self):
        self.mode = "malformed-list"
        self.run_probe(success=False)

    def test_lost_socket_never_launches_herdr_fallback(self):
        self.mode = "lost-socket"
        self.run_probe(success=False)
        self.assertEqual(self.prompts(), [])

    def test_lost_prompt_reply_is_not_retried(self):
        self.mode = "lost-prompt-reply"
        result = self.run_probe("--prompt", "test", success=False)
        self.assertEqual(len(self.prompts()), 1)
        self.assertIn("Do not automatically retry", result.stderr)

    def test_no_new_completion_cannot_pass(self):
        self.mode = "stale-completion"
        self.run_probe("--prompt", "test", success=False)
        self.assertEqual(len(self.prompts()), 1)

    def test_blank_prompt_rejected_before_io(self):
        self.run_probe("--prompt", " ", success=False)
        self.assertEqual(self.calls, [])


if __name__ == "__main__":
    unittest.main()
