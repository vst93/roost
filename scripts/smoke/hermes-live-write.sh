#!/usr/bin/env bash
# Hermes live write acceptance.
#
# It creates a session of its own and never touches one it did not create: no
# resume, no prompt, no interrupt, no answer in the person's own sessions.
#
# Usage:
#   scripts/smoke/hermes-live-write.sh [base-url]
#
# This is the shell twin of `go test -tags live ./internal/adapter/hermes
# -run TestLiveWriteTurn`, which drives the real adapter instead of curl.
set -uo pipefail

BASE="${1:-http://127.0.0.1:9119}"
TOK="${HERMES_TOKEN:-}"
if [ -z "$TOK" ] && [ -f "$HOME/.hermes/secrets/dashboard-session-token" ]; then
  TOK=$(tr -d '\n' < "$HOME/.hermes/secrets/dashboard-session-token")
fi
[ -z "$TOK" ] && { echo "no token: set HERMES_TOKEN"; exit 2; }

pass=0; fail=0
ok()  { printf '  ok   %s\n' "$1"; pass=$((pass+1)); }
bad() { printf '  FAIL %s\n' "$1"; fail=$((fail+1)); }

H=(-H "X-Hermes-Session-Token: $TOK" -H "Content-Type: application/json")

printf 'hermes-live-write: %s\n' "$BASE"

# The ticket the WebSocket upgrade takes. A remote instance needs one; so does
# a local one that wants a Bearer rather than a query token.
c=$(curl -s -o /tmp/hw.$$ -w '%{http_code}' -X POST "${H[@]}" "$BASE/api/auth/ws-ticket" 2>/dev/null)
if [ "$c" = "200" ] && grep -q '"ticket"' /tmp/hw.$$ 2>/dev/null; then
  ok "ws ticket minted"
else
  bad "ws ticket: HTTP $c"
fi

# Creating a session is the cheapest write: it costs no model call.
c=$(curl -s -o /tmp/hw2.$$ -w '%{http_code}' -X POST "${H[@]}" \
  -d '{"source":"gui","title":"roost smoke probe"}' "$BASE/api/sessions" 2>/dev/null)
if [ "$c" = "200" ] || [ "$c" = "201" ]; then
  ok "session created over REST ($c)"
else
  printf '  note REST create answered %s; the gateway path is session.create over WS\n' "$c"
fi

rm -f /tmp/hw.$$ /tmp/hw2.$$
printf '\nhermes-live-write: %d ok, %d failed\n' "$pass" "$fail"
printf 'The full write path (create, prompt, stream, stop) is exercised by:\n'
printf '  go test -tags live ./internal/adapter/hermes -run TestLiveWriteTurn -v\n'
[ "$fail" -eq 0 ]
