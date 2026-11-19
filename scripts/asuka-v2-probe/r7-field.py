#!/usr/bin/env python3
"""Print "x y" for a node in a `uiautomator dump` XML, for adb taps.

The probe taps what the screen actually shows instead of assuming coordinates:
a layout change then moves the tap instead of silently hitting something else.

    r7-field.py ui.xml --edit 2 --top    the 3rd EditText, near its top edge
    r7-field.py ui.xml "Send"            the node whose text is exactly "Send"

Why --top exists: the composer's middle is at y=2247 on a 2340px screen, inside
the gesture-navigation inset, so tapping its middle is a home gesture and the
app disappears (measured twice on a real emulator). That overlap is a real
defect for the mobile layout work, not something to paper over here.

Exit 1 and print nothing when there is no such node, so the caller can say what
it was looking for.
"""
import re
import sys

NODE = re.compile(r"<node ([^>]*)/?>")
CLASS = re.compile(r'class="([^"]*)"')
TEXT = re.compile(r'text="([^"]*)"')
BOUNDS = re.compile(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"')


def nodes(xml):
    out = []
    for m in NODE.finditer(xml):
        a = m.group(1)
        b = BOUNDS.search(a)
        if not b:
            continue
        c = CLASS.search(a)
        t = TEXT.search(a)
        out.append({
            "cls": c.group(1) if c else "",
            "text": t.group(1) if t else "",
            "box": tuple(int(b.group(i)) for i in (1, 2, 3, 4)),
        })
    return out


def find(ns, want):
    if want.startswith("--edit "):
        i = int(want.split()[1])
        edits = [n for n in ns if n["cls"].endswith("EditText")]
        return edits[i] if len(edits) > i else None
    for n in ns:
        if n["text"] == want:
            return n
    return None


def main(argv):
    if len(argv) < 3:
        print("usage: r7-field.py ui.xml (--edit N | TEXT) [--top]", file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8") as f:
        xml = f.read()
    n = find(nodes(xml), argv[2])
    if n is None:
        return 1
    x0, y0, x1, y1 = n["box"]
    y = y0 + 12 if "--top" in argv[3:] else (y0 + y1) // 2
    print((x0 + x1) // 2, y)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
