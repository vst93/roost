#!/usr/bin/env python3
"""M243-U9: the settings fields are drawn by the theme, not by GTK.

The round's claim is that a text field is a surface: `theme.field` (elevated,
8-point corner, 1px hairline, [8, 12] of padding) plus `plain: true`, which is
what drops the platform's own frame. A claim about a *look* is not a claim about
a number of points, so the reading that decides is the one M240-U6 used: the
same crop of the same screen from two builds, diffed.

What is measured, on the settings sheet (the window with the most fields):

  * the sheet, before (the commit this round's parent) and after, per theme;
  * every band of changed pixels, so "the fields moved" can be told from "the
    whole pane was repainted";
  * a **control run**: the same build twice, which must diff to zero. Without it
    a nonzero diff could be the compositor, not the change.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import sys
import time
from pathlib import Path

from PIL import Image, ImageChops

sys.path.insert(0, str(Path(__file__).resolve().parent))
from importlib import import_module

ink = import_module('desktop-type-ink')


def open_settings(probe, hub, port, token, binary, label):
    """A window on the settings sheet, and its screenshot."""
    xvfb = probe.start(['Xvfb', ':98', '-screen', '0', '1400x1200x24'], 'xvfb')
    probe.env['DISPLAY'] = ':98'
    time.sleep(1.5)
    probe.start(['openbox'], 'openbox')
    probe.start([str(hub), '--listen', '127.0.0.1:%d' % port,
                 '--token', token, '--no-pending'], 'hub')
    time.sleep(1.0)
    proc = probe.start([str(binary)], 'window')
    wid = probe.wait_window(proc, probe.out / ('%s-window.log' % label))
    ink.run(['xdotool', 'windowsize', wid, '1200', '1160'], env=probe.env)
    ink.run(['xdotool', 'windowmove', wid, '0', '0'], env=probe.env)
    time.sleep(1.0)
    # The Settings control is the last word on the header row; OCR finds it.
    words = probe.words(probe.shot(wid, label + '-list'))
    hit = None
    for w in words:
        if ink.norm(w['text']) == 'settings':
            hit = w
    if hit is None:
        raise SystemExit('%s: no Settings control on the header row' % label)
    ink.run(['xdotool', 'mousemove', str(hit['x'] + hit['w'] // 2),
             str(hit['y'] + hit['h'] // 2)], env=probe.env)
    ink.run(['xdotool', 'click', '1'], env=probe.env)
    time.sleep(2.0)
    shot = probe.shot(wid, label + '-settings')
    return Image.open(shot).convert('RGB')


def bands(a, b, least=2, floor=30):
    d = ImageChops.difference(a, b).convert('L')
    px = d.load()
    rows = [y for y in range(d.height)
            if sum(1 for x in range(d.width) if px[x, y] > floor) >= least]
    out = []
    for y in rows:
        if out and y - out[-1][1] <= 3:
            out[-1][1] = y
        else:
            out.append([y, y])
    moved = sum(1 for y in rows for x in range(d.width) if px[x, y] > floor)
    return moved, out


def one(args, label, binary, theme, port):
    probe = ink.Probe(args.output, label + '-' + theme, binary)
    probe.port = port
    # The sheet prints the herdr socket's path, and that path contains the
    # config directory's name — which `Probe` derives from the run's label. Two
    # runs would then differ in that sentence alone, and a diff cannot tell a
    # field's surface from a longer file name. So every run reads the *same*
    # config directory: the only thing that changes between them is the binary.
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings(theme)
    try:
        return open_settings(probe, args.output / 'fakehub', port, probe.token, binary, label)
    finally:
        probe.stop()
        time.sleep(1.0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])

    results, problems = {}, []
    port = ink.free_port()
    for theme in ('black', 'white'):
        after = one(args, 'after', args.binary, theme, port)
        before = one(args, 'before', args.before, theme, port)
        # The control: the same binary, opened twice, must not differ at all.
        again = one(args, 'again', args.binary, theme, port)
        if after.size != before.size or after.size != again.size:
            problems.append('%s: the runs cropped different sheets (%s / %s / %s)'
                            % (theme, after.size, before.size, again.size))
            continue
        noise, noise_bands = bands(after, again)
        moved, moved_bands = bands(after, before)
        # The control is not zero, and the reason is worth naming rather than
        # averaging away: two runs of the *same* build differ in exactly the two
        # rows that hold a focused field, because GTK blinks that field's caret.
        # So the control's own bands are subtracted from the reading — a band
        # that changes between two identical builds cannot be evidence for a
        # change between two different ones.
        def fresh(band):
            return not any(abs(band[0] - c[0]) <= 4 or abs(band[1] - c[1]) <= 4
                           for c in noise_bands)

        own = [b for b in moved_bands if fresh(b)]
        results[theme] = {'moved': moved, 'bands': moved_bands,
                          'control': noise, 'control_bands': noise_bands,
                          'own_bands': own}
        print('%s: after-vs-before %d px in %d bands (%d of them the control\'s own); '
              'control (same build twice) %d px in %d bands %s'
              % (theme, moved, len(moved_bands), len(moved_bands) - len(own),
                 noise, len(noise_bands), noise_bands))
        print('   bands: %s' % (moved_bands[:14],))
        # A control that is large or spread out means the display is noisy and
        # the before/after number says nothing. Two caret rows is the shape the
        # probe measured; more than that is not a caret.
        if noise > 4000 or len(noise_bands) > 3:
            problems.append('%s: the control run differs by %d px in %d bands — that is not a caret, and the reading is not about the fields'
                            % (theme, noise, len(noise_bands)))
        if moved < 2000:
            problems.append('%s: only %d px differ — the fields still look like the platform\'s'
                            % (theme, moved))
        # The fields are separate rows of the sheet: a diff that lands in fewer
        # than four rows of its own is a repaint, not eight fields each gaining
        # a surface.
        if len(own) < 4:
            problems.append('%s: the change is in %d rows of its own — the sheet has more fields than that'
                            % (theme, len(own)))
        # And it must not be the whole sheet: a full repaint (every row changed)
        # would mean the palette moved rather than the fields.
        if len(own) > 40:
            problems.append('%s: %d rows changed — that is a repaint, not a field style'
                            % (theme, len(own)))

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_FIELD=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    print('DESKTOP_FIELD=PASS (settings sheet, deep + light, control quiet)')


if __name__ == '__main__':
    main()
