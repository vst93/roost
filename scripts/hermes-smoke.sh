#!/usr/bin/env bash
# hermes-smoke.sh — prove the Hermes adapter against a real, token-authenticated
# `hermes serve`, not against a fake.
#
#   ./scripts/hermes-smoke.sh               # everything, including real turns
#   ./scripts/hermes-smoke.sh --skip-turn   # empty-home reads (no model call)
#   ./scripts/hermes-smoke.sh --keep        # retain artifacts, stop all processes
#   ./scripts/hermes-smoke.sh --desktop-stop /absolute/roost --keep
#     Run the real X11 Stop slice against this isolated instance (needs model credentials).
#   ./scripts/hermes-smoke.sh --desktop-approve /absolute/roost --keep
#     Run the real X11 approval slice: the window is asked to approve a command and
#     the turn continues (needs model credentials and an approvals.mode that asks).
#   ./scripts/hermes-smoke.sh --runtime-python /absolute/venv/bin/python --skip-turn
#     Use an existing Hermes venv read-only; disable automatic dependency installs.
#
# Why a *second* instance: the machine's own `hermes serve` on 9119 answers 401
# to everything because it was started for interactive login (M26-H12), so every
# "no real evidence" blind spot since M21 ended at that wall. A throwaway
# instance on a free port with HERMES_DASHBOARD_SESSION_TOKEN set is reachable
# with a Bearer token, which is exactly what roost needs.
#
# Each run owns a fresh HERMES_HOME and working directory. No user history,
# config or credentials are discovered. Supply model credentials through the
# environment, or ROOST_SMOKE_CONFIG=/path/to/explicit-throwaway-config.yaml.
# That temporary profile is deleted even with --keep. The supervisor stops the entire probe process
# group on success, failure or signals, then removes the temporary home.
# Requires Linux + bwrap: Hermes sees a read-only filesystem except for the
# probe's temporary directory. An unavailable sandbox aborts the runtime launch.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
if [ "${1:-}" != --isolated-child ]; then
  exec python3 "$repo/scripts/lib/hermes-smoke-runtime.py" "${BASH_SOURCE[0]}" "$@"
