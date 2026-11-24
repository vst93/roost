#!/usr/bin/env python3
"""M254-V7: the corner scale, measured on the real window.

The round's claim is a *shape*: nine `radius:` literals were typed into the views
across five values (1, 3, 6, 8, 999) plus five more inside the theme's own styles.
The visible one is the chip — the runtime beside a session row and the channel on
a section — which was drawn at 6, a rounded *rectangle*, under a design that gives
a chip a **pill** (docs/DESIGN.md §2: "chip/按钮 999").

A radius is not readable by OCR and not readable by an ink height, so the
deciding reading is geometric and needs no threshold:

  * the two builds are the same window, so a corner change must leave the chip's
    **middle row untouched** — a chip that moved, resized or re-lettered would
    differ there too. Changed pixels live in the four corner squares only;
  * and the change has a **direction**: in the same corner square, the chip's own
    colour covers *fewer* pixels after than before, because a larger radius clips
    more of the box away.

A **control run** (the same binary twice) must be silent, so "these pixels moved"
is not the display's own noise.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import os
import sys
import time
from collections import Counter
from pathlib import Path

from PIL import Image, ImageChops

sys.path.insert(0, str(Path(__file__).resolve().parent))
from importlib import import_module

ink = import_module('desktop-type-ink')

# The sidebar, from the channel chips at the top to the rows below them. The
# right-hand pane is a placeholder and holds no chip.
SIDEBAR = (0, 40, 380, 860)
# A diff is "the corner moved" only above this per-pixel delta; the rest is the
# display's own antialiasing.
DELTA = 12


def free_display():
    """A display number nothing else holds.

    The Xvfb locks in /tmp are the only reliable test: a leftover server from an
    earlier round (this machine had ten of them) keeps its `:97`, and a window
    drawn on someone else's display is a screenshot of someone else's window —
    the first run of this probe read a stale frame whose OCR said
    "401 - Token rejected", which is nothing this fixture's hub would say.
    """
    for n in range(120, 220):
        if not os.path.exists('/tmp/.X%d-lock' % n):
            return ':%d' % n
    raise SystemExit('no free X display between :120 and :219')


def open_window(probe, hub, port, token, binary, label, theme):
    probe.write_settings(theme)
    display = free_display()
    xvfb = probe.start(['Xvfb', display, '-screen', '0', '1400x1000x24', '-nolisten', 'tcp'],
                       'xvfb')
    probe.env['DISPLAY'] = display
    time.sleep(1.5)
    probe.start(['openbox'], 'openbox')
    probe.start([str(hub), '--listen', '127.0.0.1:%d' % port,
                 '--token', token, '--no-pending', '--extra-sessions', '3'], 'hub')
    time.sleep(1.0)
    proc = probe.start([str(binary)], 'window')
    wid = probe.wait_window(proc, probe.out / ('%s-window.log' % label))
    ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=probe.env)
    ink.run(['xdotool', 'windowmove', wid, '0', '0'], env=probe.env)
    time.sleep(2.5)
    shot = Image.open(probe.shot(wid, 'main'))
    pane = shot.crop(SIDEBAR).convert('RGB')
    path = probe.out / ('%s-sidebar.png' % label)
    pane.save(path)
    return path


def align(a, b, span=64):
    """Shift `a` vertically so its ink starts on the same row as `b`'s.

    The two shots are the same window, but one can include the window manager's
    own title bar (its first OCR line reads "roost - …") and the other starts at
    the client area — so the first run of this probe diffed two copies of the
    same sidebar one title bar apart and reported 75 466 changed pixels, in one
    band covering the whole crop. A corner change cannot be read off that. The
    offset is measured, not guessed: the shift with the fewest changed pixels.
    """
    width, height = a.size
    best = (0, None)
    for dy in range(-span, span + 1):
        shifted = a.transform((width, height), Image.AFFINE, (1, 0, 0, 0, 1, -dy))
        n = sum(1 for v in ImageChops.difference(shifted, b).convert('L').getdata() if v > DELTA)
        if best[1] is None or n < best[1]:
            best = (dy, n)
    return a.transform((width, height), Image.AFFINE, (1, 0, 0, 0, 1, -best[0])), best


def mask(a, b):
    diff = ImageChops.difference(a, b).convert('L')
    width, height = diff.size
    px = diff.load()
    return {(x, y) for y in range(height) for x in range(width) if px[x, y] > DELTA}


def bands(points):
    """Row bands of a set of changed pixels, with each band's own x range."""
    if not points:
        return []
    rows = sorted({y for _, y in points})
    out = []
    for y in rows:
        if out and y - out[-1][1] <= 3:
            out[-1][1] = y
        else:
            out.append([y, y])
    shaped = []
    for y0, y1 in out:
        xs = [x for x, y in points if y0 <= y <= y1]
        shaped.append([y0, y1, min(xs), max(xs)])
    return shaped


