#!/usr/bin/env bash
# web-hermes.sh — drive the built Web bundle in a real browser against a real,
# password-gated `hermes serve`, with the hub logging in by account + password.
#
#   ./scripts/web-hermes.sh              # build the bundle if missing, then run
#   ./scripts/web-hermes.sh --build      # rebuild the web bundle first
#   ./scripts/web-hermes.sh --keep       # leave the instance and the bundle alone
#   ./scripts/web-hermes.sh --skip-browser # only stand the gated instance up
#   ./scripts/web-hermes.sh --two-agents # one hub: local codex + the gated hermes
#   ./scripts/web-hermes.sh --skip-turn  # skip the one real model turn
#   ./scripts/web-hermes.sh --approval-scan  # make a real approval card and deny it
#                                            # in the browser (implies --skip-turn)
#   ./scripts/web-hermes.sh --approval-allow # same card, answered with `once`: the
#                                            # command must really run
#   ./scripts/web-hermes.sh --clarify-scan   # make a real clarify card and answer it
#                                            # in the browser (skips honestly when the
#                                            # model does not ask)
#
# Why: `M51-H23`/`M52-H24`/`M55-H27` proved the four-step PKCE login from unit
# tests and from the CLI, and `M53-H25`/`M54-H26` drove the panel in a browser —
# but never both at once. Every UI report since M53 carries the same blind spot:
# "no real Hermes + real browser". This is that run: one throwaway gated server
# (gate configured by env only, D0 rule 1), the hub holding the account
# credential, and the browser reading sessions + a transcript through it.
#
# The gate is the per-process env of `hermes serve`:
#
#   HERMES_DASHBOARD_BASIC_AUTH_USERNAME / _PASSWORD / _SECRET / _TTL_SECONDS
#
# so a dedicated server can be started with a throwaway password without writing
# any config file and without touching a running dashboard. `--isolated` keeps
# the host multiplexer from refusing the second server.
#
# Ground truth for the login is the server's own audit log
# ($HOME/.hermes/logs/dashboard-auth.log, read here, never written): the four
# steps roost claims to walk, plus `ws_ticket_minted` — the feed must upgrade
# with a ticket, not with the access token in a query string.
#
# M63-H33 adds the write direction: the browser types one turn into the composer
# and sends it, so the *write* path (POST /api/v1/sessions -> the hub -> the gated
# service's feed) is proven in a real browser too, not only from the CLI. That
# one call is a real model turn; --skip-turn drops it.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
build=0
keep=0
skip_browser=0
two_agents=0
turn=1
approval=0
allow=0
clarify=0
port=""
web_port="${WEB_PORT:-8589}"
hub_port="${HUB_PORT:-8590}"

while [ $# -gt 0 ]; do
  case "$1" in
    --build) build=1 ;;
    --keep) keep=1 ;;
    --skip-browser) skip_browser=1 ;;
    --two-agents) two_agents=1 ;;
    --skip-turn) turn=0 ;;
    # A real approval card (M64-H34): one long, unscannable command the service
    # refuses to decide alone, answered by pressing deny in the browser. It is a
    # turn too, so the plain marker turn is skipped to keep one model call.
    --approval-scan) approval=1; turn=0 ;;
    # The other half (M65-H35): the same card answered with the choice that lets
    # the command run. "A refuse is respected" says nothing about whether the
    # card releases anything, and the released path has never been in a browser.
    --approval-allow) allow=1; approval=1; turn=0 ;;
    # The third card (M69-B12): a clarify cannot be forced by a command, so the
    # prompt asks the model to use the tool and a run where it does not ask is a
    # skip, not a pass. Still a real turn, so the marker turn is skipped.
    --clarify-scan) clarify=1; turn=0 ;;
    --port) shift; port=${1:-} ;;
    --web-port) shift; web_port=${1:-} ;;
    --hub-port) shift; hub_port=${1:-} ;;
    -h|--help) sed -n '2,30p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "web-hermes: unknown flag $1" >&2; exit 2 ;;
  esac
  shift
done

tmp=$(mktemp -d)
log="$tmp/serve.log"
smoke_log="$tmp/smoke.log"
pass=0
fail=0
skip=0

ok()  { pass=$((pass + 1)); printf '  ok   %s\n' "$*"; }
bad() { fail=$((fail + 1)); printf '  FAIL %s\n' "$*"; }
skipf(){ skip=$((skip + 1)); printf '  skip %s\n' "$*"; }

