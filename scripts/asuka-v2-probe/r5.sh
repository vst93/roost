#!/usr/bin/env bash
# R5 probe (docs/ASUKA-V2.md §3.7): the read face — Markdown prose, tool rows
# folded to one line, search through the hub.
#
# Sourced by scripts/asuka-v2-probe.sh (it uses that file's say/die/ensure_*
# helpers); not meant to be run on its own. One file per feature face, the same
# rule scripts/smoke/*.mjs follow.

R5_DIR="$WORK/r5"
R5_SHOT_DIR="$REPO/docs/probes/asuka-v2-r5"
R5_BIN_NAME=roost-asuka-v2-r5
R5_TITLE='roost · Asuka v0.2 R5 probe'
# The session is a real one (read-only): 30 tool results, one of them 89 KB, and
# assistant text with **bold** and `code` in it. Reading it is what roost's right
# column does; nothing here writes to it.
R5_SESSION="${R5_SESSION:-20261119_134631_a75c1b26}"

r5_bin() { printf '%s' "$R5_DIR/dist/linux-amd64/$R5_BIN_NAME/bin/$R5_BIN_NAME"; }

sync_r5() {
  rm -rf "$R5_DIR"
  mkdir -p "$WORK"
  cp -R "$REPO/probes/asuka-v2-r5" "$R5_DIR"
}

cmd_r5() {
  need_cli
  mkdir -p "$WORK" "$R5_SHOT_DIR"
  ensure_display
  sync_r5
  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)"
  ( cd "$R5_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r5-build.log" 2>&1 \
    || { tail -20 "$WORK/r5-build.log" >&2; die "asuka build failed"; }
  say "built: $(r5_bin)"
}

