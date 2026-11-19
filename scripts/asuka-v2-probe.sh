#!/usr/bin/env bash
# asuka-v2-probe.sh — rebuild and re-run the Asuka v0.2 R1 probe (docs/ASUKA-V2.md §3).
#
# Why this exists: the v0.2 probe lived in /tmp and could not be re-checked by
# anyone else. This script keeps the probe source in probes/asuka-v2-r1/ (R1) and
# probes/asuka-v2-r2/ (R2), probes/asuka-v2-r3/ (R3), probes/asuka-v2-r4/ (R4) and does
# the whole loop with real processes: a real `roostd serve` in front of a real
# `hermes serve`, a real GTK window under Xvfb, a real screenshot + OCR.
#
# It never touches go.mod, app/ or the v0.1.x asuka CLI in ~/go/bin.
#
#   scripts/asuka-v2-probe.sh up       # hub + build + window
#   scripts/asuka-v2-probe.sh shot     # screenshot + OCR of the window
#   scripts/asuka-v2-probe.sh pick TEXT # click the session row whose title has TEXT
#   scripts/asuka-v2-probe.sh test     # asuka test in the throwaway copy
#   scripts/asuka-v2-probe.sh r2       # build the R2 probe (three themes + glass)
#   scripts/asuka-v2-probe.sh r2-shot  # three theme shots + per-layer colour steps
#   scripts/asuka-v2-probe.sh r2-test  # asuka test of the R2 probe
#   scripts/asuka-v2-probe.sh r3       # build the R3 probe (settings + i18n + store)
#   scripts/asuka-v2-probe.sh r3-shot  # four states + zh/white + restart, real clicks
#   scripts/asuka-v2-probe.sh r3-test  # asuka test of the R3 probe
#   scripts/asuka-v2-probe.sh r4       # build the R4 probe (composer + send + reply)
#   scripts/asuka-v2-probe.sh r4-shot  # real model: type, send, reply as a bubble
#   scripts/asuka-v2-probe.sh r4-test  # asuka test of the R4 probe
#   scripts/asuka-v2-probe.sh r5       # build the R5 probe (markdown + fold + search)
#   scripts/asuka-v2-probe.sh r5-shot  # real hub + real window: fold, Copy, search
#   scripts/asuka-v2-probe.sh r5-parity # same .md: v0.2 screen vs app/markdown.go
#   scripts/asuka-v2-probe.sh r5-test  # asuka test of the R5 probe
#   scripts/asuka-v2-probe.sh r7       # build the R7 probe for the web (needs Zig)
#   scripts/asuka-v2-probe.sh r7-shot  # real Chromium + real hub + real model, 5 shots
#   scripts/asuka-v2-probe.sh r7-test  # asuka test of the R7 probe
#   scripts/asuka-v2-probe.sh r7-android # real emulator: install, type, send, reply
#   scripts/asuka-v2-probe.sh r6       # R6: build (wide/desktop branch)
#   scripts/asuka-v2-probe.sh r6-test  # asuka test of the R6 probe
#   scripts/asuka-v2-probe.sh r6-android # install R6 on the emulator
#   scripts/asuka-v2-probe.sh r6-shot  # measure SafeArea / 48dp / gesture bar on it
#   scripts/asuka-v2-probe.sh r6-wide  # the wide branch is still two columns
#   scripts/asuka-v2-probe.sh r6-control # negative control: R7's source fails R6's criterion
#   scripts/asuka-v2-probe.sh r8         # build the R8 probe (the uitest assertions)
#   scripts/asuka-v2-probe.sh r8-test    # asuka test: 9 assertions moved from app/*_test.go
#   scripts/asuka-v2-probe.sh r8-coverage # what of app/ is portable, and what blocks the rest
#   scripts/asuka-v2-probe.sh r8-control # negative control: 8 breaks, 8 must go red
#   scripts/asuka-v2-probe.sh r8-shot    # real window: the list, the chip, the Settings door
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


# ---- R2: three themes + the three glass layers (docs/ASUKA-V2.md §3.2) ----

R2_DIR="$WORK/r2"
R2_SHOT_DIR="$REPO/docs/probes/asuka-v2-r2"
R2_BIN_NAME=roost-asuka-v2-r2

