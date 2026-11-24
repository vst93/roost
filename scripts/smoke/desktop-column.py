#!/usr/bin/env python3
"""M249-U15: the 760-point reading column, measured on the screen.

M248-U14 wrote `maxWidth: theme.columnWidth` into `app/transcript.asuka` and
said its own blind spot out loud: a nested `Column` with `grow: 1` can compile
and still draw the wrong thing — the compiler proves a prop exists, not that
the pane is 760 wide, that the composer is still inside the window, or that the
column is in the middle of the pane.

So the reading that decides is the one the screen gives: the widest *surface* in
the right-hand pane (the composer's field, or the tool result's block), measured
as the longest contiguous run of pixels that differ from that row's own
background. A column at 760 leaves two empty margins and a run of ~760; a column
at the pane's width leaves a run of ~900. Nothing in between is ambiguous, which
is why the thresholds below are two bands apart and not a tolerance.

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
from collections import Counter
from importlib import import_module
from pathlib import Path

from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')

# The window is 1280 wide and the sidebar is a fixed 340-point column, so the
# pane starts at 340 and ends at the window's own edge. One point of slack on
# the left for the pane's rim.
PANE_LEFT = 342


def window_height(shot):
    return Image.open(shot).height


def surfaces(shot, region, floor=6):
    """Every long run of "not this row's background", one entry per row.

    The background of a row is the colour most of that row is: the pane is a
    glass gradient, so a fixed colour would call one end of a row background and
    the other end ink. A run has to be contiguous — glyphs are many short runs,
    a surface is one long one.
    """
    img = Image.open(shot).convert('RGB')
    x0, y0, x1, y1 = region
    x1 = min(x1, img.width)
    y1 = min(y1, img.height)
    out = []
    for y in range(y0, y1):
        row = [img.getpixel((x, y)) for x in range(x0, x1)]
        if not row:
            continue
        modal = Counter(row).most_common(1)[0][0]
        best, start = None, None
        for i, px in enumerate(row + [modal]):
            far = (max(abs(px[0] - modal[0]), abs(px[1] - modal[1]),
                       abs(px[2] - modal[2])) > floor)
            if far and start is None:
                start = i
            elif not far and start is not None:
                if best is None or i - start > best[1] - best[0]:
                    best = (start, i)
                start = None
        if best is not None and best[1] - best[0] > 40:
            out.append({'y': y, 'left': x0 + best[0], 'right': x0 + best[1],
                        'width': best[1] - best[0]})
    return out


def widest(shot, region, floor=6):
    """The widest surface, as the row that has the longest run."""
    runs = surfaces(shot, region, floor)
    if not runs:
        return None
    runs.sort(key=lambda r: r['width'], reverse=True)
    return runs[0]


def ocr(probe, shot, box, tag):
    """The words inside `box`, read at 2x (as `Probe.words` does for the pane)."""
    img = Image.open(shot)
    crop = img.crop((box[0], box[1], min(box[2], img.width), min(box[3], img.height)))
    small = probe.out / ('%s-ocr-crop.png' % tag)
    big = probe.out / ('%s-ocr-big.png' % tag)
    crop.save(small)
    ink.run(['convert', str(small), '-resize', '200%', str(big)], env=probe.env, timeout=60)
    raw = ink.run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6'],
                  env=probe.env, timeout=180).stdout
    return raw.split()


def free_display():
    """A display number whose X socket is not on this machine right now."""
    for n in range(96, 88, -1):
        if not Path('/tmp/.X11-unix/X%d' % n).exists():
            return ':%d' % n
    raise SystemExit('no free X display left in :89..:96')


def find_word(probe, shot, word, tag, left_of=None):
    """The centre of a word on the whole window, from OCR at 2x.

    Not `Probe.words`: that one crops the right-hand pane by design (it reads
    the pane's two sentences), and the session row lives in the sidebar.
    """
    big = probe.out / ('%s-ocr.png' % tag)
    ink.run(['convert', str(shot), '-resize', '200%', str(big)], env=probe.env,
            check=False)
    raw = ink.run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  env=probe.env, check=False).stdout
    header = None
    for line in raw.splitlines():
        cols = line.split('\t')
        if header is None:
            header = cols
            continue
        if len(cols) != len(header):
            continue
        row = dict(zip(header, cols))
        text = (row.get('text') or '').strip().lower()
        if row.get('level') != '5' or word not in text:
            continue
        try:
            x = int(row['left']) // 2
            y = int(row['top']) // 2
            w = int(row['width']) // 2
            h = int(row['height']) // 2
        except (KeyError, ValueError):
            continue
        if left_of is not None and x >= left_of:
            continue          # the transcript can hold the same word
        return x + w // 2, y + h // 2
    return None


def open_session(probe, args, label, binary):
    """A window with the fixture's session open; returns (wid, shot)."""
    display = free_display()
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
    time.sleep(2.0)

    # Open the hub's session. The two local sections draw above the hub's list,
    # so its rows start below the fold (docs/M245-U11.md §4): scroll the sidebar
    # to its end and read the row off the screen rather than guess a y.
    spot = None
    for _ in range(3):
        ink.run(['xdotool', 'mousemove', '170', '500'], env=probe.env, check=False)
        ink.run(['xdotool', 'click', '--repeat', '40', '--delay', '40', '5'],
                env=probe.env, check=False)
        time.sleep(1.0)
        spot = find_word(probe, probe.shot(wid, label + '-list'), 'deploy',
                         label + '-list', left_of=PANE_LEFT)
        if spot is not None:
            break
    if spot is None:
        raise SystemExit('%s: the sidebar never showed the fixture session' % label)
    ink.run(['xdotool', 'mousemove', str(spot[0]), str(spot[1]), 'click', '1'],
            env=probe.env, check=False)
    time.sleep(2.5)
    return wid, probe.shot(wid, label + '-open')


def one(args, label, binary, theme):
    probe = ink.Probe(args.output, label + '-' + theme, binary)
    probe.port = args.port
    # Every run reads the *same* config directory: the window prints the herdr
    # socket's path, which contains the config directory's name, and two runs
    # would then differ in a sentence rather than in the column
    # (docs/M243-U9.md §4).
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings(theme)
    try:
        wid, shot = open_session(probe, args, label, binary)
        height = window_height(shot)
        # The toolbar (back / refresh / terminal) belongs to the window and sits
        # at the pane's own edge, so the reading starts under it; the last rows
        # hold the composer, which is part of the column.
        top = 40
        found = widest(shot, (PANE_LEFT, top, 1279, height - 2))
        if found is None:
            raise SystemExit('%s: no surface in the pane read at all' % label)
        # The composer's placeholder is the check that the column did not push
        # the composer out of the window. `Probe.words` stops at y 620 by design
        # (it reads the pane's two sentences), so the bottom band is read here.
        bottom = ocr(probe, shot, (PANE_LEFT, 700, 1279, height - 2), label + '-' + theme)
        composer = [w for w in bottom if ink.norm(w) in ('message', 'send')]
        reading = {'theme': theme, 'surface': found, 'pane_left': PANE_LEFT,
                   'window': [Image.open(shot).width, height],
                   'width': found['width'], 'left': found['left'],
                   'right': found['right'],
                   'centre': found['left'] + found['width'] // 2,
                   'composer': len(composer) >= 2, 'composer_words': composer[:6]}
        print('%s %-10s surface %d..%d w=%d at y=%d  composer=%s'
              % (theme, label, reading['left'], reading['right'], reading['width'],
                 found['y'], reading['composer_words']), flush=True)
        return reading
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
        before = None
        if args.before:
            before = one(args, 'before', args.before, theme)
            results['before-' + theme] = before

        if abs(after['width'] - again['width']) > 2:
            problems.append('%s: the control run is %d wide against %d — the display is moving'
                            % (theme, again['width'], after['width']))
        if not 700 <= after['width'] <= 790:
            problems.append('%s: the widest surface is %d points — not the 760 column'
                            % (theme, after['width']))
        if after['left'] - PANE_LEFT < 60:
            problems.append('%s: the column starts %d points from the pane edge — it is not centred'
                            % (theme, after['left'] - PANE_LEFT))
        centre_of_pane = (PANE_LEFT + after['window'][0]) // 2
        if abs(after['centre'] - centre_of_pane) > 25:
            problems.append('%s: the surface centres on %d against the pane\'s %d'
                            % (theme, after['centre'], centre_of_pane))
        if not after['composer']:
            problems.append('%s: the composer\'s own words are not on the screen' % theme)
        if before is not None:
            if before['width'] <= 860:
                problems.append('%s: the parent build reads %d wide — it was already a column, '
                                'so this probe is not measuring the change'
                                % (theme, before['width']))
            if before['left'] - PANE_LEFT > 60:
                problems.append('%s: the parent build already had %d points of margin'
                                % (theme, before['left'] - PANE_LEFT))

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_COLUMN=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    suffix = '' if args.before else ' (no parent build: report only)'
    print('DESKTOP_COLUMN=PASS (760 column, centred, composer in the window, '
          'control quiet)%s' % suffix)


if __name__ == '__main__':
    main()
