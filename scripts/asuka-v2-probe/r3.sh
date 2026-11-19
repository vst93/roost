#!/usr/bin/env bash
# R3 probe (docs/ASUKA-V2.md §3.3): the settings page, i18n, persistence and the
# three connection states — against a real hub, in a real GTK window, with real
# clicks and a real X11 clipboard.
#
# Sourced by scripts/asuka-v2-probe.sh (it uses its say/die/ensure_* helpers); not
# meant to be run on its own. Keeping it in its own file is the same rule the
# web-smoke shards follow: one file per feature face, so a fix here cannot break
# R1/R2's runner.

R3_DIR="$WORK/r3"
R3_SHOT_DIR="$REPO/docs/probes/asuka-v2-r3"
R3_BIN_NAME=roost-asuka-v2-r3
R3_TITLE='roost · Asuka v0.2 R3 probe'

r3_bin() { printf '%s' "$R3_DIR/dist/linux-amd64/$R3_BIN_NAME/bin/$R3_BIN_NAME"; }

sync_r3() {
  rm -rf "$R3_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r3" "$R3_DIR"
}

cmd_r3() {
  need_cli
  mkdir -p "$WORK" "$R3_SHOT_DIR"
  ensure_display
  sync_r3
  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)"
  ( cd "$R3_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r3-build.log" 2>&1 \
    || { tail -20 "$WORK/r3-build.log" >&2; die "asuka build failed"; }
  say "built: $(r3_bin)"
}

