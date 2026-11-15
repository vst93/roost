#!/usr/bin/env bash
# hermes-password.sh — prove the account + password mode (native PKCE) against a
# real, password-gated `hermes serve`, not against a fake.
#
#   ./scripts/hermes-password.sh                # login, REST, WS turn, refresh, re-login
#   ./scripts/hermes-password.sh --skip-turn    # read paths + refresh + re-login, no model call
#   ./scripts/hermes-password.sh --home DIR     # reuse a prepared HERMES_HOME
#
# Why this exists: `M51-H23` shipped `AuthMode=password` (authorize →
# password-login → native/token → refresh) with httptest evidence only. The
# written-down reason was that a real password-gated instance could not be
# stood up here: a fresh HERMES_HOME wants a full Python dependency sync
# ("Installing Python dependencies"), and the machine's own instance on 9119 is
# gated for a login whose password roost must not guess. The gate is in fact
# configurable per process, by env alone:
#
#   HERMES_DASHBOARD_BASIC_AUTH_USERNAME / _PASSWORD / _SECRET / _TTL_SECONDS
#
# so a dedicated server can be started with a throwaway password without writing
# any config file (D0 rule 1) and without touching the running instance. That is
# what this script does; the same `--isolated` flag `hermes-smoke.sh` needs keeps
# the multiplexer from refusing a second server on the same host.
#
# Ground truth is the server's own audit log (`$HERMES_HOME/logs/dashboard-auth.log`,
# one JSON object per line, token-like fields stripped before writing). It is read
# here, never written: it names the four steps roost claims to walk
# (`native_authorize_start` → `login_success` → `native_code_issued` →
# `native_token_success`), the ticket the WS upgrade used (`ws_ticket_minted`) and
# whether a long-lived channel refreshed instead of logging in again
# (`refresh_success` with no second `login_success`), and — when the secret is
# rotated under the channel — a refused refresh (`refresh_failure`) followed by
# one fresh `login_success` (M55-H27).
#
# It also counts refused logins (`login_failure`): a wrong password used to be
# retried per request (twice per read, because of the 401 retry), which spent the
# service's 10-logins-per-minute-per-address budget — the one the user's own
# dashboard login shares. Step 9 asserts one refusal for one read (M56-H28).
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
skip_turn=0
keep=0
port=""
home=""
ttl="${PASSWORD_TTL:-90}"

while [ $# -gt 0 ]; do
  case "$1" in
    --skip-turn) skip_turn=1 ;;
    --keep) keep=1 ;;
    --port) shift; port=${1:-} ;;
    --home) shift; home=${1:-} ;;
    --ttl) shift; ttl=${1:-90} ;;
    -h|--help) sed -n '2,40p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "hermes-password: unknown flag $1" >&2; exit 2 ;;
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
  for pid in "${hub_pid:-}" "${serve_pid:-}"; do
    [ -n "$pid" ] || continue
    if [ "$keep" = 0 ]; then
      kill "$pid" 2>/dev/null
      for _ in $(seq 1 40); do
        kill -0 "$pid" 2>/dev/null || break
        sleep 0.25
      done
      kill -9 "$pid" 2>/dev/null
    fi
  done
  if [ "$keep" = 1 ]; then
    printf 'kept: server pid %s on %s, hub pid %s, logs in %s\n' \
      "${serve_pid:-none}" "${url:-}" "${hub_pid:-none}" "$tmp"
  else
    rm -rf "$tmp"
  fi
}
trap cleanup EXIT

command -v hermes >/dev/null 2>&1 || { echo "hermes-password: no hermes on PATH" >&2; exit 1; }

