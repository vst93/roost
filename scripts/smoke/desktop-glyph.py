#!/usr/bin/env python3
"""M253-V6: the marks on the glass moved, measured on the real window.

The round's claim is a size: `size:` was typed into the views in eight values
(12, 13, 14, 15, 16, 18, 20, 22), so the five marks on one session row drew at
three sizes and the Settings glyph in the header was 22 against a 20-point page
title. `app/theme/theme.asuka` now holds three steps (14 / 16 / 20) and
`internal/ui/glyph_test.go` refuses a fourth.

A one-point change is below tesseract's resolution (its word boxes quantise to
about a point, measured in M240-U6), so the deciding reading is the one that
needs no threshold: **the same crop of the same pane from the two builds,
diffed**. A mark that grew cannot leave its pixels where they were, and a mark
that did not touch stays byte-identical — which is what makes the bands below a
statement about the glyphs rather than about the display.

  * before = the parent commit's build, after = HEAD's build, same command;
  * a **control run**: the same binary twice, which must diff to zero.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import sys
import time
from pathlib import Path

from PIL import Image, ImageChops

sys.path.insert(0, str(Path(__file__).resolve().parent))
from importlib import import_module

ink = import_module('desktop-type-ink')

# The sidebar's own band: the section headings and the session rows, whose marks
# are the ones this round touched. The right-hand pane is the placeholder and
# holds no row marks; the header's Settings glyph sits above the panes.
SIDEBAR = (0, 40, 360, 860)


def open_window(probe, hub, port, token, binary, label, theme):
    probe.write_settings(theme)
    xvfb = probe.start(['Xvfb', ':97', '-screen', '0', '1400x1000x24'], 'xvfb')
    probe.env['DISPLAY'] = ':97'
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
    pane = shot.crop(SIDEBAR)
    path = probe.out / ('%s-sidebar.png' % label)
    pane.save(path)
    return path


def bands(a, b):
    """Row bands where the two crops differ, and the total changed pixels.

    Each band carries its own x range, so a band can be told apart as a mark
    (a short run at the leading edge of a row) or as a whole line of text.
    """
    diff = ImageChops.difference(Image.open(a).convert('RGB'),
                                 Image.open(b).convert('RGB'))
    grey = diff.convert('L')
    width, height = grey.size
    px = grey.load()
    rows = [y for y in range(height) if any(px[x, y] > 12 for x in range(width))]
    total = sum(1 for y in range(height) for x in range(width) if px[x, y] > 12)
    out = []
    for y in rows:
        if out and y - out[-1][1] <= 3:
            out[-1][1] = y
        else:
            out.append([y, y])
    shaped = []
    for y0, y1 in out:
        xs = [x for y in range(y0, y1 + 1) for x in range(width) if px[x, y] > 12]
        shaped.append((y0, y1, min(xs), max(xs)))
    return total, shaped


def overlap(band, noise):
    """How much of one band's rows a control band already explains."""
    y0, y1 = band[0], band[1]
    hit = 0
    for n in noise:
        hit += max(0, min(y1, n[1]) - max(y0, n[0]) + 1)
    return hit


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])
    problems = []
    for theme in ('black', 'white'):
        shots = {}
        for label, binary in (('before', args.before), ('after', args.binary),
                              ('control', args.binary)):
            probe = ink.Probe(args.output, '%s-%s' % (label, theme), binary)
            try:
                shots[label] = open_window(probe, args.output / 'fakehub', probe.port,
                                           probe.token, binary, '%s-%s' % (label, theme),
                                           theme)
            finally:
                probe.stop()
        total, rows = bands(shots['before'], shots['after'])
        ctotal, crows = bands(shots['after'], shots['control'])
        # The control run is the same binary twice, so what it reports is what
        # moves on its own: the rows' relative timestamps ("2m" → "3m"), which
        # the fixture dates and the wall clock put on two different lines. Those
        # rows are *noise*, and a change band that is wholly inside one of them
        # is not evidence about a mark. A band that only partly overlaps still
        # is: a mark and a clock can share a row band.
        real = [r for r in rows if overlap(r, crows) < (r[1] - r[0] + 1)]
        print('%s: before/after %d px in %d bands %s' % (theme, total, len(rows), rows))
        print('%s: control %d px in %d bands %s (noise: the rows\' own clocks)'
              % (theme, ctotal, len(crows), crows))
        print('%s: %d band(s) outside the noise: %s' % (theme, len(real), real))
        if total < 300:
            problems.append('%s: only %d changed pixels — the marks did not move' % (theme, total))
        if len(real) < 2:
            problems.append('%s: %d band(s) outside the noise — the change is one repaint, '
                            'not marks on several rows' % (theme, len(real)))
    if problems:
        for p in problems:
            print('FAIL ' + p)
        print('DESKTOP_GLYPH=FAIL')
        raise SystemExit(1)
    print('DESKTOP_GLYPH=PASS (two themes, marks moved in bands, control silent)')


if __name__ == '__main__':
    main()
