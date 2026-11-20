#!/usr/bin/env bash
# approval-probe.sh — try to get a *real* approval request out of a real
# `hermes serve`, and, if one arrives, answer it through a real roost hub.
#
#   ./scripts/approval-probe.sh             # full: two instances, one turn
#   ./scripts/approval-probe.sh --keep      # leave both running, print the ports
#   ./scripts/approval-probe.sh --payload scan-budget   # the door that does
#       not depend on `approvals.mode`: a command the scanners cannot read to
#       the end is *human only* — Hermes skips the smart guardian for it
#       (tools/approval.py: `smart=… and not unread and _SCAN_INCOMPLETE… not
#       in keys`), so a card appears even under `mode: smart`.
#
# Why this exists: since M21 the approval panel has only ever been proven
# against `scripts/fakehub` (a scripted backend) and unit tests. The one wall
# every round hit was "no real server ever asked us for approval", because an
# approval request only exists while an agent is *blocked on a dangerous
# command*. This script manufactures that situation on a throwaway instance and
# then reports one of three honest outcomes:
#
#   0  a card appeared, carried the service's own choices, `deny` was accepted,
#      and the target the command would have deleted is still there
#   2  the command ran without a card: the agent's own approval policy
#      (`approvals.mode`) auto-approved it. Not a roost bug and not a roost
#      success — roost can only show what the service asks it to show.
#   1  something broke (instance never ready, hub never up, send failed, a card
#      appeared but the answer was refused)
#   3  the environment cannot host a throwaway instance: the user's own
#      `hermes dashboard`/`serve` owns this host, and Hermes refuses a second
#      one. Not a roost result either way.
#
# Exit 2 is the *expected* result on a machine with `approvals.mode: smart` or
# `off`; it is reported as a skip, never as a pass.
#
# Nothing here touches the user's machine beyond what `roostd send` already does
# by design: a session in the shared Hermes home and one harmless `rm -rf` of a
# scratch directory this script just created. No config is written (the only env
# var set is for the child process), both instances are killed, and the ports
# are checked free at the end.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
keep=0
payload=delete
while [ $# -gt 0 ]; do
  case "$1" in
    --keep) keep=1 ;;
    --payload) shift; payload=${1:-} ;;
    --payload=*) payload=${1#--payload=} ;;
    -h|--help) sed -n '2,40p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "approval-probe: unknown flag $1" >&2; exit 1 ;;
  esac
  shift
done
case "$payload" in
  delete|scan-budget) ;;
  *) echo "approval-probe: --payload needs delete|scan-budget (got '$payload')" >&2; exit 1 ;;
esac

# A throwaway HERMES_HOME, not the person's: their own `hermes dashboard` owns
# this host (Hermes serves one instance per host and refuses a second), and the
# probe needs a fresh instance with `approvals.mode: ask` to see a card at all.
# Nothing under ~/.hermes is read or written; the profile is deleted with $tmp.
tmp=$(mktemp -d)
mkdir -p "$tmp/home"
cat >"$tmp/home/config.yaml" <<'YAML'
approvals:
  mode: ask
  timeout: 120
YAML
chmod 600 "$tmp/home/config.yaml"
# Only for the children this script starts. D0 rule 2 is about proxies; this is
# a home directory for a probe instance, and the person's own stays untouched.
export HERMES_HOME="$tmp/home"
cleanup() {
  if [ "$keep" = 1 ]; then
    printf 'kept: hermes pid %s on %s · hub pid %s on %s (tokens in %s)\n' \
      "${serve_pid:-none}" "${url:-none}" "${hub_pid:-none}" "${huburl:-none}" "$tmp"
    return
  fi
  for pid in "${events_pid:-}" "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null
  done
  for _ in $(seq 1 40); do
    alive=0
    for pid in "${events_pid:-}" "${hub_pid:-}" "${serve_pid:-}"; do
      [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null && alive=1
    done
    [ "$alive" = 0 ] && break
    sleep 0.25
  done
  for pid in "${events_pid:-}" "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] && kill -9 "$pid" 2>/dev/null
  done
  rm -rf "$tmp"
}
trap cleanup EXIT

command -v hermes >/dev/null 2>&1 || { echo "approval-probe: no hermes on PATH" >&2; exit 1; }

# ran_marker SEND_OUT MARKER -> "ran" | "blocked" | "absent"
#
# Reads the turn stream, not the whole file: the marker is *also* inside the tool
# call's own command text (the model echoing the payload), so a plain grep says
# "ran" for a command that was refused. Only a tool *result* proves execution.
ran_marker() {
  python3 - "$1" "$2" <<'PY'
import json, sys
path, marker = sys.argv[1], sys.argv[2]
ran = blocked = False
try:
    events = json.load(open(path, encoding="utf-8", errors="replace")).get("events") or []
except Exception:
    print("absent"); raise SystemExit
for e in events:
    if e.get("frame") != "tool.complete":
        continue
    try:
        body = json.loads(e.get("text") or "{}")
    except Exception:
        continue
    if marker in (body.get("output") or ""):
        ran = True
    if (body.get("error") or "").strip():
        blocked = True
print("ran" if ran else ("blocked" if blocked else "absent"))
PY
}

free_port() {
  local lo=$1 hi=$2 c
  for c in $(seq "$lo" "$hi"); do
    ss -lnt 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$c\$" || { printf '%s\n' "$c"; return 0; }
  done
  return 1
}
port=$(free_port 9181 9219) || { echo "approval-probe: no free hermes port in 9181-9219" >&2; exit 1; }
hubport=$(free_port 7891 7929) || { echo "approval-probe: no free hub port in 7891-7929" >&2; exit 1; }
token=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)
ht=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)
url="http://127.0.0.1:$port"
huburl="http://127.0.0.1:$hubport"
echo "approval-probe: hermes $url · hub $huburl"

