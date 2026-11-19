#!/usr/bin/env bash
# R4 probe (docs/ASUKA-V2.md §3.4): type into the window, send, and the reply
# lands as a bubble — through the hub's HTTP write path (the only one that works
# on phones and in a browser, where std/command does not exist).
#
# Sourced by scripts/asuka-v2-probe.sh (it uses that file's say/die/ensure_*
# helpers); not meant to be run on its own. One file per feature face, the same
# rule scripts/smoke/*.mjs follow.

R4_DIR="$WORK/r4"
R4_SHOT_DIR="$REPO/docs/probes/asuka-v2-r4"
R4_BIN_NAME=roost-asuka-v2-r4
R4_TITLE='roost · Asuka v0.2 R4 probe'
# The reply is the product of 6 and 7: the prompt says 6 and 7, so a "42" on
# screen cannot be the prompt echoed back — it can only be what the agent said.
R4_PROMPT='reply with only the product of 6 and 7'
R4_REPLY='42'

r4_bin() { printf '%s' "$R4_DIR/dist/linux-amd64/$R4_BIN_NAME/bin/$R4_BIN_NAME"; }

sync_r4() {
  rm -rf "$R4_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r4" "$R4_DIR"
}

cmd_r4() {
  need_cli
  mkdir -p "$WORK" "$R4_SHOT_DIR"
  ensure_display
  sync_r4
  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)"
  ( cd "$R4_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r4-build.log" 2>&1 \
    || { tail -20 "$WORK/r4-build.log" >&2; die "asuka build failed"; }
  say "built: $(r4_bin)"
}