port_in_use() { ss -lnt 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$1\$"; }
if [ -z "$port" ]; then
  for candidate in $(seq 9161 9200); do
    port_in_use "$candidate" || { port=$candidate; break; }
  done
fi
[ -n "$port" ] || { echo "hermes-password: no free port in 9161-9200" >&2; exit 1; }
url="http://127.0.0.1:$port"

# Throwaway credentials for a throwaway gate; never the user's.
user="probe$$"
password=$(head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
secret=$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 43)

# The audit log lives under HERMES_HOME. Default: the machine's home, because a
# real turn needs the model configuration that lives there (and `--isolated`
# gives the dedicated server without touching the running dashboard). A fresh
# home works too but pays a full dependency sync on first start.
audit_home=${home:-$HOME/.hermes}

echo "hermes-password: building roostd into the temp dir"
if ! (cd "$repo" && go build -o "$tmp/roostd" ./cmd/roostd); then
  echo "hermes-password: go build failed" >&2
  exit 1
fi
roostd="$tmp/roostd"

echo "hermes-password: starting a password-gated hermes serve on $url (user $user)"
serve_args=(--port "$port" --isolated --skip-build)
env_args=(
  "HERMES_DASHBOARD_BASIC_AUTH_USERNAME=$user"
  "HERMES_DASHBOARD_BASIC_AUTH_PASSWORD=$password"
  "HERMES_DASHBOARD_BASIC_AUTH_SECRET=$secret"
  "HERMES_DASHBOARD_BASIC_AUTH_TTL_SECONDS=$ttl"
)
if [ -n "$home" ]; then env_args+=("HERMES_HOME=$home"); fi
env "${env_args[@]}" hermes serve "${serve_args[@]}" >"$log" 2>&1 &
serve_pid=$!

ready=0
for _ in $(seq 1 4000); do
  if grep -q "HERMES_BACKEND_READY" "$log"; then ready=1; break; fi
  kill -0 "$serve_pid" 2>/dev/null || break
  sleep 0.25
done
if [ "$ready" != 1 ]; then
  # Name the environment case as itself: another instance owning the host is not
  # something this script may fix by touching the user's process (D0 rule 1).
  if grep -q "is already served by" "$log" 2>/dev/null; then
    bad "hermes serve refused: another instance owns this host even with --isolated: $(grep -m1 -o 'already served by PID [0-9]*' "$log")"
  else
    bad "hermes serve never became ready in 1000s (log: $(tail -c 200 "$log" | tr '\n' ' '))"
  fi
  echo "hermes-password: FAILED ($pass ok, $fail failed, $skip skipped)"
  exit 1
fi
ok "hermes serve ready on $url (pid $serve_pid, ttl ${ttl}s)"

# Audit lines for this run only: the log is shared with the user's own instance
# and with earlier runs of this script, so only what was appended after this
# server came up is evidence about this script.
audit_log="$audit_home/logs/dashboard-auth.log"
audit_offset=0
[ -f "$audit_log" ] && audit_offset=$(wc -l < "$audit_log" | tr -d ' ')
new_lines() { [ -f "$audit_log" ] && tail -n "+$((audit_offset + 1))" "$audit_log" 2>/dev/null; }
audit() { new_lines | grep -F "\"user_id\":\"$user\""; }
audit_count() { audit | grep -c "\"event\":\"$1\"" | tr -d ' '; }
# A refused refresh is logged without a user_id (there is no session to name),
# so it is matched by its event and the loopback address instead — our server is
# the only thing on 127.0.0.1 in this run.
audit_event_count() { new_lines | grep -F "\"event\":\"$1\"" | grep -c '"ip":"127.0.0.1"' | tr -d ' '; }
# `native_authorize_start` is written before anyone has authenticated, so it
# carries a provider and no user_id — it still belongs to this run's flow.
audit_flow() {
  new_lines | grep -E "\"user_id\":\"$user\"|\"event\":\"native_authorize_start\",\"provider\":\"basic\""
}

# run <args...> — roostd against this instance, with the account credential.
run() {
  env ROOST_HERMES_AUTH=password \
      ROOST_HERMES_USERNAME="$user" \
      ROOST_HERMES_PASSWORD="$password" \
      "$roostd" "$@" --hermes-url "$url"
}

# 1. The gate is really engaged, and it really is the password provider: the
#    public status the settings page reads must name it, and a read must 401.
code=$(curl -sS -o "$tmp/status.json" -w '%{http_code}' "$url/api/status")
providers=$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(",".join(d.get("auth_providers") or []))' "$tmp/status.json" 2>/dev/null)
flows=$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(",".join(d.get("auth_flows") or []))' "$tmp/status.json" 2>/dev/null)
unauth=$(curl -sS -o /dev/null -w '%{http_code}' "$url/api/sessions")
if [ "$code" = 200 ] && printf '%s' "$providers" | grep -q basic && printf '%s' "$flows" | grep -q native_pkce && [ "$unauth" = 401 ]; then
  ok "gate: /api/status 200 (providers: $providers · flows: $flows), /api/sessions 401"
else
  bad "gate: status=$code providers='${providers}' flows='${flows}' unauth_sessions=$unauth"
fi

# 2. A wrong password must be refused with the sentence that says what to fix,
#    and the password itself must never be echoed back.
wrong_out=$(env ROOST_HERMES_AUTH=password ROOST_HERMES_USERNAME="$user" \
  ROOST_HERMES_PASSWORD="${password}-wrong" "$roostd" connect --hermes-url "$url" 2>&1)
wrong_exit=$?
if [ "$wrong_exit" != 0 ] &&
   printf '%s' "$wrong_out" | grep -q "refused that username and password" &&
   printf '%s' "$wrong_out" | grep -q "settings → Hermes → Account" &&
   ! printf '%s' "$wrong_out" | grep -q -- "${password}-wrong"; then
  ok "wrong password: exit $wrong_exit, hint names the setting, the password is not echoed"
else
  bad "wrong password: exit $wrong_exit, output $(printf '%s' "$wrong_out" | tail -c 300 | tr '\n' ' ')"
fi

# 3. The four steps, end to end: connect logs in once and reads with the access
#    token. `sent:` is a description of the mechanism, never the secret.
out=$(run connect 2>&1)
exit_code=$?
if [ "$exit_code" = 0 ] &&
   printf '%s' "$out" | grep -q "mode: password" &&
   printf '%s' "$out" | grep -q "account + password" &&
   printf '%s' "$out" | grep -qE "^sessions: [0-9]+"; then
  ok "connect: $(printf '%s' "$out" | grep -E '^(version|sent|sessions):' | tr '\n' ' ' | sed 's/  */ /g')"
else
  bad "connect (exit $exit_code) did not log in with the account: $(printf '%s' "$out" | tail -c 300 | tr '\n' ' ')"
fi

# 4. REST with the access token: rows, not an empty page.
sessions=$(run sessions --limit 3 2>&1)
first_id=$(printf '%s' "$sessions" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
if [ -n "$first_id" ]; then
  ok "sessions --limit 3: first id $first_id"
else
  bad "sessions returned no ids: $(printf '%s' "$sessions" | tail -c 200)"
fi

# 5. What the server saw. Four events in order == the flow roost implements;
#    a missing `native_token_success` would mean roost kept a cookie session and
#    never exchanged the code.
events=$(audit_flow | grep -o '"event":"[^"]*"' | cut -d'"' -f4 | tr '\n' ' ')
for want in native_authorize_start login_success native_code_issued native_token_success; do
  printf '%s' " $events " | grep -q " $want " || { bad "server audit is missing $want (saw: $events)"; events=""; break; }
done
if [ -n "$events" ]; then
  ok "server audit: $(printf '%s' "$events" | tr ' ' '\n' | grep -c . | tr -d ' ') event(s) for $user, four-step flow complete"
fi

if [ "$skip_turn" = 1 ]; then
  skipf "WS turn (--skip-turn)"
else
  # 6. The WS leg: the upgrade must carry a ticket minted from the access token
  #    (`ws_ticket_minted`), never the access token itself in the URL.
  turn=$(run send --new --source roost --cwd /tmp/roost-password --text "reply with the single word OK" --timeout 180s 2>&1)
  turn_id=$(printf '%s' "$turn" | grep -o 'session_id: [^ ]*' | head -1 | awk '{print $2}')
  if [ -n "$turn_id" ] && printf '%s' "$turn" | grep -q "OK"; then
    if [ "$(audit_count ws_ticket_minted)" -ge 1 ]; then
      ok "send --new: $turn_id replied OK over a WS ticket (audit: ws_ticket_minted)"
    else
      bad "send --new replied $turn_id but the server minted no WS ticket (did the upgrade carry ?token=?)"
    fi
  else
    bad "send --new did not complete a turn: $(printf '%s' "$turn" | tail -c 300 | tr '\n' ' ')"
  fi
fi

# 7. Refresh instead of a second login. The access token is short-lived by
#    design (`--ttl`), and a channel that outlives it must rotate the refresh
#    token — the wall M51-H23 left untested against a real server.
if [ "$ttl" -gt 30 ]; then
  hubport=""
  for candidate in $(seq 7951 7990); do
    port_in_use "$candidate" || { hubport=$candidate; break; }
  done
fi
if [ -z "${hubport:-}" ]; then
  skipf "refresh (needs a free hub port and ttl > 30)"
else
  htoken=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)
  env ROOST_HERMES_AUTH=password ROOST_HERMES_USERNAME="$user" ROOST_HERMES_PASSWORD="$password" \
    "$roostd" serve --agent hermes --hermes-url "$url" \
    --listen "127.0.0.1:$hubport" --token "$htoken" >"$tmp/hub.log" 2>&1 &
  hub_pid=$!
  huburl="http://127.0.0.1:$hubport"
  hub_up=0
  for _ in $(seq 1 160); do
    curl -fsS "$huburl/healthz" >/dev/null 2>&1 && { hub_up=1; break; }
    kill -0 "$hub_pid" 2>/dev/null || break
    sleep 0.25
  done
  # Login #1 for this channel happens at startup; the count is the baseline the
  # assertion below compares against, so a re-login shows up as a rise.
  logins_before=$(audit_count login_success)
  t0=$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $htoken" "$huburl/api/v1/sessions?limit=2")
  # Refresh fires `ttl - 60s` (the client's lead) after the token was minted.
  wait_s=$(( ttl - 60 + 12 ))
  [ "$wait_s" -lt 5 ] && wait_s=5
  sleep "$wait_s"
  t1=$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $htoken" "$huburl/api/v1/sessions?limit=2")
  logins_after=$(audit_count login_success)
  refreshes=$(audit_count refresh_success)
  if [ "$hub_up" = 1 ] && [ "$t0" = 200 ] && [ "$t1" = 200 ] &&
     [ "${refreshes:-0}" -ge 1 ] && [ "$logins_after" = "$logins_before" ]; then
    ok "refresh: read at t0 200, after ${wait_s}s still 200, server rotated the refresh token ($refreshes refresh_success, logins $logins_before → $logins_after)"
  else
    bad "refresh: hub_up=$hub_up t0=$t0 t1=$t1 refresh_success=${refreshes:-0} logins $logins_before → $logins_after (hub: $(tail -c 200 "$tmp/hub.log" | tr '\n' ' '))"
  fi
fi

# 8. Refresh refused → roost signs in again (M51-H23 §5.2 / M52-H24 §5.2).
#    The password provider HMAC-signs its tokens with a key derived from
#    dashboard.basic_auth.secret, so restarting the instance with a NEW secret
#    invalidates the access and refresh tokens the hub is holding — precisely
#    "the deployment rotated its secret". The next read must still succeed:
#    the 401 makes roost refresh, the refresh is refused with session_expired,
#    and the branch that had only unit tests signs in once more. `--skip-turn`
#    still runs this; it needs step 7's hub.
if [ -z "${huburl:-}" ] || [ "${hub_up:-0}" != 1 ]; then
  skipf "re-login after a refused refresh (needs the hub from step 7)"
else
  kill "$serve_pid" 2>/dev/null
  for _ in $(seq 1 80); do
    kill -0 "$serve_pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -9 "$serve_pid" 2>/dev/null
  for _ in $(seq 1 80); do
    port_in_use "$port" || break
    sleep 0.25
  done

  secret2=$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 43)
  env_args=(
    "HERMES_DASHBOARD_BASIC_AUTH_USERNAME=$user"
    "HERMES_DASHBOARD_BASIC_AUTH_PASSWORD=$password"
    "HERMES_DASHBOARD_BASIC_AUTH_SECRET=$secret2"
    "HERMES_DASHBOARD_BASIC_AUTH_TTL_SECONDS=$ttl"
  )
  if [ -n "$home" ]; then env_args+=("HERMES_HOME=$home"); fi
  : >"$log"
  env "${env_args[@]}" hermes serve --port "$port" --isolated --skip-build >"$log" 2>&1 &
  serve_pid=$!
  ready2=0
  for _ in $(seq 1 4000); do
    if grep -q "HERMES_BACKEND_READY" "$log"; then ready2=1; break; fi
    kill -0 "$serve_pid" 2>/dev/null || break
    sleep 0.25
  done
  if [ "$ready2" != 1 ]; then
    bad "restart with a new secret never became ready (log: $(tail -c 200 "$log" | tr '\n' ' '))"
  else
    logins_before2=$(audit_count login_success)
    fails_before=$(audit_event_count refresh_failure)
    t2=$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $htoken" \
      "$huburl/api/v1/sessions?limit=2")
    logins_after2=$(audit_count login_success)
    fails_after=$(audit_event_count refresh_failure)
    if [ "$t2" = 200 ] && [ "$logins_after2" -gt "$logins_before2" ] && [ "$fails_after" -gt "$fails_before" ]; then
      ok "re-login: a read is still $t2 after the secret rotated; the refused refresh (${fails_before}→${fails_after}) forced one new login (${logins_before2}→${logins_after2})"
    else
      bad "re-login: t2=$t2 logins $logins_before2 → $logins_after2 refresh_failure ${fails_before} → ${fails_after} (hub: $(tail -c 200 "$tmp/hub.log" | tr '\n' ' '))"
    fi
  fi
