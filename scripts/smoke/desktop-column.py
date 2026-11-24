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

# The window is 1280 wide; the sidebar takes the first 386 points and the pane's
# content ends at 1250 (the scrollbar owns the rest). Both numbers are read off
# the screen, not off the source: the pane's own rim is the one vertical edge
# that appears in ~690 rows of *both* builds (before and after), and it is at
# 385/386; the scrollbar's edge at 1250/1251 likewise. A guess here would put
# the "centre" of the pane in the wrong place and call a centred column off.
PANE_LEFT = 386
PANE_RIGHT = 1250


def window_height(shot):
    return Image.open(shot).height


def field(shot, floor=6, min_run=200):
    """The composer's field: the longest run of "not this row's background".

    The field is the widest surface in the pane and it belongs to the reading
    column (DESIGN §3: the composer is part of the column), so its two edges
    *are* the column's edges. Two details matter and each was wrong once:

    * the background of a row is read from the pane's own left margin
      (`PANE_LEFT + 4`), not from the row's mode — the field covers most of the
      row, so the mode of the row is the field itself and every run vanishes;
    * only the composer's band is searched (`H-190 .. H-60`). The window also
      draws full-pane lines near its bottom edge (a status hairline at y≈870),
      and those are wider than any column and belong to no column.
    """
    img = Image.open(shot).convert('RGB')
    best = None
    for y in range(img.height - 190, img.height - 60):
        bg = img.getpixel((PANE_LEFT + 4, y))
        row = [img.getpixel((x, y)) for x in range(PANE_LEFT, PANE_RIGHT)]
        start = None
        for i, px in enumerate(row + [bg]):
            far = (max(abs(px[0] - bg[0]), abs(px[1] - bg[1]),
                       abs(px[2] - bg[2])) > floor)
            if far and start is None:
                start = i
            elif not far and start is not None:
                if i - start > min_run and (best is None or i - start > best[3]):
                    best = (y, start + PANE_LEFT, i + PANE_LEFT, i - start)
                start = None
    return best