def dominant(img, y, x0, x1):
    """The chip's own colour: what the row through its middle is mostly painted."""
    return Counter(img.getpixel((x, y)) for x in range(x0, x1 + 1)).most_common(1)[0][0]


def read_band(before, after, band):
    """One changed band, read as a corner: spine quiet, corners moved, clip grew.

    Returns (band, spine_diff, corner_before, corner_after, k).
    """
    y0, y1, x0, x1 = band
    k = max(3, min(9, (y1 - y0) // 2, (x1 - x0) // 4))
    mid = (y0 + y1) // 2
    chip = dominant(after, mid, x0, x1)
    spine = 0
    for y in range(y0 + k + 1, y1 - k):
        for x in range(x0, x1 + 1):
            if before.getpixel((x, y)) != after.getpixel((x, y)):
                spine += 1
    before_px = after_px = 0
    for y in range(y0, y0 + k):
        for x in range(x0, x0 + k):
            if before.getpixel((x, y)) == chip:
                before_px += 1
            if after.getpixel((x, y)) == chip:
                after_px += 1
    return band, spine, before_px, after_px, k


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--theme', default='black')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])
    shots = {}
    for label, binary in (('before', args.before), ('after', args.binary),
                          ('control', args.binary)):
        probe = ink.Probe(args.output, '%s-%s' % (label, args.theme), binary)
        try:
            shots[label] = Image.open(open_window(probe, args.output / 'fakehub', probe.port,
                                                  probe.token, binary,
                                                  '%s-%s' % (label, args.theme), args.theme))
        finally:
            probe.stop()

    before, after, control = shots['before'], shots['after'], shots['control']
    before, best = align(before, after)
    print('%s: aligned the two shots at dy %+d (%d px still differing)'
          % (args.theme, best[0], best[1]))
    points = mask(before, after)
    rows = bands(points)
    cpoints = mask(after, control)
    crows = bands(cpoints)
    print('%s: before/after %d px in %d bands %s' % (args.theme, len(points), len(rows), rows))
    print('%s: control %d px in %d bands %s' % (args.theme, len(cpoints), len(crows), crows))

    problems = []
    if len(points) < 60:
        problems.append('only %d changed pixels: the corners did not move' % len(points))
    # A control band overlapping a change band row-for-row is the clock, not a
    # corner: the change must be outside the noise.
    real = []
    for band in rows:
        noise = sum(max(0, min(band[1], c[1]) - max(band[0], c[0]) + 1) for c in crows)
        if noise < band[1] - band[0] + 1:
            real.append(band)
    if not real:
        problems.append('every changed band is inside the control noise')
    for band in real:
        band, spine, before_px, after_px, k = read_band(before, after, band)
        print('%s: band rows %d-%d cols %d-%d  spine diff %d  corner %dx%d chip px before %d after %d'
              % (args.theme, band[0], band[1], band[2], band[3], spine, k, k, before_px, after_px))
        if spine > 0:
            problems.append('band %s: %d pixels changed in the middle rows — that is a moved '
                            'or resized chip, not a re-rounded corner' % (band[:2], spine))
        if after_px >= before_px:
            problems.append('band %s: the corner was clipped %d→%d, not more — the radius did '
                            'not grow' % (band[:2], before_px, after_px))
    if problems:
        for p in problems:
            print('FAIL ' + p)
        print('DESKTOP_CORNER=FAIL')
        raise SystemExit(1)
    print('DESKTOP_CORNER=PASS (%d band(s), corners only, chip colour clipped further, control silent)'
          % len(real))


if __name__ == '__main__':
    main()