fi

# 9. A refused login is remembered, not repeated per request (M56-H28). One
#    `sessions` command is one GET plus its 401 retry; before the fix each of
#    those ran the whole four-step login, so one read with a wrong password
#    spent two of the service's ten sanctioned attempts. The server's own audit
#    log is the count: a refused login is a `login_failure` line (with the
#    address, because there is no session to name yet) either way.
if [ -z "${url:-}" ]; then
  skipf "one refusal per read (needs the running instance)"
else
  fails_before3=$(audit_event_count login_failure)
  burst_out=$(env ROOST_HERMES_AUTH=password ROOST_HERMES_USERNAME="$user" \
    ROOST_HERMES_PASSWORD="${password}-wrong" "$roostd" sessions --limit 1 --hermes-url "$url" 2>&1)
  burst_exit=$?
  fails_after3=$(audit_event_count login_failure)
  new_fails=$(( fails_after3 - fails_before3 ))
  if [ "$burst_exit" != 0 ] && [ "$new_fails" = 1 ] &&
     printf '%s' "$burst_out" | grep -q "refused that username and password"; then
    ok "refused login: one read cost one login_failure ($fails_before3 → $fails_after3), and the hint still names the account"
  else
    bad "refused login: exit=$burst_exit new login_failure=$new_fails (${fails_before3} → ${fails_after3}): $(printf '%s' "$burst_out" | tail -c 300 | tr '\n' ' ')"
  fi
fi

echo "hermes-password: $pass ok, $fail failed, $skip skipped"
[ "$fail" = 0 ] || exit 1
