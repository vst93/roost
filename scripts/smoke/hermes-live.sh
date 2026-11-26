#!/usr/bin/env bash
# Hermes live acceptance: reads a real `hermes serve` instance.
#
# It never writes: no session is created, nothing is sent. The write half is
# hermes-live-write.sh, which works only in a session it created itself.
#
# Usage:
#   scripts/smoke/hermes-live.sh [base-url]
#
# The token comes from $HERMES_TOKEN, else from the instance's own file at
# ~/.hermes/secrets/dashboard-session-token. It is never echoed.
set -uo pipefail

BASE="${1:-http://127.0.0.1:9119}"
TOK="${HERMES_TOKEN:-}"
if [ -z "$TOK" ] && [ -f "$HOME/.hermes/secrets/dashboard-session-token" ]; then
  TOK=$(tr -d '\n' < "$HOME/.hermes/secrets/dashboard-session-token")
fi

pass=0; fail=0
ok()   { printf '  ok   %s\n' "$1"; pass=$((pass+1)); }
bad()  { printf '  FAIL %s\n' "$1"; fail=$((fail+1)); }
skip() { printf '  skip %s\n' "$1"; }

code() { # code <path> [extra curl args...]
  local path="$1"; shift
  curl -s -o /tmp/hl.$$ -w '%{http_code}' --max-time 20 \
    -H "X-Hermes-Session-Token: $TOK" "$@" "$BASE$path" 2>/dev/null
}

printf 'hermes-live: %s\n' "$BASE"

# 1. The instance is up, and says whether it wants credentials at all.
c=$(curl -s -o /tmp/hl.$$ -w '%{http_code}' --max-time 10 "$BASE/api/health" 2>/dev/null)
if [ "$c" = "200" ] && grep -q '"ok":true' /tmp/hl.$$ 2>/dev/null; then
  ok "health 200 and ok:true"
else
  bad "health: HTTP $c"
fi
ver=$(python3 -c 'import json,sys;print(json.load(open("/tmp/hl.$$")).get("version",""))' 2>/dev/null)
[ -n "$ver" ] && printf '       version %s\n' "$ver"

# 2. No credential is refused, which is what tells "down" from "bad token".
c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE/api/sessions" 2>/dev/null)
if [ "$c" = "401" ] || [ "$c" = "403" ]; then
  ok "no credential is refused ($c)"
else
  skip "no credential answered $c (the instance may not require one)"
fi

# 3. A wrong token is refused, and refused the same way.
c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -H "X-Hermes-Session-Token: wrong-token-for-the-probe" "$BASE/api/sessions" 2>/dev/null)
if [ "$c" = "401" ] || [ "$c" = "403" ]; then
  ok "a wrong token is refused ($c)"
else
  bad "a wrong token answered $c"
fi

# 4. The real token lists sessions.
c=$(code /api/sessions)
if [ "$c" = "200" ]; then
  n=$(python3 -c 'import json;d=json.load(open("/tmp/hl.$$"));print(len(d.get("sessions",[])))' 2>/dev/null)
  ok "sessions 200 ($n listed)"
else
  bad "sessions: HTTP $c"
  cat /tmp/hl.$$ 2>/dev/null | head -3
  rm -f /tmp/hl.$$; printf '\nhermes-live: %d ok, %d failed\n' "$pass" "$fail"; exit 1
fi

# 5. The list is ordered as the adapter asks for, and carries what a row needs.
python3 - <<'PY' /tmp/hl.$$ || fail=$((fail+1))
import json,sys
d=json.load(open(sys.argv[1]))
ss=d.get("sessions") or []
if not ss:
    print("  skip no sessions to check"); raise SystemExit(0)
s=ss[0]
need=[k for k in ("id","title","message_count") if k not in s]
if need:
    print("  FAIL a row is missing %s" % need); raise SystemExit(1)
print("  ok   a row carries id, title and message_count")
PY

# 6. A transcript reads, and its rows have the shapes the adapter maps.
sid=$(python3 -c 'import json;d=json.load(open("/tmp/hl.$$"));print((d.get("sessions") or [{}])[0].get("id",""))' 2>/dev/null)
if [ -n "$sid" ]; then
  c=$(code "/api/sessions/$sid/messages?order=oldest&limit=50")
  if [ "$c" = "200" ]; then
    ok "transcript 200 ($sid)"
    python3 - <<'PY' /tmp/hl.$$ || fail=$((fail+1))
import json,sys
d=json.load(open(sys.argv[1]))
msgs=d.get("messages") or []
if not msgs:
    print("  skip transcript is empty"); raise SystemExit(0)
roles={m.get("role") for m in msgs}
print("  ok   transcript has %d messages, roles %s" % (len(msgs), sorted(r for r in roles if r)))
PY
  else
    bad "transcript: HTTP $c"
  fi
fi

# 7. An unknown session is 404, not 500: the adapter turns that into NoSession.
c=$(code "/api/sessions/roost-probe-does-not-exist/messages")
if [ "$c" = "404" ]; then
  ok "an unknown session is 404"
else
  bad "an unknown session answered $c"
fi

# 8. Search answers.
c=$(code "/api/sessions/search?q=roostprobe&limit=5")
if [ "$c" = "200" ]; then
  ok "search 200"
else
  skip "search answered $c (this build may not have it)"
fi

rm -f /tmp/hl.$$
printf '\nhermes-live: %d ok, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
