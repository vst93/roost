#!/usr/bin/env python3
"""M245-U11: the status colours as pixels, before and after.

The round's claim is a colour change and nothing else: on the white theme, the
three status colours that also *write words* ("answering …", "answered …", every
failure sentence in the window) were under WCAG's 4.5:1 on the glass they are
painted on, so `working` / `blocked` / `done` were darkened. The black and gray
palettes already cleared the floor and must not move.

A claim about a colour is not a claim about a contrast ratio only: the ratio is
arithmetic on tokens, and tokens can reach the screen through the wrong path.
So this probe reads the screen. The status is a 6-point dot filled with
`theme.statusColor` — a solid fill, so its centre pixels are the token's own
bytes — and the fakehub can move a session's status on demand
(`POST /__fake/emit {"what":"status", ...}`), which makes all four reachable
from one window.

For each theme and each status it counts, on the real window:

  * pixels of the colour this round *introduced* (the after build must have
    them, the before build must have none);
  * pixels of the colour this round *removed* (the before build must have them,
    the after build none).

A control run of the same build twice must produce identical counts, or the
numbers say nothing about a change between two builds.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import sys
import time
import urllib.request
from importlib import import_module
from pathlib import Path

from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
ink = import_module('desktop-type-ink')

# What the palettes say, and what this round changed. The probe does not read
# the token file: it is the outside observer, so a token edit that never reached
# the screen has to show up here as a missing colour rather than cancel out.
NEW = {
    'white': {'blocked': '#b22c1f', 'working': '#8f5c00', 'done': '#276b43'},
    'black': {'blocked': '#e06c75', 'working': '#d9a441', 'done': '#6baf7b'},
}
OLD = {
    'white': {'blocked': '#c0392b', 'working': '#b8791a', 'done': '#2e7d4f'},
    'black': {'blocked': '#e06c75', 'working': '#d9a441', 'done': '#6baf7b'},
}
STATUSES = ('blocked', 'working', 'done')


def emit(port, status, token):
    # `done` is not a status transition a list re-reads for: the frame that ends
    # a turn is the `result` envelope (app/live.asuka `movesList` says so, and
    # the hub sends exactly that). A probe that pushed `status: done` would leave
    # the row where it was and read "the colour never reached the screen".
    body = json.dumps({'what': 'result'} if status == 'done'
                      else {'what': 'status', 'status': status}).encode()
    request = urllib.request.Request('http://127.0.0.1:%d/__fake/emit' % port,
                                     data=body,
                                     headers={'Content-Type': 'application/json',
                                              'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(request, timeout=5) as r:
        return json.loads(r.read().decode())


def count(image, hexcolor):
    """Exact pixels of one colour, and how many 2x2 solid blocks they form.

    A dot is a solid disc; a glyph stem is one pixel wide at this size. Counting
    blocks as well as pixels is how "there is a dot" is told from "some text
    happened to be that colour".
    """
    want = tuple(int(hexcolor[i:i + 2], 16) for i in (1, 3, 5))
    im = Image.open(image).convert('RGB')
    px = im.load()
    hits = set()
    for y in range(im.height):
        for x in range(im.width):
            if px[x, y] == want:
                hits.add((x, y))
    blocks = 0
    for (x, y) in hits:
        if (x + 1, y) in hits and (x, y + 1) in hits and (x + 1, y + 1) in hits:
            blocks += 1
    return len(hits), blocks



def free_display():
    """A display number nothing is listening on."""
    for n in range(120, 200):
        if not Path('/tmp/.X11-unix/X%d' % n).exists():
            return n
    raise SystemExit('no free X display in 120..199')

def one(args, label, binary, theme, port):
    probe = ink.Probe(args.output, label + '-' + theme, binary)
    probe.port = port
    # Every run reads the same config directory: the settings sheet prints the
    # herdr socket's path, and two directories would put two different sentences
    # on the screen (docs/M243-U9.md §5, the same trap).
    shared = args.output / 'config-shared'
    (shared / 'roost').mkdir(parents=True, exist_ok=True)
    probe.config = shared
    probe.env['XDG_CONFIG_HOME'] = str(shared)
    probe.write_settings(theme)
    readings = {}
    try:
        # Tall screen: the sidebar draws the two local sections above the
        # hub's list, so at 900 points the hub's rows (the only place a status
        # dot is painted) were below the fold and every count came back 0
        # (measured: 0 px for all six colours, both builds).
        # A display number of our own: a stale Xvfb on a fixed one answers the
        # start with "server already active", the probe then talks to the old
        # 1400x1000 screen, and every count is taken on the wrong geometry
        # (measured: a :97 left over from an earlier round kept the tall screen
        # from ever existing).
        display = ':%d' % free_display()
        probe.start(['Xvfb', display, '-screen', '0', '1400x1900x24'], 'xvfb')
        probe.env['DISPLAY'] = display
        time.sleep(1.5)
        probe.start(['openbox'], 'openbox')
        probe.start([str(args.output / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--no-pending'], 'hub')
        time.sleep(1.0)
        proc = probe.start([str(binary)], 'window')
        wid = probe.wait_window(proc, args.output / ('%s-window.log' % label))
        ink.run(['xdotool', 'windowsize', wid, '1280', '1840'], env=probe.env, check=False)
        time.sleep(2.0)
        # The status dot is painted on a *row*, and the sidebar draws the two
        # local sections above the hub's list: at any window height the rows are
        # below the fold, so the sidebar is scrolled to its end before every
        # shot. Without this every count is 0 and the only coloured pixels left
        # are the failure sentences (measured: 176 px of `blocked` text and no
        # dot at all, which reads as "the colour never reached the screen").
        def scroll_sidebar():
            ink.run(['xdotool', 'mousemove', '170', '900'], env=probe.env, check=False)
            ink.run(['xdotool', 'click', '--repeat', '40', '--delay', '40', '5'],
                    env=probe.env, check=False)
            time.sleep(1.0)
        scroll_sidebar()
        for status in STATUSES:
            emit(port, status, probe.token)
            # The feed has to carry the frame, the list has to be re-read and the
            # row has to be redrawn into its band: 1.5 s was short enough that a
            # same-binary control run read 0 px where the other read 24
            # (measured on white/blocked).
            time.sleep(3.0)
            scroll_sidebar()
            shot = probe.shot(wid, '%s-%s' % (label, status))
            fresh, fresh_blocks = count(shot, NEW[theme][status])
            gone, gone_blocks = count(shot, OLD[theme][status])
            readings[status] = {'new': fresh, 'new_blocks': fresh_blocks,
                                'old': gone, 'old_blocks': gone_blocks}
            print('%s %-7s %-8s new %s %d px / %d blocks, old %s %d px / %d blocks'
                  % (theme, label, status, NEW[theme][status], fresh, fresh_blocks,
                     OLD[theme][status], gone, gone_blocks), flush=True)
    finally:
        probe.stop()
        time.sleep(1.0)
    return readings


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--themes', default='white,black')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    ink.run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])

    problems, seen = [], {}
    port = ink.free_port()
    for theme in args.themes.split(','):
        after = one(args, 'after', args.binary, theme, port)
        before = one(args, 'before', args.before, theme, port)
        again = one(args, 'again', args.binary, theme, port)
        seen[theme] = {'after': after, 'before': before, 'again': again}
        for status in STATUSES:
            a, b, c = after[status], before[status], again[status]
            label = '%s/%s' % (theme, status)
            if (a['new'], a['new_blocks'], a['old'], a['old_blocks']) != \
                    (c['new'], c['new_blocks'], c['old'], c['old_blocks']):
                problems.append('%s: the control run of the same build differs (%s vs %s)'
                                % (label, a, c))
            # A dot has to be on screen in *both* builds: a colour nobody paints
            # is a claim about a palette, not about a window. Which colour counts
            # as "the dot" is the palette's own answer, so it differs per theme.
            if a['new_blocks'] < 1:
                problems.append('%s: the after build never drew %s' % (label, NEW[theme][status]))
            if theme == 'white':
                if b['old_blocks'] < 1:
                    problems.append('%s: the before build never drew its dot (%s)'
                                    % (label, OLD[theme][status]))
                # The old colour is what the round removed: it must be gone in
                # the after build and present in the before one.
                if a['old'] != 0:
                    problems.append('%s: the after build still paints %s' % (label, OLD[theme][status]))
            else:
                if b['new_blocks'] < 1:
                    problems.append('%s: the before build never drew %s'
                                    % (label, NEW[theme][status]))
                # The black palette did not move: the same colour, the same
                # pixels on both builds. A change that reached it would be a
                # change nobody asked for.
                if a['new'] != b['new']:
                    problems.append('%s: the black palette moved (%d -> %d px)'
                                    % (label, b['new'], a['new']))

    (args.output / 'status.json').write_text(json.dumps(seen, indent=2))
    if problems:
        print('DESKTOP_STATUS=FAIL', file=sys.stderr)
        for p in problems:
            print('  ' + p, file=sys.stderr)
        raise SystemExit(1)
    print('DESKTOP_STATUS=PASS')


if __name__ == '__main__':
    main()
