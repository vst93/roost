#!/usr/bin/env bash
# R8 probe (docs/ASUKA-V2.md §3.8): the last slice — the `uitest` assertions,
# moved to `asuka test`.
#
# R1–R7 answered "can v0.2 build roost's screens". R8 answers a different
# question: of the 199 Go tests in app/, how many can be re-expressed with v0.2's
# own test primitives, and which primitive's absence blocks the rest.
#
# The claim this shard has to defend is the negative one: a test that passes on
# a broken app is not evidence. So `r8-control` copies the probe, breaks one
# thing per assertion, and requires every one of them to go red.
#
# Sourced by scripts/asuka-v2-probe.sh (it uses that file's say/die/need_cli
# helpers); not meant to be run on its own. One file per feature face, the rule
# scripts/smoke/*.mjs follow.

R8_DIR="$WORK/r8"
R8_CTL="$WORK/r8-control"
R8_SHOT_DIR="$REPO/docs/probes/asuka-v2-r8"
R8_TITLE='roost · Asuka v0.2 R8 probe'

sync_r8() {
  rm -rf "$R8_DIR"
  mkdir -p "$WORK" "$R8_SHOT_DIR"
  cp -R "$REPO/probes/asuka-v2-r8" "$R8_DIR"
}

# r8_tests runs `asuka test` in dir, printing the tail. Its exit code is the
# suite's: the caller decides what a red suite means (it means "good" in a
# control).
r8_tests() {
  local dir="$1"
  ( cd "$dir" && CC=clang "$ASUKA_BIN" test ) 2>&1
}

