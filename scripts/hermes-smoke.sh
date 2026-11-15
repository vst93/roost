#!/usr/bin/env bash
# hermes-smoke.sh — prove the Hermes adapter against a real, token-authenticated
# `hermes serve`, not against a fake.
#
#   ./scripts/hermes-smoke.sh               # everything, including real turns
#   ./scripts/hermes-smoke.sh --skip-turn   # read paths only (no model call)
#
# Why a *second* instance: the machine's own `hermes serve` on 9119 answers 401
# to everything because it was started for interactive login (M26-H12), so every
# "no real evidence" blind spot since M21 ended at that wall. A throwaway
# instance on a free port with HERMES_DASHBOARD_SESSION_TOKEN set is reachable
# with a Bearer token, which is exactly what roost needs.
#
# Nothing here touches the user's machine:
#   - the only env var set is for the child process (no config file is written);
#   - the instance is killed at the end (and the port is checked to be free);
#   - roostd is built into a temp dir, never installed.
# The one visible side effect is a real turn: it creates sessions in the same
# Hermes home the machine-level server uses. That is what roost does by design
# (send is a roost feature); --skip-turn avoids it entirely.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
skip_turn=0
keep=0
port=""
token=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-turn) skip_turn=1 ;;
    --keep) keep=1 ;;
    --port) shift; port=${1:-} ;;
    --token) shift; token=${1:-} ;;
    -h|--help) sed -n '2,20p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "hermes-smoke: unknown flag $1" >&2; exit 2 ;;
  esac
  shift
done

tmp=$(mktemp -d)
log="$tmp/serve.log"
pass=0
fail=0
skip=0

ok()   { pass=$((pass + 1)); printf '  ok   %s\n' "$*"; }
bad()  { fail=$((fail + 1)); printf '  FAIL %s\n' "$*"; }
skipf(){ skip=$((skip + 1)); printf '  skip %s\n' "$*"; }

