#!/usr/bin/env bash
# asuka-r6c.sh — a throwaway `hermes serve`, then scripts/smoke/asuka-r6c.py
# against it in a real GTK window: Stop, pressed on the screen, ends the turn.
#
# The instance's `approvals.mode: ask` is not what this slice tests (R6a is);
# it is here so a command that *would* need approval never gets silently
# approved by a guardian while the probe is measuring a stop.
#
# Why this wrapper exists: the person's own `hermes dashboard` owns this host
# (Hermes serves one instance per host and refuses a second), and its profile is
# `approvals.mode: smart` — the guardian LLM may approve a command by itself, and
# a card that never appears would then be a fact about their config, not about
# roost. So the probe gets its own instance: a fresh HERMES_HOME under a temp
# dir, `approvals.mode: ask`, and the read-only bwrap sandbox
# (scripts/lib/hermes-smoke-runtime.py) so the instance cannot write outside it.
#
# Nothing under ~/.hermes is read or written; the temp root is removed on exit.
#
#   scripts/smoke/asuka-r6c.sh                 # build + run the whole slice
#   scripts/smoke/asuka-r6c.sh --keep          # leave the evidence directory
#   ROOST_R6C_OUTPUT=/tmp/x scripts/smoke/asuka-r6c.sh
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
keep=0
[ "${1:-}" = --keep ] && keep=1

python=${ROOST_HERMES_PYTHON:-/home/tar/.hermes/hermes-agent/venv/bin/python}
[ -x "$python" ] || { echo "asuka-r6c: no python at $python (set ROOST_HERMES_PYTHON)" >&2; exit 1; }

tmp=$(mktemp -d /tmp/roost-r6c-hermes-XXXXXX)
mkdir -p "$tmp/home" "$tmp/work"
# The throwaway instance needs *a model* as well as `approvals.mode: ask`: a
# fresh HERMES_HOME has no provider, and a turn that cannot reach one never
# reaches a tool call, so no approval would ever be asked (measured: 502
# "Hermes is not connected to any AI provider yet"). Only the `model:` block is
# copied out of the profile — read only, 0600 inside the temp root, removed with
# it. The approvals policy is the probe's, never the person's.
: >"$tmp/home/config.yaml"
chmod 600 "$tmp/home/config.yaml"
python3 - "$tmp/home/config.yaml" "${ROOST_R6C_PROFILE:-${HERMES_HOME:-$HOME/.hermes}/config.yaml}" <<'PY'
import re, sys
out, profile = sys.argv[1], sys.argv[2]
try:
    text = open(profile, encoding="utf-8").read()
except OSError:
    text = ""
block = ""
m = re.search(r"^model:\s*\n(?:[ \t].*\n|\s*\n)*", text, re.M)
if m:
    block = m.group(0).rstrip("\n") + "\n"
with open(out, "a", encoding="utf-8") as f:
    f.write(block)
    f.write("approvals:\n  mode: ask\n  timeout: 180\n")
PY
grep -q "^model:" "$tmp/home/config.yaml" || {
  echo "asuka-r6c: no model block in the profile; set ROOST_R6C_PROFILE to a config that has one" >&2
  exit 1
}
token=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)

port=""
for candidate in $(seq 9281 9320); do
  ss -lnt 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$candidate\$" || { port=$candidate; break; }
done
[ -n "$port" ] || { echo "asuka-r6c: no free port in 9281-9320" >&2; exit 1; }
url="http://127.0.0.1:$port"

cleanup() {
  # The evidence directory is the probe's own; on a tmpfs with a 7.7 GB budget,
  # six runs of frames and two Go builds fill it (measured: link failed with
  # "no space left on device"). Keep the JSON and the text, drop the pixels —
  # a --keep run keeps everything.
  if [ "$keep" != 1 ] && [ -n "${ROOST_R6C_OUTPUT:-}" ]; then
    find "$ROOST_R6C_OUTPUT" -maxdepth 1 -name '*.png' -delete 2>/dev/null
    rm -rf "$ROOST_R6C_OUTPUT/unpacked" "$ROOST_R6C_OUTPUT/cache" 2>/dev/null
  fi
  [ -n "${serve_pid:-}" ] && kill "$serve_pid" 2>/dev/null
  for _ in $(seq 1 40); do
    [ -n "${serve_pid:-}" ] && kill -0 "$serve_pid" 2>/dev/null || break
    sleep 0.25
  done
  [ -n "${serve_pid:-}" ] && kill -9 "$serve_pid" 2>/dev/null
  if [ "$keep" = 1 ]; then
    echo "asuka-r6c: kept $tmp (hermes home + work dir; probe evidence is in ROOST_R6C_OUTPUT)"
  else
    rm -rf "$tmp"
  fi
}
trap cleanup EXIT

echo "asuka-r6c: starting a throwaway hermes serve on $url (home $tmp/home, approvals.mode ask)"
HERMES_HOME="$tmp/home" TMPDIR="$tmp" HERMES_DISABLE_LAZY_INSTALLS=1 \
  HERMES_DASHBOARD_SESSION_TOKEN="$token" \
  python3 "$repo/scripts/lib/hermes-smoke-runtime.py" --serve "$tmp" "$port" "$python" \
  >"$tmp/serve.log" 2>&1 &
serve_pid=$!

ready=0
for _ in $(seq 1 480); do
  grep -q HERMES_BACKEND_READY "$tmp/serve.log" && { ready=1; break; }
  kill -0 "$serve_pid" 2>/dev/null || break
  sleep 0.25
done
if [ "$ready" != 1 ]; then
  echo "asuka-r6c: hermes serve never became ready: $(tail -c 400 "$tmp/serve.log" | tr '\n' ' ')" >&2
  exit 1
fi
echo "asuka-r6c: hermes ready (pid $serve_pid)"

# The probe's scratch targets live in the instance's own work directory: it is
# the only path the sandbox binds writable, and the session's cwd.
ROOST_HERMES_URL="$url" ROOST_HERMES_TOKEN="$token" ROOST_R6C_WORK="$tmp/work" \
  python3 "$repo/scripts/smoke/asuka-r6c.py"
