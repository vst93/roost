#!/usr/bin/env python3
"""Count the colour steps down a band of a screenshot, ignoring what's drawn on it.

Why this exists: roost's glass contract (docs/DESIGN.md §2.1, M155-U2) says a
glass layer is not a flat tint -- it is lit from above, so its body goes
rim -> tint -> shade. The v0.2 probe has to answer the same question on its own
screenshots, and an eye is not a measurement.

The first version of this script counted every row down one column, and it
counted 26 steps on a *flat* fill: the column ran through text, borders and
shadows. So a row counts only when the whole band across it is one colour --
that is a background row -- and the steps are the distinct colours of those
rows. A gradient keeps them; a flat fill has one.

    glass_steps.py SHOT.png --x0 24 --x1 296 --y0 150 --y1 860
    → "rows=690 steps=27 top=#2e2e2f bottom=#09090a"

--tol merges neighbours within that many levels (GTK dithers a gradient by 1).

Only the standard library plus Pillow, which the repo's screenshot tooling
already uses.
"""
import sys

from PIL import Image


def band_steps(img, x0, x1, y0, y1, tol=2):
    """Distinct background colours down the band, top to bottom.

    A row is a background row when every pixel in [x0, x1) is within tol of the
    row's first pixel. Text, hairlines and shadow edges fail that test and drop
    out, which is the point: they are drawn *on* the layer, not part of it.
    """
    steps = []
    rows = 0
    for y in range(max(0, y0), min(img.height, y1)):
        first = img.getpixel((min(x0, img.width - 1), y))[:3]
        uniform = True
        for x in range(x0, min(x1, img.width), 2):
            px = img.getpixel((x, y))[:3]
            if max(abs(a - b) for a, b in zip(px, first)) > tol:
                uniform = False
                break
        if not uniform:
            continue
        rows += 1
        if not steps or max(abs(a - b) for a, b in zip(first, steps[-1])) > tol:
            steps.append(first)
    return steps, rows


def main(argv):
    if len(argv) < 2:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    path = argv[1]
    img = Image.open(path).convert("RGB")

    x0, x1 = 0, img.width
    y0, y1 = 0, img.height
    tol = 2
    i = 2
    while i < len(argv):
        a = argv[i]
        if a == "--x0":
            x0 = int(argv[i + 1]); i += 2
        elif a == "--x1":
            x1 = int(argv[i + 1]); i += 2
        elif a == "--y0":
            y0 = int(argv[i + 1]); i += 2
        elif a == "--y1":
            y1 = int(argv[i + 1]); i += 2
        elif a == "--tol":
            tol = int(argv[i + 1]); i += 2
        else:
            print("unknown argument %r" % a, file=sys.stderr)
            return 2

    steps, rows = band_steps(img, x0, x1, y0, y1, tol)
    if not steps:
        print("band %d..%d x %d..%d: no background rows" % (x0, x1, y0, y1))
        return 1
    print(
        "band %d..%d y %d..%d rows=%d steps=%d top=#%02x%02x%02x bottom=#%02x%02x%02x"
        % (x0, x1, y0, y1, rows, len(steps), *steps[0], *steps[-1])
    )
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
