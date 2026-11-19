#!/usr/bin/env bash
# R6 probe (docs/ASUKA-V2.md §3.6): the mobile layout — `SafeArea`, 48dp hit
# targets and two screens instead of two squeezed columns.
#
# R7 put R4's window on a real emulator and finished a whole turn there, then
# wrote down three defects it did NOT fix and one criterion for R6:
#
#   > composer 的下缘必须在手势条之上
#
# and the measured numbers: the composer's box was 2185..2309 with the gesture
# bar from 2250 (101px of overlap), and its connect form's fields were 124px
# tall, i.e. 45dp where the contract asks for 48.
#
# That criterion is what this shard measures. It is a *geometry* claim, so the
# evidence is the phone's own `uiautomator dump` boxes against the phone's own
# `dumpsys window` insets — not a screenshot someone looks at, and not a number
# the app prints about itself.
#
# Sourced by scripts/asuka-v2-probe.sh (it uses that file's say/die/need_cli
# helpers); not meant to be run on its own. One file per feature face, the rule
# scripts/smoke/*.mjs follow: a fix here cannot break R7's runner.

R6_DIR="$WORK/r6"
R6_SHOT_DIR="$REPO/docs/probes/asuka-v2-r6"
R6_PKG=com.example.roostasukaav2r6

sync_r6() {
  rm -rf "$R6_DIR"
  mkdir -p "$WORK" "$R6_SHOT_DIR"
  cp -R "$REPO/probes/asuka-v2-r6" "$R6_DIR"
}

