#!/usr/bin/env python3
"""herdr-core (hc) smoke: prove roost's core adapter against a *real* core.

Milestones C1–C3 (docs/M149-C1.md, docs/M150-C2.md, docs/M151-C3.md). What
this script does, in order:

  1. finds `hc` (herdr-core). Nothing is installed by this script: if `hc` is
     missing it prints the official install line and exits 3. Install it into an
     isolated prefix yourself, e.g.

         curl -fsSL https://releases.herdr.dev/core/install.sh \
           | HC_INSTALL_DIR=/tmp/roost-hc/bin sh

  2. starts a core whose config, state and runtime dirs are all inside a
     throwaway XDG tree, so the user's own ~/.config/herdr-core,
     ~/.local/state/herdr-core and /run/user/<uid>/herdr-core are never touched
     (D0 rule 1). HOME is left alone: it is what the programs the core runs
     read, and an agent with a throwaway HOME has no credentials.

  3. starts real terminals whose programs report their own status through OSC
     7501 (the Program Status Protocol), which is the only status source
     herdr-core has: no screen scraping, no agent list.

  4. speaks OpenRPC over the socket *directly* (raw request/response frames,
     printed verbatim) and then asks roostd the same question, so the report can
     show the wire and roost's answer side by side.

  5. removes the temp tree and stops the core; asserts nothing of the user's was
     written.

  6. with --real-model, also runs one *real agent turn* in a core terminal: a
     real `pi` process answering a prompt through the core's own terminal, read
     back from the core. That is the "real pane + real model" evidence C1 needs;
     the status checks above use programs that speak OSC 7501 themselves,
     because that is the only status source the core has.

Exit codes: 0 pass, 1 a check failed, 2 a prerequisite is missing, 3 hc absent.
"""

import json
import os
import pwd
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

failures = []
checks = []


def check(name, ok, detail=""):
    checks.append((name, bool(ok), detail))
    if not ok:
        failures.append(f"{name}: {detail}")
    print(("PASS " if ok else "FAIL ") + name + (("  " + detail) if detail else ""))


def run(cmd, env, cwd=None, timeout=60, stdin=None):
    return subprocess.run(
        cmd, env=env, cwd=cwd, timeout=timeout, input=stdin,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )


def find_hc():
    env = os.environ.copy()
    for cand in (env.get("HC_BIN"), shutil.which("hc"), "/tmp/roost-hc/bin/hc"):
        if cand and os.access(cand, os.X_OK):
            return cand
    return None


def rpc(path, frames, settle=1.0):
    """Send raw frames on one connection and return the raw response lines.

    This is the point of the exercise: the report shows these bytes, not a
    paraphrase of them.
    """
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    # The socket timeout must cover the whole settle window: `terminal.interrupt`
    # is answered after the core has watched for an effect (up to its timeout),
    # and a 5 s socket read would cut that answer off and make the frame look
    # missing (measured: docs/M188-C7.md §2.4).
    s.settimeout(max(5.0, settle))
    s.connect(path)
    for f in frames:
        s.sendall((json.dumps(f) + "\n").encode())
    buf = b""
    deadline = time.time() + settle
    while time.time() < deadline:
        try:
            chunk = s.recv(1 << 16)
        except socket.timeout:
            break
        if not chunk:
            break
        buf += chunk
        if buf.count(b"\n") >= len(frames):
            break
    s.close()
    return [line for line in buf.decode(errors="replace").splitlines() if line.strip()]


