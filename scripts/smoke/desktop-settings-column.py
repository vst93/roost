#!/usr/bin/env python3
"""M269-V13: the settings form's column, measured on the screen.

M269-V13 gave `component Group` — the block every settings field and every
explanation sits in — the transcript's reading measure (`theme.columnWidth`,
centred), and said its own blind spot out loud: `maxWidth` on a nested Column can
be swallowed by its parent, and `internal/ui/settings_column_test.go` reads
source, not geometry.

So the reading that decides is the screen's: the widest *surface* in the sheet,
measured as the longest contiguous run of pixels that differ from that row's own
background (the window's own left margin). Before the change that run is the
sheet's full inner width (1280 - 2*24 = 1232); after it is the column (760).
Nothing in between is ambiguous, which is why the two bands are 400 points apart
and not a tolerance.

The reading is a **median over the form's rows**, not a maximum: the header row's
hairline and the Save row are drawn on the window's own edges in both builds (they
belong to the window, not to the paragraph), so a maximum would read 1232 on a
correct build. The form's surface spans hundreds of rows; the two rules span one
or two.

`--before` is the parent build (same command, `asuka build app -p linux`), and
the same build is opened twice as a control: a run that moves between two
identical builds is the display, not the change.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import sys
import time
from importlib import import_module
from pathlib import Path

from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')
col = import_module('desktop-column')

FLOOR = 2
MIN_RUN = 200
# The window's own 1px frame (and the gradient under it) lives in the first few
# columns; sampling a row's background there read the frame as "the surface" and
# every row's run became the whole window (measured: 1272 on a correct build).
EDGE = 12
# The sheet's own vertical extent, as fractions of the window: the header row and
# its hairline are above 0.09, the Save row and its status line below 0.90.
TOP, BOTTOM = 0.12, 0.86


def surface_runs(shot):
    """Every row's longest far-from-background run, as (y, left, width)."""
    img = Image.open(shot).convert('RGB')
    rows = []
    for y in range(int(img.height * TOP), int(img.height * BOTTOM)):
        bg = img.getpixel((EDGE, y))
        start, best = None, None
        for x in range(EDGE, img.width - EDGE):
            px = img.getpixel((x, y))
            far = max(abs(px[0] - bg[0]), abs(px[1] - bg[1]), abs(px[2] - bg[2])) > FLOOR
            if far and start is None:
                start = x
            elif not far and start is not None:
                if best is None or x - start > best[1]:
                    best = (start, x - start)
                start = None
        if start is not None and (best is None or img.width - EDGE - start > best[1]):
            best = (start, img.width - EDGE - start)
        if best is not None and best[1] >= MIN_RUN:
            rows.append((y, best[0], best[1]))
    return rows


def form_width(shot):
    """The form's width: the median run width, and where that run starts."""
    rows = surface_runs(shot)
    if not rows:
        return None
    widths = sorted(r[2] for r in rows)
    median = widths[len(widths) // 2]
    # The left edge of the rows that *are* the form, not of the hairline that
    # crosses them: the median run's own left, over the rows within 4 points of
    # it (the pane's gradient edge is antialiased).
    lefts = sorted(r[1] for r in rows if abs(r[2] - median) <= 4)
    left = lefts[len(lefts) // 2]
    return {'width': median, 'left': left, 'rows': len(rows),
            'window': Image.open(shot).width}


def one(args, label, binary, theme):
    probe = ink.Probe(args.output, label + '-' + theme, binary)
    probe.port = args.port
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings(theme)
    display = col.free_display()
    probe.start(['Xvfb', display, '-screen', '0', '1400x1000x24'], 'xvfb')
    probe.env['DISPLAY'] = display
    time.sleep(1.5)
    probe.start(['openbox'], 'openbox')
    probe.start([str(args.output / 'fakehub'), '--listen', '127.0.0.1:%d' % probe.port,
                 '--token', probe.token, '--no-pending'], 'hub')
    time.sleep(1.0)
    proc = probe.start([str(binary)], 'window')
    try:
        wid = probe.wait_window(proc, args.output / ('%s-window.log' % label))
        ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=probe.env, check=False)
        time.sleep(2.0)
        spot = col.find_word(probe, probe.shot(wid, label + '-boot'), 'settings',
                             label + '-boot')
        if spot is None:
            raise SystemExit('%s: the Settings control was never readable' % label)
        ink.run(['xdotool', 'mousemove', str(spot[0]), str(spot[1]), 'click', '1'],
                env=probe.env, check=False)
        time.sleep(2.5)
        shot = probe.shot(wid, label + '-sheet')
        # The sheet has to be the sheet: its header ends in `Done` and its first
        # field is the hub's address. A frame that still shows the list would be
        # measured as the list. (Not the word "Connection": tesseract reads that
        # group title as part of the sentence under it, measured.)
        words = col.ocr(probe, shot, (0, 0, Image.open(shot).width, 700), label + '-top')
        if not (any(w == 'Done' for w in words) and any('ddress' in w for w in words)):
            raise SystemExit('%s: the settings sheet did not open; read %r'
                             % (label, words[:20]))
        found = form_width(shot)
        if found is None:
            raise SystemExit('%s: nothing to measure in the sheet' % label)
        found['theme'] = theme
        print('%-6s %-7s form %d..%d w=%d (%d rows)'
              % (theme, label, found['left'], found['left'] + found['width'],
                 found['width'], found['rows']), flush=True)
        return found
    finally:
        probe.stop()
        time.sleep(1.0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', type=Path,
                        help='the parent build; without it the probe only reports')
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])
    args.port = ink.free_port()

    results, problems = {}, []
    for theme in ('black', 'white'):
        after = one(args, 'after', args.binary, theme)
        again = one(args, 'again', args.binary, theme)
        results['after-' + theme] = after
        results['control-' + theme] = again

        # The column, from the window's own width: 760 centred in 1280 starts at
        # 260. Not a constant in the probe — the window's width is read off the
        # shot, so a different window size would move this number with it.
        want = 760
        centre = after['window'] // 2
        if abs(after['width'] - want) > 24:
            problems.append('%s: the form reads %d points wide — not the %d the reading '
                            'column declares' % (theme, after['width'], want))
        if abs((after['left'] + after['width'] // 2) - centre) > 24:
            problems.append('%s: the form is centred at %d, the window at %d — it is not '
                            'on the column' % (theme, after['left'] + after['width'] // 2,
                                               centre))
        if abs(again['width'] - after['width']) > 4:
            problems.append('%s: the control run reads %d against %d — the display is moving'
                            % (theme, again['width'], after['width']))

        if args.before:
            before = one(args, 'before', args.before, theme)
            results['before-' + theme] = before
            if before['width'] < 1000:
                problems.append('%s: the parent already reads %d points — this probe is not '
                                'measuring the change' % (theme, before['width']))

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_SETTINGS_COLUMN=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    suffix = '' if args.before else ' (no parent build: report only)'
    print('DESKTOP_SETTINGS_COLUMN=PASS (the settings form stands on the 760-point '
          'reading column, centred, control quiet)%s' % suffix)


if __name__ == '__main__':
    main()