cmd_r6() {
  need_cli
  sync_r6
  say "build: CC=clang asuka build -p linux (the desktop branch is the wide one)"
  ( cd "$R6_DIR" && CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r6-build.log" 2>&1 \
    || { tail -20 "$WORK/r6-build.log" >&2; die "asuka build -p linux failed"; }
  say "built: $R6_DIR/dist/linux-amd64/roost-asuka-v2-r6"
}

cmd_r6_test() {
  need_cli
  sync_r6
  ( cd "$R6_DIR" && CC=clang "$ASUKA_BIN" test ) 2>&1 | tail -10
}

# r6_android installs on the emulator the caller started.
cmd_r6_android() {
  need_cli
  local sdk="${ANDROID_HOME:-$HOME/opt/android-sdk}"
  local adb="$sdk/platform-tools/adb"
  [[ -x "$adb" ]] || die "no adb at $adb (set ANDROID_HOME)"
  local serial="${ANDROID_SERIAL:-emulator-5580}"
  "$adb" -s "$serial" get-state >/dev/null 2>&1 || die "no device at $serial (start one first)"
  sync_r6
  say "build: CC=clang asuka dev -p android -d $serial --once"
  ( cd "$R6_DIR" && ANDROID_HOME="$sdk" JAVA_HOME="${JAVA_HOME:-$HOME/opt/jdk17}" \
      CC=clang PATH="$sdk/platform-tools:$sdk/cmdline-tools/latest/bin:$PATH" \
      "$ASUKA_BIN" dev -p android -d "$serial" --once ) >"$WORK/r6-android.log" 2>&1 \
    || { tail -20 "$WORK/r6-android.log" >&2; die "asuka dev -p android failed"; }
  say "installed: $R6_PKG"
}

# cmd_r6_shot is the criterion, measured. It:
#   1. reads the gesture bar's top edge from the phone (`dumpsys window`);
#   2. reads every node's box from the phone (`uiautomator dump`);
#   3. asserts the composer's bottom is above that edge, and that the Send
#      button's box is at least 48dp on each side (density from `wm density`);
#   4. taps the middle of Send — the exact point R7 said sends the app home —
#      and asserts the app is still in front afterwards.
cmd_r6_shot() {
  need_cli
  local sdk="${ANDROID_HOME:-$HOME/opt/android-sdk}"
  local adb="$sdk/platform-tools/adb"
  [[ -x "$adb" ]] || die "no adb at $adb (set ANDROID_HOME)"
  local serial="${ANDROID_SERIAL:-emulator-5580}"
  "$adb" -s "$serial" get-state >/dev/null 2>&1 || die "no device at $serial"
  mkdir -p "$R6_SHOT_DIR" "$WORK"

  local density px
  # `wm density` prints the physical value and, when the runner changed it, an
  # override. The override is what the app is laid out with (measured: physical
  # 160 with override 440 on this emulator, so reading the first line makes 48dp
  # come out as 48px instead of 132px and every target "fails").
  density="$("$adb" -s "$serial" shell wm density \
    | sed -n 's/.*Override density: \([0-9]*\).*/\1/p' | head -1)"
  if [[ -z "$density" ]]; then
    density="$("$adb" -s "$serial" shell wm density | sed -n 's/.*Physical density: \([0-9]*\).*/\1/p' | head -1)"
  fi
  [[ -n "$density" ]] || die "cannot read the display density"
  # 48dp in pixels. The probe compares boxes in pixels because that is what
  # uiautomator reports; dp is what the contract is written in.
  px="$(python3 -c "print(round(48 * $density / 160))")"
  say "density: ${density}dpi → 48dp = ${px}px"

  "$adb" -s "$serial" shell monkey -p "$R6_PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
  sleep 8
  "$adb" -s "$serial" exec-out screencap -p > "$R6_SHOT_DIR/01-android-list.png"
  say "shot: $R6_SHOT_DIR/01-android-list.png"

  # The gesture bar's top edge: the navigation-bar inset's frame, from the phone.
  local navtop
  navtop="$("$adb" -s "$serial" shell dumpsys window 2>/dev/null \
    | sed -n 's/.*type=navigationBars frame=\[\([0-9]*\),\([0-9]*\)\]\[[0-9]*,[0-9]*\].*/\2/p' | head -1)"
  [[ -n "$navtop" ]] || die "cannot read the navigation bar's frame (no gesture bar on this device?)"
  say "gesture bar: top edge at y=$navtop"

  # The composer is on the transcript screen, not on the list: in a two-screen
  # layout they are never both up (that is the third rule). So open a session
  # first, by tapping the row whose title the probe knows.
  local box x y
  box="$("$adb" -s "$serial" shell uiautomator dump /sdcard/r6row.xml >/dev/null 2>&1; \
    "$adb" -s "$serial" shell cat /sdcard/r6row.xml >"$WORK/r6-row.xml"; \
    python3 "$REPO/scripts/asuka-v2-probe/r7-field.py" "$WORK/r6-row.xml" "手机上 composer 跨进手势条")"
  [[ -n "$box" ]] || die "cannot find the session row on screen"
  read -r x y <<<"$box"
  "$adb" -s "$serial" shell input tap "$x" "$y"
  sleep 2
  say "opened: a session (tap at $x,$y)"
  "$adb" -s "$serial" exec-out screencap -p > "$R6_SHOT_DIR/01-android-transcript.png"
  say "shot: $R6_SHOT_DIR/01-android-transcript.png"

  "$adb" -s "$serial" shell uiautomator dump /sdcard/r6.xml >/dev/null 2>&1
  "$adb" -s "$serial" shell cat /sdcard/r6.xml >"$WORK/r6-ui.xml"
  python3 "$REPO/scripts/asuka-v2-probe/r6-layout.py" "$WORK/r6-ui.xml" \
    --nav-top "$navtop" --min-px "$px" --one-screen \
    || die "the layout does not meet R6's criterion (see the lines above)"

  # The tap that used to lose the app: the middle of Send. R7 measured 2247 on a
  # 2340px screen, inside the gesture inset, and the app went home.
  box="$("$adb" -s "$serial" shell uiautomator dump /sdcard/r6t.xml >/dev/null 2>&1; \
    "$adb" -s "$serial" shell cat /sdcard/r6t.xml >"$WORK/r6-tap.xml"; \
    python3 "$REPO/scripts/asuka-v2-probe/r7-field.py" "$WORK/r6-tap.xml" "Send")"
  [[ -n "$box" ]] || die "cannot find the Send button on screen"
  read -r x y <<<"$box"
  say "tap: Send's centre at $x,$y (the point that used to be a home gesture)"
  "$adb" -s "$serial" shell input tap "$x" "$y"
  sleep 2
  local focus
  focus="$("$adb" -s "$serial" shell dumpsys window 2>/dev/null | sed -n 's/.*mCurrentFocus=.*\(com\.example\.[a-z0-9]*\).*/\1/p' | head -1)"
  [[ "$focus" == "$R6_PKG" ]] \
    || die "the app is not in front after tapping Send's centre (focus: ${focus:-none}) — the tap went to the system"
  say "still in front after the tap: $focus"
  "$adb" -s "$serial" exec-out screencap -p > "$R6_SHOT_DIR/02-android-after-tap.png"
  say "shot: $R6_SHOT_DIR/02-android-after-tap.png"
  say "R6_ANDROID=PASS"
}

# cmd_r6_wide is the negative control: the same source at a wide size must still
# be two columns. Without it, "two screens" could be satisfied by a layout that
# is always one column — which would be a different bug, not a fix.
cmd_r6_wide() {
  need_cli
  mkdir -p "$WORK"
  ensure_display
  sync_r6
  ( cd "$R6_DIR" && DISPLAY="$DISPLAY" CC=clang "$ASUKA_BIN" build -p linux ) >"$WORK/r6-wide.log" 2>&1 \
    || { tail -20 "$WORK/r6-wide.log" >&2; die "asuka build -p linux failed"; }
  local bin="$R6_DIR/dist/linux-amd64/roost-asuka-v2-r6/bin/roost-asuka-v2-r6"
  [[ -x "$bin" ]] || die "no binary at $bin"
  DISPLAY="$DISPLAY" setsid "$bin" >"$WORK/r6-wide-app.log" 2>&1 &
  echo $! >"$WORK/r6-wide.pid"
  sleep 4
  # The window carries the `Window` block's title (measured: "roost · Asuka v0.2
  # R6 mobile probe"). The app also owns a 1x1 hidden window named after
  # asuka.toml's `name`, and `import -window` on that one fails with "missing an
  # image filename" — which reads like a shell bug and is really "wrong window".
  # So search by the title, and wait: the first frame takes several seconds, and
  # a search that runs too early finds nothing and blames the build.
  local win="" id
  for _ in $(seq 1 40); do
    for id in $(DISPLAY="$DISPLAY" xdotool search --name 'roost · Asuka v0.2 R6' 2>/dev/null); do
      win="$id"
      break
    done
    [[ -n "$win" ]] && break
    sleep 0.5
  done
  [[ -n "$win" ]] || die "no window (see $WORK/r6-wide-app.log)"
  DISPLAY="$DISPLAY" import -window "$win" "$R6_SHOT_DIR/03-linux-wide.png"
  say "shot: $R6_SHOT_DIR/03-linux-wide.png ($(identify -format '%wx%h' "$R6_SHOT_DIR/03-linux-wide.png"))"
  say "--- OCR ---"
  local txt
  txt="$(tesseract "$R6_SHOT_DIR/03-linux-wide.png" stdout -l eng+chi_sim 2>/dev/null)"
  sed '/^$/d' <<<"$txt" | head -12

  # The wide branch is two columns: sidebar rows on the left AND the transcript
  # pane on the right, at the same time. In the narrow branch those two are never
  # up together (the narrow test asserts exactly that), so this is what tells the
  # branches apart. Matched on "msgs" (every sidebar row's second line) rather
  # than on "N sessions": OCR reads that 10-point line as noise ("18 session
  # FIERMMIFEED" measured), and a criterion that depends on OCR's mood is not one.
  grep -qi "msgs" <<<"$txt" || die "the wide window lost its session list rows"
  grep -qi "pick a session" <<<"$txt" || die "the wide window lost its transcript pane"
  say "wide: the list and the transcript pane are both on screen (two columns)"
  say "R6_WIDE=PASS"
}

# cmd_r6_control is the negative control: the SAME checker against R7's source,
# which has the defect. R6 passing means nothing unless the thing it measures
# fails on the code that was broken — so this installs R7's app, measures it with
# the same helper, and requires a FAIL.
cmd_r6_control() {
  need_cli
  local sdk="${ANDROID_HOME:-$HOME/opt/android-sdk}"
  local adb="$sdk/platform-tools/adb"
  [[ -x "$adb" ]] || die "no adb at $adb (set ANDROID_HOME)"
  local serial="${ANDROID_SERIAL:-emulator-5580}"
  "$adb" -s "$serial" get-state >/dev/null 2>&1 || die "no device at $serial"
  mkdir -p "$R6_SHOT_DIR" "$WORK"
  sync_r7
  say "control: installing R7's source unchanged (it is the one with the defect)"
  ( cd "$R7_DIR" && ANDROID_HOME="$sdk" JAVA_HOME="${JAVA_HOME:-$HOME/opt/jdk17}" \
      CC=clang PATH="$sdk/platform-tools:$sdk/cmdline-tools/latest/bin:$PATH" \
      "$ASUKA_BIN" dev -p android -d "$serial" --once ) >"$WORK/r6-control.log" 2>&1 \
    || { tail -20 "$WORK/r6-control.log" >&2; die "asuka dev -p android (R7) failed"; }

  "$adb" -s "$serial" shell monkey -p com.example.roostasukaav2r7 -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1
  sleep 8
  local density px navtop
  density="$("$adb" -s "$serial" shell wm density | sed -n 's/.*Override density: \([0-9]*\).*/\1/p' | head -1)"
  [[ -n "$density" ]] || density="$("$adb" -s "$serial" shell wm density | sed -n 's/.*Physical density: \([0-9]*\).*/\1/p' | head -1)"
  px="$(python3 -c "print(round(48 * $density / 160))")"
  navtop="$("$adb" -s "$serial" shell dumpsys window 2>/dev/null \
    | sed -n 's/.*type=navigationBars frame=\[\([0-9]*\),\([0-9]*\)\]\[[0-9]*,[0-9]*\].*/\2/p' | head -1)"
  "$adb" -s "$serial" shell uiautomator dump /sdcard/r6c.xml >/dev/null 2>&1
  "$adb" -s "$serial" shell cat /sdcard/r6c.xml >"$WORK/r6-control-ui.xml"
  "$adb" -s "$serial" exec-out screencap -p > "$R6_SHOT_DIR/04-android-control-r7.png"
  say "shot: $R6_SHOT_DIR/04-android-control-r7.png"
  say "density: ${density}dpi → 48dp = ${px}px; gesture bar top y=$navtop"
  if python3 "$REPO/scripts/asuka-v2-probe/r6-layout.py" "$WORK/r6-control-ui.xml" \
      --nav-top "$navtop" --min-px "$px"; then
    die "R7's unchanged source PASSED R6's criterion — the criterion has no teeth"
  fi
  say "R6_CONTROL=PASS (R7's source fails the same criterion, as it must)"
}

stop_r6() {
  [[ -r "$WORK/r6-wide.pid" ]] && kill "$(cat "$WORK/r6-wide.pid")" 2>/dev/null || true
  rm -f "$WORK/r6-wide.pid"
}