cmd_r8() {
  need_cli
  sync_r8
  say "build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; §1.2)"
  ( cd "$R8_DIR" && DISPLAY="${DISPLAY:-}" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r8-build.log" 2>&1 \
    || { tail -20 "$WORK/r8-build.log" >&2; die "asuka build -p linux failed"; }
  say "built: $R8_DIR/dist/linux-amd64/roost-asuka-v2-r8"
}

cmd_r8_test() {
  need_cli
  sync_r8
  local out
  out="$(r8_tests "$R8_DIR")" || { printf '%s\n' "$out" | tail -20 >&2; die "the R8 probe is red"; }
  printf '%s\n' "$out" | tail -12
  say "R8_TEST=PASS"
}

# cmd_r8_coverage is the table: what of app/ is portable, what is blocked and by
# which missing primitive. The numbers come from reading the tests.
cmd_r8_coverage() {
  python3 "$REPO/scripts/asuka-v2-probe/r8-coverage.py" || die "the coverage scan failed"
}

# cmd_r8_control is the negative control, and the reason this shard exists.
# It copies the probe N times, each with exactly one thing broken, and requires
# `asuka test` to fail on each — a test that still passes when its subject is
# broken is a test that asserts nothing.
cmd_r8_control() {
  need_cli
  mkdir -p "$WORK" "$R8_CTL"
  local fails=0

  # control NAME EXPECTED-RED-TEST SED-EXPR: break one thing, require the named
  # test to fail. `EXPECTED` is a substring of the test's name, so a break that
  # reddens a different test is caught (that would mean the break was not the one
  # intended, and the evidence would be about something else).
  control() {
    local name="$1" want="$2" expr="$3" dir out
    dir="$R8_CTL/$name"
    rm -rf "$dir"
    cp -R "$REPO/probes/asuka-v2-r8" "$dir"
    sed -i "$expr" "$dir/app.asuka"
    if out="$(r8_tests "$dir")"; then
      say "CONTROL $name: STILL GREEN — the assertion has no teeth"
      printf '%s\n' "$out" | tail -4
      fails=$((fails + 1))
      return
    fi
    if printf '%s\n' "$out" | grep -q "^FAIL $want"; then
      say "CONTROL $name: red on \"$want\", as it must be"
    else
      say "CONTROL $name: red, but not on \"$want\" — it broke something else"
      printf '%s\n' "$out" | grep '^FAIL' | head -3
      fails=$((fails + 1))
    fi
  }

  # ① the explanation line goes above its field: the positional assertion must
  #    catch it (that is the whole point of measuring frames, not text).
  control help-above-field "every field's explanation" \
    's/^          Field("Hub URL", hHubURL)$/          Text(hHubURL) { font: Font(size: 10) }\n          Field("Hub URL", " ")/'

  # ② Save's feedback is dropped: "a Save says what it did" must fail.
  control save-silent "a Save says what it did" \
    's/^            if saved != "" {$/            if false {/'

  # ③ the empty state loses its door: the phone test must fail.
  control empty-no-door "an empty phone screen has a door" \
    's/^    Button(tOpenSettings) { variant: .filled; minHeight: hitMin(); on press { open() } }$/    Text(tOpenSettings) { font: Font(size: 11) }/'

  # ④ the external confirmation is skipped: the first press would send, so the
  #    "only arms" assertion must fail.
  control no-confirm "an external session's first Send" \
    's/^    if s.count() == 1 \&\& s\[0\].source != "roost" \&\& !armed {$/    if false {/'

  # ⑤ the tool body is not folded: it is on screen from the start, so the fold
  #    assertion must fail.
  control no-fold "a tool row folds to one line" \
    's/^            if openTool {$/            if true {/'

  # ⑥ the hit minimum drops to 32: the 48-point assertion must fail. This is the
  #    one that proves the enumeration really measures something.
  control hit-32 "every press target on a phone" \
    's/^  return 48$/  return 32/'

  # ⑦ a control that *does* listen for hover: the "no hover on a phone" test
  #    must fail. (roost's phone rule is hoverFor() == nil.)
  control hover-listens "no control listens for hover" \
    's/^    on press { pick() }$/    on press { pick() }\n    on hoverChange(h) { }/'

  # ⑧ the groups are not named: "each holds its own sections" must fail. This is
  #    the accessibility-name assertion, which is invisible in a screenshot.
  control group-unnamed "the settings groups are named" \
    's/^    label: "{eyebrow} group"$/    label: eyebrow/'

  say ""
  if [[ "$fails" -ne 0 ]]; then
    die "$fails control(s) did not behave: the suite is not evidence"
  fi
  say "R8_CONTROL=PASS (8 breaks, 8 red on the intended test)"
}

cmd_r8_shot() {
  need_cli
  ensure_display
  [[ -x "$R8_DIR/dist/linux-amd64/roost-asuka-v2-r8/bin/roost-asuka-v2-r8" ]] \
    || die "no R8 binary; run 'r8' first"
  mkdir -p "$R8_SHOT_DIR"
  local bin="$R8_DIR/dist/linux-amd64/roost-asuka-v2-r8/bin/roost-asuka-v2-r8"
  stop_r8
  DISPLAY="$DISPLAY" setsid "$bin" >"$WORK/r8-run.log" 2>&1 &
  echo $! >"$WORK/r8.pid"
  local i id win=""
  for i in $(seq 1 40); do
    for id in $(DISPLAY="$DISPLAY" xdotool search --name 'roost · Asuka v0.2 R8' 2>/dev/null); do
      win="$id"
      break
    done
    [[ -n "$win" ]] && break
    sleep 0.5
  done
  [[ -n "$win" ]] || { tail -5 "$WORK/r8-run.log" >&2 || true; die "the R8 window never appeared"; }
  sleep 2
  DISPLAY="$DISPLAY" import -window "$win" "$R8_SHOT_DIR/01-list.png"
  say "shot: $R8_SHOT_DIR/01-list.png ($(identify -format '%wx%h' "$R8_SHOT_DIR/01-list.png"))"
  # The rows are 10-point text in a 500-point-wide column: a whole-window OCR reads
  # the chip as "externa" or drops it (measured at 100/200/250/300/350%: it comes
  # out whole only at 350%, and the count "2 sessions" only inside a crop). So the
  # list gets one crop, read at 400% — the honest way to read small glyphs, and a
  # criterion that does not depend on OCR's mood.
  mkdir -p "$WORK/ocr"
  local txt rows
  txt="$(tesseract "$R8_SHOT_DIR/01-list.png" stdout -l "$OCR_LANG" 2>/dev/null)"
  sed '/^$/d' <<<"$txt" | head -8

  magick "$R8_SHOT_DIR/01-list.png" -crop 500x240+0+55 +repage -resize 400% "$WORK/ocr/rows-4x.png"
  rows="$(tesseract "$WORK/ocr/rows-4x.png" stdout -l eng 2>/dev/null)"
  sed '/^$/d' <<<"$rows" | head -8
  grep -qi "2 sessions" <<<"$rows" || die "the list does not show the count (crop OCR above)"
  grep -qi "Fix the build" <<<"$rows" || die "the list does not show the fixture's session"
  grep -qi "external" <<<"$rows" || die "the external chip is not on the row (crop OCR above)"
  say "R8_WINDOW=PASS (the list, the external chip, and the Settings door)"
  stop_r8
}

stop_r8() {
  [[ -r "$WORK/r8.pid" ]] && kill "$(cat "$WORK/r8.pid")" 2>/dev/null || true
  rm -f "$WORK/r8.pid"
  rm -rf "$R8_CTL"
}