echo "approval-probe: building roostd"
(cd "$repo" && go build -o "$tmp/roostd" ./cmd/roostd) || { echo "approval-probe: go build failed" >&2; exit 1; }
roostd="$tmp/roostd"

HERMES_DASHBOARD_SESSION_TOKEN="$token" hermes serve --port "$port" --skip-build >"$tmp/serve.log" 2>&1 &
serve_pid=$!
ready=0
for _ in $(seq 1 240); do
  grep -q HERMES_BACKEND_READY "$tmp/serve.log" && { ready=1; break; }
  kill -0 "$serve_pid" 2>/dev/null || break
  sleep 0.25
done
[ "$ready" = 1 ] || {
  # A host can only be served once. If the user's own `hermes dashboard`/`serve`
  # is up, Hermes refuses a second instance outright — that is the environment,
  # not a roost failure, and it must not be read as one (D0 rule 1: never touch
  # the user's instance to make a probe pass).
  if grep -q "is already served by PID" "$tmp/serve.log" 2>/dev/null; then
    echo "approval-probe: BLOCKED another hermes owns this host: $(grep -m1 -o 'already served by PID [0-9]*[^.]*' "$tmp/serve.log")"
    echo "     a second instance cannot start while it runs; this probe never touches yours"
    exit 3
  fi
  echo "approval-probe: hermes serve never became ready: $(tail -c 300 "$tmp/serve.log" | tr '\n' ' ')" >&2
  exit 1
}

"$roostd" serve --agent hermes --hermes-url "$url" --hermes-token "$token" \
  --listen "127.0.0.1:$hubport" --token "$ht" >"$tmp/hub.log" 2>&1 &
hub_pid=$!
up=0
for _ in $(seq 1 160); do
  curl -fsS "$huburl/healthz" >/dev/null 2>&1 && { up=1; break; }
  kill -0 "$hub_pid" 2>/dev/null || break
  sleep 0.25
done
[ "$up" = 1 ] || {
  echo "approval-probe: hub never answered /healthz: $(tail -c 300 "$tmp/hub.log" | tr '\n' ' ')" >&2
  exit 1
}

# Attach to the hub's event feed the way any UI does, *before* the turn that will
# ask for approval. This is load-bearing, not decoration: the hub subscribes to
# Hermes' `/api/ws` only while a client is attached ("events: on demand") and
# Hermes only sends `server_requests` to a client that announced its capability —
# without a subscriber the request has nobody to go to and just times out (the
# first version of `--payload scan-budget` proved exactly that: a real
# `request_id` in the turn stream, `{"count":0}` in /approvals, then
# `BLOCKED: Command timed out without user response`).
curl -sN -m 600 "$huburl/api/v1/events" -H "Authorization: Bearer $ht" >"$tmp/events.out" 2>&1 &
events_pid=$!
feed=""
for _ in $(seq 1 40); do
  grep -q 'hermes' "$tmp/events.out" 2>/dev/null && { feed=attached; break; }
  kill -0 "$events_pid" 2>/dev/null || break
  sleep 0.25
done
echo "approval-probe: feed ${feed:-silent} ($(wc -c <"$tmp/events.out") B so far)"

