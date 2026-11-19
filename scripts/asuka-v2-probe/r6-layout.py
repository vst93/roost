#!/usr/bin/env python3
"""Check R6's criterion against a phone's own view boxes.

R6 (docs/ASUKA-V2.md §3.6) is the mobile layout: `SafeArea`, 48dp hit targets and
two screens instead of two squeezed columns. R7 measured the three defects this
fixes and left one criterion behind:

    composer 的下缘必须在手势条之上

So the check is geometry, and the numbers come from the phone, not from the app:
`uiautomator dump` says where each node's box is, `dumpsys window` says where the
gesture bar starts, `wm density` says how many pixels a dp is.

    r6-layout.py ui.xml --nav-top 1788 --min-px 132

Exit 0 when every rule holds, 1 with one line per broken rule. Printing the
numbers either way is deliberate: a probe that only says "FAIL" tells the next
person nothing about how far off it was.

The rules, and why each one is here:

1. **The composer clears the gesture bar.** Its box's bottom must be above the
   bar's top edge. R7 measured the composer at 2185..2309 with the bar from 2250:
   the middle of the field was a "go home" gesture, and the app disappeared.
2. **Every pressable control is at least 48dp each way.** R7's connect form
   measured 124px = 45dp on a 440dpi emulator, under the 48dp the contract
   (§2.3 of refactor-roost-ui.md) asks for on a phone. (R7 also recorded a
   38×22 Send — that was the browser at 393×852, not the emulator.)
3. **Only one screen is on show.** The list and the transcript must not both be
   up: 393 points split 264/129 is neither a list nor a reader. This is checked
   by the caller (it taps through both screens and compares); here it is a
   `--one-screen` flag so the rule has one home.
"""
import re
import sys

NODE = re.compile(r"<node ([^>]*)/?>")
CLASS = re.compile(r'class="([^"]*)"')
TEXT = re.compile(r'text="([^"]*)"')
BOUNDS = re.compile(r'bounds="\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]"')

# What a finger can press: a control class, or anything uiautomator marks
# clickable (a View with `on press` becomes one). TextViews are NOT in this list
# even though they can be pressed on their own: a row's two labels are children
# of the clickable row, and measuring a 41px label inside a 158px row would
# report a hit-target bug that does not exist. The row is the target.
CONTROL = ("android.widget.Button", "android.widget.EditText", "android.widget.ToggleButton")


def nodes(xml):
    out = []
    for m in NODE.finditer(xml):
        a = m.group(1)
        b = BOUNDS.search(a)
        if not b:
            continue
        c = CLASS.search(a)
        t = TEXT.search(a)
        clickable = re.search(r'clickable="true"', a) is not None
        out.append({
            "cls": c.group(1) if c else "",
            "text": (t.group(1) if t else ""),
            "clickable": clickable,
            "box": tuple(int(b.group(i)) for i in (1, 2, 3, 4)),
        })
    return out


def find_composer(ns):
    """The composer is the field with the prompt's placeholder.

    Located by placeholder, not by index: R7's helper used `--edit 2`, which
    silently became the wrong field the moment the connect form was gone (this
    probe has no connect form, so there are fewer fields on screen).
    """
    for n in ns:
        if n["cls"].endswith("EditText") and "Message the agent" in n["text"]:
            return n
    # A field with text typed into it shows the text, not the placeholder: fall
    # back to the lowest field on screen, which is where a composer is.
    fields = [n for n in ns if n["cls"].endswith("EditText")]
    return max(fields, key=lambda n: n["box"][3]) if fields else None


def find_send(ns):
    for n in ns:
        if n["text"] == "Send":
            return n
    return None


def check(ns, nav_top, min_px, one_screen=False):
    """Return a list of (rule, detail) for every rule that fails."""
    bad = []
    seen = []

    composer = find_composer(ns)
    if composer is None:
        bad.append(("composer", "no EditText with the composer's placeholder on screen"))
    else:
        x0, y0, x1, y1 = composer["box"]
        seen.append(f"composer box {x0},{y0}..{x1},{y1} (bottom {y1}) vs gesture bar top {nav_top}")
        if y1 > nav_top:
            bad.append(("composer", f"its bottom {y1} is below the gesture bar's top {nav_top} "
                                    f"by {y1 - nav_top}px — the middle of the field is a home gesture"))
        if y1 <= y0 or x1 <= x0:
            bad.append(("composer", f"its box {composer['box']} is empty"))

    send = find_send(ns)
    if send is None:
        bad.append(("send", 'no node whose text is exactly "Send"'))
    else:
        x0, y0, x1, y1 = send["box"]
        w, h = x1 - x0, y1 - y0
        seen.append(f"Send box {x0},{y0}..{x1},{y1} = {w}x{h}px, minimum {min_px}px")
        if w < min_px or h < min_px:
            bad.append(("send", f"its box is {w}x{h}px, under the {min_px}px (48dp) minimum"))

    # Every other pressable node too: a control nobody measured is a control
    # nobody fixed (R7 only found Send because it was the one being tapped).
    for n in ns:
        if n is send or n is composer:
            continue
        # What counts: anything uiautomator marks clickable (a row with `on
        # press`, whether or not it has text), and any control class that shows
        # a word. A row's labels are TextViews that are NOT clickable and are not
        # controls, so they are skipped — measuring a 41px label inside a 158px
        # row would report a bug that does not exist (measured: the first run of
        # this checker did exactly that).
        if not n["clickable"]:
            if n["cls"] not in CONTROL or not n["text"]:
                continue
        x0, y0, x1, y1 = n["box"]
        w, h = x1 - x0, y1 - y0
        if w < min_px or h < min_px:
            what = n["text"][:24] if n["text"] else n["cls"].rsplit(".", 1)[-1]
            bad.append(("hit target",
                        f'"{what}" ({n["cls"].rsplit(".", 1)[-1]}) is {w}x{h}px, '
                        f"under the {min_px}px (48dp) minimum"))

    if one_screen:
        # The row count is the list's own line ("8 sessions"); the role header is
        # the transcript's. Both on screen at once = two squeezed columns.
        has_list = any(n["text"].endswith(" sessions") for n in ns)
        has_tr = any(n["text"] == "user · user_message" for n in ns)
        seen.append(f"one screen: list={has_list} transcript={has_tr}")
        if has_list and has_tr:
            bad.append(("one screen", "the list and the transcript are both up: that is two squeezed columns, not two screens"))

    return bad, seen


def main(argv):
    if len(argv) < 2:
        print("usage: r6-layout.py ui.xml --nav-top N --min-px N [--one-screen] [--shot png]",
              file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8") as f:
        xml = f.read()
    nav_top = None
    min_px = None
    one_screen = False
    for i, a in enumerate(argv):
        if a == "--nav-top":
            nav_top = int(argv[i + 1])
        elif a == "--min-px":
            min_px = int(argv[i + 1])
        elif a == "--one-screen":
            one_screen = True
    if nav_top is None or min_px is None:
        print("usage: r6-layout.py ui.xml --nav-top N --min-px N [--one-screen]", file=sys.stderr)
        return 2

    bad, seen = check(nodes(xml), nav_top, min_px, one_screen)
    for line in seen:
        print(line)
    for rule, detail in bad:
        print(f"FAIL [{rule}] {detail}")
    if bad:
        return 1
    print("R6_LAYOUT=PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