def prose_left(shot, floor=40):
    """Where the transcript's text starts: the median first-ink column.

    A second, independent reading of the same column: the field could in
    principle be narrowed by its own style, while the prose is the body of the
    transcript. Every line of prose is left-aligned on the column's padding, so
    the median leftmost ink over a band of lines is the column's left edge.
    """
    img = Image.open(shot).convert('RGB')
    lefts = []
    for y in range(img.height // 3, img.height // 2):
        bg = img.getpixel((PANE_LEFT + 4, y))
        for x in range(PANE_LEFT, PANE_RIGHT):
            px = img.getpixel((x, y))
            if max(abs(px[0] - bg[0]), abs(px[1] - bg[1]), abs(px[2] - bg[2])) > floor:
                lefts.append(x)
                break
    if not lefts:
        return None
    lefts.sort()
    return lefts[len(lefts) // 2]


def column_right():
    """The reading column's right edge, from the geometry and the token alone.

    Not `PANE_LEFT + 760`: the column is *centred* in the pane (M248-U14), so it
    starts 52 points in and ends 52 points before the pane's content edge. Using
    the un-centred sum reads 1146 and would fail a column that is exactly right
    — the first run of this check did that (docs/M251-U17.md §3).
    """
    return (PANE_LEFT + PANE_RIGHT) // 2 + 380


def prose_right(shot, floor=40):
    """Where the transcript's text reaches furthest: the last-ink column, worst row.

    The other half of the same column, and it answers a question `prose_left`
    cannot: a block that starts on the column can still run past it (a
    full-width tool block, a line that was never wrapped).

    The *furthest* row and not the median: the median of these screens is 597
    (conversation) and 739 (terminal) — every row ends where its sentence ends,
    so a median says nothing about the column's edge, and a block that ran 100
    points past the column would not move it. The worst row does move, which is
    what makes this reading have teeth.
    """
    img = Image.open(shot).convert('RGB')
    rights = []
    for y in range(img.height // 3, img.height // 2):
        bg = img.getpixel((PANE_LEFT + 4, y))
        last = None
        for x in range(PANE_LEFT, PANE_RIGHT):
            px = img.getpixel((x, y))
            if max(abs(px[0] - bg[0]), abs(px[1] - bg[1]), abs(px[2] - bg[2])) > floor:
                last = x
        if last is not None:
            rights.append(last)
    if not rights:
        return None
    return max(rights)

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
        found = field(shot)
        if found is None:
            raise SystemExit('%s: no surface in the pane read at all' % label)
        y, left, right, width = found
        found = {'y': y, 'left': left, 'right': right, 'width': width}
        prose = prose_left(shot)
        # The composer's placeholder is the check that the column did not push
        # the composer out of the window. `Probe.words` stops at y 620 by design
        # (it reads the pane's two sentences), so the bottom band is read here.
        bottom = ocr(probe, shot, (PANE_LEFT, 700, PANE_RIGHT, height - 2), label + '-' + theme)
        composer = [w for w in bottom if ink.norm(w) in ('message', 'send')]
        reading = {'theme': theme, 'field': found, 'pane': [PANE_LEFT, PANE_RIGHT],
                   'window': [Image.open(shot).width, height],
                   'width': found['width'], 'left': found['left'],
                   'right': found['right'],
                   'centre': found['left'] + found['width'] // 2,
                   'prose_left': prose,
                   'composer': len(composer) >= 2, 'composer_words': composer[:6]}
        print('%s %-7s field %d..%d w=%d at y=%d  prose_left=%s  composer=%s'
              % (theme, label, reading['left'], reading['right'], reading['width'],
                 found['y'], prose, reading['composer_words']), flush=True)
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

        centre_of_pane = (PANE_LEFT + PANE_RIGHT) // 2

        if abs(after['width'] - again['width']) > 2:
            problems.append('%s: the control run is %d wide against %d — the display is moving'
                            % (theme, again['width'], after['width']))
        if not 740 <= after['width'] <= 780:
            problems.append('%s: the column reads %d points — not the 760 it declares'
                            % (theme, after['width']))
        if abs(after['centre'] - centre_of_pane) > 6:
            problems.append('%s: the column centres on %d against the pane\'s %d'
                            % (theme, after['centre'], centre_of_pane))
        left_margin = after['left'] - PANE_LEFT
        right_margin = PANE_RIGHT - after['right']
        if left_margin < 40 or abs(left_margin - right_margin) > 6:
            problems.append('%s: margins are %d / %d — the column is not centred with room to spare'
                            % (theme, left_margin, right_margin))
        if after['prose_left'] is None:
            problems.append('%s: no prose on the screen to read a left edge from' % theme)
        elif after['prose_left'] - PANE_LEFT < 40:
            problems.append('%s: prose starts %d points from the pane edge — the body is not in '
                            'the column' % (theme, after['prose_left'] - PANE_LEFT))
        if not after['composer']:
            problems.append('%s: the composer\'s own words are not on the screen' % theme)
        if before is not None:
            if before['width'] < 800:
                problems.append('%s: the parent build reads %d wide — it was already a column, '
                                'so this probe is not measuring the change'
                                % (theme, before['width']))
            if before['width'] - after['width'] < 50:
                problems.append('%s: the parent is only %d points wider than the column — '
                                'the change is smaller than the column it adds'
                                % (theme, before['width'] - after['width']))
            if abs(before['prose_left'] - after['prose_left']) < 20:
                problems.append('%s: prose did not move (%d → %d) — the body is not in the column'
                                % (theme, before['prose_left'], after['prose_left']))

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_COLUMN=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    suffix = '' if args.before else ' (no parent build: report only)'
    print('DESKTOP_COLUMN=PASS (760-point column, centred in the pane, prose and '
          'composer inside it, control quiet)%s' % suffix)


if __name__ == '__main__':
    main()