cmd_r2() {
  need_cli
  mkdir -p "$WORK" "$R2_SHOT_DIR"
  ensure_display
  sync_r2

  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)"
  ( cd "$R2_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r2-build.log" 2>&1 \
    || { tail -20 "$WORK/r2-build.log" >&2; die "asuka build failed"; }
  say "built: $R2_DIR/dist/linux-amd64/$R2_BIN_NAME/bin/$R2_BIN_NAME"
}

sync_r2() {
  rm -rf "$R2_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r2" "$R2_DIR"
}

r2_bin() { printf '%s' "$R2_DIR/dist/linux-amd64/$R2_BIN_NAME/bin/$R2_BIN_NAME"; }

# r2_window starts the app for one theme and waits for its window. ROOST_PROBE_FLAT=1
# is the negative control (the same layout with flat fills instead of gradients).
r2_window() {
  local theme="$1" flat="${2:-0}"
  stop_r2
  [[ -x "$(r2_bin)" ]] || die "no R2 binary; run 'r2' first"
  # No setsid here: setsid forks when the shell already put us in a process
  # group, so $! would be setsid's pid (which exits at once) and not the app's --
  # r2_win matches the window to the pid, and it would never match.
  DISPLAY="$DISPLAY" ROOST_PROBE_THEME="$theme" ROOST_PROBE_FLAT="$flat" \
    "$(r2_bin)" >"$WORK/r2-run-$theme.log" 2>&1 &
  echo $! >"$WORK/r2.pid"
  local i
  for i in $(seq 1 60); do
    r2_win >/dev/null 2>&1 && break
    sleep 0.5
  done
  r2_win >/dev/null 2>&1 || {
    tail -5 "$WORK/r2-run-$theme.log" >&2 || true
    die "the R2 window never appeared for theme $theme"
  }
  # The window exists before its first frame is drawn; a screenshot taken in that
  # gap is a blank one (measured: the whole body came out as the window's colour).
  sleep 2
}

# r2_win prints the window of the *process this script started*. Searching by
# title alone returns the previous run's window too -- its title is the same and
# X keeps it for a moment after the process is killed -- and a screenshot of a
# dying window is a half-painted frame. That happened: three themes produced one
# identical PNG with only the header drawn. So the window must belong to the pid.
r2_win() {
  local pid id
  pid="$(cat "$WORK/r2.pid" 2>/dev/null)" || return 1
  [[ -n "$pid" ]] || return 1
  for id in $(DISPLAY="$DISPLAY" xdotool search --name 'roost · Asuka v0.2 R2 probe' 2>/dev/null); do
    [[ "$(DISPLAY="$DISPLAY" xdotool getwindowpid "$id" 2>/dev/null)" == "$pid" ]] || continue
    printf '%s' "$id"
    return 0
  done
  return 1
}

# stop_r2 kills the app and waits for it to be gone: starting the next theme
# while the last one still holds the display is how the stale window got picked.
stop_r2() {
  [[ -r "$WORK/r2.pid" ]] || return 0
  local pid; pid="$(cat "$WORK/r2.pid")"
  kill "$pid" 2>/dev/null || true
  local i
  for i in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -9 "$pid" 2>/dev/null || true
  rm -f "$WORK/r2.pid"
  sleep 0.5
}

# The three bands are the three layers, measured where nothing is drawn on them:
#   L1 the sidebar's inner body  (x 20..314, below its header)
#   L2 the transcript card's body (its right half, below its own text)
#   L3 the send circle's face     (x 352..360, the circle's middle, below the glyph)
#
# The bands are in the 1400x900 window's pixels. They were located by finding
# rows whose whole width is one colour (the only rows that are the layer itself),
# not guessed: the first L3 band pointed at empty window below the circle and
# measured 1 step in both modes, which would have "passed" the flat control.
R2_L1_BAND="20 314 145 875"
R2_L2_BAND="1290 1370 244 350"
R2_L3_BAND="352 360 372 402"

# steps_of prints one band's line from glass_steps.py.
steps_of() {
  local png="$1" band="$2"
  # shellcheck disable=SC2086
  python3 "$REPO/scripts/asuka-v2-probe/glass_steps.py" "$png" \
    --x0 "$(echo "$band" | cut -d' ' -f1)" --x1 "$(echo "$band" | cut -d' ' -f2)" \
    --y0 "$(echo "$band" | cut -d' ' -f3)" --y1 "$(echo "$band" | cut -d' ' -f4)"
}