fi
shift
tmp=$1
shift
skip_turn=0
port=""
token=""
runtime_python=""
desktop_stop=""
desktop_approve=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-turn) skip_turn=1 ;;
    --keep) : ;; # Artifact retention belongs to the supervisor.
    --port) shift; port=${1:-} ;;
    --token) shift; token=${1:-} ;;
    --desktop-stop) shift; desktop_stop=${1:-}
      if [[ "$desktop_stop" != /* ]] || [ ! -x "$desktop_stop" ]; then
        echo "hermes-smoke: --desktop-stop requires an absolute executable roost path" >&2
        exit 2
      fi ;;
    --desktop-approve) shift; desktop_approve=${1:-}
      if [[ "$desktop_approve" != /* ]] || [ ! -x "$desktop_approve" ]; then
        echo "hermes-smoke: --desktop-approve requires an absolute executable roost path" >&2
        exit 2
      fi ;;
    --runtime-python) shift; runtime_python=${1:-}
      if [[ "$runtime_python" != /* ]] || [ ! -f "$runtime_python" ] || [ ! -x "$runtime_python" ]; then
        echo "hermes-smoke: --runtime-python requires an absolute executable Python path" >&2
        exit 2
      fi ;;
    -h|--help) sed -n '2,24p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "hermes-smoke: unknown flag $1" >&2; exit 2 ;;
  esac
  shift
done

log="$tmp/serve.log"
pass=0
fail=0
skip=0

ok()   { pass=$((pass + 1)); printf '  ok   %s\n' "$*"; }
bad()  { fail=$((fail + 1)); printf '  FAIL %s\n' "$*"; }
skipf(){ skip=$((skip + 1)); printf '  skip %s\n' "$*"; }

cleanup() {
  for pid in "${clarify_send_pid:-}" "${events_pid:-}" "${send_pid:-}" "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null
  done
  # The supervisor also stops descendants and removes (or retains) artifacts.
  return 0
}
trap cleanup EXIT

if [ -z "$runtime_python" ]; then
  command -v hermes >/dev/null 2>&1 || { echo "hermes-smoke: no hermes on PATH" >&2; exit 1; }
fi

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
# --isolated, not just a different port: since the multiplexer landed, a host can
# only be served ONCE, so a second `hermes serve` on any port is refused outright
# while the user's own `hermes dashboard` (or `serve`) is up — observed here as
# "Refusing to start: this host is already served by PID 2262624 … You asked for
# --port 9121". That is the environment, not a roost failure, and the answer is
# not to stop the user's instance (D0 rule 1): `--isolated` asks for a dedicated
# server scoped to this throwaway instance, which is exactly what a probe wants.
HERMES_DASHBOARD_SESSION_TOKEN="$token" python3 "$repo/scripts/lib/hermes-smoke-runtime.py" \
  --serve "$tmp" "$port" "$runtime_python" >"$log" 2>&1 &
serve_pid=$!

ready=0
for _ in $(seq 1 240); do
  if grep -q "HERMES_BACKEND_READY" "$log"; then ready=1; break; fi
  kill -0 "$serve_pid" 2>/dev/null || break
  sleep 0.25
done
if [ "$ready" != 1 ]; then
  # Name the environment case as itself rather than as a failure: a host already
  # served by another instance is neither a roost result nor something this
  # script may fix by touching the user's process.
  if grep -q "is already served by" "$log" 2>/dev/null; then
    bad "hermes serve refused: another instance owns this host even with --isolated: $(grep -m1 -o 'already served by PID [0-9]*' "$log")"
  else
    bad "hermes serve never became ready in 60s (log: $(tail -c 200 "$log" | tr '\n' ' '))"
  fi
  echo "hermes-smoke: FAILED ($pass ok, $fail failed, $skip skipped)"
  exit 1
fi
ok "hermes serve ready on $url (pid $serve_pid)"

if [ -n "$desktop_approve" ]; then
  ROOST_HERMES_URL="$url" ROOST_HERMES_TOKEN="$token" python3 \
    "$repo/scripts/smoke/desktop-approve.py" --binary "$desktop_approve" \
    --roostd "$roostd" --root "$tmp"
  exit $?
fi

if [ -n "$desktop_stop" ]; then
  ROOST_HERMES_URL="$url" ROOST_HERMES_TOKEN="$token" python3 \
    "$repo/scripts/smoke/desktop-stop.py" --binary "$desktop_stop" \
    --roostd "$roostd" --root "$tmp"
  exit $?
fi

# r <args...> — run roostd with the instance's endpoint already attached.
r() { "$roostd" "$@" --hermes-url "$url" --hermes-token "$token"; }

# 1. connect: the same command a user runs first.
out=$(r connect 2>&1)
connect_rc=$?
if [ "$connect_rc" = 0 ] && printf '%s' "$out" | grep -q "auth:    true (token from --hermes-token)"; then
  ok "connect: $(printf '%s' "$out" | grep -E '^(version|sessions):' | tr '\n' ' ')"
else
  bad "connect did not report token auth: $(printf '%s' "$out" | tail -c 200 | tr '\n' ' ')"
fi

# Create our own real history before asserting list/read/search. No seeding of
# databases or dependence on sessions left by another run.
q="roost-smoke-$$-$(date +%s)"
if [ "$skip_turn" = 0 ]; then
  turn=$(r send --new --source roost --text "$q reply with the single word OK" --timeout 120s 2>&1)
  turn_rc=$?
  turn_id=$(printf '%s' "$turn" | grep -o 'session_id: [^ ]*' | head -1 | awk '{print $2}')
  if [ "$turn_rc" = 0 ] && [ -n "$turn_id" ] && printf '%s' "$turn" | grep -q "OK"; then
    ok "send --new: $turn_id replied OK"
  else
    bad "send --new did not complete a turn: $(printf '%s' "$turn" | tail -c 300 | tr '\n' ' ')"
    echo "hermes-smoke: $pass ok, $fail failed, $skip skipped"
    exit 1
  fi
fi

# 2. sessions: accept an empty JSON array only in the no-model mode. Errors or
# malformed JSON must not masquerade as a valid empty home.
sessions=$(r sessions --limit 3 2>"$tmp/sessions.err")
sessions_rc=$?
first_id=$(printf '%s' "$sessions" | python3 -c 'import json,sys
rows=json.load(sys.stdin)
assert isinstance(rows,list)
print(rows[0]["id"] if rows else "")' 2>/dev/null)
json_rc=$?
if [ "$sessions_rc" != 0 ] || [ "$json_rc" != 0 ]; then
  bad "sessions: CLI failure or invalid JSON (exit $sessions_rc/$json_rc)"
elif [ -n "$first_id" ]; then
  ok "sessions --limit 3: first id $first_id"
elif [ "$skip_turn" = 1 ]; then
  ok "sessions --limit 3: empty isolated home"
else
  bad "sessions: the completed turn is missing"
fi

# 3. transcript: read the session the list just named.
if [ -n "$first_id" ]; then
  events=$(r transcript --id "$first_id" 2>"$tmp/transcript.err")
  transcript_rc=$?
  n=$(printf '%s' "$events" | grep -o '"role"' | wc -l | tr -d ' ')
  if [ "$transcript_rc" = 0 ] && [ "${n:-0}" -gt 0 ]; then
    ok "transcript $first_id: $n event(s)"
  else
    bad "transcript $first_id returned no events: $(printf '%s' "$events" | tail -c 200)"
  fi
fi

# 4. search must find this run's real prompt; a fresh no-model run has no history.
hits=$(r search --q "$q" --limit 3 2>"$tmp/search.err")
search_rc=$?
n=$(printf '%s' "$hits" | grep -o '"session_id"' | wc -l | tr -d ' ')
if [ "$search_rc" != 0 ] || ! printf '%s' "$hits" | python3 -c 'import json,sys; assert isinstance(json.load(sys.stdin),list)' 2>/dev/null; then
  bad "search: CLI failure or invalid JSON"
elif [ "${n:-0}" -gt 0 ]; then
  src=$(printf '%s' "$hits" | grep -o '"source":"[^"]*"' | head -1 | cut -d'"' -f4)
  ok "search '$q': $n hit(s), first source ${src:-unset}"
elif [ "$skip_turn" = 1 ]; then
  skipf "transcript/search: no history in the isolated home (--skip-turn)"
else
  bad "search '$q': the completed turn was not found"
fi

if [ "$skip_turn" = 1 ]; then
  skipf "turn + interrupt (--skip-turn)"
  echo "hermes-smoke: $pass ok, $fail failed, $skip skipped"
  [ "$fail" = 0 ] || exit 1
  exit 0
fi

if [ "$fail" != 0 ]; then
  echo "hermes-smoke: $pass ok, $fail failed, $skip skipped"
  exit 1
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
  bad "interrupt: the turn never acquired a session id"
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

# 7. clarify through a real hub (M49-H21). Until this round the clarify half of
#    the protocol had unit-test evidence only, and the reason it stayed that way
#    is the same wall approval hit: a clarify request exists only while an agent
#    is *blocked waiting for a human*. A turn that asks one on demand is the
#    only way to manufacture it, and the agent decides whether to comply — an
#    answer that never asks is a skip, not a failure.
#
#    The bug this step exists for: Hermes mints a question's id as `qid`
#    (`tools/clarify_tool.py`, copied verbatim by `tui_gateway/server.py`), and
#    roost decoded `json:"id"`. Every real card therefore carried its words and
#    dropped its ids — visible, unanswerable. The assertion below is on the ids
#    reaching the hub's own /approvals, not on the tool result.
if [ "$skip_turn" = 1 ]; then
  skipf "clarify: needs a real turn (--skip-turn)"
else
  # A hub in front of the same instance: the CLI has no `approvals` verb, so the
  # only place a clarify card is visible is the hub (which is also what the UI
  # reads). Free port, killed by cleanup.
  hubport=""
  for candidate in $(seq 7921 7960); do
    port_in_use "$candidate" || { hubport=$candidate; break; }
  done
  if [ -z "$hubport" ]; then
    bad "clarify: no free hub port in 7921-7960"
  else
    huburl="http://127.0.0.1:$hubport"
    htoken=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)
    "$roostd" serve --agent hermes --hermes-url "$url" --hermes-token "$token" \
      --listen "127.0.0.1:$hubport" --token "$htoken" >"$tmp/hub.log" 2>&1 &
    hub_pid=$!
    hub_up=0
    for _ in $(seq 1 120); do
      curl -fsS "$huburl/healthz" >/dev/null 2>&1 && { hub_up=1; break; }
      kill -0 "$hub_pid" 2>/dev/null || break
      sleep 0.25
    done
    if [ "$hub_up" != 1 ]; then
      bad "clarify: hub never answered /healthz ($(tail -c 200 "$tmp/hub.log" | tr '\n' ' '))"
    else
      # The hub subscribes to Hermes' /api/ws only while a client is attached, and
      # Hermes sends server requests only to a client that announced
      # `server_requests` — without a subscriber the clarify has nobody to go to
      # and times out (exactly what M47-H19 measured for approval).
      curl -sN -m 240 "$huburl/api/v1/events" -H "Authorization: Bearer $htoken" \
        >"$tmp/events.out" 2>&1 &
      events_pid=$!
      for _ in $(seq 1 40); do
        grep -q 'hermes' "$tmp/events.out" 2>/dev/null && break
        sleep 0.25
      done

      curl -sS -m 200 -X POST "$huburl/api/v1/sessions" \
        -H "Authorization: Bearer $htoken" -H 'Content-Type: application/json' \
        -d '{"text":"Use the clarify tool exactly once with two independent questions in one call. Q1: which deployment target? choices: staging, production. Q2 (no choices, open ended): what release tag? After the answers, reply DONE."}' \
        >"$tmp/clarify-send.out" 2>&1 &
      clarify_send_pid=$!

      # Poll the way a UI would. 30 x 5s: a cold instance takes ~12s for the
      # first WS dial and the model then has to decide to call the tool.
      card=""
      for _ in $(seq 1 30); do
        body=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $htoken" 2>/dev/null)
        n=$(printf '%s' "$body" | python3 -c 'import json,sys
try: print(json.load(sys.stdin).get("count",0))
except Exception: print(0)')
        if [ "${n:-0}" -gt 0 ]; then card=$body; break; fi
        kill -0 "$clarify_send_pid" 2>/dev/null || { sleep 2; body=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $htoken" 2>/dev/null); n=$(printf '%s' "$body" | python3 -c 'import json,sys
try: print(json.load(sys.stdin).get("count",0))
except Exception: print(0)'); [ "${n:-0}" -gt 0 ] && card=$body; break; }
        sleep 5
      done

      if [ -z "$card" ]; then
        skipf "clarify: the model did not ask a question this run (the agent decides whether to use the tool)"
      else
        # The whole point: a card a client can *answer* carries ids. Parse the
        # ids out and answer by them — a card whose questions came back empty is
        # the exact regression this step guards.
        verdict=$(printf '%s' "$card" | python3 -c '
import json,sys
d = json.load(sys.stdin)
a = (d.get("approvals") or [{}])[0]
qs = a.get("questions") or []
ids = [q.get("id") for q in qs]
print(a.get("request_id",""), a.get("kind",""), len(qs), ",".join(x or "" for x in ids))
')
        rid=$(printf '%s' "$verdict" | awk '{print $1}')
        kind=$(printf '%s' "$verdict" | awk '{print $2}')
        nq=$(printf '%s' "$verdict" | awk '{print $3}')
        ids=$(printf '%s' "$verdict" | awk '{print $4}')
        if [ "$kind" != "clarify" ] || [ -z "$rid" ]; then
          bad "clarify: the card is not a clarify (kind=$kind id=$rid)"
        elif [ "${nq:-0}" -lt 1 ] || printf '%s' "$ids" | grep -q '^,*$'; then
          # This is the M49-H21 regression, named as itself: the words arrived and
          # the ids did not, so no client can answer.
          bad "clarify: the card carried $nq question(s) but no ids (ids='$ids') — a client can see it and cannot answer it"
        else
          ok "clarify card $rid: $nq question(s) with ids $ids"
          # Answer the first question by its own id, whatever the service named it.
          first_id=$(printf '%s' "$ids" | cut -d, -f1)
          ans=$(curl -sS -X POST "$huburl/api/v1/approvals/$rid" \
            -H "Authorization: Bearer $htoken" -H 'Content-Type: application/json' \
            -d "$(FIRST="$first_id" python3 -c 'import json,os; print(json.dumps({"answers":{os.environ["FIRST"]:"staging"}}))')" \
            -w ' HTTP %{http_code}' 2>&1)
          case "$ans" in
            *"HTTP 200"*) ok "clarify $rid: answered by id ($first_id)" ;;
            *) bad "clarify $rid: the hub refused the answer: $(printf '%s' "$ans" | tail -c 200)" ;;
          esac
          # And it must leave the pending list — an answer that is accepted but
          # never settles would keep the agent blocked.
          left=1
          for _ in $(seq 1 20); do
            nleft=$(curl -sS "$huburl/api/v1/approvals" -H "Authorization: Bearer $htoken" 2>/dev/null | python3 -c 'import json,sys
try: print(json.load(sys.stdin).get("count",0))
except Exception: print(1)')
            if [ "${nleft:-1}" = 0 ]; then left=0; break; fi
            sleep 0.5
          done
          [ "$left" = 0 ] && ok "clarify $rid: left the pending list" || bad "clarify $rid: still listed after the answer"
        fi
      fi
      kill "$events_pid" 2>/dev/null
      wait "$clarify_send_pid" 2>/dev/null
    fi
    kill "$hub_pid" 2>/dev/null
  fi
fi

# 8. replay: `session.events.since` across a real drop (M44-H16). The adapter's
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