cmd_r3_test() {
  need_cli
  sync_r3
  ( cd "$R3_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

# r3_win prints the window of the process this script started. Matching by title
# alone returns the previous run's window (same title, X keeps it a moment after
# the kill) and a screenshot of a dying window is a half-painted frame — R2 hit
# exactly that, so the pid is checked here too.
r3_win() {
  local pid id
  pid="$(cat "$WORK/r3.pid" 2>/dev/null)" || return 1
  [[ -n "$pid" ]] || return 1
  for id in $(DISPLAY="$DISPLAY" xdotool search --name "$R3_TITLE" 2>/dev/null); do
    [[ "$(DISPLAY="$DISPLAY" xdotool getwindowpid "$id" 2>/dev/null)" == "$pid" ]] || continue
    printf '%s' "$id"
    return 0
  done
  return 1
}

stop_r3() {
  [[ -r "$WORK/r3.pid" ]] || return 0
  local pid; pid="$(cat "$WORK/r3.pid")"
  kill "$pid" 2>/dev/null || true
  local i
  for i in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -9 "$pid" 2>/dev/null || true
  rm -f "$WORK/r3.pid"
  sleep 0.5
}

# r3_window THEME LOCALE HUB_URL TOKEN starts one run and waits until it is drawn.
# Env vars are how the probe names a state; without them the app reads std/store,
# which is what the persistence check uses.
r3_window() {
  local theme="$1" locale="$2" hub="$3" token="$4"
  stop_r3
  [[ -x "$(r3_bin)" ]] || die "no R3 binary; run 'r3' first"
  DISPLAY="$DISPLAY" \
    ROOST_PROBE_THEME="$theme" ROOST_PROBE_LOCALE="$locale" \
    ROOST_PROBE_HUB_URL="$hub" ROOST_PROBE_HUB_TOKEN="$token" \
    "$(r3_bin)" >"$WORK/r3-run.log" 2>&1 &
  echo $! >"$WORK/r3.pid"
  local i
  for i in $(seq 1 60); do
    r3_win >/dev/null 2>&1 && break
    sleep 0.5
  done
  r3_win >/dev/null 2>&1 || { tail -5 "$WORK/r3-run.log" >&2 || true; die "the R3 window never appeared"; }
  # The window exists before its first frame is drawn (R2 measured this): a
  # screenshot in that gap is blank.
  sleep 2
}

r3_shot() {
  local name="$1" id png
  id="$(r3_win)" || die "no R3 window"
  png="$R3_SHOT_DIR/$name.png"
  mkdir -p "$R3_SHOT_DIR"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  say "shot: $png ($(identify -format '%wx%h' "$png"))"
}

# r3_click TEXT clicks the view whose visible text contains TEXT, located from the
# screenshot's OCR boxes rather than a guessed coordinate. The sidebar filter of
# locate_row.py is turned off here: this window is one form, not two columns.
r3_click() {
  local want="$1" id ts png box x y w h
  id="$(r3_win)" || die "no R3 window"
  png="$WORK/r3-locate.png"
  ts="$WORK/r3-locate.tsv"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  tesseract "$png" stdout -l "$OCR_LANG" tsv >"$ts" 2>/dev/null || true
  box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$want" --sidebar-width 4000 --loose)" || true
  [[ -n "$box" ]] || { die "cannot find \"$want\" on screen; OCR read: $(awk -F'\t' 'NR>1 && $12!="" {print $12}' "$ts" | head -20 | tr '\n' ' ')"; }
  read -r x y w h <<<"$box"
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" $((x + w / 2)) $((y + h / 2)) click 1
  sleep 2
}

# r3_ocr prints what the window says and asserts that it says it. The 10pt labels
# OCR badly at 100% (measured: "Test connection" came back as "Testconnection",
# and Chinese labels as noise), so the OCR reads a 2x copy of the same pixels.
r3_ocr() {
  local name="$1" want="${2:-}" text
  mkdir -p "$WORK/ocr"
  magick "$R3_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name.png" 2>/dev/null \
    || convert "$R3_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name.png" 2>/dev/null
  text="$(tesseract "$WORK/ocr/$name.png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d')"
  say "--- OCR ($name, top 20 lines) ---"
  printf '%s\n' "$text" | head -20
  if [[ -n "$want" ]]; then
    printf '%s\n' "$text" | grep -Eq "$want" \
      || die "the window does not say /$want/ (OCR above; full text in $WORK/ocr/$name.png)"
    say "ocr: matches /$want/"
  fi
}

# The clipboard check is what makes "可复制的修法" a fact instead of a claim:
# Copy puts the command on X11's clipboard and xclip reads it back from another
# process. The command is then handed to `bash -n` — a fix that does not parse is
# not a fix.
r3_check_clipboard() {
  local expect="$1" got
  got="$(DISPLAY="$DISPLAY" xclip -o -selection clipboard 2>/dev/null || true)"
  say "clipboard: ${got:-(empty)}"
  [[ "$got" == "$expect" ]] || die "clipboard is not the fix: want [$expect], got [$got]"
  printf '%s\n' "$got" | bash -n || die "the copied fix does not parse: $got"
  say "clipboard: matches, and parses (bash -n)"
}

cmd_r3_shot() {
  need_cli
  ensure_display
  ensure_hub
  [[ -x "$(r3_bin)" ]] || die "no R3 binary; run 'r3' first"
  mkdir -p "$R3_SHOT_DIR"
  local hub="http://127.0.0.1:$HUB_PORT"

  # ---- 1. ok: the real hub answers 200 ----
  r3_window black en "$hub" "$HUB_TOKEN"
  r3_click "Test connection"
  r3_shot 01-ok
  r3_ocr 01-ok "answered 200"

  # ---- 2. refused: a real 401 from the same hub ----
  stop_r3
  r3_window black en "$hub" "wrong-token"
  r3_click "Test connection"
  r3_shot 02-refused
  r3_ocr 02-refused "refused: 401"
  r3_click "Copy the fix"
  r3_check_clipboard 'cat ~/.config/roost/settings.json'
  r3_shot 02-refused-copied

  # ---- 3. unreachable: nothing is listening on 7791 ----
  stop_r3
  r3_window black en "http://127.0.0.1:7791" "probe-token"
  r3_click "Test connection"
  r3_shot 03-unreachable
  r3_ocr 03-unreachable "cannot reach"
  r3_click "Copy the fix"
  r3_check_clipboard 'roostd serve --listen 127.0.0.1:7799'
  r3_shot 03-unreachable-copied

  # ---- 4. zh: every label comes from locales/zh.json ----
  stop_r3
  r3_window black zh "$hub" "$HUB_TOKEN"
  r3_shot 04-zh
  r3_ocr 04-zh "black [·.-] *zh"

  # ---- 5. white theme ----
  stop_r3
  r3_window white zh "$hub" "$HUB_TOKEN"
  r3_shot 05-white-zh
  r3_ocr 05-white-zh "white [·.-] *zh"

  # ---- 6. persistence: written by the run above, read by a run with no env ----
  stop_r3
  local store_json
  store_json="$(cat "$HOME/.local/share/com.example.roostasukaav2r3/store.json" 2>/dev/null || echo '(none)')"
  say "store.json: $store_json"
  # No ROOST_PROBE_* here: the window must come up in whatever was last saved.
  DISPLAY="$DISPLAY" "$(r3_bin)" >"$WORK/r3-run.log" 2>&1 &
  echo $! >"$WORK/r3.pid"
  local i
  for i in $(seq 1 60); do r3_win >/dev/null 2>&1 && break; sleep 0.5; done
  sleep 2
  r3_shot 06-restart-kept
  r3_ocr 06-restart-kept "white [·.-] *zh"
  stop_r3

  # ---- 7. negative control: with the store gone, the same no-env run must come
  # up in the defaults. Without this, "it kept white/zh" could just be "it always
  # starts white/zh" — R2's flat-fill control exists for the same reason.
  local store="$HOME/.local/share/com.example.roostasukaav2r3/store.json"
  mv "$store" "$store.probe-bak" 2>/dev/null || true
  DISPLAY="$DISPLAY" "$(r3_bin)" >"$WORK/r3-run.log" 2>&1 &
  echo $! >"$WORK/r3.pid"
  for i in $(seq 1 60); do r3_win >/dev/null 2>&1 && break; sleep 0.5; done
  sleep 2
  r3_shot 07-fresh-default
  r3_ocr 07-fresh-default "black [·.-] *en"
  stop_r3
  # Put the saved one back: the control must not eat what it measured.
  mv "$store.probe-bak" "$store" 2>/dev/null || true
}
