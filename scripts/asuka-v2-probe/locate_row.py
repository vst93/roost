#!/usr/bin/env python3
"""Locate a session row in a probe-window screenshot.

The probe's sidebar rows are as tall as their titles need: a title that wraps to
two lines makes its row taller, so "row N is at y = 158 + 40*N" clicks the wrong
session. This reads the screenshot's OCR boxes and returns the box of the row
whose title contains the wanted text (sidebar only: x < the split).

    locate_row.py SHOT.tsv "PROBE_OK reply" [--sidebar-width 340] [--loose] [--index N]
    → "left top width height" on stdout, exit 1 when the text is not on screen

--index N picks the N-th (0-based) match in reading order, for a probe that has
to click the second "▸ skill_view" and not the first: the same label really does
appear several times on a transcript, and clicking the first one would silently
open the wrong row.

--word matches one OCR word instead of a whole line. Without it, "Copy" on the
line "output · 89,581 chars   Copy" returns the line's box, and clicking its
centre clicks the heading beside the button (measured on the R5 window: the
clipboard stayed empty).

--loose compares with every space removed. Small text is OCR'd as one blob
("Test connection" comes back as "Testconnection" at 100%), and a probe that
clicks by label would otherwise fail on a window that plainly shows the label.

Only the standard library, and it reads a TSV that tesseract already produced, so
it adds no dependency to the probe.
"""
import sys


def main(argv):
    if len(argv) < 3:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    path, want = argv[1], argv[2].lower()
    sidebar = 340
    if "--sidebar-width" in argv:
        sidebar = int(argv[argv.index("--sidebar-width") + 1])
    # Loose matching: OCR glues small words together and splits others, so a
    # label the user can plainly read may not match verbatim.
    loose = "--loose" in argv
    index = 0
    if "--index" in argv:
        index = int(argv[argv.index("--index") + 1])
    word_only = "--word" in argv
    if loose:
        want = "".join(want.split())

    def matches(text):
        text = text.lower()
        return ("".join(text.split()) if loose else text).find(want) != -1

    # OCR gives one row per word. Group words that share a block/par/line so a
    # wrapped title can be matched as the phrase the user actually sees.
    lines = {}
    with open(path) as f:
        for row in f.read().splitlines()[1:]:
            c = row.split("\t")
            if len(c) < 12 or not c[11].strip():
                continue
            try:
                box = (int(c[6]), int(c[7]), int(c[8]), int(c[9]))
            except ValueError:
                continue
            lines.setdefault((c[1], c[2], c[3], c[4]), []).append((box, c[11]))

    if word_only:
        found = []
        for words in lines.values():
            for box, text in words:
                t = text.lower()
                if (("".join(t.split()) if loose else t).find(want) != -1
                        and box[0] < sidebar):
                    found.append((box[1], box[0], "%d %d %d %d" % box))
        if found:
            found.sort()
            print(found[min(index, len(found) - 1)][2])
            return 0

    hits = []
    for words in lines.values():
        text = " ".join(w for _, w in words).lower()
        left = min(b[0] for b, _ in words)
        if left >= sidebar or not matches(text):
            continue
        top = min(b[1] for b, _ in words)
        right = max(b[0] + b[2] for b, _ in words)
        bottom = max(b[1] + b[3] for b, _ in words)
        hits.append((top, left, "%d %d %d %d" % (left, top, right - left, bottom - top)))
    if hits:
        hits.sort()
        print(hits[min(index, len(hits) - 1)][2])
        return 0

    # A long title wraps, so the phrase spans two lines and never matches one.
    # Fall back to the first word of the query, which is on the title's own line.
    first = want.split()[0] if want.split() else ""
    for words in lines.values():
        for box, word in words:
            if word.lower() == first and box[0] < sidebar:
                print("%d %d %d %d" % box)
                return 0
    return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
