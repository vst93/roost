#!/usr/bin/env python3
"""Locate a session row in a probe-window screenshot.

The probe's sidebar rows are as tall as their titles need: a title that wraps to
two lines makes its row taller, so "row N is at y = 158 + 40*N" clicks the wrong
session. This reads the screenshot's OCR boxes and returns the box of the row
whose title contains the wanted text (sidebar only: x < the split).

    locate_row.py SHOT.tsv "PROBE_OK reply" [--sidebar-width 340]
    → "left top width height" on stdout, exit 1 when the text is not on screen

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

    for words in lines.values():
        text = " ".join(w for _, w in words).lower()
        left = min(b[0] for b, _ in words)
        if left >= sidebar or want not in text:
            continue
        top = min(b[1] for b, _ in words)
        right = max(b[0] + b[2] for b, _ in words)
        bottom = max(b[1] + b[3] for b, _ in words)
        print("%d %d %d %d" % (left, top, right - left, bottom - top))
        return 0

    # A long title wraps, so the phrase spans two lines and never matches one.
    # Fall back to the first word of the query, which is on the title's own line.
    first = want.split()[0]
    for words in lines.values():
        for box, word in words:
            if word.lower() == first and box[0] < sidebar:
                print("%d %d %d %d" % box)
                return 0
    return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