cleanup() {
  if [ "$keep" = 0 ]; then
    if [ -n "${serve_pid:-}" ]; then
      kill "$serve_pid" 2>/dev/null
      for _ in $(seq 1 40); do
        kill -0 "$serve_pid" 2>/dev/null || break
        sleep 0.25
      done
      kill -9 "$serve_pid" 2>/dev/null
    fi
    rm -rf "$tmp"
  else
    printf 'kept: server pid %s on %s, logs in %s\n' "${serve_pid:-none}" "${url:-}" "$tmp"
  fi
}
trap cleanup EXIT

command -v hermes >/dev/null 2>&1 || { echo "web-hermes: no hermes on PATH" >&2; exit 1; }
command -v node >/dev/null 2>&1 || { echo "web-hermes: no node on PATH" >&2; exit 1; }

port_in_use() { ss -lnt 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$1\$"; }
if [ -z "$port" ]; then
  for candidate in $(seq 9161 9200); do
    port_in_use "$candidate" || { port=$candidate; break; }
  done
fi
[ -n "$port" ] || { echo "web-hermes: no free port in 9161-9200" >&2; exit 1; }
for p in "$web_port" "$hub_port"; do
  port_in_use "$p" && { echo "web-hermes: port $p is busy (use --web-port/--hub-port)" >&2; exit 1; }
done
url="http://127.0.0.1:$port"

# Throwaway credentials for a throwaway gate; never the user's.
user="browser$$"
password=$(head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
secret=$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 43)

web_dir="$repo/dist/web"
if [ "$build" = 1 ] || [ ! -f "$web_dir/index.html" ]; then
  echo "web-hermes: building the web bundle (this is the thing the browser loads)"
  if ! (cd "$repo" && ./scripts/dist.sh web >"$tmp/dist.log" 2>&1); then
    bad "web build: $(tail -c 300 "$tmp/dist.log" | tr '\n' ' ')"
    echo "web-hermes: FAILED ($pass ok, $fail failed)"
    exit 1
  fi
  ok "web bundle built at dist/web"
else
  echo "web-hermes: reusing dist/web (--build to rebuild it)"
fi

echo "web-hermes: starting a password-gated hermes serve on $url (user $user)"
serve_args=(--port "$port" --isolated --skip-build)
env_args=(
  "HERMES_DASHBOARD_BASIC_AUTH_USERNAME=$user"
  "HERMES_DASHBOARD_BASIC_AUTH_PASSWORD=$password"
  "HERMES_DASHBOARD_BASIC_AUTH_SECRET=$secret"
  "HERMES_DASHBOARD_BASIC_AUTH_TTL_SECONDS=300"
)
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
    bad "hermes serve never became ready (log: $(tail -c 300 "$log" | tr '\n' ' '))"
  fi
  echo "web-hermes: FAILED ($pass ok, $fail failed)"
  exit 1
fi
ok "hermes serve ready on $url (pid $serve_pid)"

# Audit lines for this run only: the log is shared with the user's own instance
# and with earlier runs, so only what was appended after this server came up is
# evidence about this run.
audit_log="$HOME/.hermes/logs/dashboard-auth.log"
audit_offset=0
[ -f "$audit_log" ] && audit_offset=$(wc -l < "$audit_log" | tr -d ' ')
new_lines() { [ -f "$audit_log" ] && tail -n "+$((audit_offset + 1))" "$audit_log" 2>/dev/null; }
# `native_authorize_start` is written before anyone has authenticated, so it has
# no user_id; the loopback address is this run's server.
flow_count() { new_lines | grep -F "\"event\":\"$1\"" | grep -c '"ip":"127.0.0.1"' | tr -d ' '; }
user_count() { new_lines | grep -F "\"user_id\":\"$user\"" | grep -c "\"event\":\"$1\"" | tr -d ' '; }

# 1. The gate is really engaged and really is the password provider.
code=$(curl -sS -o "$tmp/status.json" -w '%{http_code}' "$url/api/status")
providers=$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(",".join(d.get("auth_providers") or []))' "$tmp/status.json" 2>/dev/null)
unauth=$(curl -sS -o /dev/null -w '%{http_code}' "$url/api/sessions")
if [ "$code" = 200 ] && printf '%s' "$providers" | grep -q basic && [ "$unauth" = 401 ]; then
  ok "gate: /api/status names basic ($providers), /api/sessions answers 401 without a credential"
else
  bad "gate: status=$code providers='${providers}' unauth_sessions=$unauth"
fi

if [ "$skip_browser" = 1 ]; then
  echo "web-hermes: browser skipped (--skip-browser)"
else
  # 2. The browser run. The account credential is passed in the environment so
  #    it stays out of `ps`; the hub logs in once and shares that one session
  #    between REST and the feed.
  echo "web-hermes: driving the built bundle in headless Chromium"
  # --two-agents puts a local codex adapter and the gated Hermes on one hub. The
  # two disagree about "expand" (codex cuts tool bodies at 4000 runes, Hermes
  # never does), which is the only way a browser can see that the client asks
  # the *agent* and not the window (M60-B9 §6.2). codex is first, so it is the
  # primary and the bare paths stay the local adapter's.
  smoke_agents=hermes
  [ "$two_agents" = 1 ] && smoke_agents=codex,hermes
  # One real turn, and a word no model would emit by accident: the browser must
  # show it twice (the question it typed, and the answer the service produced).
  marker="ROOSTWEB$(date +%H%M%S)"
  [ "$turn" = 1 ] || marker=""
  approval_flag=""
  [ "$approval" = 1 ] && approval_flag=--approval-scan
  [ "$allow" = 1 ] && approval_flag=--approval-allow
  [ "$clarify" = 1 ] && approval_flag=--clarify-scan
  if env -u ROOST_HERMES_URL -u ROOST_HERMES_TOKEN \
        ROOST_HERMES_AUTH=password \
        ROOST_HERMES_USERNAME="$user" \
        ROOST_HERMES_PASSWORD="$password" \
        NODE_PATH=/usr/lib/node_modules \
        node "$repo/scripts/web-smoke.mjs" \
          --agents "$smoke_agents" \
          --hermes-url "$url" \
          --turn-marker "$marker" \
          ${approval_flag:+"$approval_flag"} \
          --web-dir "$web_dir" \
          --port "$web_port" \
          --hub-port "$hub_port" >"$smoke_log" 2>&1; then
    ok "browser smoke passed against the gated instance ($(grep -c '^ok  ' "$smoke_log") ok)"
  else
    bad "browser smoke against the gated instance: $(grep -m3 '^FAIL' "$smoke_log" | tr '\n' ' ')"
    # The first FAIL is the headline; the tail is why (which requests were made).
    sed -n '1,200p' "$smoke_log" | tail -n 20 | sed 's/^/     | /'
  fi
  # The lines this run is responsible for: the account mode, and the fact that
  # nothing was refused after the login.
  # The write direction (M63-H33): one turn typed into the composer, sent, and
  # answered — in the browser, through the hub, against the gated instance.
  if [ "$turn" = 1 ]; then
    answered=$(grep -c '^ok   the answer came back and landed in the transcript' "$smoke_log")
    created=$(grep -c '^ok   the browser created the session over POST /api/v1/sessions' "$smoke_log")
    if [ "$answered" -ge 1 ] && [ "$created" -ge 1 ] && ! grep -q '^FAIL' "$smoke_log"; then
      ok "a turn typed in the browser was sent and answered by the gated instance ($marker)"
    else
      bad "the browser's turn: $(grep -m3 '^FAIL' "$smoke_log" | tr '\n' ' ')"
    fi
  fi
  # The card half (M64-H34): a request the service would not decide by itself
  # reached the browser, this browser answered it, and the turn resumed.
  if [ "$approval" = 1 ]; then
    choice=deny
    [ "$allow" = 1 ] && choice=once
    reached=$(grep -c '^ok   a real approval request reached the panel' "$smoke_log")
    denied=$(grep -c "^ok   pressing $choice posted that choice to that request id" "$smoke_log")
    resumed=$(grep -c "^ok   the \\(allowed\\|denied\\) turn resumed and finished" "$smoke_log")
    if [ "$allow" = 1 ]; then
      ran=$(grep -c '^ok   the released command really ran' "$smoke_log")
      same=$(grep -c '^ok   the marker on disk is the marker on screen' "$smoke_log")
    else
      ran=$(grep -c '^ok   the refused command never ran' "$smoke_log")
      same=1
    fi
    printf '     card reached: %s · %s posted: %s · turn resumed: %s · execution witness: %s\n' \
      "$reached" "$choice" "$denied" "$resumed" "$ran"
    if [ "$reached" -ge 1 ] && [ "$denied" -ge 1 ] && [ "$resumed" -ge 1 ] \
       && [ "$ran" -ge 1 ] && [ "$same" -ge 1 ] && ! grep -q '^FAIL' "$smoke_log"; then
      if [ "$allow" = 1 ]; then
        ok "a real approval card was answered with once in the browser and the command ran"
      else
        ok "a real approval card was answered with deny in the browser and the command never ran"
      fi
    else
      bad "the browser's approval card: $(grep -m3 '^FAIL' "$smoke_log" | tr '\n' ' ')"
    fi
  fi
  if [ "$clarify" = 1 ]; then
    reached=$(grep -c 'a real clarify request reached the panel' "$smoke_log")
    answered=$(grep -c 'pressing Answer posted the answers to that request id' "$smoke_log")
    qids=$(grep -c "the answer map is keyed by the service's own question ids" "$smoke_log")
    tag=$(grep -c 'the tag typed into the card reached the turn' "$smoke_log")
    gone=$(grep -c 'the answered clarify left the panel' "$smoke_log")
    multi=$(grep -c 'the multi-select answer is the JSON list of the labels on screen' "$smoke_log")
    parts=$(grep -c 'both picked labels came back in the turn' "$smoke_log")
    multi_skip=$(grep -c 'the model sent no multi_select question this run' "$smoke_log")
    if [ "$reached" -eq 0 ] && grep -q 'the model did not ask a question this run' "$smoke_log"; then
      skipf "the clarify card: the model did not ask a question this run (the agent decides; rerun to retry)"
    else
      printf '     card reached: %s · answers posted: %s · qids: %s · tag back: %s · card gone: %s\n' \
        "$reached" "$answered" "$qids" "$tag" "$gone"
      if [ "$reached" -ge 1 ] && [ "$answered" -ge 1 ] && [ "$qids" -ge 1 ] \
         && [ "$tag" -ge 1 ] && [ "$gone" -ge 1 ] && ! grep -q '^FAIL' "$smoke_log"; then
        ok "a real clarify card was answered in the browser and the answers reached the turn"
      else
        bad "the browser's clarify card: $(grep -m3 '^FAIL' "$smoke_log" | tr '\n' ' ')"
      fi
      # M70-B13: the multi-select question (M54-H26) needs the service to have
      # been asked for one; the flag is the model's own choice.
      if [ "$multi" -ge 1 ] && [ "$parts" -ge 1 ]; then
        ok "the multi-select question was answered with the labels on screen as a JSON list"
      elif [ "$multi_skip" -ge 1 ]; then
        skipf "the multi-select question: the model did not set multi_select this run"
      else
        bad "the multi-select question: $(grep -m2 'multi-select answer is the JSON list' "$smoke_log" | tr '\n' ' ')"
      fi
    fi
  fi
  if grep -qE '^ok +the hub adopted the account \+ password mode' "$smoke_log"; then
    ok "the hub's banner reports the account mode the login used"
  else
    bad "the hub never reported the account mode: $(grep -m2 '^FAIL' "$smoke_log" | tr '\n' ' ')"
  fi
  # The per-agent half (M60-B9): one window, two adapters that disagree about
  # whether their read cuts tool text. Only the cutting one offers the switch,
  # and pressing it there asks that agent's expand read.
  if [ "$two_agents" = 1 ]; then
    no_switch=$(grep -c 'the switch is not offered on hermes' "$smoke_log")
    back_switch=$(grep -c 'the switch is back on codex' "$smoke_log")
    asked_expand=$(grep -c "asked that agent's expand read" "$smoke_log")
    printf '     switch on hermes: %s · back on codex: %s · expand read: %s\n' \
      "$no_switch" "$back_switch" "$asked_expand"
    if [ "$no_switch" -ge 1 ] && [ "$back_switch" -ge 1 ] && [ "$asked_expand" -ge 1 ] \
       && ! grep -q '^FAIL' "$smoke_log"; then
      ok "the switch followed the agent, not the window (codex has it, hermes does not)"
    else
      bad "the per-agent switch: $(grep -m3 '^FAIL' "$smoke_log" | tr '\n' ' ')"
    fi
  fi
fi

# 3. The service's own ledger says the login happened — the four steps and the
#    ticket the feed upgraded with. The browser cannot fake these.
steps_ok=1
for event in native_authorize_start login_success native_token_success ws_ticket_minted; do
  n=$(flow_count "$event")
  [ "$n" -ge 1 ] || steps_ok=0
  printf '     %-24s %s\n' "$event" "$n"
done
if [ "$steps_ok" = 1 ]; then
  ok "the server's ledger shows authorize → login → token → ws ticket for this run"
else
  bad "the server's ledger is missing a step (see the counts above)"
fi
if [ "$(user_count login_success)" -ge 1 ]; then
  ok "the login is attributed to this run's throwaway account"
else
  bad "no login_success carries this run's user id"
fi

if [ "$keep" = 1 ]; then
  printf '\n--- smoke output (kept) ---\n'; tail -n 25 "$smoke_log" 2>/dev/null
else
  if [ "$fail" = 0 ]; then
    printf '\n--- smoke tail ---\n'; tail -n 12 "$smoke_log" 2>/dev/null
  fi
fi

echo "web-hermes: $pass ok, $fail failed, $skip skipped"
[ "$fail" = 0 ] && echo "WEB_HERMES=PASS" || echo "WEB_HERMES=FAIL"
[ "$fail" = 0 ] || exit 1