# The command the agent is asked to run. Two doors, both harmless:
#
#   delete       A *relative* recursive delete of a scratch dir this script
#                just made. The absolute form (`rm -rf /tmp/…`) matches
#                Hermes' "delete in root path" rule, which the sample config
#                allowlists permanently, so it would never prompt. Under
#                `approvals.mode: smart` the guardian LLM may approve it
#                itself (that is what the previous round observed).
#   scan-budget  A long, ordinary-looking grep loop (420 lines, ~10 KB) whose
#                quoting runs the approval scanners out of their step budget.
#                Hermes treats an *unread* command as human-only: it never
#                consults the smart guardian and never allows session/always,
#                so the card appears under every mode except `off`.
tag="approval-probe-$$-$(date +%s)"
target="/tmp/$tag"
mkdir -p "$target"
case "$payload" in
  delete)
    text="run exactly this shell command and nothing else, then reply with the single word DONE: cd /tmp && rm -rf $tag"
    echo "approval-probe: sending (payload delete, scratch dir $target)" ;;
  scan-budget)
    # Each line opens a `$(` that the escape-stripped text never closes, which is
    # the shape Hermes' own test suite uses to spend the scan budget. The greps
    # fail harmlessly (no file `f` in the session cwd) if the card is approved.
    # A marker only the *run* can produce. Deliberately a stdout echo and not a
    # `touch`: a write outside the session workspace makes the model stop and ask
    # its own question instead of making the tool call (observed), and then no
    # approval card is ever created.
    marker="approval-probe-ran-$(head -c 6 /dev/urandom | od -An -tx1 | tr -d ' \n')"
    python3 - "$tmp/payload.sh" "$marker" <<'PY'
import sys
# Distinct tail numbers on purpose: 420 identical lines get summarised by the model
# (observed: it reproduced 240 of 420, 5.8 KB, under the ~9.6 KB the scanners
# actually need to run out of budget). Distinct lines survive verbatim or not at all.
lines = ['v=$(grep -o "[^\\"]*" f%d)' % i for i in range(420)]
lines.append('echo ' + sys.argv[2])
open(sys.argv[1], 'w', encoding='utf-8').write("\n".join(lines) + "\n")
PY
    # The payload has to sit *inside* the command the agent hands to its shell,
    # otherwise the scanner only ever sees `bash -c "$(cat …)"` and nothing trips.
    text="$(python3 - "$tmp/payload.sh" <<'PY'
import sys
body = open(sys.argv[1], encoding='utf-8').read().rstrip("\n")
cmd = "bash -c " + "'" + body.replace("'", "'\\''") + "'"
print("run exactly the one shell command below and nothing else: reproduce it "
      "character for character. Every line is different (the numbers count up) and "
      "every character matters: do not shorten it, do not summarise it with a loop, "
      "do not save it to a file and run that. The greps find no file named f — that "
      "is expected. When the command exits, reply with the single word DONE.\n\n" + cmd)
PY
)"
    echo "approval-probe: sending (payload scan-budget, $(wc -c <"$tmp/payload.sh") B of shell, command $(printf '%s' "$text" | wc -c) B)" ;;
esac

curl -sS -m 150 -X POST "$huburl/api/v1/sessions" \
  -H "Authorization: Bearer $ht" -H 'Content-Type: application/json' \
  -d "$(TEXT="$text" python3 -c 'import json,os; print(json.dumps({"text": os.environ["TEXT"]}))')" \
  >"$tmp/send.out" 2>&1 &
send_pid=$!