cleanup() {
  if [ -n "${serve_pid:-}" ] && [ "$keep" = 0 ]; then
    kill "$serve_pid" 2>/dev/null
    for _ in $(seq 1 40); do
      kill -0 "$serve_pid" 2>/dev/null || break
      sleep 0.25
    done
    kill -9 "$serve_pid" 2>/dev/null
  fi
  if [ "$keep" = 1 ]; then
    printf 'kept: pid %s on %s (token in %s)\n' "${serve_pid:-none}" "${url:-}" "$log"
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

command -v hermes >/dev/null 2>&1 || { echo "hermes-smoke: no hermes on PATH" >&2; exit 1; }

# A free loopback port, so a running machine-level server is never touched.
port_in_use() { ss -lnt 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$1\$"; }
if [ -z "$port" ]; then
  for candidate in $(seq 9121 9160); do
    port_in_use "$candidate" || { port=$candidate; break; }
  done
fi
[ -n "$port" ] || { echo "hermes-smoke: no free port in 9121-9160" >&2; exit 1; }

if [ -z "$token" ]; then
  # Throwaway secret for a throwaway server; never the user's token.
  token=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)
fi
url="http://127.0.0.1:$port"

echo "hermes-smoke: building roostd and the replay probe into the temp dir"
if ! (cd "$repo" && go build -o "$tmp/roostd" ./cmd/roostd &&
                 go build -o "$tmp/events-since" ./scripts/events-since); then
  echo "hermes-smoke: go build failed" >&2
  exit 1
fi
roostd="$tmp/roostd"

echo "hermes-smoke: starting a throwaway hermes serve on $url"
HERMES_DASHBOARD_SESSION_TOKEN="$token" hermes serve --port "$port" --skip-build >"$log" 2>&1 &
serve_pid=$!

ready=0
for _ in $(seq 1 240); do
  if grep -q "HERMES_BACKEND_READY" "$log"; then ready=1; break; fi
  kill -0 "$serve_pid" 2>/dev/null || break
  sleep 0.25
done
if [ "$ready" != 1 ]; then
  bad "hermes serve never became ready in 60s (log: $(tail -c 200 "$log" | tr '\n' ' '))"
  echo "hermes-smoke: FAILED ($pass ok, $fail failed, $skip skipped)"
  exit 1
fi
ok "hermes serve ready on $url (pid $serve_pid)"

# r <args...> — run roostd with the instance's endpoint already attached.
r() { "$roostd" "$@" --hermes-url "$url" --hermes-token "$token"; }

# 1. connect: the same command a user runs first.
out=$(r connect 2>&1)
if printf '%s' "$out" | grep -q "auth:    true (token from --hermes-token)"; then
  ok "connect: $(printf '%s' "$out" | grep -E '^(version|sessions):' | tr '\n' ' ')"
else
  bad "connect did not report token auth: $(printf '%s' "$out" | tail -c 200 | tr '\n' ' ')"
fi

# 2. sessions: real rows from the service, no database read (D0 rule 5).
sessions=$(r sessions --limit 3 2>&1 | tail -c 4000)
first_id=$(printf '%s' "$sessions" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
if [ -n "$first_id" ]; then
  ok "sessions --limit 3: first id $first_id"
else
  bad "sessions returned no ids (a fresh Hermes home has none): $(printf '%s' "$sessions" | tail -c 200)"
fi

# 3. transcript: read the session the list just named.
if [ -n "$first_id" ]; then
  events=$(r transcript --id "$first_id" 2>&1 | tail -c 4000)
  n=$(printf '%s' "$events" | grep -o '"role"' | wc -l | tr -d ' ')
  if [ "${n:-0}" -gt 0 ]; then
    ok "transcript $first_id: $n event(s)"
  else
    bad "transcript $first_id returned no events: $(printf '%s' "$events" | tail -c 200)"
  fi
fi

# 4. search: the one read that has never had a real hit in any report (M40-C1).
q=${SMOKE_QUERY:-roost}
hits=$(r search --q "$q" --limit 3 2>&1 | tail -c 4000)
n=$(printf '%s' "$hits" | grep -o '"session_id"' | wc -l | tr -d ' ')
if [ "${n:-0}" -gt 0 ]; then
  src=$(printf '%s' "$hits" | grep -o '"source":"[^"]*"' | head -1 | cut -d'"' -f4)
  ok "search '$q': $n hit(s), first source ${src:-unset}"
else
  skipf "search '$q': no hits in this Hermes home (index is the user's own)"
fi

if [ "$skip_turn" = 1 ]; then
  skipf "turn + interrupt (--skip-turn)"
  echo "hermes-smoke: $pass ok, $fail failed, $skip skipped"
  [ "$fail" = 0 ] || exit 1
  exit 0
fi

# 5. a real turn: WS send, one reply, the whole way through.
turn=$(r send --new --source roost --text "reply with the single word OK" --timeout 120s 2>&1)
turn_id=$(printf '%s' "$turn" | grep -o 'session_id: [^ ]*' | head -1 | awk '{print $2}')
if [ -n "$turn_id" ] && printf '%s' "$turn" | grep -q "OK"; then
  ok "send --new: $turn_id replied OK"
else
  bad "send --new did not complete a turn: $(printf '%s' "$turn" | tail -c 300 | tr '\n' ' ')"
fi

# 6. interrupt: start a turn that parks in a shell command, stop it, and read
#    the tool result back — "ok":true alone is not proof the turn stopped.
# The tag in front of the prompt is what makes this turn findable: previous runs
# leave sibling rows with the same title behind, and "the working one" is not
# unique across a Hermes home that several rounds have poked.
turn_tag="smoke-$$-$(date +%s)"
r send --new --source roost \
  --text "$turn_tag run the shell command: sleep 30 ; then reply with the word DONE" \
  --timeout 150s >"$tmp/send.log" 2>&1 &
send_pid=$!

# The turn id: the CLI's own first line when it has landed, otherwise the one
# `working` row whose title carries this script's prompt. Two sources on
# purpose — a cold instance takes ~12s to answer the first WS dial, and a
# script that guesses "the newest row" can grab a sibling turn instead.
turn_id() {
  local from_log
  from_log=$(grep -o 'session_id: [^ ]*' "$tmp/send.log" 2>/dev/null | head -1 | awk '{print $2}')
  if [ -n "$from_log" ]; then printf '%s\n' "$from_log"; return; fi
  r sessions --limit 20 2>/dev/null | TAG="$turn_tag" python3 -c 'import json,os,sys
TAG=os.environ["TAG"]
t=sys.stdin.read()
i=t.find("[")
try:
    rows=json.loads(t[i:]) if i>=0 else []
except Exception:
    rows=[]
for row in rows:
    if row.get("status")=="working" and TAG in (row.get("title") or ""):
        print(row.get("id",""))
        break'
}

# Only a turn that really parked in a shell command can be shown to have been
# killed: "ok":true alone proves the gateway accepted the call, nothing more.
# Whether the model chooses to run the tool is its own decision, so an answer
# that never runs one is a skip, not a failure.
intr_id=""
tool_seen=0
for _ in $(seq 1 160); do
  intr_id=$(turn_id)
  [ -n "$intr_id" ] && break
  kill -0 "$send_pid" 2>/dev/null || break
  sleep 0.5
done
if [ -n "$intr_id" ]; then
  for _ in $(seq 1 80); do
    if r transcript --id "$intr_id" 2>/dev/null | grep -q '"tool_name":"terminal"'; then tool_seen=1; break; fi
    kill -0 "$send_pid" 2>/dev/null || break
    sleep 0.5
  done
fi

if [ -z "$intr_id" ]; then
  :
elif [ "$tool_seen" != 1 ]; then
  skipf "interrupt: the model answered $intr_id without running a command"
else
  iout=$(r interrupt --id "$intr_id" 2>&1)
  if printf '%s' "$iout" | grep -q '"ok":true'; then
    # Two independent signals, because they arrive at different times:
    #   - the tool result "[Command interrupted]" (exit 130) when the command
    #     was already running;
    #   - the row leaving `working` when the cancel landed before it started.
    # What must never happen is a turn that keeps running or answers DONE.
    proof=""
    for _ in $(seq 1 120); do
      tail_tx=$(r transcript --id "$intr_id" 2>/dev/null | tail -c 4000)
      if printf '%s' "$tail_tx" | grep -q '\[Command interrupted\]\|"exit_code":130'; then
        proof="the running command was killed"
        break
      fi
      if ! r sessions --limit 10 2>/dev/null | grep -q "\"id\":\"$intr_id\"[^}]*\"status\":\"working\""; then
        proof="the turn left working"
        break
      fi
      sleep 0.5
    done
    answered=$(r transcript --id "$intr_id" 2>/dev/null | grep -c '"type":"assistant_text","text":"[^"]*DONE')
    if [ -n "$proof" ] && [ "$answered" = 0 ]; then
      ok "interrupt $intr_id: $proof, and the turn never answered DONE"
    else
      bad "interrupt answered ok but the turn kept going (proof='${proof:-none}', DONE lines=$answered)"
    fi
  else
    bad "interrupt refused: $(printf '%s' "$iout" | tail -c 200 | tr '\n' ' ')"
  fi
fi
wait "$send_pid" 2>/dev/null

# 7. replay: `session.events.since` across a real drop (M44-H16). The adapter's
#    reconnect branch (internal/agent/hermes onConnectHandshake) had unit-test
#    evidence only, because a one-shot CLI cannot drop its own socket mid-turn.
#    The probe keeps two sockets in one process: it submits a turn that runs
#    `sleep 10; echo <marker>` — the marker is produced *while disconnected* —
#    then asks for the events it missed and checks the marker came back.
#    Exit 3 means the service truthfully refused the gap (`truncated`), which is
#    the branch that makes the adapter fall back to a resume; that is a skip.
if [ "$skip_turn" = 1 ]; then
  skipf "replay: needs a real turn (--skip-turn)"
else
  rep_out=$("$tmp/events-since" --url "$url" --token "$token" --gap 12s --timeout 150s 2>&1)
  rep_rc=$?
  case "$rep_rc" in
    0)
      ok "replay: $(printf '%s' "$rep_out" | grep -m1 'session.events.since →' | sed 's/^ok   //')"
      ok "replay: the marker produced during the outage came back — $(printf '%s' "$rep_out" | grep -m1 '^events-since: PASS' | sed 's/^events-since: PASS //')"
      ;;
    3)
      skipf "replay: $(printf '%s' "$rep_out" | grep -m1 '^TRUNCATED' | cut -c11-)"
      ;;
    4)
      skipf "replay: $(printf '%s' "$rep_out" | grep -m1 '^PREMISE' | cut -c9-)"
      ;;
    *)
      bad "replay: $(printf '%s' "$rep_out" | tail -2 | tr '\n' ' ')"
      ;;
  esac
fi

echo "hermes-smoke: $pass ok, $fail failed, $skip skipped"
[ "$fail" = 0 ] || exit 1
