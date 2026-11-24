#!/usr/bin/env python3
"""M241-U7: pressing a session row anywhere on the card opens it.

The round makes one claim that no unit test can see: the card that lights up on
hover (and carries the open row's glass) *is* the press target, so pressing the
metadata line under the title — not only the title itself — opens the
conversation in the right-hand pane.

The claim is measured on the real window, with a real pointer, twice:

  * click the **title** line of a row that the hub listed (the control: both
    builds must open it, or the probe is clicking the wrong place);
  * click the **card's empty right-hand side**, on the title's line. The line
    under the title cannot answer this: the previous build's title `Button` is
    48 points tall and its box covers that line (measured — see §4 of
    docs/M241-U7.md), so pressing it presses the button on both builds.

The right-hand pane is the read-out, read from its own crop: before a session
is open it says "Pick a session"; after one opens it carries the fixture's
reply. Two readings, both required for "opened" — the offer gone *and* the
reply present. The untouched frame must read "not opened", which is what gives
the read its teeth. Run with `--before` and the same probe prints the previous
build's answer beside it.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke. The window, the hub and the settings come from `desktop-chosen.py`
(reused as a module, not copied): one description of how a roost window is
started in this repository.
"""

import argparse
import importlib.util
import json
import os
import signal
import socket
import sys
import time
import urllib.request
from pathlib import Path

from PIL import Image

HERE = Path(__file__).resolve().parent


def sibling(name):
    spec = importlib.util.spec_from_file_location(name.replace('.py', ''), str(HERE / name))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


chosen = sibling('desktop-chosen.py')

# The sidebar is a pinned 340-point column at the window's left edge
# (`theme.split()` is true from 720 points up, and app.asuka pins the column at
# 340 with a 16-point gap). Everything right of 380 is the transcript pane.
PANE_X = 380
# The fixture's assistant line, for every session it can read: it is in the
# transcript and nowhere else in the window. That makes it a *positive* read of
# "a conversation is open", instead of the absence of the empty state.
NEEDLE = 'waiting on you'


def pane_text(image, out):
    """What the right-hand pane says, OCR'd from that pane's own crop.

    The whole-frame pass (`Probe.rows`) does not read this pane's empty state:
    measured on a 1280x2500 window, the hero line is on screen (ink at
    x 404-618, y 182-205) and this crop reads "Pick a session", while the
    frame-wide pass returns no line for it at all — so the old read, which
    looked for that sentence in `Probe.rows`, read every press as "opened"
    (docs/M241-U7.md §4, run 3). A read that cannot see the pane cannot answer
    whether a press opened anything.
    """
    height = Image.open(str(image)).size[1]
    crop = out / (image.stem + '-pane.png')
    chosen.run(['convert', str(image), '-crop',
                '900x%d+%d+0' % (height, PANE_X), '+repage', '-resize', '250%', str(crop)],
               timeout=60)
    return chosen.run(['tesseract', str(crop), 'stdout', '-l', 'eng', '--psm', '6'],
                      timeout=120).stdout


def offers(lines_text):
    """Is the pane still asking to be given a conversation?"""
    return 'pick a session' in ' '.join(lines_text.lower().split())


def opened(lines_text):
    """Two readings, both required: the offer is gone *and* the reply is there."""
    low = ' '.join(lines_text.lower().split())
    return (not offers(low)) and NEEDLE in low


def excerpt(lines_text):
    return ' '.join(lines_text.split())[:180]