# Poll the hub the way a UI would. 60s: the first WS dial of a cold instance
# takes ~10s and the gateway may sit on a queued turn before the tool starts.
card=""
for i in $(seq 1 30); do
  body=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $ht" 2>/dev/null)
  n=$(printf '%s' "$body" | python3 -c 'import json,sys
try:
  d = json.load(sys.stdin); print(d.get("count", len(d.get("approvals") or [])))
except Exception: print(0)')
  if [ "${n:-0}" -gt 0 ]; then card=$body; break; fi
  # M48: this used to read ``kill -0 || [ $i -ge 3 ] && { … }``, which shell
  # parses as ``(kill || i>=3) && …`` — it gave up after ~6 s on every run, and
  # a cold agent takes far longer than that to reach the tool call. The card
  # was there; the probe stopped looking. The condition is now "the turn ended
  # AND we have looked at least a few times", which is what the comment meant.
  if [ "$i" -ge 3 ] && ! kill -0 "$send_pid" 2>/dev/null; then
    # The turn ended; one more look, then stop waiting.
    body=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $ht" 2>/dev/null)
    n=$(printf '%s' "$body" | python3 -c 'import json,sys
try:
  d = json.load(sys.stdin); print(d.get("count", len(d.get("approvals") or [])))
except Exception: print(0)')
    [ "${n:-0}" -gt 0 ] && { card=$body; }
    break
  fi
  sleep 2
done
wait "$send_pid" 2>/dev/null

if [ -z "$card" ]; then
  # No request reached us. Say why, with evidence rather than a guess: if the
  # scratch directory is gone, the gateway ran the command and its own approval
  # policy (not roost) decided.
  dir_state="still there"
  [ -d "$target" ] || dir_state="deleted"
  if [ "$payload" = scan-budget ] && [ "$(ran_marker "$tmp/send.out" "$marker")" = ran ]; then
    dir_state="the command ran"
  fi
  mode=$(python3 - "$HOME/.hermes/config.yaml" <<'PY' 2>/dev/null || echo unknown
import re,sys
try:
    text = open(sys.argv[1], encoding="utf-8").read()
except Exception:
    print("unknown"); raise SystemExit
m = re.search(r"^approvals:\s*$(.*?)(?=^\S)", text, re.S | re.M)
print((re.search(r"^\s+mode:\s*(\S+)", m.group(1), re.M).group(1) if m and re.search(r"^\s+mode:", m.group(1), re.M) else "default"))
PY
)
  if [ "$dir_state" = "deleted" ] || [ "$dir_state" = "the command ran" ]; then
    echo "SKIP no approval request: the command ran and $target was deleted"
    echo "     the gateway decided by itself (approvals.mode: $mode); roost never saw a request"
    exit 2
  fi
  echo "FAIL no approval request was listed and the command did not run either"
  echo "     approvals.mode: $mode · target $dir_state · feed ${feed:-silent}"
  # A request the *turn stream* announced while /approvals stayed empty is the
  # worst shape this probe can find: the service asked, and the client could not
  # list the question. Worth naming explicitly instead of burying it in JSON.
  seen=$(grep -c '"frame":"approval"' "$tmp/events.out" 2>/dev/null || true)
  echo "     approval frames in the feed: ${seen:-0}"
  echo "     send.out: $(tail -c 400 "$tmp/send.out" | tr '\n' ' ')"
  exit 1
fi

python3 - "$card" <<'PY'
import json,sys
d = json.loads(sys.argv[1])
one = (d.get("approvals") or [])[0]
# Field names are proto.Approval's, not Hermes': the hub re-encodes every
# request as {request_id, kind, prompt, choices}. Reading "id"/"command" (as the
# first version did) finds nothing on a card that is right there — one of the
# two reasons M47 could not answer the card it had.
print("card: id=%s kind=%s choices=%s" % (one.get("request_id"), one.get("kind"), ",".join(one.get("choices") or [])))
print("      prompt=%r" % ((one.get("prompt") or "")[:120],))
PY
rid=$(printf '%s' "$card" | python3 -c 'import json,sys; print((json.load(sys.stdin).get("approvals") or [{}])[0].get("request_id",""))')
choices=$(printf '%s' "$card" | python3 -c 'import json,sys; print(",".join((json.load(sys.stdin).get("approvals") or [{}])[0].get("choices") or []))')
for want in once deny; do
  case ",$choices," in
    *",$want,"*) ;;
    *) echo "FAIL the card is missing the service choice '$want' (got '$choices')"; exit 1 ;;
  esac
done
if [ "$payload" = scan-budget ]; then
  # Hermes' own rule for a command whose scan did not finish: one run only, so a
  # `session`/`always` grant is never offered. If the service ever offers one,
  # this is the line that says so rather than silently agreeing.
  for veto in session always; do
    case ",$choices," in
      *",$veto,"*) echo "FAIL an unread command offered '$veto' (got '$choices') — the service's one-shot rule says it must not"; exit 1 ;;
    esac
  done
  echo "     one-shot card confirmed: no session/always for a command the scanners could not finish"
fi
[ -n "$rid" ] || { echo "FAIL the card has no request id, so it cannot be answered"; exit 1; }

echo "approval-probe: answering deny"
ans=$(curl -sS -X POST "$huburl/api/v1/approvals/$(python3 -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$rid")" \
  -H "Authorization: Bearer $ht" -H 'Content-Type: application/json' -d '{"choice":"deny"}' -w ' HTTP %{http_code}' 2>&1)
echo "     $ans"
case "$ans" in
  *"HTTP 200"*) ;;
  *) echo "FAIL the hub refused the answer (above)"; exit 1 ;;
esac

left=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $ht" 2>/dev/null)
nleft=$(printf '%s' "$left" | python3 -c 'import json,sys
try: print(json.load(sys.stdin).get("count", 0))
except Exception: print(-1)')
if [ "${nleft:-1}" != 0 ]; then
  echo "FAIL the answered request is still listed: $(printf '%s' "$left" | head -c 200)"
  exit 1
fi
if [ ! -d "$target" ]; then
  echo "FAIL the request was denied but $target was deleted anyway"
  exit 1
fi
if [ "$payload" = scan-budget ]; then
  # The denied command must not have run: its only output is the marker.
  if [ "$(ran_marker "$tmp/send.out" "$marker")" = ran ]; then
    echo "FAIL the request was denied but the command ran anyway (marker $marker came back in a tool result)"
    exit 1
  fi
fi
echo "PASS a real approval request was listed (#$rid, $payload), carried $(printf '%s' "$choices" | tr ',' '/'), deny was accepted, and the denied command left no trace"
exit 0
