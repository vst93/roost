#!/usr/bin/env python3
"""Verify an existing herdr TUI socket through a real roostd binary.

Read-only by default. --prompt explicitly selects an already prepared test
pane; this probe never creates workspaces, starts agents or edits configuration.
Fixture runs validate the probe, not a live agent or herdr-core integration.
"""

import argparse
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys


MAX_FRAME = 16 * 1024 * 1024


class ProbeError(Exception):
    pass


def require(condition, message):
    if not condition:
        raise ProbeError(message)


def objects(value, label):
    require(isinstance(value, list) and all(isinstance(x, dict) for x in value),
            f"{label}: expected a JSON object array")
    return value


class Probe:
    def __init__(self, args):
        self.args = args
        self.sequence = 0
        self.send_attempted = False
        self.env = dict(os.environ)
        for key in list(self.env):
            if key.startswith("HERDR_"):
                del self.env[key]
        # Open requires an executable even for socket access. A failing system
        # binary makes CLI fallback fail closed without launching real herdr.
        fallback = shutil.which("false", path=os.defpath)
        require(fallback is not None, "POSIX false executable is required")
        self.env.update(HERDR_SOCKET_PATH=args.socket, HERDR_BIN=fallback)

    def rpc(self, method, params=None):
        self.sequence += 1
        request_id = f"roost-smoke-{self.sequence}"
        with socket.socket(socket.AF_UNIX) as connection:
            connection.settimeout(self.args.timeout)
            connection.connect(self.args.socket)
            connection.sendall(json.dumps({"id": request_id, "method": method,
                                           "params": params or {}}).encode() + b"\n")
            with connection.makefile("rb") as stream:
                frame = stream.readline(MAX_FRAME + 1)
        require(len(frame) <= MAX_FRAME and frame.endswith(b"\n"),
                f"{method}: incomplete or oversized response")
        result = json.loads(frame)
        require(isinstance(result, dict) and result.get("id") == request_id,
                f"{method}: response id mismatch")
        require(not result.get("error"), f"{method}: RPC error")
        require(isinstance(result.get("result"), dict), f"{method}: missing result")
        return result["result"]

    def target(self, for_send=False):
        result = self.rpc("agent.list")
        require(result.get("type") == "agent_list", "agent.list: unexpected result type")
        entries = objects(result.get("agents"), "agent.list")
        matches = [row for row in entries if row.get("pane_id") == self.args.pane]
        require(len(matches) == 1, "target pane missing or duplicated")
        target = matches[0]
        require(target.get("workspace_id") == self.args.workspace,
                "target workspace mismatch")
        if for_send:
            require(target.get("focused") is False, "refusing prompt: pane focused or focus unknown")
            require(target.get("agent_status") in ("idle", "done"),
                    "refusing prompt: agent is not idle/done")
            sequence = target.get("completion_seq")
            require(type(sequence) is int and sequence >= 0,
                    "refusing prompt: missing completion sequence")
        return target

    def cli(self, command, *flags):
        try:
            result = subprocess.run(
                [self.args.roostd, command, "--agent", "herdr", "--json", *flags],
                env=self.env, capture_output=True, timeout=self.args.timeout + 15)
        except subprocess.TimeoutExpired as error:
            raise ProbeError(f"roostd {command}: timed out") from error
        require(result.returncode == 0, f"roostd {command}: exit {result.returncode}")
        expected = f"herdr: channel socket {self.args.socket} (HERDR_SOCKET_PATH)"
        require(expected in result.stderr.decode(errors="replace").splitlines(),
                f"roostd {command}: did not report the selected socket")
        return objects(json.loads(result.stdout), f"roostd {command}")

    def run(self):
        self.target(for_send=self.args.prompt is not None)
        sessions = self.cli("sessions")
        selected = [row for row in sessions if row.get("id") == self.args.pane]
        require(len(selected) == 1 and selected[0].get("agent") == "herdr",
                "roostd sessions: target pane missing or duplicated")
        # recent may scroll alternate-screen history and is refused while an
        # agent works. visible inspects only the current screen without scrolling.
        screen = self.rpc("agent.read", {"target": self.args.pane, "source": "visible",
                                         "format": "text"})
        require(isinstance(screen.get("read"), dict) and
                isinstance(screen["read"].get("text"), str), "agent.read: missing screen text")
        events = self.cli("transcript", "--id", self.args.pane)
        require(events and all(isinstance(event.get("text"), str) for event in events),
                "roostd transcript: empty or malformed events; read not demonstrated")
        print(f"HERDR_READ=PASS ({len(events)} transcript events)", flush=True)
        if self.args.prompt is None:
            print("HERDR_PROMPT=SKIP (no --prompt; read-only run)")
            return

        # Recheck after reads. roostd also checks workspace immediately before
        # agent.prompt. Focus can still change: only use a dedicated test pane.
        before = self.target(for_send=True)
        self.send_attempted = True
        events = self.cli("send", "--id", self.args.pane,
                          "--probe-workspace", self.args.workspace,
                          "--text", self.args.prompt, "--timeout", f"{self.args.timeout}s")
        require(all(event.get("session_id") == self.args.pane and
                    not event.get("is_error") and not event.get("error") and
                    event.get("exit_code") in (None, 0) for event in events),
                "roostd send: wrong session or error event")
        submitted = [event for event in events if event.get("type") == "user_message" and
                     event.get("frame") == "agent.prompt" and
                     event.get("text") == self.args.prompt]
        terminal = [event for event in events if event.get("type") == "result" and
                    event.get("frame") == "agent.prompt"]
        require(len(submitted) == 1 and len(terminal) == 1,
                "roostd send: missing or duplicated prompt/result events")
        after = self.target()
        require(after.get("agent_status") == "done" and
                type(after.get("completion_seq")) is int and
                after["completion_seq"] > before["completion_seq"],
                "prompt returned without a completed new turn")
        print("HERDR_PROMPT=PASS (prompt/result events and advanced completion sequence)")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--roostd", required=True, help="path to the roostd binary under test")
    parser.add_argument("--socket", required=True, help="explicit herdr TUI Unix socket")
    parser.add_argument("--workspace", required=True, help="expected workspace ID")
    parser.add_argument("--pane", required=True, help="explicit pane ID (never auto-selected)")
    parser.add_argument("--prompt", help="send this exact text once to a dedicated test pane")
    parser.add_argument("--timeout", type=int, default=30, help="RPC/turn deadline in seconds")
    args = parser.parse_args()
    if args.timeout <= 0 or any(not value.strip() for value in
                                (args.socket, args.workspace, args.pane, args.roostd)):
        parser.error("paths/IDs must be nonempty and timeout positive")
    if args.prompt is not None and not args.prompt.strip():
        parser.error("--prompt must not be blank")
    args.roostd = str(Path(args.roostd).resolve())
    args.socket = str(Path(args.socket).absolute())
    probe = None
    try:
        probe = Probe(args)
        probe.run()
    except (ProbeError, OSError, ValueError) as error:
        # Never print captured transcript, prompt, or arbitrary upstream bodies.
        message = str(error) if isinstance(error, ProbeError) else type(error).__name__
        print(f"HERDR_SMOKE=FAIL ({message})", file=sys.stderr)
        if probe is not None and probe.send_attempted:
            print("Send was attempted; its outcome may be uncertain. Do not automatically retry.",
                  file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
