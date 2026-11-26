#!/usr/bin/env bash
# herdr live acceptance: reads the TUI that is already running.
#
# It never types into a pane: a pane is the person's live terminal, and this
# script has no business touching it. Writing is covered by
# `go test -tags live ./internal/adapter/herdrtui`, which is read-only too.
#
# Usage:
#   scripts/smoke/herdr-live.sh [socket-path]
set -uo pipefail

SOCK="${1:-${HERDR_SOCKET_PATH:-${HERDR_SOCKET:-$HOME/.config/herdr/herdr.sock}}}"
pass=0; fail=0
ok()   { printf '  ok   %s\n' "$1"; pass=$((pass+1)); }
bad()  { printf '  FAIL %s\n' "$1"; fail=$((fail+1)); }
skip() { printf '  skip %s\n' "$1"; }

printf 'herdr-live: %s\n' "$SOCK"

if [ ! -S "$SOCK" ]; then
  printf '  no socket: herdr is not running here (roost never starts it)\n'
  printf '\nherdr-live: 0 ok, 1 failed\n'; exit 1
fi
ok "socket is there"

python3 - "$SOCK" <<'PY'
import json, socket, sys

sock = sys.argv[1]
def rpc(method, params=None):
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(15)
    s.connect(sock)
    s.sendall(json.dumps({"id": "probe", "method": method, "params": params or {}}).encode() + b"\n")
    buf = b""
    while b"\n" not in buf:
        chunk = s.recv(65536)
        if not chunk:
            break
        buf += chunk
    s.close()
    return json.loads(buf.split(b"\n")[0])

p = 0
f = 0
def ok(m):
    global p; p += 1; print("  ok   " + m)
def bad(m):
    global f; f += 1; print("  FAIL " + m)

# 1. agent.list, with the fields a row needs.
r = rpc("agent.list")
if r.get("error"):
    bad("agent.list: " + str(r["error"].get("message")))
    raise SystemExit(1)
agents = (r.get("result") or {}).get("agents") or []
ok("agent.list answered (%d agents in panes)" % len(agents))

if agents:
    a = agents[0]
    need = [k for k in ("pane_id", "agent", "agent_status") if not a.get(k)]
    if need:
        bad("an entry is missing %s" % need)
    else:
        ok("an entry carries pane_id, agent and agent_status")
    # The title is `terminal_title`, not `title`: the live runtime names it
    # after the terminal's own title bar.
    if "terminal_title" in a:
        ok("the title field is terminal_title")
    else:
        bad("no terminal_title on an entry: rows would be named after their directory")

    # 2. agent.read takes target+source and nests the text under `read`.
    pane = a["pane_id"]
    r = rpc("agent.read", {"target": pane, "source": "recent"})
    if r.get("error"):
        bad("agent.read: " + str(r["error"].get("message")))
    else:
        rd = (r.get("result") or {}).get("read") or {}
        if "text" in rd:
            ok("agent.read nests text under read (%d bytes)" % len(rd.get("text") or ""))
        else:
            bad("agent.read answered without read.text")
        if "truncated" in rd:
            ok("agent.read says whether it truncated")

# 3. An unknown pane is refused, not silently empty.
r = rpc("agent.read", {"target": "w0:p999", "source": "recent"})
if r.get("error"):
    ok("an unknown pane is refused (%s)" % r["error"].get("code"))
else:
    bad("an unknown pane answered")

# 4. The write methods take the field names roost sends: `target` for the
#    agent-addressed ones, `pane_id` for the pane ones. A missing field is
#    refused with a message naming it, which is how this was found.
for method, params, want in [
    ("agent.prompt", {"target": "w0:p999"}, "text"),
    ("agent.send_keys", {"target": "w0:p999"}, "keys"),
]:
    r = rpc(method, params)
    msg = str((r.get("error") or {}).get("message", ""))
    if ("missing field `%s`" % want) in msg:
        ok("%s takes %s (and target)" % (method, want))
    elif r.get("error"):
        ok("%s answered: %s" % (method, msg[:60]))
    else:
        bad("%s accepted a request without %s" % (method, want))

print()
print("herdr-live: %d ok, %d failed" % (p, f))
raise SystemExit(0 if f == 0 else 1)
PY
rc=$?
printf '\nThe adapter against this socket is covered by:\n'
printf '  go test -tags live ./internal/adapter/herdrtui -v\n'
exit $rc
