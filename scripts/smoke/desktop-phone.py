#!/usr/bin/env python3
"""U3: the phone rules in a real GTK window, at this build's narrowest width.

The contract (refactor-roost-ui.md §2.3) has three facts about a narrow window,
and `scripts/smoke/mobile.mjs` holds them in Chromium at 393×852 — a browser, not
the desktop build. This probe asks the same three of the shipped binary, at 640
points, which is the narrowest a desktop window goes (main.go's MinWidth) and
below the 700-point phone breakpoint:

  * 不许纯黑底: the window's backdrop is brighter than #0a0a0a;
  * 底部主操作区避开系统栏: the composer card ends at least 96 points above the
    window's content bottom (the clearance a phone's gesture bar needs);
  * 功能区之间要有色调区分: the header strip, the transcript field and the
    composer card are three different tones.

Every number is a pixel measurement of a real window on a real `hermes serve`;
the screenshot is for a person to look at, the assertions decide the result. It
never writes outside --output and its own temporary config directory, never types
into the composer and never sends a turn.
"""

import argparse
from importlib import import_module
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')

# The narrow width: main.go's MinWidth, and under theme.go's phoneWindow (700).
NARROW = 640
# §2.3's clearance, and the contract's "not black" floor (#0a0a0a is 10/255).
CLEARANCE = 96
BLACK_FLOOR = 10


def pixel(image, x, y):
    out = desktop.run(['convert', str(image), '-crop', '1x1+%d+%d' % (x, y), '+repage',
                       '-depth', '8', '-format', '%[hex:p{0,0}]', 'info:'])
    hexv = out.strip()[:6]
    return tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))


def luma(rgb):
    r, g, b = rgb
    return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255


def rgb_hex(rgb):
    return '#%02X%02X%02X' % rgb


