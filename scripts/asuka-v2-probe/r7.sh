#!/usr/bin/env bash
# R7 probe (docs/ASUKA-V2.md §3.5): the same window, in a real browser and on a
# real Android emulator. R1–R4 were all Linux GTK only, which left the single
# question the "port or not" decision turns on unanswered: does one Asuka source
# really run on more than one 端?
#
# Sourced by scripts/asuka-v2-probe.sh (it uses that file's say/die/ensure_*
# helpers); not meant to be run on its own. One file per feature face, the same
# rule scripts/smoke/*.mjs follow.
#
# What is real here: a real `roostd serve` in front of a real `hermes serve`, a
# real static site served over HTTP, a real Chromium (Playwright) driving it, and
# a real Android emulator with the real .apk installed. The hub URL and token are
# typed into the app's own connect form — a browser has no environment to read,
# so std/store is the only path, exactly as roost's web build does it.

R7_DIR="$WORK/r7"
R7_SHOT_DIR="$REPO/docs/probes/asuka-v2-r7"
R7_BIN_NAME=roost-asuka-v2-r7
R7_WEB_PORT="${R7_WEB_PORT:-8791}"
R7_PROMPT='reply with only the product of 6 and 7'
R7_REPLY='42'
# The negative control's hub: same hermes, but started without --allow-origin.
R7_NOCORS_PORT="${R7_NOCORS_PORT:-7797}"

sync_r7() {
  rm -rf "$R7_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r7" "$R7_DIR"
}

cmd_r7() {
  need_cli
  mkdir -p "$WORK" "$R7_SHOT_DIR"
  sync_r7
  # Web needs Zig (measured: without it cbuild says so and stops).
  local zig="${ZIG_DIR:-/tmp/zig-x86_64-linux-0.15.1}"
  [[ -x "$zig/zig" ]] || die "web needs Zig: set ZIG_DIR to a directory holding zig (docs/ASUKA-V2.md §6.4)"
  say "build: CC=clang PATH=$zig asuka build -p web"
  ( cd "$R7_DIR" && CC=clang PATH="$zig:$PATH" "$ASUKA_BIN" build -p web ) >"$WORK/r7-build.log" 2>&1 \
    || { tail -20 "$WORK/r7-build.log" >&2; die "asuka build -p web failed"; }
  say "built: $R7_DIR/dist/web ($(du -sh "$R7_DIR/dist/web" | cut -f1))"
}

