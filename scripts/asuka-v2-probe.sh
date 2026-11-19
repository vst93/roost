#!/usr/bin/env bash
# asuka-v2-probe.sh — rebuild and re-run the Asuka v0.2 R1 probe (docs/ASUKA-V2.md §3).
#
# Why this exists: the v0.2 probe lived in /tmp and could not be re-checked by
# anyone else. This script keeps the probe source in probes/asuka-v2-r1/ and does
# the whole loop with real processes: a real `roostd serve` in front of a real
# `hermes serve`, a real GTK window under Xvfb, a real screenshot + OCR.
#
# It never touches go.mod, app/ or the v0.1.x asuka CLI in ~/go/bin.
#
#   scripts/asuka-v2-probe.sh up       # hub + build + window
#   scripts/asuka-v2-probe.sh shot     # screenshot + OCR of the window
#   scripts/asuka-v2-probe.sh pick TEXT # click the session row whose title has TEXT
#   scripts/asuka-v2-probe.sh test     # asuka test in the throwaway copy
#   scripts/asuka-v2-probe.sh down     # kill everything this script started
#
# Env:
#   ASUKA_BIN   the v0.2.x CLI (default /tmp/asuka-v0210/asuka)
#   WORK        scratch dir (default /tmp/roost-asuka-v2-probe)
#   DISPLAY     X display (default :97; started here if nothing answers)
#   HUB_PORT    the hub's port (default 7798)
#   HERMES_URL  upstream hermes (default http://127.0.0.1:9119)
#   OCR_LANG    tesseract languages (default eng+chi_sim; titles are often Chinese)
#   ROOST_PROBE_OPEN  session id to open on launch (a reproducible transcript shot)
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ASUKA_BIN="${ASUKA_BIN:-/tmp/asuka-v0210/asuka}"
WORK="${WORK:-/tmp/roost-asuka-v2-probe}"
DISPLAY="${DISPLAY:-:97}"
HUB_PORT="${HUB_PORT:-7798}"
HERMES_URL="${HERMES_URL:-http://127.0.0.1:9119}"
HUB_TOKEN="probe-token"
# chi_sim matters: the hub's session titles are often Chinese, and eng-only OCR
# reads them as noise (then `pick` cannot find the row it was told to click).
OCR_LANG="${OCR_LANG:-eng+chi_sim}"
APP_DIR="$WORK/app"
SHOT_DIR="$REPO/docs/probes/asuka-v2-r1"
HUB_LOG="$WORK/hub.log"
APP_LOG="$WORK/app.log"
XVFB_PID="$WORK/xvfb.pid"
HUB_PID="$WORK/hub.pid"
APP_PID="$WORK/app.pid"

say() { printf '%s\n' "$*"; }
die() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

need_cli() {
  [[ -x "$ASUKA_BIN" ]] || die "no asuka CLI at $ASUKA_BIN (ASUKA_BIN=… or see docs/ASUKA-V2.md §6)"
  local mod
  mod="$(go version -m "$ASUKA_BIN" 2>/dev/null | awk '$1=="mod"{print $3; exit}')"
  [[ "$mod" == v0.2.* ]] || die "$ASUKA_BIN is $mod, not v0.2.x — this probe is v0.2 only"
}

# A throwaway copy: building in place would litter the repo with dist/ and let a
# stray `asuka` write .generated/ next to the source we commit.
sync_app() {
  rm -rf "$APP_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r1" "$APP_DIR"
}

ensure_display() {
  if DISPLAY="$DISPLAY" xdotool getdisplaygeometry >/dev/null 2>&1; then
    say "display: $DISPLAY (already running)"
    return
  fi
  setsid Xvfb "$DISPLAY" -screen 0 1440x1000x24 >"$WORK/xvfb.log" 2>&1 &
  echo $! >"$XVFB_PID"
  for _ in $(seq 1 40); do
    DISPLAY="$DISPLAY" xdotool getdisplaygeometry >/dev/null 2>&1 && { say "display: $DISPLAY (started)"; return; }
    sleep 0.25
  done
  die "Xvfb $DISPLAY never came up (see $WORK/xvfb.log)"
}

ensure_hub() {
  if curl -s -m 2 -o /dev/null -H "Authorization: Bearer $HUB_TOKEN" \
      "http://127.0.0.1:$HUB_PORT/api/v1/agents"; then
    say "hub: http://127.0.0.1:$HUB_PORT (already running)"
    return
  fi
  # The upstream token is read here and only ever lives in the hub's environment.
  local tok_file="${ROOST_HERMES_TOKEN_FILE:-$HOME/.hermes/secrets/dashboard-session-token}"
  [[ -r "$tok_file" ]] || die "cannot read $tok_file (the probe needs a local hermes serve)"
  ( cd "$REPO" && go build -o "$WORK/roostd" ./cmd/roostd ) || die "go build ./cmd/roostd failed"
  ROOST_HERMES_TOKEN="$(cat "$tok_file")" setsid "$WORK/roostd" serve \
    --agent hermes \
    --listen "127.0.0.1:$HUB_PORT" \
    --token "$HUB_TOKEN" \
    --hermes-url "$HERMES_URL" \
    >"$HUB_LOG" 2>&1 &
  echo $! >"$HUB_PID"
  for _ in $(seq 1 60); do
    if curl -s -m 2 -o /dev/null -H "Authorization: Bearer $HUB_TOKEN" \
        "http://127.0.0.1:$HUB_PORT/api/v1/agents"; then
      say "hub: http://127.0.0.1:$HUB_PORT (started, log $HUB_LOG)"
      grep -E '^(agent|hermes|service):' "$HUB_LOG" | sed 's/^/  /' || true
      return
    fi
    sleep 0.5
  done
  tail -5 "$HUB_LOG" >&2 || true
  die "hub never answered on :$HUB_PORT"
}