def tallest_span(image, x, y0, y1):
    """The tallest run of one colour in a column: a surface's body."""
    raw = desktop.run(['convert', str(image), '-crop', '1x%d+%d+%d' % (y1 - y0, x, y0),
                       '+repage', '-depth', '8', 'txt:-'])
    spans, prev, start = {}, None, None
    rows = []
    for line in raw.splitlines()[1:]:
        if ':' not in line or '#' not in line:
            continue
        pos, rest = line.split(':', 1)
        hexv = rest.split('#')[1][:6]
        rgb = tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))
        rows.append((int(pos.split(',')[1]) + y0, rgb))
    for i, (y, rgb) in enumerate(rows):
        if rgb != prev:
            if prev is not None and start is not None:
                spans[prev] = spans.get(prev, 0) + (y - start)
            prev, start = rgb, y
    if prev is not None and start is not None:
        spans[prev] = spans.get(prev, 0) + (rows[-1][0] + 1 - start)
    if not spans:
        raise RuntimeError('empty column')
    return max(spans, key=spans.get)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--url', default='http://127.0.0.1:9119')
    parser.add_argument('--token-file', type=Path,
                        default=Path.home() / '.hermes/secrets/dashboard-session-token')
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    args.output = args.output.resolve()
    for executable in ['Xvfb', 'xdotool', 'import', 'convert', 'tesseract']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    token = args.token_file.read_text().strip()
    if not token:
        parser.error('empty token file')
    args.output.mkdir(parents=True, exist_ok=False)

    with tempfile.TemporaryDirectory(prefix='roost-phone-') as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=scratch, GDK_BACKEND='x11', GDK_SCALE='1',
                   GDK_DPI_SCALE='1')
        readfd, writefd = os.pipe()
        with (args.output / 'xvfb.log').open('w') as log:
            xvfb = subprocess.Popen(['Xvfb', '-displayfd', str(writefd), '-screen',
                                     '0', '1280x900x24', '-nolisten', 'tcp'],
                                    pass_fds=(writefd,), stdout=log, stderr=log,
                                    start_new_session=True)
        os.close(writefd)
        try:
            with os.fdopen(readfd) as pipe:
                env['DISPLAY'] = ':' + pipe.readline().strip()
            with desktop.Window(args, env, token, args.url, 'narrow') as window:
                window.see('01-narrow', 'Pick a session')
                # The window is 1100×800 when it opens (main.go); narrow it to
                # the build's minimum and let the layout settle. xdotool's
                # windowsize takes width then height.
                wid = window_rect(env)[0]
                desktop.run(['xdotool', 'windowsize', str(wid), str(NARROW), '800'],
                            env=env)
                desktop.until(lambda: window_rect(env)[3] <= NARROW + 40,
                              'the window narrowed', 10)
                time.sleep(1.0)
                image = window.capture('02-narrow')
                _, x, y, width, height = window_rect(env)
                print('ok window %dx%d at %d,%d' % (width, height, x, y), flush=True)

                # The transcript's field: the column's most common colour in the
                # middle band (between the header and the composer).
                field = tallest_span(image, x + width // 2, y + 60, y + height - 220)
                if luma(field) <= BLACK_FLOOR / 255.0:
                    raise RuntimeError('the narrow window\'s backdrop is %s, not '
                                       'brighter than #0a0a0a' % rgb_hex(field))
                print('ok backdrop %s (luma %.3f) is brighter than #0a0a0a'
                      % (rgb_hex(field), luma(field)), flush=True)

                # The composer: the tallest non-field stretch in the lower part
                # of the column, measured from the pixels (the card's height
                # changes with its content).
                card_top, card_bottom, card_rgb = lower_box(image, x, y, width, height, field)
                gap = y + height - card_bottom
                print('ok composer %s y=%d..%d, %d points above the window\'s bottom'
                      % (rgb_hex(card_rgb), card_top, card_bottom, gap), flush=True)
                if gap < CLEARANCE:
                    raise RuntimeError('the composer ends %d points above the window, '
                                       'under the %d-point clearance' % (gap, CLEARANCE))

                # The header strip: the band just above the field, inside the
                # content (the window's own GTK title bar is not the app's). A
                # phone paints it; a desktop leaves it transparent, so this is
                # also the check that the phone layout is the one on screen.
                # The header strip is the first painted band under the app's own
                # content top: the tallest run at the top of the column is the
                # strip, the second is the field.
                header = strip_colour(image, x + width // 2, y, y + height)
                print('ok tones: header %s / field %s / composer %s'
                      % (rgb_hex(header), rgb_hex(field), rgb_hex(card_rgb)), flush=True)
                if len({header, field, card_rgb}) != 3:
                    raise RuntimeError('the header, the field and the composer are not '
                                       'three tones: %s / %s / %s'
                                       % (rgb_hex(header), rgb_hex(field), rgb_hex(card_rgb)))
                # The negative control: the same build, widened past the
                # breakpoint, must *not* paint a strip and must *not* keep the
                # clearance — otherwise "three tones" would pass on any window and
                # the number would prove nothing about the phone layout.
                desktop.run(['xdotool', 'windowsize', str(wid), '1100', '800'], env=env)
                desktop.until(lambda: window_rect(env)[3] >= 1000,
                              'the window widened', 10)
                # The app lays out again on the environment event, which is a
                # frame after the resize: capture after it settles, or the shot
                # is the narrow layout in a wide window.
                desktop.until(lambda: True, 'settle', 1)
                time.sleep(1.0)
                wide = window.capture('03-wide')
                _, wx, wy, ww, wh = window_rect(env)
                wide_field = tallest_span(wide, wx + ww // 2, wy + 60, wy + wh - 220)
                wide_strip = strip_colour(wide, wx + ww // 2, wy, wy + wh)
                wide_top, wide_bottom, wide_card = lower_box(wide, wx, wy, ww, wh, wide_field)
                wide_gap = wy + wh - wide_bottom
                print('ok wide window %dx%d: strip %s / field %s, composer ends %d points '
                      'above the bottom' % (ww, wh, rgb_hex(wide_strip), rgb_hex(wide_field),
                                            wide_gap), flush=True)
                if wide_strip != wide_field:
                    raise RuntimeError('the desktop window paints a header strip (%s vs %s): '
                                       'the phone layout is on at %d points'
                                       % (rgb_hex(wide_strip), rgb_hex(wide_field), ww))
                if wide_gap >= CLEARANCE:
                    raise RuntimeError('the desktop window keeps the phone clearance (%d '
                                       'points, window %dx%d)' % (wide_gap, ww, wh))
                print('PHONE_WINDOW=PASS (%dx%d narrow, %dx%d wide, %s)'
                      % (width, height, ww, wh, args.output), flush=True)
        finally:
            desktop.stop(xvfb)


def window_rect(env):
    """The real window's box: (id, x, y, width, height), >100 points across."""
    ids = desktop.run(['xdotool', 'search', '--name', 'roost'], env=env).split()
    for wid in ids:
        geometry = desktop.run(['xdotool', 'getwindowgeometry', wid], env=env)
        position = [line for line in geometry.splitlines() if 'Position' in line][0]
        size = [line for line in geometry.splitlines() if 'Geometry' in line][0]
        x, y = (int(v) for v in position.split()[1].rstrip(',').split(','))
        w, h = (int(v) for v in size.split()[1].split('x'))
        if w > 100 and h > 100:
            return wid, x, y, w, h
    raise RuntimeError('no roost window with a real size: %r' % (ids,))


def strip_colour(image, x, y0, y1):
    """The header strip's fill: the second-tallest run of one colour in the whole
    column. The tallest is the transcript's field; the strip is a shorter band
    at the top of it (a desktop leaves it transparent, so there it *is* the
    field, which is the difference this reads)."""
    raw = desktop.run(['convert', str(image), '-crop', '1x%d+%d+%d' % (y1 - y0, x, y0),
                       '+repage', '-depth', '8', 'txt:-'])
    rows = []
    for line in raw.splitlines()[1:]:
        if ':' not in line or '#' not in line:
            continue
        pos, rest = line.split(':', 1)
        hexv = rest.split('#')[1][:6]
        rows.append((int(pos.split(',')[1]) + y0,
                     tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))))
    spans, prev, start = [], None, None
    for yy, rgb in rows:
        if rgb != prev:
            if prev is not None:
                spans.append((start, yy - 1, prev))
            prev, start = rgb, yy
    if prev is not None:
        spans.append((start, rows[-1][0], prev))
    if len(spans) < 2:
        raise RuntimeError('the column has one colour: no strip, no field')
    ordered = sorted(spans, key=lambda s: s[1] - s[0], reverse=True)
    # The strip is painted at the app's top; take the first long run that starts
    # in the upper tenth of the window and is not the field itself.
    field = ordered[0][2]
    for span in ordered:
        if span[0] < y0 + (y1 - y0) // 8 and span[2] != field and span[1] - span[0] >= 20:
            return span[2]
    return field


def lower_box(image, x, y, width, height, field):
    """The composer card: the tallest stretch in the lower third that is not the
    field's colour, as (top, bottom, rgb)."""
    column = x + width // 2
    y0, y1 = y + height // 2, y + height - 4
    raw = desktop.run(['convert', str(image), '-crop', '1x%d+%d+%d' % (y1 - y0, column, y0),
                       '+repage', '-depth', '8', 'txt:-'])
    rows = []
    for line in raw.splitlines()[1:]:
        if ':' not in line or '#' not in line:
            continue
        pos, rest = line.split(':', 1)
        hexv = rest.split('#')[1][:6]
        rows.append((int(pos.split(',')[1]) + y0,
                     tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))))
    spans, prev, start = [], None, None
    for yy, rgb in rows:
        if rgb != prev:
            if prev is not None and prev != field:
                spans.append((start, yy - 1, prev))
            prev, start = rgb, yy
    if prev is not None and prev != field:
        spans.append((start, rows[-1][0], prev))
    spans = [s for s in spans if s[1] - s[0] >= 40]
    if not spans:
        raise RuntimeError('no composer card under the field (field %s)' % rgb_hex(field))
    return max(spans, key=lambda s: s[1] - s[0])


if __name__ == '__main__':
    main()