cmd_r7_test() {
  need_cli
  sync_r7
  ( cd "$R7_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

# r7_serve serves dist/web. A plain `python3 -m http.server` is not enough: it
# sends .wasm as application/octet-stream, and a browser refuses to
# instantiateStreaming that (the page then stays blank with one console error).
r7_serve() {
  local root="$1" port="$2" pidfile="$3"
  [[ -r "$pidfile" ]] && kill "$(cat "$pidfile")" 2>/dev/null || true
  python3 - "$port" "$root" >"$WORK/r7-serve-$port.log" 2>&1 <<'PY' &
import http.server, functools, sys
class H(http.server.SimpleHTTPRequestHandler):
    extensions_map = {**http.server.SimpleHTTPRequestHandler.extensions_map,
                      '.wasm': 'application/wasm', '.js': 'text/javascript'}
    def log_message(self, *a): pass
port, root = int(sys.argv[1]), sys.argv[2]
http.server.ThreadingHTTPServer(('127.0.0.1', port), functools.partial(H, directory=root)).serve_forever()
PY
  echo $! >"$pidfile"
  local i
  for i in $(seq 1 40); do
    curl -s -m 2 -o /dev/null "http://127.0.0.1:$port/" && return 0
    sleep 0.25
  done
  die "the static site never answered on :$port"
}

cmd_r7_shot() {
  need_cli
  ensure_display
  ensure_hub
  [[ -d "$R7_DIR/dist/web" ]] || die "no web build; run 'r7' first"
  mkdir -p "$R7_SHOT_DIR"

  r7_serve "$R7_DIR/dist/web" "$R7_WEB_PORT" "$WORK/r7-serve.pid"
  say "site: http://127.0.0.1:$R7_WEB_PORT (dist/web)"

  # A real session opened by a real turn, so the window has history to show.
  say "session: POST /api/v1/sessions (real hermes)"
  local hub="http://127.0.0.1:$HUB_PORT" sid
  sid="$(curl -s -m 240 -X POST -H "Authorization: Bearer $HUB_TOKEN" \
    -H 'Content-Type: application/json' -d '{"cwd":"/tmp/roost-probe","text":"reply with exactly: R7READY"}' \
    "$hub/api/v1/sessions" | python3 -c 'import json,sys;print(json.load(sys.stdin)["session_id"])')" \
    || die "the hub would not open a session"
  say "session: $sid"

  # The browser is driven by Playwright (already a dependency of scripts/web-smoke.mjs).
  ( cd "$REPO" && R7_OUT="$R7_SHOT_DIR" R7_HUB="$hub" R7_TOKEN="$HUB_TOKEN" R7_SID="$sid" \
      R7_PORT="$R7_WEB_PORT" R7_PROMPT="$R7_PROMPT" R7_REPLY="$R7_REPLY" \
      node scripts/asuka-v2-probe/r7-browser.mjs ) || die "the browser run failed"

  # Negative control: the same window against a hub started *without*
  # --allow-origin. If this still listed sessions, the browser assertions above
  # would be proving nothing about CORS.
  say ""
  say "negative control: a hub without --allow-origin on :$R7_NOCORS_PORT"
  ( cd "$REPO" && ROOST_HERMES_TOKEN="$(cat "${ROOST_HERMES_TOKEN_FILE:-$HOME/.hermes/secrets/dashboard-session-token}")" \
    go build -o "$WORK/roostd" ./cmd/roostd ) || die "go build ./cmd/roostd failed"
  ROOST_HERMES_TOKEN="$(cat "${ROOST_HERMES_TOKEN_FILE:-$HOME/.hermes/secrets/dashboard-session-token}")" \
    setsid "$WORK/roostd" serve --agent hermes --listen "127.0.0.1:$R7_NOCORS_PORT" \
    --token "$HUB_TOKEN" --hermes-url "$HERMES_URL" >"$WORK/r7-nocors.log" 2>&1 &
  echo $! >"$WORK/r7-nocors.pid"
  local i
  for i in $(seq 1 60); do
    curl -s -m 2 -o /dev/null -H "Authorization: Bearer $HUB_TOKEN" \
      "http://127.0.0.1:$R7_NOCORS_PORT/api/v1/agents" && break
    sleep 0.5
  done
  ( cd "$REPO" && R7_OUT="$R7_SHOT_DIR" R7_NOCORS="http://127.0.0.1:$R7_NOCORS_PORT" \
      R7_TOKEN="$HUB_TOKEN" R7_PORT="$R7_WEB_PORT" node scripts/asuka-v2-probe/r7-nocors.mjs ) \
    || die "the CORS negative control did not fail the way it must"
  kill "$(cat "$WORK/r7-nocors.pid")" 2>/dev/null || true
  rm -f "$WORK/r7-nocors.pid"

  # The phone-width slice: 393x852, the same page. R6 (the mobile layout) turns on
  # what this measures, so it is part of R7's evidence rather than a nice-to-have.
  say ""
  say "narrow: 393x852 in the same browser"
  ( cd "$REPO" && R7_OUT="$R7_SHOT_DIR" R7_HUB="$hub" R7_TOKEN="$HUB_TOKEN" \
      R7_PORT="$R7_WEB_PORT" R7_PROMPT="$R7_PROMPT" R7_REPLY="$R7_REPLY" \
      node scripts/asuka-v2-probe/r7-narrow.mjs ) || die "the narrow-width run failed"

  # The wire must agree with the screen.
  curl -s -H "Authorization: Bearer $HUB_TOKEN" "$hub/api/v1/sessions/$sid/transcript?limit=8" \
    >"$WORK/r7-after.json"
  python3 - "$WORK/r7-after.json" "$R7_REPLY" <<'PY' || die "the hub's transcript does not have the reply"
import json, sys
d = json.load(open(sys.argv[1]))
last = [(e.get("role"), e.get("text")) for e in d["events"]][-2:]
print("transcript after:", last)
sys.exit(0 if any(t == sys.argv[2] for _, t in last) else 1)
PY
  say "wire: the hub's transcript has the assistant's $R7_REPLY"
}

# r7-android builds and installs on a real emulator, then does the whole loop with
# `adb input` — the phone's own input path, not a preset state.
cmd_r7_android() {
  need_cli
  ensure_hub
  local sdk="${ANDROID_HOME:-$HOME/opt/android-sdk}"
  local adb="$sdk/platform-tools/adb"
  [[ -x "$adb" ]] || die "no adb at $adb (set ANDROID_HOME)"
  local serial="${ANDROID_SERIAL:-emulator-5554}"
  "$adb" -s "$serial" get-state >/dev/null 2>&1 || die "no device at $serial (start an emulator first)"
  mkdir -p "$R7_SHOT_DIR"
  # Sync before building: `r7-android` builds $R7_DIR, so without this it builds
  # whatever a previous run left there and a source change silently never lands
  # (measured: the Refresh button was in the repo and not in the .apk).
  sync_r7

  say "build: CC=clang asuka dev -p android -d $serial --once"
  ( cd "$R7_DIR" && ANDROID_HOME="$sdk" JAVA_HOME="${JAVA_HOME:-$HOME/opt/jdk17}" \
      CC=clang PATH="$sdk/platform-tools:$sdk/cmdline-tools/latest/bin:$PATH" \
      "$ASUKA_BIN" dev -p android -d "$serial" --once ) >"$WORK/r7-android.log" 2>&1 \
    || { tail -20 "$WORK/r7-android.log" >&2; die "asuka dev -p android failed"; }
  say "installed: $(grep -o 'com\.example\.[a-z0-9]*' "$WORK/r7-android.log" | head -1)"

  local pkg=com.example.roostasukaav2r7
  # Wait for the list, not for a clock: right after Connect the pane still says
  # "loading…", and a screenshot taken then proves nothing (measured).
  for i in $(seq 1 20); do
    r7_android_has_text "$adb" "$serial" "sessions" >/dev/null && break
    sleep 1
  done
  "$adb" -s "$serial" exec-out screencap -p > "$R7_SHOT_DIR/10-android-list.png"
  say "shot: $R7_SHOT_DIR/10-android-list.png"
  tesseract "$R7_SHOT_DIR/10-android-list.png" stdout -l eng 2>/dev/null | sed '/^$/d' | head -8
  [[ "$i" -lt 20 ]] || die "the phone did not list the hub's sessions"

  # ---- open the session the runner made, type into the composer, send ----
  #
  # The session is created *before* the app's first load, not after: the probe's
  # own Refresh button does not reliably refetch on Android (measured: the press
  # handler fires in the browser and silently does nothing on the emulator, so the
  # list keeps the rows it loaded at launch). Rather than depend on it, the runner
  # makes the row exist first — the phone then lists it on its first fetch, which
  # is the thing worth proving anyway.
  local hub="http://127.0.0.1:$HUB_PORT" sid nonce
  nonce="R7AND$(date +%s)"
  sid="$(curl -s -m 240 -X POST -H "Authorization: Bearer $HUB_TOKEN" \
    -H 'Content-Type: application/json' -d "{\"cwd\":\"/tmp/roost-probe\",\"text\":\"reply with exactly: $nonce\"}" \
    "$hub/api/v1/sessions" | python3 -c 'import json,sys;print(json.load(sys.stdin)["session_id"])')" \
    || die "the hub would not open a session"
  say "nonce: $nonce"
  say "session: $sid"
  # 10.0.2.2 is the emulator's alias for this host: 127.0.0.1 inside the emulator
  # is the emulator itself, which is why a probe that hardcoded loopback would
  # "work" on a desktop and fail on a phone.
  r7_android_fill "$adb" "$serial" "$pkg" "http://10.0.2.2:$HUB_PORT" "$HUB_TOKEN"
  # Wait for the list, not for a clock: right after Connect the pane still says
  # "loading…", and a screenshot taken then proves nothing (measured).
  for i in $(seq 1 20); do
    r7_android_has_text "$adb" "$serial" "sessions" >/dev/null && break
    sleep 1
  done
  "$adb" -s "$serial" exec-out screencap -p > "$R7_SHOT_DIR/10-android-list.png"
  say "shot: $R7_SHOT_DIR/10-android-list.png"
  tesseract "$R7_SHOT_DIR/10-android-list.png" stdout -l eng 2>/dev/null | sed '/^$/d' | head -8
  [[ "$i" -lt 20 ]] || die "the phone did not list the hub's sessions"

  # Tap the row whose title carries the nonce. Polled: the first fetch is a real
  # round trip through the hub, so the row arrives a moment after the list does.
  local i
  for i in $(seq 1 20); do
    r7_android_tap_text "$adb" "$serial" "$nonce" >/dev/null && break
    sleep 1
  done
  [[ "$i" -lt 20 ]] || die "the phone's list never showed the new session ($nonce)"
  for i in $(seq 1 20); do
    r7_android_has_text "$adb" "$serial" "user" >/dev/null && break
    sleep 1
  done
  [[ "$i" -lt 20 ]] || die "the phone never opened the session's transcript"

  # The composer is the last EditText on screen.
  local box x y
  box="$(r7_android_field "$adb" "$serial" "--edit 2" --top)"
  [[ -n "$box" ]] || die "cannot find the composer on screen"
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"; sleep 2
  "$adb" -s "$serial" shell input keyevent KEYCODE_MOVE_END
  for i in $(seq 1 40); do "$adb" -s "$serial" shell input keyevent KEYCODE_DEL; done
  # Spaces go in as KEYCODE_SPACE: `input text` with the IME up drops them
  # (measured: "reply with only 11 plus 31" arrived as "reply with only11plus31").
  local w
  for w in reply with only the product of 6 and 7; do
    "$adb" -s "$serial" shell input text "$w"
    "$adb" -s "$serial" shell input keyevent KEYCODE_SPACE
  done
  sleep 1
  "$adb" -s "$serial" exec-out screencap -p > "$R7_SHOT_DIR/11-android-typed.png"

  # The Send button sits under the on-screen keyboard (measured: its box is
  # 805..1047 x 2181..2313 and the IME covers from ~1700), so dismiss the IME
  # first. That is a real defect for R6 to fix, not a workaround to hide.
  #
  # KEYCODE_BACK closes the IME when one is up and closes the *app* when one is
  # not, so ask the IME first instead of pressing and hoping (measured: a blind
  # ESCAPE dropped the app to the home screen mid-run).
  if "$adb" -s "$serial" shell dumpsys input_method 2>/dev/null | grep -q "mInputShown=true"; then
    "$adb" -s "$serial" shell input keyevent KEYCODE_BACK; sleep 2
  fi
  # --top here too: the Send button's centre is y=2247, the same gesture-inset
  # trap the composer has. Its box is 805..1047 x 2181..2313, so tapping the
  # middle is a home gesture and the app vanishes (measured: "Send at 926 2247"
  # did nothing, "926 2193" sent).
  box="$(r7_android_field "$adb" "$serial" "Send" --top)"
  [[ -n "$box" ]] || die "cannot find the Send button on screen"
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"

  local i
  for i in $(seq 1 60); do
    "$adb" -s "$serial" exec-out screencap -p > "$R7_SHOT_DIR/12-android-replied.png"
    tesseract "$R7_SHOT_DIR/12-android-replied.png" stdout -l eng 2>/dev/null | grep -q "reply in" && break
    sleep 2
  done
  tesseract "$R7_SHOT_DIR/12-android-replied.png" stdout -l eng 2>/dev/null | sed '/^$/d' | tail -6
  grep -q "reply in" <(tesseract "$R7_SHOT_DIR/12-android-replied.png" stdout -l eng 2>/dev/null) \
    || die "the phone never showed the reply"

  curl -s -H "Authorization: Bearer $HUB_TOKEN" "$hub/api/v1/sessions/$sid/transcript?limit=8" \
    >"$WORK/r7-android-after.json"
  python3 "$REPO/scripts/asuka-v2-probe/r7-last-turn.py" "$WORK/r7-android-after.json" \
    || die "the phone's send is not in the hub's transcript"
  say "wire: the phone's turn is in the hub's transcript"
}

# r7_android_has_text succeeds when the screen contains TEXT.
r7_android_has_text() {
  local adb="$1" serial="$2" want="$3" xml
  "$adb" -s "$serial" shell uiautomator dump /sdcard/r7h.xml >/dev/null 2>&1
  xml="$("$adb" -s "$serial" shell cat /sdcard/r7h.xml 2>/dev/null)"
  printf '%s' "$xml" | grep -q "$want"
}

# r7_android_tap_text taps the node whose text *contains* TEXT. Contains, not
# starts-with: a session's title is "Reply with exact string <nonce>", so the
# nonce the runner looks for is at the end (measured: a prefix match never found
# the row, and the probe kept saying the list did not have it while the screen
# plainly did).
r7_android_tap_text() {
  local adb="$1" serial="$2" want="$3" xml x y
  "$adb" -s "$serial" shell uiautomator dump /sdcard/r7t.xml >/dev/null 2>&1
  xml="$("$adb" -s "$serial" shell cat /sdcard/r7t.xml 2>/dev/null)"
  x="$(printf '%s' "$xml" | python3 -c '
import re, sys
want = sys.argv[1]
s = sys.stdin.read()
for m in re.finditer(r"<node ([^>]*)/?>", s):
    a = m.group(1)
    t = re.search(r"text=\"([^\"]*)\"", a)
    b = re.search(r"bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"", a)
    if t and b and want in t.group(1):
        print((int(b.group(1)) + int(b.group(3))) // 2, (int(b.group(2)) + int(b.group(4))) // 2)
        break
' "$want")"
  [[ -n "$x" ]] || return 1
  "$adb" -s "$serial" shell input tap $x
}

# r7_android_fill types the hub URL and token into the app's own connect form.
# `adb shell input text` is not enough on its own: with the IME up it drops
# characters (measured: "reply with only 11 plus 31" arrived as "rreply with only
# 11 plus 3"), so spaces go in as KEYCODE_SPACE and the field is cleared first.
r7_android_fill() {
  local adb="$1" serial="$2" pkg="$3" url="$4" token="$5"
  "$adb" -s "$serial" shell monkey -p "$pkg" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
  sleep 6
  # The form's fields, located rather than assumed (the layout moves when the IME
  # opens, and a stale y taps the wrong field — measured, it corrupted the URL).
  local box
  box="$(r7_android_field "$adb" "$serial" "--edit 0")"
  [[ -n "$box" ]] || die "cannot find the hub URL field on screen"
  local x y
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"; sleep 1
  "$adb" -s "$serial" shell input keyevent KEYCODE_MOVE_END
  local i; for i in $(seq 1 40); do "$adb" -s "$serial" shell input keyevent KEYCODE_DEL; done
  "$adb" -s "$serial" shell input text "$url"; sleep 1
  "$adb" -s "$serial" shell input keyevent KEYCODE_BACK; sleep 1
  box="$(r7_android_field "$adb" "$serial" "--edit 1")"
  [[ -n "$box" ]] || die "cannot find the token field on screen"
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"; sleep 1
  # The token field keeps its saved value across launches (std/store), so it has
  # to be cleared too — the first run of this appended a second token and the hub
  # answered 401 with 22 characters in the field.
  "$adb" -s "$serial" shell input keyevent KEYCODE_MOVE_END
  for i in $(seq 1 60); do "$adb" -s "$serial" shell input keyevent KEYCODE_DEL; done
  "$adb" -s "$serial" shell input text "$token"; sleep 1
  "$adb" -s "$serial" shell input keyevent KEYCODE_BACK; sleep 1
  box="$(r7_android_field "$adb" "$serial" "Connect")"
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"; sleep 5
}

# r7_android_field prints "x y" for the centre of a node. Two ways to name one:
#   --edit N   the Nth EditText, in screen order (0 is the hub URL, 1 the token)
#   TEXT       a node whose text is exactly TEXT (a button's label)
# The EditText route exists because a field that already holds a saved value has
# no placeholder left to match: a locator that only knew placeholders failed the
# first time this ran on a device that had been used once (the value is in
# std/store, so it survives a restart — which is the behaviour we want).
r7_android_field() {
  local adb="$1" serial="$2" want="$3" flag="${4:-}" xml
  "$adb" -s "$serial" shell uiautomator dump /sdcard/r7.xml >/dev/null 2>&1
  xml="$("$adb" -s "$serial" shell cat /sdcard/r7.xml 2>/dev/null)"
  printf '%s' "$xml" >"$WORK/r7-ui.xml"
  python3 "$REPO/scripts/asuka-v2-probe/r7-field.py" "$WORK/r7-ui.xml" "$want" $flag
}

stop_r7() {
  [[ -r "$WORK/r7-serve.pid" ]] && kill "$(cat "$WORK/r7-serve.pid")" 2>/dev/null || true
  rm -f "$WORK/r7-serve.pid"
}
