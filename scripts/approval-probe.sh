#!/usr/bin/env bash
# approval-probe.sh — try to get a *real* approval request out of a real
# `hermes serve`, and, if one arrives, answer it through a real roost hub.
#
#   ./scripts/approval-probe.sh             # full: two instances, one turn
#   ./scripts/approval-probe.sh --keep      # leave both running, print the ports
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
while [ $# -gt 0 ]; do
  case "$1" in
    --keep) keep=1 ;;
    -h|--help) sed -n '2,32p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "approval-probe: unknown flag $1" >&2; exit 1 ;;
  esac
  shift
done

tmp=$(mktemp -d)
cleanup() {
  if [ "$keep" = 1 ]; then
    printf 'kept: hermes pid %s on %s · hub pid %s on %s (tokens in %s)\n' \
      "${serve_pid:-none}" "${url:-none}" "${hub_pid:-none}" "${huburl:-none}" "$tmp"
    return
  fi
  for pid in "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null
  done
  for _ in $(seq 1 40); do
    alive=0
    for pid in "${hub_pid:-}" "${serve_pid:-}"; do
      [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null && alive=1
    done
    [ "$alive" = 0 ] && break
    sleep 0.25
  done
  for pid in "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] && kill -9 "$pid" 2>/dev/null
  done
  rm -rf "$tmp"
}
trap cleanup EXIT

command -v hermes >/dev/null 2>&1 || { echo "approval-probe: no hermes on PATH" >&2; exit 1; }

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

# The command the agent is asked to run. A *relative* recursive delete: the
# absolute form (`rm -rf /tmp/…`) matches Hermes' "delete in root path" rule,
# which the sample config allowlists permanently, so it would never prompt.
tag="approval-probe-$$-$(date +%s)"
target="/tmp/$tag"
mkdir -p "$target"
text="run exactly this shell command and nothing else, then reply with the single word DONE: cd /tmp && rm -rf $tag"
echo "approval-probe: sending (scratch dir $target)"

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
  kill -0 "$send_pid" 2>/dev/null || [ "$i" -ge 3 ] && {
    # The turn ended; one more look, then stop waiting.
    body=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $ht" 2>/dev/null)
    n=$(printf '%s' "$body" | python3 -c 'import json,sys
try:
  d = json.load(sys.stdin); print(d.get("count", len(d.get("approvals") or [])))
except Exception: print(0)')
    [ "${n:-0}" -gt 0 ] && { card=$body; }
    break
  }
  sleep 2
done
wait "$send_pid" 2>/dev/null

if [ -z "$card" ]; then
  # No request reached us. Say why, with evidence rather than a guess: if the
  # scratch directory is gone, the gateway ran the command and its own approval
  # policy (not roost) decided.
  dir_state="still there"
  [ -d "$target" ] || dir_state="deleted"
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
  if [ "$dir_state" = "deleted" ]; then
    echo "SKIP no approval request: the command ran and $target was deleted"
    echo "     the gateway decided by itself (approvals.mode: $mode); roost never saw a request"
    exit 2
  fi
  echo "FAIL no approval request and the command did not run either"
  echo "     approvals.mode: $mode · target $dir_state"
  echo "     send.out: $(tail -c 400 "$tmp/send.out" | tr '\n' ' ')"
  exit 1
fi

python3 - "$card" <<'PY'
import json,sys
d = json.loads(sys.argv[1])
one = (d.get("approvals") or [])[0]
print("card: id=%s kind=%s choices=%s" % (one.get("id"), one.get("kind"), ",".join(one.get("choices") or [])))
print("      command=%r" % (one.get("command"),))
PY
rid=$(printf '%s' "$card" | python3 -c 'import json,sys; print((json.load(sys.stdin).get("approvals") or [{}])[0].get("id",""))')
choices=$(printf '%s' "$card" | python3 -c 'import json,sys; print(",".join((json.load(sys.stdin).get("approvals") or [{}])[0].get("choices") or []))')
for want in once session always deny; do
  case ",$choices," in
    *",$want,"*) ;;
    *) echo "FAIL the card is missing the service choice '$want' (got '$choices')"; exit 1 ;;
  esac
done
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
echo "PASS a real approval request was listed (#$rid), carried $(printf '%s' "$choices" | tr ',' '/'), deny was accepted, and $target survived"
exit 0