def metadata_line(lines, row, plain=False):
    """The line under a row's title, in the same column, within one row's height.

    Row anatomy: title (15 semibold), then the metadata line (status · agent ·
    count) `theme.space4` below it. 60 points is generous enough for the
    padding and tight enough not to reach the next row's title.

    `plain` asks for a row whose metadata line is *text* and not one of the
    card's own controls. A session that needs an answer draws `@ needs you` as
    a pressable badge on this line, and pressing it opens the session on **both**
    builds — measured here, where the previous build answered "opened" from that
    point. That badge is a legitimate second door into the row, so a probe that
    used it would be measuring the badge and not the card; the round's claim is
    about the metadata line of an ordinary row.
    """
    for line in lines:
        if line['x'] > 400 or line is row:
            continue
        if row['y'] + 6 < line['y'] < row['y'] + 60:
            if plain and 'needs you' in line['text'].lower():
                continue
            return line
    return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--label', required=True)
    # Both builds must press the *same* row: the two windows OCR a different
    # order out of the same list, and before this option the previous build
    # pressed "deploy the staging build" while this one pressed "quiet session
    # 1" (measured) — two different cards, so the numbers were not comparable.
    parser.add_argument('--title', help='the session row to press, by its hub title')
    args = parser.parse_args()

    probe = chosen.Probe(args)
    # A plain token for this probe: the placeholder the shared module carries is
    # substituted by the harness in *text*, and a run that disagrees about the
    # bytes reads as "the hub rejected the token" rather than as the thing being
    # measured. Both sides (the hub's `--token` and the settings file) take this
    # one string.
    probe.token = 'm241-probe-token-0123456789'
    repo = Path(__file__).resolve().parents[2]
    results = {}

    display = next(n for n in range(500, 600)
                   if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                   and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
    probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x2600x24',
                 '-nolisten', 'tcp'], 'xvfb')
    probe.env['DISPLAY'] = ':{0}'.format(display)
    deadline = time.monotonic() + 20
    while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
        if time.monotonic() > deadline:
            raise SystemExit('no X socket for :%d' % display)
        time.sleep(.2)
    probe.start(['openbox'], 'openbox')
    time.sleep(.8)

    try:
        chosen.run(['go', 'build', '-o', str(probe.out / 'fakehub'), './scripts/fakehub'],
                   cwd=str(repo))
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            port = s.getsockname()[1]
        probe.start([str(probe.out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '3'], 'fakehub')
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                request = urllib.request.Request(
                    'http://127.0.0.1:%d/api/v1/sessions' % port,
                    headers={'Authorization': 'Bearer ' + probe.token})
                with urllib.request.urlopen(request, timeout=2) as r:
                    sessions = json.loads(r.read().decode())
                break
            except Exception:
                time.sleep(.3)
        else:
            raise SystemExit('the hub never answered')
        titles = [s['title'] for s in sessions['sessions'] if s.get('title')]
        if not titles:
            raise SystemExit('the hub listed no titled session')
        results['titles'] = titles

        for binary, label in ((args.binary, args.label), (args.before, 'before')):
            if binary is None:
                continue
            probe.write_settings(port, 'black')
            before_ids = set(chosen.run(
                ['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                env=probe.env, check=False).stdout.split())
            log = probe.out / ('%s-window.log' % label)
            window = probe.start(['dbus-run-session', '--', str(binary)], '%s-window' % label)
            wid = probe.wait_window(window, log, before_ids)
            # Taller than the shared probe's 1280x1400: the sidebar draws a
            # section per source (this computer's Hermes, this computer's herdr,
            # then the hub), each with its own first-run form when it has no
            # rows — and the hub's rows were below the fold at 1400 (measured:
            # 30 OCR lines, "Connected · 4 sessions", not one row).
            chosen.run(['xdotool', 'windowsize', wid, '1280', '2500'], env=probe.env, check=False)
            time.sleep(1.5)
            chosen.run(['xdotool', 'mousemove', '--sync', '1390', '990'], env=probe.env, check=False)
            time.sleep(1.2)
            rest = probe.shot(wid, '%s-rest' % label)
            rest_text = pane_text(rest, probe.out)
            # Before any press the pane must *say* it has nothing open, or the
            # read has no teeth: a frame nothing was pressed on would otherwise
            # read as "opened" for free (that is exactly what the old read did).
            results['%s/rest_offers' % label] = offers(rest_text)
            results['%s/rest_said' % label] = excerpt(rest_text)
            lines = probe.rows(rest)
            row, meta = None, None
            for title in ([args.title] if args.title else titles):
                row = chosen.find_row(lines, title)
                meta = metadata_line(lines, row, plain=True) if row else None
                if row and meta:
                    results['%s/title' % label] = title
                    break
                row = None
            if row is None:
                (probe.out / ('%s-lines.json' % label)).write_text(json.dumps(lines, indent=2))
                raise SystemExit('no session row found in the sidebar (%d OCR lines, %s): %s'
                                 % (len(lines), probe.out / ('%s-lines.json' % label),
                                    [l['text'] for l in lines]))
            results['%s/row' % label] = {'title': row['text'], 'y': row['y'],
                                         'x': row['x'], 'right': row['right']}
            results['%s/meta' % label] = {'text': meta['text'], 'y': meta['y']} if meta else None

            # The control: a click on the title opens the row on both builds.
            title_point = (max(8, row['x'] + 24), row['y'] + max(6, row['h'] // 2))
            chosen.run(['xdotool', 'mousemove', '--sync', str(title_point[0]),
                        str(title_point[1])], env=probe.env, check=False)
            time.sleep(.4)
            chosen.run(['xdotool', 'click', '1'], env=probe.env, check=False)
            time.sleep(2.0)
            shot = probe.shot(wid, '%s-after-title' % label)
            text = pane_text(shot, probe.out)
            results['%s/title_click_opened' % label] = opened(text)
            results['%s/title_click_said' % label] = excerpt(text)

            # Fresh window: the point is a *first* press on an untouched list,
            # not a second press on a row that is already open (which would read
            # as "it opened" no matter what the card answers to).
            # The window this probe opened, and only it: `Probe.stop` would take
            # Xvfb and the hub down with it.
            try:
                os.killpg(window.pid, signal.SIGTERM)
                window.wait(timeout=5)
            except Exception:
                pass
            # Wait for the dead window to leave the X server before asking which
            # windows exist. The X server **reuses window ids**: measured in this
            # probe, the second window got the same id (6291461) as the first, so
            # a `before_ids` snapshot taken while the old window was still listed
            # excluded the new one and the 45 s wait timed out on a window that
            # was on screen the whole time.
            deadline = time.monotonic() + 10
            while chosen.run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                             env=probe.env, check=False).stdout.strip() and time.monotonic() < deadline:
                time.sleep(.3)
            before_ids = set(chosen.run(
                ['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                env=probe.env, check=False).stdout.split())
            window = probe.start(['dbus-run-session', '--', str(binary)], '%s-window2' % label)
            wid = probe.wait_window(window, probe.out / ('%s-window2.log' % label), before_ids)
            chosen.run(['xdotool', 'windowsize', wid, '1280', '2500'], env=probe.env, check=False)
            time.sleep(1.5)
            chosen.run(['xdotool', 'mousemove', '--sync', '1390', '990'], env=probe.env, check=False)
            time.sleep(1.2)
            rest2 = probe.shot(wid, '%s-rest2' % label)
            lines = probe.rows(rest2)
            row = chosen.find_row(lines, results['%s/title' % label])
            meta = metadata_line(lines, row, plain=True) if row else None
            if row is None:
                results['%s/card_click_opened' % label] = None
                results['%s/card_click_said' % label] = 'no row to press'
                continue
            # The card's own right-hand side, on the title's line: empty space in
            # the card, and — this is the point — horizontally outside the title.
            # The previous build's title `Button` carries `minHeight: 48`, whose box
            # reaches ~48 points below the title's top and therefore **covers the
            # metadata line**: pressing that line in the previous build presses the
            # button (measured here — `before/meta_click_opened` was true at
            # title y+35). So the metadata line cannot answer the round's question;
            # the card's empty side can, and it is the same claim: the card that
            # lights up on hover is the press target, not only the title.
            point = (min(320, max(row['right'] + 40, row['x'] + 120)), row['y'] + max(6, row['h'] // 2))
            results['%s/card_point' % label] = point
            chosen.run(['xdotool', 'mousemove', '--sync', str(point[0]), str(point[1])],
                       env=probe.env, check=False)
            time.sleep(.4)
            chosen.run(['xdotool', 'click', '1'], env=probe.env, check=False)
            time.sleep(2.0)
            shot = probe.shot(wid, '%s-after-card' % label)
            text = pane_text(shot, probe.out)
            results['%s/card_click_opened' % label] = opened(text)
            results['%s/card_click_said' % label] = excerpt(text)

        (probe.out / 'rowhit.json').write_text(json.dumps(results, indent=2))
        print(json.dumps(results, indent=2))
        after = results.get('%s/card_click_opened' % args.label)
        before = results.get('before/card_click_opened')
        fails = []
        if results.get('%s/rest_offers' % args.label) is not True:
            fails.append('the untouched pane does not read "Pick a session" (%r), so this probe '
                         'cannot tell an open pane from a closed one'
                         % (results.get('%s/rest_said' % args.label),))
        if results.get('%s/title_click_opened' % args.label) is not True:
            fails.append('the title click did not open a row even on this build; the probe is '
                         'pressing the wrong place')
        if after is not True:
            fails.append('pressing the card beside the title did not open the session')
        if args.before is not None and before is not False:
            fails.append('the previous build opened the session from the card as well, so this '
                         'round changed nothing there (read: %r)' % (before,))
        if args.before is not None and results.get('%s/title' % args.label) != results.get('before/title'):
            fails.append('the two builds pressed different rows (%r vs %r); the numbers are not '
                         'comparable — pass --title'
                         % (results.get('%s/title' % args.label), results.get('before/title')))
        print('ROW_HIT=' + ('PASS' if not fails else 'FAIL'))
        for f in fails:
            print('  - ' + f)
        sys.exit(0 if not fails else 1)
    finally:
        probe.stop()


if __name__ == '__main__':
    main()