cmd_r2_shot() {
  local theme id png l1 l2 l3
  mkdir -p "$R2_SHOT_DIR"
  for theme in black white gray; do
    r2_window "$theme" 0
    id="$(r2_win)" || die "no R2 window for $theme"
    case $theme in
      black) png="$R2_SHOT_DIR/01-black.png" ;;
      white) png="$R2_SHOT_DIR/02-white.png" ;;
      gray)  png="$R2_SHOT_DIR/03-gray.png" ;;
    esac
    DISPLAY="$DISPLAY" import -window "$id" "$png"
    say "shot: $png ($(identify -format '%wx%h' "$png"))"
    l1="$(steps_of "$png" "$R2_L1_BAND")"
    l2="$(steps_of "$png" "$R2_L2_BAND")"
    l3="$(steps_of "$png" "$R2_L3_BAND")"
    say "  L1 $l1"
    say "  L2 $l2"
    say "  L3 $l3"
    say "--- OCR (top 14 lines) ---"
    tesseract "$png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d' | head -14
  done
  stop_r2

  # The negative control: the same window, the same bands, flat fills. If this
  # still counts many steps then the measurement is not measuring the gradient.
  say ""
  say "negative control: ROOST_PROBE_FLAT=1 (flat fills, same bands)"
  r2_window black 1
  id="$(r2_win)" || die "no R2 window for the flat control"
  png="$WORK/r2-flat.png"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  say "  L1 $(steps_of "$png" "$R2_L1_BAND")"
  say "  L2 $(steps_of "$png" "$R2_L2_BAND")"
  say "  L3 $(steps_of "$png" "$R2_L3_BAND")"
  stop_r2
}

cmd_r2_test() {
  need_cli
  sync_r2
  ( cd "$R2_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

# R3 lives in its own shard (scripts/asuka-v2-probe/r3.sh): one file per feature
# face, the same rule scripts/smoke/*.mjs follow.
# shellcheck source=asuka-v2-probe/r3.sh
. "$REPO/scripts/asuka-v2-probe/r3.sh"
# shellcheck source=asuka-v2-probe/r4.sh
. "$REPO/scripts/asuka-v2-probe/r4.sh"
# shellcheck source=asuka-v2-probe/r7.sh
. "$REPO/scripts/asuka-v2-probe/r7.sh"
. "$REPO/scripts/asuka-v2-probe/r6.sh"
# shellcheck source=asuka-v2-probe/r5.sh
. "$REPO/scripts/asuka-v2-probe/r5.sh"
# shellcheck source=asuka-v2-probe/r8.sh
. "$REPO/scripts/asuka-v2-probe/r8.sh"

case "${1:-}" in
  up) cmd_up ;;
  r2) cmd_r2 ;;
  r2-shot) cmd_r2_shot ;;
  r2-test) cmd_r2_test ;;
  r3) cmd_r3 ;;
  r3-shot) cmd_r3_shot ;;
  r3-test) cmd_r3_test ;;
  r4) cmd_r4 ;;
  r4-shot) cmd_r4_shot ;;
  r4-test) cmd_r4_test ;;
  r5) cmd_r5 ;;
  r5-shot) cmd_r5_shot ;;
  r5-parity) cmd_r5_parity ;;
  r5-test) cmd_r5_test ;;
  r7) cmd_r7 ;;
  r7-shot) cmd_r7_shot ;;
  r7-test) cmd_r7_test ;;
  r7-android) cmd_r7_android ;;
  r6) cmd_r6 ;;
  r6-test) cmd_r6_test ;;
  r6-android) cmd_r6_android ;;
  r6-shot) cmd_r6_shot ;;
  r6-wide) cmd_r6_wide ;;
  r6-control) cmd_r6_control ;;
  r8) cmd_r8 ;;
  r8-test) cmd_r8_test ;;
  r8-coverage) cmd_r8_coverage ;;
  r8-control) cmd_r8_control ;;
  r8-shot) cmd_r8_shot ;;
  shot) shift; cmd_shot "${1:-window}" ;;
  pick) shift; cmd_pick "${1:-}" ;;
  test) cmd_test ;;
  down) cmd_down; stop_r2; stop_r3; stop_r4; stop_r7; stop_r6; stop_r5; stop_r8 ;;
  *) sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
