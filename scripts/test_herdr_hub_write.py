#!/usr/bin/env python3
"""Exercise scripts/smoke/herdr-hub-write.py with a fake hub, never a live one.

The fake hub is a real HTTP server on loopback, so the probe's own HTTP client,
its status handling and its refusals are all exercised. What these tests cannot
say is anything about a real herdr: that is the live run's job (M146-F4 §3).
"""

import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import sys
import unittest


ROOT = Path(__file__).resolve().parent
PROBE = ROOT / "smoke" / "herdr-hub-write.py"


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, body):
        payload = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):
        fixture = self.server.fixture
        fixture.requests.append(("GET", self.path, None))
        if self.headers.get("Authorization") != "Bearer fixture-token":
            return self.reply(401, {"error": {"code": "unauthorized"}})
        if self.path == "/api/v1/agents":
            if fixture.mode == "no-send-bit":
                return self.reply(200, {"agents": [{"name": "herdr", "send": False}]})
            return self.reply(200, {"agents": [{"name": "herdr", "send": True}]})
        if self.path == "/api/v1/sessions":
            sessions = [{"id": "probe:p1", "agent": "herdr"}]
            if fixture.mode == "pane-missing":
                sessions = []
            return self.reply(200, {"sessions": sessions})
        return self.reply(404, {})

    def do_POST(self):
        fixture = self.server.fixture
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        fixture.requests.append(("POST", self.path, body))
        if self.headers.get("Authorization") != "Bearer fixture-token":
            return self.reply(401, {"error": {"code": "unauthorized"}})
        if "/user:p1/send" in self.path:
            if fixture.mode == "scope-ignored":
                return self.reply(200, {"events": []})
            return self.reply(502, {"error": {
                "code": "upstream_error",
                "message": 'herdr: refusing to prompt pane "user:p1": it is in workspace "user", '
                           'not the probe workspace "probe"'}})
        if "/probe:p1/send" in self.path:
            if fixture.mode == "no-result":
                return self.reply(200, {"events": [
                    {"seq": 1, "type": "user_message", "text": body.get("text")}]})
            if fixture.mode == "no-sequence":
                return self.reply(200, {"events": [
                    {"seq": 1, "type": "user_message", "text": body.get("text")},
                    {"seq": 2, "type": "result", "text": json.dumps({"agent": {"pane_id": "probe:p1"}})}]})
            if fixture.mode == "other-pane":
                return self.reply(200, {"events": [
                    {"seq": 1, "type": "user_message", "text": body.get("text")},
                    {"seq": 2, "type": "result",
                     "text": json.dumps({"agent": {"pane_id": "somebody:else", "completion_seq": 9}})}]})
            if fixture.mode == "text-mangled":
                return self.reply(200, {"events": [
                    {"seq": 1, "type": "user_message", "text": body.get("text", "") + " "},
                    {"seq": 2, "type": "result",
                     "text": json.dumps({"agent": {"pane_id": "probe:p1", "completion_seq": 9}})}]})
            return self.reply(200, {"events": [
                {"seq": 1, "type": "user_message", "text": body.get("text")},
                {"seq": 2, "type": "result",
                 "text": json.dumps({"agent": {"pane_id": "probe:p1", "completion_seq": 9}})}]})
        return self.reply(404, {})


class HerdrHubWrite(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.fixture = self
        self.mode = ""
        self.requests = []
        self.thread = threading.Thread(target=self.server.serve_forever,
                                       kwargs={"poll_interval": 0.01}, daemon=True)
        self.thread.start()
        self.addCleanup(self.stop)
        self.hub = f"http://127.0.0.1:{self.server.server_address[1]}"

    def stop(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=3)

    def run_probe(self, *extra, success=True):
        result = subprocess.run([
            sys.executable, str(PROBE), "--hub", self.hub, "--token", "fixture-token",
            "--pane", "probe:p1", *extra],
            text=True, capture_output=True, timeout=30)
        self.assertEqual(result.returncode == 0, success, result.stdout + result.stderr)
        return result

    def sends(self):
        return [body for method, path, body in self.requests
                if method == "POST" and "/send" in path]

    def test_happy_path_sends_once(self):
        result = self.run_probe("--other-pane", "user:p1", "--prompt", "reply with exactly: OK")
        self.assertIn("HERDR_HUB_LIST=PASS", result.stdout)
        self.assertIn("HERDR_HUB_REFUSE=PASS", result.stdout)
        self.assertIn("HERDR_HUB_PROMPT=PASS", result.stdout)
        # One refusal attempt, one real prompt: nothing else.
        self.assertEqual(len(self.sends()), 2)

    def test_read_only_requires_the_honest_false(self):
        self.mode = "no-send-bit"
        result = self.run_probe("--read-only")
        self.assertIn("HERDR_HUB_WRITE=REFUSED", result.stdout)
        self.assertEqual(self.sends(), [])

    def test_read_only_fails_when_a_hub_without_scope_claims_send(self):
        self.run_probe("--read-only", success=False)

    def test_missing_send_bit_never_sends(self):
        self.mode = "no-send-bit"
        self.run_probe("--prompt", "hello", success=False)
        self.assertEqual(self.sends(), [])

    def test_probe_pane_must_be_listed(self):
        self.mode = "pane-missing"
        self.run_probe("--prompt", "hello", success=False)
        self.assertEqual(self.sends(), [])

    def test_ignored_scope_cannot_pass(self):
        # The hub accepted a send into another workspace: the probe must fail.
        self.mode = "scope-ignored"
        self.run_probe("--other-pane", "user:p1", "--prompt", "hello", success=False)

    def test_turn_without_terminal_frame_cannot_pass(self):
        self.mode = "no-result"
        self.run_probe("--prompt", "hello", success=False)

    def test_turn_without_completion_sequence_cannot_pass(self):
        self.mode = "no-sequence"
        self.run_probe("--prompt", "hello", success=False)

    def test_turn_that_settled_elsewhere_cannot_pass(self):
        self.mode = "other-pane"
        self.run_probe("--prompt", "hello", success=False)

    def test_mangled_text_cannot_pass(self):
        self.mode = "text-mangled"
        self.run_probe("--prompt", "hello", success=False)

    def test_prompt_is_required(self):
        result = subprocess.run([
            sys.executable, str(PROBE), "--hub", self.hub, "--token", "fixture-token",
            "--pane", "probe:p1"], text=True, capture_output=True, timeout=30)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.requests, [])

    def test_blank_prompt_is_rejected_before_io(self):
        result = subprocess.run([
            sys.executable, str(PROBE), "--hub", self.hub, "--token", "fixture-token",
            "--pane", "probe:p1", "--prompt", " "], text=True, capture_output=True, timeout=30)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.requests, [])

    def test_a_refused_token_cannot_pass(self):
        result = subprocess.run([
            sys.executable, str(PROBE), "--hub", self.hub, "--token", "wrong",
            "--pane", "probe:p1", "--prompt", "hello"], text=True, capture_output=True, timeout=30)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.sends(), [])


if __name__ == "__main__":
    unittest.main()