cmd_r5_test() {
  need_cli
  sync_r5
  ( cd "$R5_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

r5_win() {
  local pid id
  pid="$(cat "$WORK/r5.pid" 2>/dev/null)" || return 1
  [[ -n "$pid" ]] || return 1
  for id in $(DISPLAY="$DISPLAY" xdotool search --name "$R5_TITLE" 2>/dev/null); do
    [[ "$(DISPLAY="$DISPLAY" xdotool getwindowpid "$id" 2>/dev/null)" == "$pid" ]] || continue
    printf '%s' "$id"
    return 0
  done
  return 1
}

stop_r5() {
  [[ -r "$WORK/r5.pid" ]] || return 0
  local pid; pid="$(cat "$WORK/r5.pid")"
  kill "$pid" 2>/dev/null || true
  local i
  for i in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -9 "$pid" 2>/dev/null || true
  rm -f "$WORK/r5.pid"
  sleep 0.5
}

# r5_window SESSION TOKEN [FIXTURE] starts one run and waits until it is drawn.
r5_window() {
  local session="$1" token="$2" fixture="${3:-}"
  stop_r5
  [[ -x "$(r5_bin)" ]] || die "no R5 binary; run 'r5' first"
  DISPLAY="$DISPLAY" \
    ROOST_HUB_URL="http://127.0.0.1:$HUB_PORT" ROOST_HUB_TOKEN="$token" \
    ROOST_PROBE_SESSION="$session" ROOST_PROBE_FIXTURE="$fixture" \
    "$(r5_bin)" >"$WORK/r5-run.log" 2>&1 &
  echo $! >"$WORK/r5.pid"
  local i
  for i in $(seq 1 60); do
    r5_win >/dev/null 2>&1 && break
    sleep 0.5
  done
  r5_win >/dev/null 2>&1 || { tail -5 "$WORK/r5-run.log" >&2 || true; die "the R5 window never appeared"; }
  sleep 2
}

r5_shot() {
  local name="$1" id png
  id="$(r5_win)" || die "no R5 window"
  png="$R5_SHOT_DIR/$name.png"
  mkdir -p "$R5_SHOT_DIR"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  say "shot: $png ($(identify -format '%wx%h' "$png"))"
}

r5_ocr_text() {
  local name="$1"
  mkdir -p "$WORK/ocr"
  magick "$R5_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name-2x.png" 2>/dev/null \
    || convert "$R5_SHOT_DIR/$name.png" -resize 200% "$WORK/ocr/$name-2x.png" 2>/dev/null
  tesseract "$WORK/ocr/$name-2x.png" stdout -l "$OCR_LANG" 2>/dev/null | sed '/^$/d' >"$WORK/ocr/$name.txt"
}

r5_ocr() {
  local name="$1" want="$2" text
  r5_ocr_text "$name"
  text="$(cat "$WORK/ocr/$name.txt")"
  say "--- OCR ($name) ---"
  printf '%s\n' "$text" | head -24
  printf '%s\n' "$text" | grep -Eq "$want" \
    || die "the window does not say /$want/ (OCR above)"
  say "ocr: matches /$want/"
}

# r5_ocr_gone NAME REGEX asserts the window does NOT say REGEX — the other half
# of a fold: a collapsed row must not put its body on screen.
r5_ocr_gone() {
  local name="$1" want="$2" text
  text="$(cat "$WORK/ocr/$name.txt")"
  if printf '%s\n' "$text" | grep -Eq "$want"; then
    die "the window still says /$want/ ($name): the fold did not collapse"
  fi
  say "ocr: does not say /$want/"
}

# r5_click_text TEXT [FALLBACK] clicks what OCR finds. FALLBACK is what OCR
# actually reads for a glyph-heavy label (the fold arrow comes back as "*" at
# 100%), so a probe can still click the row a person can plainly see.
# r5_click_word TEXT clicks one OCR *word*, not the line it sits on: "Copy" lives
# on the same line as the heading, and clicking the line's centre clicks the
# heading (measured here — the clipboard stayed empty).
r5_click_word() {
  local want="$1" id ts png box x y w h
  id="$(r5_win)" || die "no R5 window"
  png="$WORK/r5-word.png"; ts="$WORK/r5-word.tsv"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  tesseract "$png" stdout -l "$OCR_LANG" tsv >"$ts" 2>/dev/null || true
  box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$want" --sidebar-width 4000 --loose --word)" || true
  [[ -n "$box" ]] || die "cannot find the word \"$want\" on screen"
  read -r x y w h <<<"$box"
  DISPLAY="$DISPLAY" xdotool windowfocus --sync "$id" 2>/dev/null || true
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" $((x + w / 2)) $((y + h / 2)) click 1
  sleep 1
}

r5_click_text() {
  local want="$1" fallback="${2:-}" index="${3:-0}" id ts png box x y w h
  id="$(r5_win)" || die "no R5 window"
  png="$WORK/r5-locate.png"
  ts="$WORK/r5-locate.tsv"
  DISPLAY="$DISPLAY" import -window "$id" "$png"
  tesseract "$png" stdout -l "$OCR_LANG" tsv >"$ts" 2>/dev/null || true
  # --sidebar-width is disabled: this window has one column, no sidebar.
  box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$want" --sidebar-width 4000 --loose --index "$index")" || true
  if [[ -z "$box" && -n "$fallback" ]]; then
    box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "$fallback" --sidebar-width 4000 --loose --index "$index")" || true
  fi
  # Last resort: the name alone. The arrow is drawing; OCR reads it as "*", "«",
  # "»" or nothing at all, and which one changes with the pixels behind it. The
  # name is what a person reads.
  if [[ -z "$box" ]]; then
    box="$(python3 "$REPO/scripts/asuka-v2-probe/locate_row.py" "$ts" "${want#* }" --sidebar-width 4000 --loose --index "$index")" || true
  fi
  [[ -n "$box" ]] || die "cannot find \"$want\" on screen; OCR read: $(awk -F'\t' 'NR>1 && $12!="" {print $12}' "$ts" | tail -12 | tr '\n' ' ')"
  read -r x y w h <<<"$box"
  DISPLAY="$DISPLAY" xdotool windowfocus --sync "$id" 2>/dev/null || true
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" $((x + w / 2)) $((y + h / 2)) click 1
  sleep 1
}

# r5_click_at X Y clicks a point inside the window, for targets whose text OCR
# mangles (monospaced bodies).
r5_click_at() {
  local x="$1" y="$2" id
  id="$(r5_win)" || die "no R5 window"
  DISPLAY="$DISPLAY" xdotool windowfocus --sync "$id" 2>/dev/null || true
  DISPLAY="$DISPLAY" xdotool mousemove --window "$id" "$x" "$y" click 1
  sleep 1
}

r5_type() {
  DISPLAY="$DISPLAY" xdotool type --clearmodifiers --delay 25 -- "$1"
  sleep 1
}

r5_key() {
  DISPLAY="$DISPLAY" xdotool key --clearmodifiers "$1"
}

# r5_clipboard is the X11 clipboard as another process reads it (R3 measured
# that device.copy really lands in GTK's clipboard, which xclip can see).
r5_clipboard() {
  DISPLAY="$DISPLAY" xclip -o -selection clipboard 2>/dev/null || true
}

cmd_r5_shot() {
  need_cli
  ensure_display
  ensure_hub
  [[ -x "$(r5_bin)" ]] || die "no R5 binary; run 'r5' first"
  mkdir -p "$R5_SHOT_DIR"
  local hub="http://127.0.0.1:$HUB_PORT"

  # ---- 0. the wire: what this session's transcript actually holds ----
  curl -s -H "Authorization: Bearer $HUB_TOKEN" \
    "$hub/api/v1/sessions/$R5_SESSION/transcript?limit=60" >"$WORK/r5-wire.json"
  python3 - "$WORK/r5-wire.json" >"$WORK/r5-wire.txt" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
ev = d.get("events", d) if isinstance(d, dict) else d
folds = [e for e in ev if e.get("type") in ("tool_call", "tool_result")]
print("events:", len(ev))
print("foldable:", len(folds))
for e in folds[:6]:
    print("  fold:", e.get("tool_name") or e.get("type"), len(e.get("text") or ""), "chars")
big = max(folds, key=lambda e: len(e.get("text") or ""))
print("biggest:", big.get("tool_name"), len(big.get("text") or ""))
print("prose:", [ (e["type"], (e.get("text") or "")[:40]) for e in ev if e["type"] in ("assistant_text","user_message")][:3])
PY
  cat "$WORK/r5-wire.txt"

  # ---- 1. the folded transcript is on screen, and no tool body is ----
  r5_window "$R5_SESSION" "$HUB_TOKEN"
  r5_shot 01-transcript
  # The fold glyph OCRs as "*" / "«" at 100% (measured here), so the assertion is
  # on the name the row carries — that is what a person reads anyway.
  r5_ocr 01-transcript 'skill_view'
  # a body that is on the wire but must not be on screen while folded
  local big_name big_len
  big_name="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));ev=d.get("events",d) if isinstance(d,dict) else d;f=[e for e in ev if e.get("type") in ("tool_call","tool_result")];b=max(f,key=lambda e:len(e.get("text") or ""));print(b.get("tool_name") or b["type"])' "$WORK/r5-wire.json")"
  big_len="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));ev=d.get("events",d) if isinstance(d,dict) else d;f=[e for e in ev if e.get("type") in ("tool_call","tool_result")];b=max(f,key=lambda e:len(e.get("text") or ""));print(len(b.get("text") or ""))' "$WORK/r5-wire.json")"
  say "largest tool body on the wire: $big_name ($big_len chars)"
  r5_ocr_gone 01-transcript 'success.:\s*true'

  # ---- 2. a click opens it: ▾ name, the heading, and the body ----
  # The biggest body is the second "skill_view" row on this transcript (the wire
  # says so above); clicking by index is safe because the heading assertion right
  # after it names the body's character count — the wrong row fails loudly.
  r5_click_text "▸ $big_name" "* $big_name" 1
  r5_shot 02-fold-open
  # The heading carries the body's real character count (89,581) — the number a
  # person uses to tell a body that continues past the fold from one that was cut.
  r5_ocr 02-fold-open 'output . 89,581 chars'

  # ---- 3. Copy copies the whole body, not the first screen of it ----
  r5_click_word "Copy"
  sleep 1
  r5_clipboard >"$WORK/r5-clip.txt"
  say "clipboard: $(wc -c <"$WORK/r5-clip.txt") bytes, starts: $(head -c 60 "$WORK/r5-clip.txt" | tr '\n' ' ')"
  python3 - "$WORK/r5-wire.json" "$WORK/r5-clip.txt" "$big_name" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
ev = d.get("events", d) if isinstance(d, dict) else d
f = [e for e in ev if e.get("type") in ("tool_call", "tool_result")]
big = [e for e in f if (e.get("tool_name") or e["type"]) == sys.argv[3]]
# max by length, not lexicographically: a string comparison picks the
# alphabetically last body, which is not the biggest one (measured here).
want = max(((e.get("text") or "") for e in big), key=len)
got = open(sys.argv[2]).read()
if got != want:
    print("FAIL: clipboard is not the body (%d bytes vs %d)" % (len(got), len(want)))
    raise SystemExit(1)
print("clipboard == the wire's body, byte for byte (%d chars)" % len(want))
PY

  # ---- 4. search through the hub, on the real index ----
  r5_click_text "Search every session"
  r5_type "ph4"
  r5_key Return
  sleep 3
  r5_shot 03-search
  r5_ocr 03-search '[0-9]+ hits for ph4'

  # ---- 5. a refused token: the hub's own words on screen ----
  stop_r5
  r5_window "$R5_SESSION" "wrong-token"
  r5_click_text "Search every session"
  r5_type "ph4"
  r5_key Return
  sleep 3
  r5_shot 04-search-refused
  r5_ocr 04-search-refused 'search failed: GET search . 401'
  stop_r5
}

# cmd_r5_parity renders the same Markdown file through v0.2's std/markdown and
# compares what the window shows with what roost's own renderer (app/markdown.go)
# shows for it. The oracle is text, not pixels: `visibleBlocks`' output, dumped by
# `go test ./app -run TestMarkdownParityDump`.
cmd_r5_parity() {
  need_cli
  ensure_display
  [[ -x "$(r5_bin)" ]] || die "no R5 binary; run 'r5' first"
  mkdir -p "$R5_SHOT_DIR" "$WORK"
  local fixture="$REPO/app/testdata/markdown-parity.md" golden="$WORK/r5-roost-visible.txt"

  say "oracle: go test ./app -run TestMarkdownParityDump"
  ( cd "$REPO" && ROOST_MD_DUMP="$golden" go test ./app -run TestMarkdownParityDump -count=1 ) >"$WORK/r5-oracle.log" 2>&1 \
    || { tail -5 "$WORK/r5-oracle.log" >&2; die "the oracle dump failed"; }
  say "oracle: $(wc -l <"$golden") lines from app/markdown.go"
  sed 's/^/  | /' "$golden"

  r5_window "" "" "$fixture"
  r5_shot 05-parity
  r5_ocr_text 05-parity
  # The window is shorter than the document (the GTK window is clamped to the
  # display's work area), so the read is two shots: the top, then the bottom.
  # Both OCR texts go into the comparison — a table whose last row fell below the
  # fold must not read as a row the renderer dropped.
  # Clicking a line by its text fails here: a monospaced body OCRs as
  # "hello-fron-narkdown". Click the content area instead and press End.
  r5_click_at 400 400
  r5_key End
  sleep 1
  r5_shot 06-parity-bottom
  r5_ocr_text 06-parity-bottom
  cat "$WORK/ocr/05-parity.txt" "$WORK/ocr/06-parity-bottom.txt" >"$WORK/ocr/05-parity-both.txt"
  say "--- v0.2 window (OCR, top then bottom) ---"
  sed 's/^/  | /' "$WORK/ocr/05-parity-both.txt" | head -50

  python3 "$REPO/scripts/asuka-v2-probe/md_parity.py" "$golden" "$WORK/ocr/05-parity-both.txt" \
    || die "the v0.2 window does not read the same document (table above)"
  say "parity: every construct roost renders is on the v0.2 screen too"
  stop_r5
}