cmd_r4_test() {
  need_cli
  sync_r4
  ( cd "$R4_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

# r4_win prints the window of the process this script started (R2 measured why the
# pid has to match: the previous run's window keeps the same title for a moment).
r4_win() {
  local pid id
  pid="$(cat "$WORK/r4.pid" 2>/dev/null)" || return 1
  [[ -n "$pid" ]] || return 1
  for id in $(DISPLAY="$DISPLAY" xdotool search --name "$R4_TITLE" 2>/dev/null); do
    [[ "$(DISPLAY="$DISPLAY" xdotool getwindowpid "$id" 2>/dev/null)" == "$pid" ]] || continue
    printf '%s' "$id"
    return 0
  done
  return 1
}

stop_r4() {
  [[ -r "$WORK/r4.pid" ]] || return 0
  local pid; pid="$(cat "$WORK/r4.pid")"
  kill "$pid" 2>/dev/null || true
  local i
  for i in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -9 "$pid" 2>/dev/null || true
  rm -f "$WORK/r4.pid"
  sleep 0.5
}

# r4_window SESSION TOKEN starts one run and waits until it is drawn.
r4_window() {
  local session="$1" token="$2"
  stop_r4
  [[ -x "$(r4_bin)" ]] || die "no R4 binary; run 'r4' first"
  DISPLAY="$DISPLAY" \
    ROOST_HUB_URL="http://127.0.0.1:$HUB_PORT" ROOST_HUB_TOKEN="$token" \
    ROOST_PROBE_SESSION="$session" \
    "$(r4_bin)" >"$WORK/r4-run.log" 2>&1 &
  echo $! >"$WORK/r4.pid"
  local i
  for i in $(seq 1 60); do
    r4_win >/dev/null 2>&1 && break
    sleep 0.5
  done
  r4_win >/dev/null 2>&1 || { tail -5 "$WORK/r4-run.log" >&2 || true; die "the R4 window never appeared"; }
  # The window exists before its first frame is drawn (R2 measured this).
  sleep 2
}

r4_shot() {
  local name="$1" id png
  id="$(r4_win)" || die "no R4 window"
  png="$R4_SHOT_DIR/$name.png"
  mkdir -p "$R4_SHOT_DIR"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  say "shot: $png ($(identify -format '%wx%h' "$png"))"
}

# r4_ocr_text NAME leaves the window's OCR text in $WORK/ocr/NAME.txt for the
# checks that need the lines rather than a regex.
r4_ocr_text() {
  local name="$1"
  mkdir -p "$WORK/ocr"
  magick "$R4_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name-2x.png" 2>/dev/null \
    || convert "$R4_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name-2x.png" 2>/dev/null
  tesseract "$WORK/ocr/$name-2x.png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d' >"$WORK/ocr/$name.txt"
}

# r4_ocr NAME REGEX asserts the window says REGEX. 10pt labels OCR badly at 100%,
# so the same pixels are read at 2x (measured in R3).
r4_ocr() {
  local name="$1" want="$2" text
  mkdir -p "$WORK/ocr"
  magick "$R4_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name.png" 2>/dev/null \
    || convert "$R4_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name.png" 2>/dev/null
  r4_ocr_text "$name"
  text="$(cat "$WORK/ocr/$name.txt")"
  say "--- OCR ($name) ---"
  printf '%s\n' "$text" | head -24
  printf '%s\n' "$text" | grep -Eq "$want" \
    || die "the window does not say /$want/ (OCR above)"
  say "ocr: matches /$want/"
}

# r4_click_text TEXT clicks what OCR finds, so a layout change moves the click
# instead of silently hitting the wrong thing.
r4_click_text() {
  local want="$1" id ts png box x y w h
  id="$(r4_win)" || die "no R4 window"
  png="$WORK/r4-locate.png"
  ts="$WORK/r4-locate.tsv"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  tesseract "$png" stdout -l "$OCR_LANG" tsv >"$ts" 2>/dev/null || true
  # --sidebar-width is disabled: this window has no sidebar, and the composer is
  # the lowest thing on screen (locate_row.py would otherwise ignore it).
  box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$want" --sidebar-width 4000 --loose)" || true
  [[ -n "$box" ]] || die "cannot find \"$want\" on screen; OCR read: $(awk -F'\t' 'NR>1 && $12!="" {print $12}' "$ts" | tail -12 | tr '\n' ' ')"
  read -r x y w h <<<"$box"
  DISPLAY="$DISPLAY" xdotool windowfocus --sync "$id" 2>/dev/null || true
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" $((x + w / 2)) $((y + h / 2)) click 1
  sleep 1
}

# r4_type TEXT types into whatever has the caret — real XTEST key events, so this
# proves the field really takes typing (not that a state was preset from an env).
r4_type() {
  DISPLAY="$DISPLAY" xdotool type --clearmodifiers --delay 25 -- "$1"
  sleep 1
}

r4_key() {
  DISPLAY="$DISPLAY" xdotool key --clearmodifiers "$1"
}

# r4_wait_for REGEX SECONDS polls screenshots until the window says REGEX.
r4_wait_for() {
  local want="$1" limit="${2:-180}" i id png text
  id="$(r4_win)" || die "no R4 window"
  png="$WORK/r4-wait.png"
  for i in $(seq 1 "$limit"); do
    DISPLAY="$DISPLAY" import -window "$id" "$png"
    magick "$png" -resize 200% "$WORK/r4-wait-2x.png" 2>/dev/null || cp "$png" "$WORK/r4-wait-2x.png"
    text="$(tesseract "$WORK/r4-wait-2x.png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d')"
    if printf '%s\n' "$text" | grep -Eq "$want"; then
      say "wait: matches /$want/ after ${i}s"
      return 0
    fi
    sleep 1
  done
  say "wait: still no /$want/ after ${limit}s; last OCR:"
  printf '%s\n' "$text" | head -20
  return 1
}

# hub_post JSON URL prints the body, and dies on a non-2xx (with the hub's words).
hub_post() {
  local body="$1" url="$2" out code
  out="$WORK/r4-post.json"
  code="$(curl -s -o "$out" -w '%{http_code}' -m 240 \
    -X POST -H "Authorization: Bearer $HUB_TOKEN" -H 'Content-Type: application/json' \
    -d "$body" "$url")" || die "curl failed for $url"
  [[ "$code" == 2* ]] || { cat "$out" >&2; die "POST $url → $code"; }
  cat "$out"
}

json_field() {
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d[sys.argv[2]])' "$1" "$2"
}

cmd_r4_shot() {
  need_cli
  ensure_display
  ensure_hub
  [[ -x "$(r4_bin)" ]] || die "no R4 binary; run 'r4' first"
  mkdir -p "$R4_SHOT_DIR"
  local hub="http://127.0.0.1:$HUB_PORT" id

  mkdir -p /tmp/roost-probe

  # ---- 0. a real session, opened by a real turn, so the window has history ----
  say "session: POST /api/v1/sessions (real hermes)"
  hub_post '{"cwd":"/tmp/roost-probe","text":"reply with exactly: READY"}' "$hub/api/v1/sessions" >"$WORK/r4-new.json"
  id="$(json_field "$WORK/r4-new.json" session_id)"
  say "session: $id"
  curl -s -H "Authorization: Bearer $HUB_TOKEN" \
    "$hub/api/v1/sessions/$id/transcript?limit=5" >"$WORK/r4-before.json"
  say "transcript before: $(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print([e.get("text") for e in d["events"]][-3:])' "$WORK/r4-before.json")"

  # ---- 1. the session is on screen, read through the hub ----
  r4_window "$id" "$HUB_TOKEN"
  r4_shot 01-arrived
  r4_ocr 01-arrived 'READY'

  # ---- 2. typing goes into the composer (real key events) ----
  r4_click_text "Message the agent"
  r4_type "$R4_PROMPT"
  r4_shot 02-typed
  r4_ocr 02-typed 'product of 6 and 7'

  # ---- 3. Return sends; the reply lands as a bubble ----
  r4_key Return
  r4_wait_for 'reply in [0-9]+ ms' 240 || die "the send never finished on screen"
  r4_shot 03-replied
  # `42` is in neither the prompt nor the composer: only the agent's answer has it.
  # reply_line.py asks "is a whole line the reply", which is what the screen shows
  # (the bubble's body is its own line). A `[^0-9]42[^0-9]` grep failed on the run
  # it was written for, because a line that is only the reply has no neighbours.
  r4_ocr_text 03-replied
  python3 "$REPO/scripts/asuka-v2-probe/reply_line.py" "$WORK/ocr/03-replied.txt" "$R4_REPLY" \
    || die "the window does not show the agent's reply ($R4_REPLY) on a line of its own"
  say "ocr: the reply $R4_REPLY is on its own line"

  # ---- 4. the wire agrees with the screen ----
  curl -s -H "Authorization: Bearer $HUB_TOKEN" \
    "$hub/api/v1/sessions/$id/transcript?limit=8" >"$WORK/r4-after.json"
  say "transcript after: $(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print([(e.get("role"),e.get("text")) for e in d["events"]][-3:])' "$WORK/r4-after.json")"
  grep -q "\"$R4_REPLY\"" "$WORK/r4-after.json" || die "the hub's transcript does not have the reply"
  say "wire: the hub's transcript has the assistant's $R4_REPLY"

  # ---- 5. a refused send: the real hub's own 401, and the draft is kept ----
  stop_r4
  r4_window "$id" "wrong-token"
  r4_shot 04-refused-read
  r4_ocr 04-refused-read '401'
  r4_click_text "Message the agent"
  r4_type "this one is refused"
  r4_key Return
  r4_wait_for 'send failed' 30 || die "a refused send said nothing on screen"
  r4_shot 05-refused-send
  r4_ocr 05-refused-send 'send failed'
  # The draft comes back, so retrying does not mean typing it again.
  r4_ocr 05-refused-send 'this one is refused'
  stop_r4
}
