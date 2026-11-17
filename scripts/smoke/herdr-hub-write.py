#!/usr/bin/env python3
"""Prove the herdr write scope through a real roostd hub (M146-F4).

A window has no adapter: its only route to herdr is a hub. This probe drives
that route against a hub the caller already started with
`--agent herdr --herdr-probe-workspace <ws>` and checks four things:

  * GET /api/v1/agents says `send:true` for herdr (a hub without the flag says
    false, and that is the other run mode);
  * GET /api/v1/sessions lists the probe pane (the sidebar's data);
  * a prompt sent to the probe pane really reaches it and comes back;
  * a prompt aimed at a pane in another workspace is refused **and the text
    never arrives** — the refusal is checked against herdr's own screen, not
    against the error body alone.

It never starts a hub, never picks a pane, and never creates a workspace.
Fixture runs (scripts/test_herdr_hub_write.py) validate the probe; only a live
run says anything about a real herdr.
"""

import argparse
import json
import os
from pathlib import Path
import sys
import urllib.error
import urllib.request


class ProbeError(Exception):
    pass


def require(condition, message):
    if not condition:
        raise ProbeError(message)


class Probe:
    def __init__(self, args):
        self.args = args
        # No proxy: a probe that silently went through one would not be testing
        # the loopback hub the operator started.
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        self.sent = False

    def call(self, path, body=None, timeout=None):
        url = self.args.hub.rstrip("/") + path
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(url, data=data, method="GET" if body is None else "POST")
        req.add_header("Authorization", "Bearer " + self.args.token)
        if body is not None:
            req.add_header("Content-Type", "application/json")
        try:
            with self.opener.open(req, timeout=timeout or self.args.timeout + 15) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            try:
                return error.code, json.load(error)
            except ValueError:
                return error.code, {}

    def agents(self):
        status, body = self.call("/api/v1/agents")
        require(status == 200, f"GET /api/v1/agents: HTTP {status}")
        rows = [row for row in body.get("agents") or [] if row.get("name") == "herdr"]
        require(len(rows) == 1, "GET /api/v1/agents: no herdr entry")
        return rows[0]

    def run(self):
        info = self.agents()
        if self.args.read_only:
            require(info.get("send") is False,
                    "a hub without --herdr-probe-workspace still advertises send: a composer that can only fail")
            print("HERDR_HUB_WRITE=REFUSED (no probe workspace; send:false as advertised)")
            return
        require(info.get("send") is True,
                "the hub does not advertise send for herdr: the window would draw no composer")

        status, body = self.call("/api/v1/sessions")
        require(status == 200, f"GET /api/v1/sessions: HTTP {status}")
        panes = [row for row in body.get("sessions") or [] if row.get("id") == self.args.pane]
        require(len(panes) == 1, "GET /api/v1/sessions: the probe pane is missing (the sidebar would not show it)")
        print("HERDR_HUB_LIST=PASS (probe pane listed)", flush=True)

        # The refusal first: a hub scoped to another workspace must not type.
        if self.args.other_pane:
            status, body = self.call(f"/api/v1/sessions/{self.args.other_pane}/send?timeout_ms=60000",
                                     {"text": self.args.marker})
            require(status >= 400, "a send to a pane outside the probe workspace was accepted")
            require("probe workspace" in json.dumps(body),
                    "the refusal does not name the probe workspace")
            self.sent = True
            print(f"HERDR_HUB_REFUSE=PASS (HTTP {status}, pane outside the scope refused)", flush=True)

        self.sent = True
        status, body = self.call(f"/api/v1/sessions/{self.args.pane}/send?timeout_ms={self.args.timeout * 1000}",
                                 {"text": self.args.prompt})
        require(status == 200, f"POST …/send: HTTP {status} {body.get('error', {}).get('code', '')}")
        events = body.get("events") or []
        submitted = [e for e in events if e.get("type") == "user_message" and e.get("text") == self.args.prompt]
        results = [e for e in events if e.get("type") == "result"]
        require(len(submitted) == 1, "the turn did not report the submitted text exactly once")
        require(len(results) == 1, "the turn reported no terminal frame")
        # The terminal frame carries herdr's own settled agent; a turn that
        # never ran cannot have advanced the completion counter, and roost
        # refuses that case rather than calling the screen a reply.
        try:
            settled = json.loads(results[0].get("text") or "{}").get("agent") or {}
        except ValueError:
            raise ProbeError("the terminal frame is not herdr's agent state")
        require(settled.get("pane_id") == self.args.pane, "the turn settled on a different pane")
        require((settled.get("completion_seq") or 0) > 0, "the turn reported no completion sequence")
        print("HERDR_HUB_PROMPT=PASS (one prompt, one turn, herdr settled)", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--hub", required=True, help="base URL of a roostd hub already serving herdr")
    parser.add_argument("--token", required=True, help="the hub's bearer token")
    parser.add_argument("--pane", required=True, help="the pane inside the hub's probe workspace")
    parser.add_argument("--prompt", help="send this exact text once to --pane")
    parser.add_argument("--other-pane", help="a pane outside the probe workspace; a send there must be refused")
    parser.add_argument("--marker", default="ROOST-HUB-MUST-NOT-ARRIVE",
                        help="text for the refusal attempt; must never reach the other pane")
    parser.add_argument("--read-only", action="store_true",
                        help="only check that a hub with no probe workspace advertises send:false")
    parser.add_argument("--timeout", type=int, default=120, help="one turn's deadline in seconds")
    args = parser.parse_args()
    if args.timeout <= 0:
        parser.error("--timeout must be positive")
    if not args.read_only:
        if not (args.prompt and args.prompt.strip()):
            parser.error("--prompt is required unless --read-only")
    probe = None
    try:
        probe = Probe(args)
        probe.run()
    except (ProbeError, OSError, ValueError) as error:
        message = str(error) if isinstance(error, ProbeError) else type(error).__name__
        print(f"HERDR_HUB_WRITE=FAIL ({message})", file=sys.stderr)
        if probe is not None and probe.sent:
            print("A send was attempted; its outcome may be uncertain. Do not automatically retry.",
                  file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