def main():
    real_model = "--real-model" in sys.argv[1:]
    hc = find_hc()
    if not hc:
        print("hc not found. Install it into an isolated prefix:")
        print("  curl -fsSL https://releases.herdr.dev/core/install.sh | HC_INSTALL_DIR=/tmp/roost-hc/bin sh")
        return 3

    # The user's real home, captured before any HOME override: an agent's
    # credentials live there and os.path.expanduser would follow the override.
    real_home = pwd.getpwuid(os.getuid()).pw_dir

    work = tempfile.mkdtemp(prefix="roost-hc-smoke-")
    home = os.path.join(work, "home")
    run_dir = os.path.join(work, "run")
    cwd = os.path.join(work, "work")
    for d in (home, run_dir, cwd):
        os.makedirs(d, mode=0o700)

    # A core's own environment: no inherited XDG, HC_* or proxy variables, and
    # every directory herdr-core writes into (config, state, runtime) is inside
    # the temp tree. HOME stays the real one on purpose: HOME is what the
    # *programs the core runs* read, and a program with a throwaway HOME has no
    # credentials and no configuration — the agent turn below would fail for a
    # reason that has nothing to do with roost. herdr-core itself resolves its
    # three directories through XDG, which are all redirected here.
    env = {
        "PATH": os.path.dirname(hc) + ":/usr/local/bin:/usr/bin:/bin",
        "HOME": real_home,
        "XDG_CONFIG_HOME": os.path.join(home, ".config"),
        "XDG_STATE_HOME": os.path.join(home, ".local", "state"),
        "XDG_RUNTIME_DIR": run_dir,
        "TERM": "xterm-256color",
    }
    sock = os.path.join(run_dir, "herdr-core", "default.sock")
    state = os.path.join(home, ".local", "state", "herdr-core")

    user_before = user_state_snapshot()

    print(f"hc: {hc}")
    version = run([hc, "--version"], env)
    check("hc runs", version.returncode == 0, version.stdout.strip() or version.stderr.strip())

    try:
        # --- 2. the core ---------------------------------------------------
        status = run([hc, "server", "status", "--json"], env)
        check("core starts in an isolated tree", status.returncode == 0, status.stdout.strip()[:200])
        check("socket is inside the temp runtime dir", os.path.exists(sock), sock)
        core = json.loads(status.stdout)
        print("  core:", json.dumps(core["core"]), "version", core["version"])

        # --- 3. real terminals with real 7501 reports ----------------------
        def turn_pane(name, label=None):
            """A real terminal that behaves like a program waiting for a prompt.

            `terminal.send` waits for the turn this send started, and a turn only
            ends when the program stops working. A program that just sleeps never
            reports `working`, so the core answers `reason: timeout` — which is
            the honest answer for it and the wrong fixture for C3. This one reads
            a line, reports working, runs it, prints the output, reports idle.
            """
            script = os.path.join(work, name + ".sh")
            with open(script, "w") as f:
                f.write('#!/bin/sh\n'
                        'printf "screen:{name}\\n"\n'
                        'printf "\\033]7501;state=idle:app=roost-smoke\\007"\n'
                        'while IFS= read -r line; do\n'
                        '  printf "\\033]7501;state=working:app=roost-smoke\\007"\n'
                        '  out=$(sh -c "$line" 2>&1)\n'
                        '  printf "%s\\n" "$out"\n'
                        '  printf "\\033]7501;state=idle:app=roost-smoke\\007"\n'
                        'done\n'.format(name=name))
            os.chmod(script, 0o755)
            argv = [hc, "run", "--bg", "--name", name]
            if label:
                argv += ["--label", "roost-workspace=" + label]
            argv.append(script)
            out = run(argv, env, cwd=cwd)
            if out.returncode != 0:
                return None
            return json.loads(out.stdout)

        def stop_pane(name, label):
            """A real terminal whose program leaves when it is told to stop.

            `terminal.interrupt` presses esc for programs that report status and
            ctrl+c otherwise, and it only answers `stopped`/`exited` if the
            program actually went away. A shell reading lines (the `turn_pane`
            fixture) ignores esc — measured: the core answers
            `{"key":"esc","outcome":"still_working"}` — so the stop fixture is a
            program that reads one byte at a time and exits on esc.
            """
            script = os.path.join(work, name + ".sh")
            with open(script, "w") as f:
                f.write('#!/bin/sh\n'
                        'printf "screen:%s\\n"\n'
                        'printf "\\033]7501;state=idle:app=roost-smoke\\007"\n'
                        'IFS= read -r line || true\n'
                        'printf "\\033]7501;state=working:app=roost-smoke\\007"\n'
                        'stty raw -echo 2>/dev/null || true\n'
                        'while : ; do\n'
                        '  c=$(dd bs=1 count=1 2>/dev/null)\n'
                        '  if [ "$c" = "$(printf \'\\033\')" ]; then\n'
                        '    printf "\\033]7501;state=idle:app=roost-smoke\\007"\n'
                        '    exit 0\n'
                        '  fi\n'
                        '  [ -z "$c" ] && exit 0\n'
                        'done\n' % name)
            os.chmod(script, 0o755)
            out = run([hc, "run", "--bg", "--name", name,
                       "--label", "roost-workspace=" + label, script], env, cwd=cwd)
            if out.returncode != 0:
                return None
            return json.loads(out.stdout)

        def pane(name, state_word, label=None):
            """A real terminal running a real program.

            state_word=None is a program that never speaks OSC 7501 at all — the
            case that must map to `unknown`, never to `idle`.
            """
            # The program prints one line a person could read, so C2's
            # terminal.read has real screen text to return (a terminal that only
            # reports status has an empty screen).
            script = os.path.join(work, name + ".sh")
            with open(script, "w") as f:
                if state_word:
                    f.write('#!/bin/sh\nprintf "screen:%s\\n"\nprintf "\\033]7501;state=%s:app=roost-smoke\\007"\nsleep 900\n'
                            % (name, state_word))
                else:
                    f.write('#!/bin/sh\nprintf "screen:%s\\n"\nsleep 900\n' % name)
            os.chmod(script, 0o755)
            argv = [hc, "run", "--bg", "--name", name]
            if label:
                # C3's gate is a label the creator put on the terminal; the core
                # has no workspace object, so this is the only place it can live.
                argv += ["--label", "roost-workspace=" + label]
            argv.append(script)
            out = run(argv, env, cwd=cwd)
            if out.returncode != 0:
                return None
            return json.loads(out.stdout)

        started = {n: pane(n, s) for n, s in (("build", "working"), ("review", "blocked"))}
        check("two real terminals started", all(started.values()), json.dumps(started))
        # A program that never reports is a real case too: it must be `unknown`.
        plain = pane("plain", None)
        time.sleep(2)
        # `hc ls --json` is the CLI's reduced shape (address/name/state/turn); the
        # full Terminal objects — the ones that carry the 7501 status — come from
        # terminal.list over the wire.
        listed = {t["name"]: t for t in json.loads(rpc(sock, [{
            "jsonrpc": "2.0", "id": "ls", "method": "terminal.list", "params": {"all": False},
        }])[0])["result"]["terminals"]}
        check("build reports working", listed.get("build", {}).get("status", {}).get("state") == "working",
              json.dumps(listed.get("build", {}).get("status")))
        check("review reports blocked", listed.get("review", {}).get("status", {}).get("state") == "blocked",
              json.dumps(listed.get("review", {}).get("status")))
        check("a program that never reported has no status",
              listed.get("plain", {}).get("status") is None,
              json.dumps(listed.get("plain", {}).get("status")))

        # --- 4a. the wire, verbatim ---------------------------------------
        frames = [
            {"jsonrpc": "2.0", "id": "r1", "method": "hello", "params": {}},
            {"jsonrpc": "2.0", "id": "r2", "method": "terminal.list", "params": {"all": False}},
            {"jsonrpc": "2.0", "id": "r3", "method": "terminal.get", "params": {"terminal": "build"}},
            {"jsonrpc": "2.0", "id": "r4", "method": "no.such.method", "params": {}},
            {"jsonrpc": "2.0", "id": "r5", "method": "terminal.read",
             "params": {"terminal": "build", "lines": 50}},
            {"jsonrpc": "2.0", "id": "r6", "method": "terminal.read",
             "params": {"terminal": "no-such-terminal", "lines": 0}},
        ]
        print("\n--- OpenRPC over the core socket (request / response, verbatim) ---")
        for f in frames:
            print("→ " + json.dumps(f))
        raw = rpc(sock, frames)
        by_id = {}
        for line in raw:
            print("← " + line[:400] + ("…" if len(line) > 400 else ""))
            obj = json.loads(line)
            by_id[obj.get("id")] = obj
        check("hello answered with methods", "terminal.list" in by_id["r1"]["result"]["methods"],
              str(len(by_id["r1"]["result"]["methods"])) + " methods")
        addrs = [t["address"] for t in by_id["r2"]["result"]["terminals"]]
        check("terminal.list answered with the real terminals", len(addrs) >= 3, str(addrs))
        check("terminal.get answered one terminal", by_id["r3"]["result"]["address"] in addrs,
              by_id["r3"]["result"]["address"])
        check("an unknown method is a JSON-RPC error with kind",
              by_id["r4"]["error"]["data"]["kind"] == "unknown_method",
              json.dumps(by_id["r4"]["error"])[:160])
        # C2: the screen plus history, as text, with the core's own verdict on
        # what that text is (how / complete / why). roost passes these through.
        read = by_id["r5"]["result"]
        check("terminal.read answered with the screen text", "screen:build" in read["text"],
              json.dumps(read)[:200])
        check("terminal.read says how it was produced", read["how"] in ("screen", "history", "stitched"),
              str(read.get("how")))
        check("terminal.read says whether it is complete", read.get("complete") is True,
              str(read.get("complete")))
        check("reading a terminal that does not exist is a not_found error",
              by_id["r6"]["error"]["data"]["kind"] == "not_found",
              json.dumps(by_id["r6"]["error"])[:160])

        # --- 4b. roostd asks the same core --------------------------------
        roostd = os.path.join(work, "roostd")
        build = run(["go", "build", "-o", roostd, "./cmd/roostd"], os.environ, cwd=ROOT, timeout=180)
        if build.returncode != 0:
            check("roostd builds", False, build.stderr.strip()[-400:])
            return 1
        check("roostd builds", True)

        probe_env = dict(env)
        probe_env["HC_SOCKET"] = sock
        probe = run([roostd, "connect", "--agent", "herdr-core", "--json"], probe_env, cwd=cwd)
        print("\n--- roostd connect --agent herdr-core --json ---")
        print(probe.stdout.strip()[:1200])
        check("probe exits 0", probe.returncode == 0, probe.stderr.strip()[:300])
        info = json.loads(probe.stdout)
        check("probe reports the core's version", info["version"] == core["version"], info["version"])
        check("probe says list/read/send exist on the core",
              all(info["probe"].values()), json.dumps(info["probe"]))
        check("probe says what a read is, and how send is gated",
              "snapshot" in info["notes"]["read"] and "roost-workspace" in info["notes"]["send"],
              json.dumps(info["notes"]))

        sessions = run([roostd, "sessions", "--agent", "herdr-core", "--json"], probe_env, cwd=cwd)
        print("\n--- roostd sessions --agent herdr-core --json (stderr shows the channel) ---")
        print("stderr: " + sessions.stderr.strip())
        print("stdout: " + sessions.stdout.strip()[:1200])
        check("sessions exits 0", sessions.returncode == 0, sessions.stderr.strip()[:300])
        rows = {r["title"]: r for r in json.loads(sessions.stdout)}
        check("roost lists the same terminals the core listed",
              set(addrs) == {r["id"] for r in json.loads(sessions.stdout)},
              f"{sorted(rows)} vs {sorted(addrs)}")
        check("working maps to working", rows.get("build", {}).get("status") == "working",
              json.dumps(rows.get("build", {}).get("status")))
        check("blocked maps to blocked", rows.get("review", {}).get("status") == "blocked",
              json.dumps(rows.get("review", {}).get("status")))
        check("a terminal that never reported is unknown",
              rows.get("plain", {}).get("status") == "unknown",
              json.dumps(rows.get("plain", {}).get("status")))
        check("every session names the runtime, not an agent",
              all(r["agent"] == "herdr-core" and r["source"] == "herdr-core" for r in rows.values()),
              "agent/source")

        # The alias is the binary's own name.
        alias = run([roostd, "sessions", "--agent", "hc", "--json"], probe_env, cwd=cwd)
        check("--agent hc is the same adapter", alias.returncode == 0 and alias.stdout == sessions.stdout,
              alias.stderr.strip()[:200])

        # --- 4b1. roostd reads one terminal (C2) --------------------------
        build_id = rows.get("build", {}).get("id", "")
        read_out = run([roostd, "transcript", "--agent", "herdr-core", "--id", build_id, "--json"],
                       probe_env, cwd=cwd)
        print("\n--- roostd transcript --agent herdr-core --id %s --json ---" % build_id)
        print(read_out.stdout.strip()[:800])
        check("transcript exits 0", read_out.returncode == 0,
              (read_out.stdout or read_out.stderr).strip()[:300])
        read_events = json.loads(read_out.stdout) if read_out.returncode == 0 else []
        check("transcript is one event, because a screen has no message boundaries",
              len(read_events) == 1, str(len(read_events)))
        body = read_events[0]["text"] if read_events else ""
        check("the event carries the terminal's screen text", "screen:build" in body,
              body[:200])
        check("the event names the terminal and says it is a snapshot",
              ("terminal %s" % build_id) in body and "snapshot" in body, body.splitlines()[0][:200] if body else "")

        again = run([roostd, "transcript", "--agent", "herdr-core", "--id", build_id,
                     "--since-id", "1", "--json"], probe_env, cwd=cwd)
        check("a second read is empty instead of duplicating the screen",
              again.returncode == 0 and json.loads(again.stdout or "[]") == [],
              again.stdout.strip()[:120])

        missing = run([roostd, "transcript", "--agent", "herdr-core", "--id", "no-such-terminal",
                       "--json"], probe_env, cwd=cwd)
        check("reading an unknown terminal fails instead of answering an empty list",
              missing.returncode != 0 and "no-such-terminal" in (missing.stdout + missing.stderr),
              (missing.stdout + missing.stderr).strip()[:200])

        # --- 4b1b. C3: sending into a core terminal -----------------------
        #
        # The gate is a label: a terminal carries `roost-workspace=<ws>` only if
        # whoever created it said so (`hc run --label`). Two real terminals are
        # started for this: one labelled with the probe workspace, one not — the
        # second stands for "a terminal the user is working in".
        probe_ws = "ws-roost-c3"
        labelled = turn_pane("c3probe", label=probe_ws)
        unlabelled = turn_pane("c3user")
        check("a labelled and an unlabelled terminal start", all((labelled, unlabelled)),
              json.dumps([labelled, unlabelled])[:200])

        def screen_of(addr):
            # rpc() hands back raw lines on purpose (the report prints them
            # verbatim); a check that only needs the text parses them here.
            got = rpc(sock, [{"jsonrpc": "2.0", "id": "rd", "method": "terminal.read",
                              "params": {"terminal": addr, "lines": 20}}])
            return json.loads(got[0])["result"]["text"]

        if labelled and unlabelled:
            lab_addr, user_addr = labelled["address"], unlabelled["address"]
            # The baseline is the *painted* screen: a terminal that has not drawn
            # anything yet answers "" and would make "the text did not arrive"
            # trivially true.
            deadline = time.time() + 20
            while time.time() < deadline and not screen_of(user_addr).strip():
                time.sleep(0.5)

            # (a) without the flag, nothing is typed and nothing is dialled.
            before_user = screen_of(user_addr)
            no_flag = run([roostd, "send", "--agent", "herdr-core", "--id", user_addr,
                           "--text", "echo MUST_NOT_APPEAR"], probe_env, cwd=cwd)
            check("send without --probe-workspace is refused before any I/O",
                  no_flag.returncode != 0 and "--probe-workspace" in no_flag.stderr,
                  no_flag.stderr.strip()[:200])
            after_user = screen_of(user_addr)
            check("the refused send typed nothing",
                  "MUST_NOT_APPEAR" not in after_user and after_user == before_user,
                  json.dumps([before_user[-80:], after_user[-80:]]))

            # (b) the user's terminal is refused even with a valid workspace:
            # the check is on the core's own labels, not on the caller's claim.
            wrong = run([roostd, "send", "--agent", "herdr-core", "--id", user_addr,
                         "--text", "echo MUST_NOT_APPEAR", "--probe-workspace", probe_ws],
                        probe_env, cwd=cwd)
            check("sending to a terminal outside the probe workspace is refused",
                  wrong.returncode != 0 and "not the probe workspace" in wrong.stderr,
                  wrong.stderr.strip()[:220])
            after_user2 = screen_of(user_addr)
            check("the refused send typed nothing either",
                  "MUST_NOT_APPEAR" not in after_user2 and after_user2 == before_user,
                  json.dumps([before_user[-80:], after_user2[-80:]]))

            # (c) the labelled terminal gets the text, and the answer is read back.
            sent = run([roostd, "send", "--agent", "herdr-core", "--id", lab_addr,
                        "--text", "echo CORE_SEND_OK", "--probe-workspace", probe_ws,
                        "--timeout", "30s"], probe_env, cwd=cwd, timeout=90)
            print("\n--- roostd send --agent herdr-core --id %s --probe-workspace %s ---" % (lab_addr, probe_ws))
            print("stderr: " + sent.stderr.strip()[:400])
            print("stdout (last 400): " + sent.stdout.strip()[-400:])
            check("send exits 0", sent.returncode == 0,
                  (sent.stdout or sent.stderr).strip()[:300])
            check("the program in the probe terminal printed the answer",
                  "CORE_SEND_OK" in screen_of(lab_addr),
                  screen_of(lab_addr)[-200:])

            # (d) the same over the wire, verbatim: the frames the adapter sent.
            raw_send = rpc(sock, [{"jsonrpc": "2.0", "id": "c3s", "method": "terminal.send",
                                   "params": {"terminal": lab_addr, "text": "echo RAW_FRAME_OK",
                                              "wait": True, "timeout": 30}}], settle=60)
            raw_send = [json.loads(line) for line in raw_send]
            print("\n→ {\"jsonrpc\":\"2.0\",\"id\":\"c3s\",\"method\":\"terminal.send\","
                  "\"params\":{\"terminal\":\"%s\",\"text\":\"echo RAW_FRAME_OK\",\"wait\":true,\"timeout\":30}}" % lab_addr)
            print("← " + json.dumps(raw_send[0])[:400])
            wire = raw_send[0].get("result", {})
            check("terminal.send reports the turn it started (wait.ended)",
                  wire.get("wait", {}).get("ended") is True, json.dumps(wire)[:200])
            check("the raw frame's text also arrived", "RAW_FRAME_OK" in screen_of(lab_addr),
                  screen_of(lab_addr)[-160:])

            # (e) the hub side: send:false without the flag, and a real POST
            # through the hub when it is scoped.
            hub_token = "smoke-token-c3"
            hub_port = 7898
            unscoped = subprocess.Popen(
                [roostd, "serve", "--agent", "herdr-core", "--listen", f"127.0.0.1:{hub_port}",
                 "--token", hub_token],
                env=probe_env, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
            )
            try:
                time.sleep(2)
                req = urllib.request.Request(
                    f"http://127.0.0.1:{hub_port}/api/v1/agents",
                    headers={"Authorization": "Bearer " + hub_token},
                )
                with urllib.request.urlopen(req, timeout=10) as resp:
                    agents_body = json.loads(resp.read())["agents"]
                check("a core hub with no probe workspace advertises send:false",
                      agents_body and agents_body[0].get("send") is False,
                      json.dumps(agents_body)[:200])
            finally:
                unscoped.terminate()
                try:
                    unscoped.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    unscoped.kill()

            hub_port2 = 7899
            scoped = subprocess.Popen(
                [roostd, "serve", "--agent", "herdr-core", "--listen", f"127.0.0.1:{hub_port2}",
                 "--token", hub_token, "--herdr-core-probe-workspace", probe_ws],
                env=probe_env, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
            )
            try:
                time.sleep(2)
                req = urllib.request.Request(
                    f"http://127.0.0.1:{hub_port2}/api/v1/agents",
                    headers={"Authorization": "Bearer " + hub_token},
                )
                with urllib.request.urlopen(req, timeout=10) as resp:
                    agents_body = json.loads(resp.read())["agents"]
                check("a scoped core hub advertises send:true",
                      agents_body and agents_body[0].get("send") is True,
                      json.dumps(agents_body)[:200])
                body = json.dumps({"text": "echo VIA_HUB_OK"}).encode()
                post = urllib.request.Request(
                    f"http://127.0.0.1:{hub_port2}/api/v1/sessions/{lab_addr}/send", data=body,
                    headers={"Authorization": "Bearer " + hub_token, "Content-Type": "application/json"},
                )
                try:
                    with urllib.request.urlopen(post, timeout=90) as resp:
                        served = json.loads(resp.read())
                    ok = any("VIA_HUB_OK" in (e.get("text") or "") for e in served.get("events", []))
                except urllib.error.HTTPError as error:
                    ok = False
                    served = {"status": error.code, "body": error.read()[:200].decode(errors="replace")}
                check("the hub types into the probe terminal and returns the screen",
                      ok, json.dumps(served)[:250])
                check("the hub's prompt really reached the program",
                      "VIA_HUB_OK" in screen_of(lab_addr), screen_of(lab_addr)[-160:])
            finally:
                scoped.terminate()
                try:
                    scoped.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    scoped.kill()

        # --- 4b2. one real agent turn in a core terminal ------------------
        if real_model:
            pi = shutil.which("pi") or "/home/tar/.pi/agent/bin/pi"
            if not os.access(pi, os.X_OK):
                check("real agent turn", False, f"no pi at {pi}")
            else:
                # The core is the one that starts the process; roost never does
                # (D0 rule 7). The prompt is a read-only question with a fixed
                # answer, so the turn is verifiable by eye and by grep.
                #
                # HOME is the user's for this one step only: the agent's own
                # credentials live in ~/.pi/agent, and an isolated HOME has no
                # model at all ("No API key found"). The agent then writes its
                # own session log, which is what running that agent means — it
                # is not roost editing a config (D0 rule 1). The core's state
                # and runtime dirs stay inside the temp tree.
                agent_env = dict(env)
                agent_env["HOME"] = real_home
                agent_env["PATH"] = os.path.dirname(pi) + ":" + env["PATH"]
                # The model is named explicitly: pi's default provider is not
                # necessarily configured, and the point of the check is the
                # turn, not pi's model resolution. ROOST_HC_SMOKE_MODEL overrides.
                provider, model = os.environ.get("ROOST_HC_SMOKE_PROVIDER", "magpie"), os.environ.get("ROOST_HC_SMOKE_MODEL", "group/dsv41")
                started = run([hc, "run", "--bg", "--name", "real-turn", pi,
                               "--provider", provider, "--model", model,
                               "-p", "reply with exactly: CORE_OK"], agent_env, cwd=cwd, timeout=60)
                check("a real agent terminal starts", started.returncode == 0, started.stdout.strip()[:200])
                turn = json.loads(started.stdout) if started.returncode == 0 else {}
                addr = turn.get("address", "")
                screen = ""
                deadline = time.time() + 180
                while time.time() < deadline:
                    got = run([hc, "read", addr, "--lines", "40"], agent_env, timeout=30)
                    screen = got.stdout
                    if "CORE_OK" in screen:
                        break
                    time.sleep(3)
                print("\n--- real agent turn: `hc read %s` ---" % addr)
                print("\n".join(screen.strip().splitlines()[-6:]))
                check("the real model answered through the core", "CORE_OK" in screen,
                      screen.strip().splitlines()[-1] if screen.strip() else "(empty)")
                if addr:
                    # `hc run --bg` ends when the program exits, and a finished
                    # terminal is hidden from the default list (that is what
                    # hidden_finished counts). --include-background asks for
                    # all=true, which is the same request a person makes with
                    # `hc ls --all`.
                    rows = run([roostd, "sessions", "--agent", "herdr-core", "--json",
                                "--include-background"], probe_env, cwd=cwd)
                    listed = {r["id"]: r for r in json.loads(rows.stdout)}
                    check("roost lists the agent terminal the core ran",
                          addr in listed, f"{addr} in {sorted(listed)}")
                    # pi does not speak OSC 7501, and the terminal is finished,
                    # so its status is `unknown` — "it did not say", never a
                    # guess from the screen and never `done`.
                    check("an agent that does not report 7501 is unknown, not idle",
                          listed.get(addr, {}).get("status") == "unknown",
                          json.dumps(listed.get(addr, {}).get("status")))

                # C3's own evidence: not a shell echoing a string, but a *real
                # model* turn that roost typed into a real core terminal. The
                # terminal is started interactively (no `-p`) so it is waiting
                # for input, and labelled with the probe workspace so roost's
                # gate lets it through. roostd sends, the core types, the model
                # answers, roost reads the screen back.
                interactive = run([hc, "run", "--bg", "--name", "real-send",
                                   "--label", "roost-workspace=" + probe_ws,
                                   pi, "--provider", provider, "--model", model],
                                  agent_env, cwd=cwd, timeout=60)
                check("an interactive agent terminal starts for the send",
                      interactive.returncode == 0, interactive.stdout.strip()[:200])
                live_addr = json.loads(interactive.stdout).get("address", "") if interactive.returncode == 0 else ""
                if live_addr:
                    # Let the TUI paint and settle: a send before the program is
                    # ready types into a terminal that is still starting up.
                    time.sleep(10)
                    typed = run([roostd, "send", "--agent", "herdr-core", "--id", live_addr,
                                 "--text", "reply with exactly: CORE_SEND_OK",
                                 "--probe-workspace", probe_ws, "--timeout", "120s"],
                                probe_env, cwd=cwd, timeout=180)
                    print("\n--- roostd send into a real model's terminal (%s) ---" % live_addr)
                    print("stderr: " + typed.stderr.strip()[:300])
                    print("stdout (last 600): " + typed.stdout.strip()[-600:])
                    check("roostd types into a real model's terminal", typed.returncode == 0,
                          (typed.stdout or typed.stderr).strip()[-300:])
                    answer = ""
                    deadline = time.time() + 120
                    while time.time() < deadline:
                        got = run([hc, "read", live_addr, "--lines", "200"], agent_env, timeout=30)
                        answer = got.stdout
                        if "CORE_SEND_OK" in answer:
                            break
                        time.sleep(3)
                    check("the real model answered the prompt roost typed", "CORE_SEND_OK" in answer,
                          "\n".join(answer.strip().splitlines()[-4:]))
                    check("roost's own read of the same terminal shows the answer",
                          "CORE_SEND_OK" in screen_of(live_addr),
                          screen_of(live_addr)[-200:])

        # --- 4c. the two herdr runtimes stay separate ---------------------
        tui = dict(env)
        tui["HERDR_BIN"] = "/bin/false"
        tui.pop("HC_SOCKET", None)
        tui["HERDR_SOCKET_PATH"] = os.path.join(work, "no-tui.sock")
        other = run([roostd, "sessions", "--agent", "herdr", "--json"], tui, cwd=cwd)
        check("a core socket does not make --agent herdr answer", other.returncode != 0,
              (other.stdout or other.stderr).strip()[:160])

        # --- 4f. C7: the core's turn frame is the turn's end ----------------
        #
        # Measured on hc 0.1.21 (docs/M188-C7.md §2): one status change is a
        # `status{state:X}` frame followed by a `turn{state:X,turn:N}` frame
        # carrying the *same* word. Before C7 roost turned both into status
        # events, so every change also produced a transition that never happened
        # (`idle→idle`), and a window reading any status as "a turn started"
        # never saw the turn end: live text and Stop stayed up with nothing left
        # to stop. This section drives a real program through a real turn and
        # reads the frames back.
        subscribe_frames = []
        stop_reading = threading.Event()

        def read_notifications(path, frames, done):
            s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            s.settimeout(0.5)
            try:
                s.connect(path)
            except OSError:
                return
            s.sendall((json.dumps({"jsonrpc": "2.0", "id": "c7",
                                   "method": "events.subscribe"}) + "\n").encode())
            buf = b""
            while not done.is_set():
                try:
                    chunk = s.recv(1 << 16)
                except socket.timeout:
                    continue
                if not chunk:
                    break
                buf += chunk
                while b"\n" in buf:
                    line, buf = buf.split(b"\n", 1)
                    if line.strip():
                        frames.append(json.loads(line))
            s.close()

        turn_reader = threading.Thread(
            target=read_notifications, args=(sock, subscribe_frames, stop_reading), daemon=True)
        turn_reader.start()
        time.sleep(1)
        c7_pane = turn_pane("c7turn")
        check("a terminal for the turn frames starts", c7_pane is not None, json.dumps(c7_pane))
        if c7_pane:
            time.sleep(1.5)
            run([hc, "send", c7_pane["address"], "echo C7_TURN"], env, cwd=cwd)
            time.sleep(5)
        stop_reading.set()
        turn_reader.join(timeout=5)

        print("\n--- events.subscribe notifications, verbatim (C7) ---")
        events = []
        for fr in subscribe_frames:
            if fr.get("id") == "c7":
                print("← " + json.dumps(fr)[:200] + "…")
                continue
            params = fr.get("params", {})
            print("← " + json.dumps(fr)[:240])
            if fr.get("method") == "event":
                events.append(params)
        check("the subscription answered with a snapshot",
              any(f.get("id") == "c7" for f in subscribe_frames),
              str(len(subscribe_frames)) + " frames")
        status_frames = [e for e in events if e.get("type") == "status"]
        turn_frames = [e for e in events if e.get("type") == "turn"]
        check("the core pushed at least one status frame", len(status_frames) >= 2,
              str(len(status_frames)))
        check("the core pushed a turn frame (its only turn boundary)", len(turn_frames) >= 1,
              str(len(turn_frames)))
        if turn_frames:
            # The pair this milestone is about: the turn frame repeats the word
            # of the status frame before it, so mapping both to status would
            # claim a second transition.
            last_turn = turn_frames[-1]
            check("the turn frame carries the state word and the counter",
                  set(last_turn["data"]) >= {"state", "turn"},
                  json.dumps(last_turn["data"])[:120])
            word = last_turn["data"].get("state")
            same_word = [s for s in status_frames
                         if (s.get("data", {}).get("status") or {}).get("state") == word]
            check("a turn frame repeats the word of the status frame before it",
                  bool(same_word), "turn state " + json.dumps(word) +
                  " vs status words " + json.dumps([
                      (s.get("data", {}).get("status") or {}).get("state") for s in status_frames]))

        # --- 4g. C6: interrupt, on a real terminal that really stops ---------
        #
        # `terminal.interrupt` is the core's *observed* stop: it presses esc (for
        # programs that report status) or ctrl+c, watches for an effect, and
        # answers what it saw. C6 wired it; this proves it against a real program
        # and proves the gate: a terminal outside the probe workspace is refused
        # with zero bytes written.
        stopped_pane = stop_pane("c6stop", "ws-roost-c6")
        check("a terminal for the stop starts", stopped_pane is not None, json.dumps(stopped_pane))
        if stopped_pane:
            stop_addr = stopped_pane["address"]
            time.sleep(1.5)
            # Put it to work: the fixture reports working once it is running,
            # which is the state Stop exists for.
            run([hc, "send", stop_addr, "go"], env, cwd=cwd)
            time.sleep(2)
            busy = json.loads(rpc(sock, [{
                "jsonrpc": "2.0", "id": "g1", "method": "terminal.get",
                "params": {"terminal": stop_addr}}])[0])["result"]
            print("\n--- terminal.get before the interrupt ---")
            print(json.dumps(busy.get("status"))[:200], "turn", busy.get("turn"))

            # (a) the gate: a terminal without the probe workspace is refused
            # before a key is pressed, and the screen is byte-identical after.
            unlabelled = turn_pane("c6user")
            if unlabelled:
                # The baseline is the *status record*, not the screen: the
                # fixture's own program keeps painting, so two screen reads
                # differ for reasons roost did not cause. What must not change
                # is the terminal's turn counter and state — a pressed key would
                # move one of them.
                def turn_of(addr):
                    got = rpc(sock, [{"jsonrpc": "2.0", "id": "g2", "method": "terminal.get",
                                      "params": {"terminal": addr}}])[0]
                    r = json.loads(got)["result"]
                    return [r.get("turn"), (r.get("status") or {}).get("state")]

                # Let the fixture's own program paint its first status before
                # the baseline is taken: it reports `idle` a moment after start,
                # and a baseline captured mid-start would differ for a reason
                # roost did not cause (measured: the same run passed and failed
                # on this line alone). What the check is really about is the turn
                # counter — a pressed key moves it.
                deadline = time.time() + 20
                while time.time() < deadline and turn_of(unlabelled["address"])[1] is None:
                    time.sleep(0.5)
                before = turn_of(unlabelled["address"])
                refused = run([roostd, "interrupt", "--agent", "herdr-core",
                               "--id", unlabelled["address"],
                               "--probe-workspace", "ws-roost-c6"], probe_env, cwd=cwd)
                print("\n--- roostd interrupt on a terminal outside the workspace ---")
                print("stderr: " + refused.stderr.strip()[:400])
                check("interrupting a terminal outside the probe workspace is refused",
                      refused.returncode != 0 and "not the probe workspace" in refused.stderr,
                      refused.stderr.strip()[:220])
                after_refusal = turn_of(unlabelled["address"])
                check("the refused interrupt pressed nothing",
                      before[0] == after_refusal[0],
                      json.dumps([before, after_refusal]))

            # (b) the real press, on the real terminal.
            print("\n--- OpenRPC terminal.interrupt (request / response, verbatim) ---")
            press_req = {"jsonrpc": "2.0", "id": "c6i", "method": "terminal.interrupt",
                         "params": {"terminal": stop_addr, "timeout": 10}}
            print("→ " + json.dumps(press_req))
            press_raw = rpc(sock, [press_req], settle=25)
            for line in press_raw:
                print("← " + line[:300])
            outcome = json.loads(press_raw[0])["result"] if press_raw else {}
            check("the core answered the interrupt with a key and an outcome",
                  set(outcome) >= {"key", "outcome"}, json.dumps(outcome))
            check("the core's key worked, and it says which effect it saw",
                  outcome.get("outcome") in ("stopped", "exited"),
                  json.dumps(outcome))

            # (c) roost's own CLI, on a fresh terminal, so the two paths are not
            # the same press measured twice.
            cli_pane = stop_pane("c6cli", "ws-roost-c6")
            if cli_pane:
                time.sleep(1.5)
                run([hc, "send", cli_pane["address"], "go"], env, cwd=cwd)
                time.sleep(2)
                cli_stop = run([roostd, "interrupt", "--agent", "herdr-core",
                                "--id", cli_pane["address"],
                                "--probe-workspace", "ws-roost-c6"], probe_env, cwd=cwd, timeout=60)
                print("\n--- roostd interrupt --agent herdr-core ---")
                print("stdout: " + cli_stop.stdout.strip()[:600])
                print("stderr: " + cli_stop.stderr.strip()[:300])
                check("roostd's interrupt exits 0 on a terminal it can prove is a probe one",
                      cli_stop.returncode == 0, (cli_stop.stdout or cli_stop.stderr).strip()[:300])
                # The core answered with a key and an outcome; the CLI must pass
                # them through instead of a bare {"ok":true}. Both words are the
                # core's, so a person can see which key was sent and whether the
                # program actually went away.
                try:
                    said = json.loads(cli_stop.stdout)
                except ValueError:
                    said = {}
                check("roostd's interrupt reports the core's own key and outcome",
                      said.get("outcome") in ("stopped", "exited") and said.get("key") in ("esc", "ctrl+c"),
                      json.dumps(said)[:200])
                # The program is gone: the sleep was really stopped, not merely
                # reported stopped.
                time.sleep(1)
                after_stop = json.loads(rpc(sock, [{
                    "jsonrpc": "2.0", "id": "g4", "method": "terminal.get",
                    "params": {"terminal": cli_pane["address"]}}])[0])["result"]
                check("the terminal really stopped working",
                      (after_stop.get("status") or {}).get("state") != "working",
                      json.dumps(after_stop.get("status")))

        # --- 4h. no core is a normal state, with the fix -------------------
        gone = dict(env)
        gone["HC_SOCKET"] = os.path.join(work, "gone.sock")
        dead = run([roostd, "sessions", "--agent", "herdr-core", "--json"], gone, cwd=cwd)
        check("no core exits 1 and names the start command",
              dead.returncode == 1 and "hc server start" in dead.stderr,
              dead.stderr.strip()[:200])

        # --- 4e. hub serves the core --------------------------------------
        token = "smoke-token"
        port = 7897
        hub_env = dict(probe_env)
        hub = subprocess.Popen(
            [roostd, "serve", "--agent", "herdr-core", "--listen", f"127.0.0.1:{port}", "--token", token],
            env=hub_env, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        try:
            time.sleep(2)
            req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/sessions",
                headers={"Authorization": "Bearer " + token},
            )
            with urllib.request.urlopen(req, timeout=10) as resp:
                body = json.loads(resp.read())
            # The C3 terminals were started after `addrs` was captured, so the
            # comparison is against what the core lists *now*.
            live_now = json.loads(rpc(sock, [{
                "jsonrpc": "2.0", "id": "ls2", "method": "terminal.list", "params": {"all": False},
            }])[0])["result"]["terminals"]
            check("hub lists the core's terminals",
                  sorted(s["id"] for s in body["sessions"]) == sorted(t["address"] for t in live_now),
                  f'{len(body["sessions"])} vs {len(live_now)}')
            agents = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/agents",
                headers={"Authorization": "Bearer " + token},
            )
            with urllib.request.urlopen(agents, timeout=10) as resp:
                names = [a["name"] for a in json.loads(resp.read())["agents"]]
            check("hub advertises the adapter", names == ["herdr-core"], str(names))
            # C2: a client that asks the hub for a terminal's transcript gets its
            # screen, not 501. (The hub's agent list has no `read` bit — a read
            # is not a capability a client is asked to gate on — so the endpoint
            # answering is the evidence.)
            body_req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/sessions/{build_id}/transcript",
                headers={"Authorization": "Bearer " + token},
            )
            with urllib.request.urlopen(body_req, timeout=10) as resp:
                served = json.loads(resp.read())
            check("hub serves the terminal's screen", any("screen:build" in e["text"] for e in served["events"]),
                  json.dumps(served)[:200])
            # A terminal the core does not know is a missing session (404), not a
            # broken gateway (502): the two make a client do different things.
            gone_req = urllib.request.Request(
                f"http://127.0.0.1:{port}/api/v1/sessions/no-such-terminal/transcript",
                headers={"Authorization": "Bearer " + token},
            )
            try:
                urllib.request.urlopen(gone_req, timeout=10)
                status = 200
            except urllib.error.HTTPError as error:
                status = error.code
            check("an unknown terminal is 404, not 502", status == 404, str(status))
        finally:
            hub.terminate()
            try:
                hub.wait(timeout=10)
            except subprocess.TimeoutExpired:
                hub.kill()
    finally:
        run([hc, "server", "stop", "--json"], env)
        time.sleep(0.5)
        after = user_state_snapshot()
        changed = sorted(k for k in set(user_before) | set(after) if user_before.get(k) != after.get(k))
        check("the user's own herdr config and state are untouched", not changed, str(changed))
        shutil.rmtree(work, ignore_errors=True)
        check("temp tree removed", not os.path.exists(work), work)

    print()
    passed = sum(1 for _, ok, _ in checks if ok)
    print(f"HERDR_CORE_SMOKE={'PASS' if not failures else 'FAIL'} {passed}/{len(checks)}")
    for f in failures:
        print("  " + f)
    return 0 if not failures else 1


def user_state_snapshot():
    """mtime+size of the user's own herdr trees, to prove no writes.

    ~/.hermes is deliberately not in here: it is a service the user runs, and its
    ticker rewrites its own lock files every few seconds — a snapshot of it would
    report noise, not whether roost wrote anything.
    """
    snap = {}
    for path in (
        os.path.expanduser("~/.config/herdr/config.toml"),
        os.path.expanduser("~/.config/herdr/herdr.sock"),
        os.path.expanduser("~/.config/herdr-core"),
        os.path.expanduser("~/.local/state/herdr-core"),
        f"/run/user/{os.getuid()}/herdr-core",
    ):
        if not os.path.exists(path):
            snap[path] = None
            continue
        for dirpath, _, files in os.walk(path):
            for name in files:
                full = os.path.join(dirpath, name)
                try:
                    st = os.stat(full)
                except OSError:
                    continue
                snap[full] = (st.st_mtime_ns, st.st_size)
    return snap


if __name__ == "__main__":
    sys.exit(main())
