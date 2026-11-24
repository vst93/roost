#!/usr/bin/env python3
"""M246-U12: a control that cannot be pressed must not look like one that can.

The round's claim is about one pixel-level fact: the composer's Send button used
to be a bright liquid-glass pill **whether or not there was anything to send**.
`submit()` returns on an empty draft, so the loudest control on the screen was
inert while it kept its accent fill — and the same was true of every `disabled:`
control in the window (sending, stopping, a queued row's Send now / ✕, a Test or
Save in flight, Clear).

So the probe reads the composer twice from the same window:

  * **empty draft** — the after build must draw no bright fill at all in the
    composer band (docs/DESIGN.md §4: `hover` fill, `text3` glyph), while the
    before build still draws its pill;
  * **one word typed** — the after build must draw the pill again, at
    essentially the count the before build had, because the button is bound to
    the draft and not switched off for good.

"Bright" is a luminance floor, not a colour match: `liquid` is a gradient whose
middle stops are the accent tint at 0.72 alpha over the pane, so its interior is
a band of shades (~175 on the black palette), while the disabled fill is `hover`
(#1C1C20, ~28) and the disabled glyph is `text3` (#8C8C94, ~140). The floor sits
between them; the counts are printed with their bounding box so the number can
be checked against what it measured.

A control run of the same build twice must agree, or the two numbers say nothing
about two builds.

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

FLOOR = 150          # luminance floor between `hover` (28) and the pill (175)
LEFT = 360           # right of the 340-point sidebar plus its inset


def luma(px):
    return (px[0] * 299 + px[1] * 587 + px[2] * 114) // 1000


def bright(image, box):
    """Pixels over the floor in the Send button's own box, and where they are.

    The box is the button's, not the composer's: the placeholder and the typed
    word are `text2`/`text` (161 and 237 on this palette) and would count as
    "bright" in a band-wide read — the pill is the only thing in the button's box
    that is bright, and only while the button can be pressed.
    """
    im = Image.open(image).convert('RGB')
    px = im.load()
    hits = []
    for y in range(max(0, box[1]), min(im.height, box[3])):
        for x in range(max(LEFT, box[0]), min(im.width, box[2])):
            if luma(px[x, y]) >= FLOOR:
                hits.append((x, y))
    if not hits:
        return {'n': 0, 'box': None}
    xs = [p[0] for p in hits]
    ys = [p[1] for p in hits]
    return {'n': len(hits), 'box': [min(xs), min(ys), max(xs), max(ys)]}


def free_display():
    for n in range(120, 200):
        if not Path('/tmp/.X11-unix/X%d' % n).exists():
            return n
    raise SystemExit('no free X display in 120..199')


def click(x, y, env, then=1.2):
    ink.run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=env, check=False)
    time.sleep(then)


def find(shot, word, env, out, tag, left=False):
    """The centre of `word` in the sidebar, from OCR of the whole window.

    The row is found by its title, not by a coordinate: the sidebar draws two
    local sections above the hub's list, so where a hub row lands depends on
    what the machine has.
    """
    big = out / ('%s-ocr.png' % tag)
    ink.run(['convert', str(shot), '-resize', '200%', str(big)], env=env, check=False)
    raw = ink.run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  env=env, check=False).stdout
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
        if left and x >= LEFT:     # the transcript may hold the same word
            continue
        return x + w // 2, y + h // 2
    return None


def one(args, label, binary, port):
    probe = ink.Probe(args.output, label, binary)
    probe.port = port
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings('black')
    readings = {}
    try:
        display = ':%d' % free_display()
        probe.start(['Xvfb', display, '-screen', '0', '1400x1000x24'], 'xvfb')
        probe.env['DISPLAY'] = display
        time.sleep(1.5)
        probe.start(['openbox'], 'openbox')
        probe.start([str(args.output / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--no-pending'], 'hub')
        time.sleep(1.0)
        proc = probe.start([str(binary)], 'window')
        wid = probe.wait_window(proc, args.output / ('%s-window.log' % label))
        ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=probe.env, check=False)
        time.sleep(2.0)
        # Open the hub's session: the composer only exists inside one. The
        # sidebar draws the two local sections above the hub's list, so at any
        # window height the hub's rows start below the fold (docs/M245-U11.md
        # §4): scroll the sidebar to its end first, and read the row off the
        # screen rather than guessing a coordinate.
        def scroll_sidebar():
            ink.run(['xdotool', 'mousemove', '170', '500'], env=probe.env, check=False)
            ink.run(['xdotool', 'click', '--repeat', '40', '--delay', '40', '5'],
                    env=probe.env, check=False)
            time.sleep(1.0)
        spot = None
        for attempt in range(3):
            scroll_sidebar()
            spot = find(probe.shot(wid, label + '-list'), 'deploy', probe.env, args.output,
                        label, left=True)
            if spot is not None:
                break
        if spot is None:
            raise SystemExit('the sidebar never showed the fixture session')
        click(spot[0], spot[1], probe.env, 2.5)
        # The composer sits at the bottom of the right pane, and its Send button
        # is the **first** thing on the composer's row — the status sentence, when
        # there is one, grows to its right. So the button's box is the left end of
        # that row, above it the full-width field. Read off the window once
        # (measured on the black palette, 1280x900): the field's line sits at
        # y 760-780, the button's row at y 786-870, the button at x 416-578.
        # The OCR'd word "send" is *not* used to place the box: a transcript can
        # hold the same word, and the read then measures the transcript.
        region = (380, 785, 660, 870)
        readings['empty'] = bright(probe.shot(wid, label + '-empty'), region)
        print('%s empty  n=%d box=%s' % (label, readings['empty']['n'], readings['empty']['box']),
              flush=True)
        # The field spans the composer's width and sits above the button's row.
        click(800, 770, probe.env, 0.8)
        ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '40', 'hello'],
                env=probe.env, check=False)
        readings['typed'] = bright(probe.shot(wid, label + '-typed'), region)
        print('%s typed  n=%d box=%s' % (label, readings['typed']['n'], readings['typed']['box']),
              flush=True)
    finally:
        probe.stop()
        time.sleep(1.0)
    return readings


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])

    port = ink.free_port()
    after = one(args, 'after', args.binary, port)
    before = one(args, 'before', args.before, port)
    again = one(args, 'again', args.binary, port)
    (args.output / 'disabled.json').write_text(json.dumps(
        {'after': after, 'before': before, 'again': again}, indent=2))

    problems = []
    if after != again:
        problems.append('the control run of the same build differs (%s vs %s)' % (after, again))
    if after['empty']['n'] >= before['empty']['n'] // 4:
        problems.append('the empty composer is still bright: after %d px vs before %d px'
                        % (after['empty']['n'], before['empty']['n']))
    if before['empty']['n'] < 1500:
        problems.append('the before build never drew its pill (%d px)'
                        % before['empty']['n'])
    if after['typed']['n'] < before['empty']['n'] // 2:
        problems.append('typing a word did not bring the pill back: %d px vs %d px'
                        % (after['typed']['n'], before['empty']['n']))
    if problems:
        print('DESKTOP_DISABLED=FAIL', file=sys.stderr)
        for p in problems:
            print('  ' + p, file=sys.stderr)
        raise SystemExit(1)
    print('DESKTOP_DISABLED=PASS')


if __name__ == '__main__':
    main()