cmd_up() {
  need_cli
  mkdir -p "$WORK" "$SHOT_DIR"
  ensure_display
  ensure_hub
  sync_app

  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)"
  ( cd "$APP_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/build.log" 2>&1 \
    || { tail -20 "$WORK/build.log" >&2; die "asuka build failed"; }

  local bin="$APP_DIR/dist/linux-amd64/roost-asuka-v2-r1/bin/roost-asuka-v2-r1"
  [[ -x "$bin" ]] || die "no binary at $bin (see $WORK/build.log)"

  # ROOST_PROBE_OPEN lets a run open one session straight away: the sidebar's
  # titles are often Chinese and OCR reads them as noise, so "click the row"
  # is not a reproducible way to reach a specific transcript.
  DISPLAY="$DISPLAY" ROOST_HUB_URL="http://127.0.0.1:$HUB_PORT" ROOST_HUB_TOKEN="$HUB_TOKEN" \
    ROOST_PROBE_OPEN="${ROOST_PROBE_OPEN:-}" \
    setsid "$bin" >"$APP_LOG" 2>&1 &
  echo $! >"$APP_PID"
  for _ in $(seq 1 60); do
    win_id >/dev/null 2>&1 && { say "window: $(win_id) (log $APP_LOG)"; return; }
    sleep 0.5
  done
  tail -5 "$APP_LOG" >&2 || true
  die "the window never appeared on $DISPLAY"
}

win_id() {
  local id
  id="$(DISPLAY="$DISPLAY" xdotool search --name 'roost · Asuka v0.2 R1 probe' 2>/dev/null | head -1)"
  [[ -n "$id" ]] || return 1
  printf '%s' "$id"
}

cmd_shot() {
  local id name="${1:-window}"
  id="$(win_id)" || die "no window; run 'up' first"
  local png="$SHOT_DIR/$name.png"
  mkdir -p "$SHOT_DIR"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  say "shot: $png ($(identify -format '%wx%h' "$png"))"
  say "--- OCR ---"
  tesseract "$png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d' | head -40
}

# Click a session row by its title, located in the window rather than assumed:
# rows are as tall as their title needs (a wrapped title makes its row taller),
# so a fixed pitch clicks the wrong session. OCR gives the row's own box.
cmd_pick() {
  local want="${1:-}" id png ts
  [[ -n "$want" ]] || die "pick needs a title substring: pick 'PROBE_OK reply'"
  id="$(win_id)" || die "no window; run 'up' first"
  mkdir -p "$SHOT_DIR"
  png="$WORK/pick-locate.png"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  ts="$WORK/pick-locate.tsv"
  tesseract "$png" stdout -l "$OCR_LANG" tsv >"$ts" 2>/dev/null || true
  # Rows are as tall as their titles need, so locate the row instead of assuming
  # a pitch (scripts/asuka-v2-probe/locate_row.py reads the OCR boxes).
  local box
  box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$want")" || true
  [[ -n "$box" ]] || { die "cannot find \"$want\" in the sidebar; OCR read: $(awk -F'\t' 'NR>1 && $12!="" && $7<340 {print $12}' "$ts" | head -12 | tr '\n' ' ')"; }
  local x y w h
  read -r x y w h <<<"$box"
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" $((x + w / 2)) $((y + h / 2)) click 1
  sleep 2
  cmd_shot "picked-$(printf '%s' "$want" | tr ' /' '__')"
}

cmd_test() {
  need_cli
  sync_app
  ( cd "$APP_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -20
}

cmd_down() {
  local killed=0
  for f in "$APP_PID" "$HUB_PID" "$XVFB_PID"; do
    [[ -r "$f" ]] || continue
    local pid; pid="$(cat "$f")"
    if kill -0 "$pid" 2>/dev/null; then kill "$pid" 2>/dev/null && killed=$((killed + 1)); fi
    rm -f "$f"
  done
  pkill -f 'dist/linux-amd64/roost-asuka-v2-r1/bin/roost-asuka-v2-r1' 2>/dev/null || true
  pkill -f "$WORK/roostd serve" 2>/dev/null || true
  say "down: stopped $killed process group(s)"
}

case "${1:-}" in
  up) cmd_up ;;
  shot) shift; cmd_shot "${1:-window}" ;;
  pick) shift; cmd_pick "${1:-}" ;;
  test) cmd_test ;;
  down) cmd_down ;;
  *) sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
