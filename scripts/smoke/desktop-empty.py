#!/usr/bin/env python3
"""M260-V12: the empty pane's column, measured on the screen.

M259-V11 (`f7a8d2e`) put the block that is drawn before a conversation is picked
onto the 760-point reading column the transcript already used — and said its own
blind spot out loud: a nested `Column` with `maxWidth` can be swallowed by its
parent, and `internal/ui/placeholder_column_test.go` reads source, not geometry.
The compiler proves a prop exists; it does not prove the pane's first ink moved.

So the reading that decides is the screen's: the leftmost ink of the empty pane
against the leftmost ink of the transcript's prose, in the **same window** — one
window, two frames, so window position, theme and font rendering are identical
and the only thing that can differ is where that block stands.

* the empty frame is read from every row whose ink fits inside the reading
  column (a row that touches the pane's own edges is a window-level hairline,
  not content) — the median of those lefts is the block's column;
* the picked frame reuses `desktop-column.prose_left`, which is already the way
  the transcript's column was measured (M249-U15), so the two numbers are the
  same reading of the same kind of thing.

`--before` is the parent commit (`b68617d`) built with the same command: there
the transcript already stood on the column and the empty pane still stood on the
pane's edge, which is exactly the 40-point gap this round closes.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import time
from importlib import import_module
from pathlib import Path

from PIL import Image
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')
col = import_module('desktop-column')

PANE_LEFT = col.PANE_LEFT
PANE_RIGHT = col.PANE_RIGHT
# A row belongs to the reading column when its ink neither touches the pane's
# own edge (a hairline drawn across the window) nor runs to the scrollbar.
COLUMN_TOL = 8
FLOOR = 40


def row_ink(img, y):
    """The leftmost and rightmost ink of one row, as (left, right) or None.

    Three consecutive far pixels, not one: a single antialiased pixel on the
    glass is not a stroke, and counting it would put the column's edge a few
    points off on a row that holds only a round glyph.
    """
    bg = img.getpixel((PANE_LEFT + 4, y))
    left = right = run = 0
    for x in range(PANE_LEFT + 2, PANE_RIGHT):
        px = img.getpixel((x, y))
        far = max(abs(px[0] - bg[0]), abs(px[1] - bg[1]), abs(px[2] - bg[2])) > FLOOR
        if far:
            run += 1
            if run >= 3:
                if left == 0:
                    left = x - 2
                right = x
        else:
            run = 0
    return (left, right) if left else None


def empty_left(shot):
    """The empty pane's column: the median first-ink column of its content rows."""
    img = Image.open(shot).convert('RGB')
    limit = col.column_right() + COLUMN_TOL
    lefts = []
    for y in range(48, img.height - 40):
        ink_row = row_ink(img, y)
        if ink_row is None:
            continue
        left, right = ink_row
        if left < PANE_LEFT + 8 or right > limit:
            continue          # the window's own hairline / the pane's rim
        lefts.append(left)
    if not lefts:
        return None, 0
    lefts.sort()
    return lefts[len(lefts) // 2], len(lefts)


def open_frames(probe, args, label, binary):
    """One window, two frames: before the pick, and after it."""
    display = col.free_display()
    probe.start(['Xvfb', display, '-screen', '0', '1400x1000x24'], 'xvfb')
    probe.env['DISPLAY'] = display
    time.sleep(1.5)
    probe.start(['openbox'], 'openbox')
    probe.start([str(args.output / 'fakehub'), '--listen', '127.0.0.1:%d' % probe.port,
                 '--token', probe.token, '--no-pending'], 'hub')
    time.sleep(1.0)
    proc = probe.start([str(binary)], 'window')
    wid = probe.wait_window(proc, args.output / ('%s-window.log' % label))
    ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=probe.env, check=False)
    time.sleep(2.5)
    empty = probe.shot(wid, label + '-empty')

    # The fixture's row lives below the fold (two local sections draw above the
    # hub's list — docs/M245-U11.md §4): scroll the sidebar to its end and read
    # the row off the screen instead of guessing a y.
    spot = None
    for _ in range(3):
        ink.run(['xdotool', 'mousemove', '170', '500'], env=probe.env, check=False)
        ink.run(['xdotool', 'click', '--repeat', '40', '--delay', '40', '5'],
                env=probe.env, check=False)
        time.sleep(1.0)
        spot = col.find_word(probe, probe.shot(wid, label + '-list'), 'deploy',
                             label + '-list', left_of=PANE_LEFT)
        if spot is not None:
            break
    if spot is None:
        raise SystemExit('%s: the sidebar never showed the fixture session' % label)
    ink.run(['xdotool', 'mousemove', str(spot[0]), str(spot[1]), 'click', '1'],
            env=probe.env, check=False)
    time.sleep(2.5)
    picked = probe.shot(wid, label + '-picked')
    return empty, picked


def one(args, label, binary, theme):
    probe = ink.Probe(args.output, label + '-' + theme, binary)
    probe.port = args.port
    # One shared config directory for every run: the window prints the herdr
    # socket's path, which holds the directory's name (docs/M243-U9.md §4).
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings(theme)
    try:
        empty, picked = open_frames(probe, args, label, binary)
        left, rows = empty_left(empty)
        prose = col.prose_left(picked)
        print('%-6s %-7s empty_left=%s (%d rows)  prose_left=%s  delta=%s'
              % (theme, label, left, rows, prose,
                 None if left is None or prose is None else left - prose), flush=True)
        return {'theme': theme, 'empty_left': left, 'rows': rows, 'prose_left': prose,
                'pane': [PANE_LEFT, PANE_RIGHT],
                'empty_shot': str(empty), 'picked_shot': str(picked)}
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

        if after['empty_left'] is None or after['prose_left'] is None:
            problems.append('%s: nothing to read in one of the two frames' % theme)
            continue
        gap = after['empty_left'] - PANE_LEFT
        if abs(after['empty_left'] - after['prose_left']) > 6:
            problems.append('%s: the empty pane starts at %d and the prose at %d — one screen '
                            'apart from the other' % (theme, after['empty_left'],
                                                      after['prose_left']))
        if gap < 40:
            problems.append('%s: the empty pane starts %d points from the pane edge — it is not '
                            'centred on the reading column' % (theme, gap))
        if abs(again['empty_left'] - after['empty_left']) > 2:
            problems.append('%s: the control run reads %d against %d — the display is moving'
                            % (theme, again['empty_left'], after['empty_left']))
        if abs(again['prose_left'] - after['prose_left']) > 2:
            problems.append('%s: the control prose reads %d against %d'
                            % (theme, again['prose_left'], after['prose_left']))

        if args.before:
            before = one(args, 'before', args.before, theme)
            results['before-' + theme] = before
            if before['empty_left'] is None or before['prose_left'] is None:
                problems.append('%s: nothing to read in the parent build' % theme)
                continue
            old_gap = before['empty_left'] - PANE_LEFT
            if old_gap > 25:
                problems.append('%s: the parent already starts %d points in — this probe is not '
                                'measuring the change' % (theme, old_gap))
            if abs(before['empty_left'] - before['prose_left']) < 20:
                problems.append('%s: in the parent the two screens read %d / %d — the gap this '
                                'round closes is not there' % (theme, before['empty_left'],
                                                               before['prose_left']))

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_EMPTY=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    suffix = '' if args.before else ' (no parent build: report only)'
    print('DESKTOP_EMPTY=PASS (the empty pane stands on the reading column the '
          'transcript uses, same window, control quiet)%s' % suffix)


if __name__ == '__main__':
    main()
