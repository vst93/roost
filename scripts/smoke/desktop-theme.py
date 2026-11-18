#!/usr/bin/env python3
"""U1: the three themes, switched from the settings panel in a real window.

The round's claim (docs/M154-U1.md) is that a person can pick black / white /
gray in the settings sheet, that the whole window changes at once, and that the
choice survives a restart. So the probe:

  * opens the real GTK window on the real `hermes serve` on this machine;
  * opens the settings sheet and clicks the segmented control's words, located
    by OCR — not by a coordinate typed here, so a moved control fails loudly
    instead of clicking the transcript;
  * measures the window's mean brightness in each theme and asserts the three
    are strictly ordered, in the sidebar *and* in the transcript: a palette that
    only repainted the panel cannot pass;
  * restarts the window on the same XDG_CONFIG_HOME and asserts it opens on the
    saved theme, with roost's own settings.json saying so;
  * starts a third window on a fresh config dir: the default is black, not
    whatever the last window used;
  * takes a 640-point-wide screenshot — this build's MinWidth, the narrowest it
    goes (phone widths belong to the mobile round).

Screenshots go to --output for a person to look at; the assertions are pixel
measurements and the settings file, and they decide the result.
"""

import argparse
import csv
from importlib import import_module
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')

# The sidebar's session area and the transcript's reading column, in the default
# 1100x800 window: the two surfaces a theme change has to reach.
SIDEBAR = (0, 200, 250, 560)
BODY = (300, 250, 700, 500)


def region_mean(image, box):
    """The mean luminance of a region, 0..1, as ImageMagick reads it."""
    x, y, w, h = box
    out = desktop.run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x, y),
                       '-colorspace', 'gray', '-format', '%[fx:mean]', 'info:'])
    return float(out.strip())


def words_in(window, name, crop=None, scale=4, psm='11'):
    """OCR the window (or a crop of it), with coordinates in window pixels.

    The UI's 13px words are below tesseract's comfort at 1x — it reads the
    display-size title and drops the rest — so every reading is an upscaled
    crop, and its boxes are divided back down.
    """
    image = window.capture(name)
    source, factor, origin = image, 1, (0, 0)
    if crop:
        x, y, w, h = crop
        source = window.args.output / (name + '-crop.png')
        desktop.run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x, y),
                     '+repage', '-resize', '%d%%' % (scale * 100),
                     '-colorspace', 'gray', '-auto-level', str(source)])
        factor, origin = scale, (x, y)
    raw = desktop.run(['tesseract', str(source), 'stdout', '--psm', psm, 'tsv'])
    rows = list(csv.DictReader(io.StringIO(raw), delimiter='\t',
                               quoting=csv.QUOTE_NONE))
    out = []
    for row in rows:
        text = (row.get('text') or '').strip()
        if not text:
            continue
        left = int(row['left']) // factor + origin[0]
        top = int(row['top']) // factor + origin[1]
        width = int(row['width']) // factor
        height = int(row['height']) // factor
        out.append((text, left + width // 2, top + height // 2))
    return out


def find_word(window, name, word, crops, scale=4):
    """The word's centre, from the first reading that finds it.

    `crops` are candidate regions, narrowest first: a control's own row reads
    cleanly when the rest of the sheet does not.
    """
    wanted = re.sub(r'\W', '', word).lower()
    for crop in crops:
        for text, x, y in words_in(window, name, crop, scale):
            if re.sub(r'\W', '', text).lower() == wanted:
                return x, y
    raise RuntimeError('the window does not show %r (see %s)'
                       % (word, window.args.output / (name + '.png')))


def click_word(window, name, word, crops, scale=4):
    x, y = find_word(window, name, word, crops, scale)
    window.click(x, y)
    print('ok clicked %r at %d,%d' % (word, x, y), flush=True)
    return x, y


# The sheet's reading column. The picker's own band is measured from the
# "Appearance" heading on every click, not typed: the note under the picker
# repeats the three words ("Black, white or gray: …"), and a whole-sheet search
# would find the sentence and click that instead of the control. The band is
# re-measured each time because a re-render may move the sheet's content.
SHEET = (255, 60, 800, 300)


def pick_theme(window, name, word):
    """Click one segment of the appearance picker, found by OCR."""
    _, heading = find_word(window, name, 'Appearance', [SHEET])
    band = (SHEET[0], heading + 8, SHEET[2], 44)
    x, y = find_word(window, name, word, [band], scale=6)
    window.click(x, y)
    print('ok clicked %r at %d,%d (under the heading at y=%d)' % (word, x, y, heading),
          flush=True)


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

    with tempfile.TemporaryDirectory(prefix='roost-theme-') as scratch:
        cfg = Path(scratch)
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=str(cfg), GDK_BACKEND='x11', GDK_SCALE='1',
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

            with desktop.Window(args, env, token, args.url, 'black') as window:
                window.see('01-black-sessions', 'Pick a session')
                black_side = region_mean(window.capture('01-black-sessions'), SIDEBAR)
                black_body = region_mean(window.capture('01-black-sessions'), BODY)
                print('ok black: sidebar %.4f, transcript %.4f'
                      % (black_side, black_body), flush=True)

                click_word(window, '02-sidebar', 'Settings', [(0, 60, 264, 200)])
                window.see('03-settings', 'Appearance')
                window.capture('03-settings')
                pick_theme(window, '04-gray-pick', 'Gray')
                time.sleep(0.4)
                gray_image = window.capture('05-gray')
                gray_side = region_mean(gray_image, SIDEBAR)
                gray_body = region_mean(gray_image, BODY)
                print('ok gray: sidebar %.4f, transcript %.4f'
                      % (gray_side, gray_body), flush=True)
                if not gray_side > black_side + 0.05:
                    raise RuntimeError('picking Gray did not brighten the sidebar: '
                                       '%.4f vs %.4f' % (gray_side, black_side))
                if not gray_body > black_body + 0.05:
                    raise RuntimeError('picking Gray did not reach the transcript: '
                                       '%.4f vs %.4f' % (gray_body, black_body))

                pick_theme(window, '06-white-pick', 'White')
                time.sleep(0.4)
                white_image = window.capture('07-white')
                white_side = region_mean(white_image, SIDEBAR)
                white_body = region_mean(white_image, BODY)
                print('ok white: sidebar %.4f, transcript %.4f'
                      % (white_side, white_body), flush=True)
                if not white_side > gray_side + 0.10:
                    raise RuntimeError('picking White did not brighten the sidebar: '
                                       '%.4f vs %.4f' % (white_side, gray_side))
                if not white_body > 0.5:
                    raise RuntimeError('the transcript is not on the white theme: %.4f'
                                       % white_body)

                # Close the sheet: the last screenshots are the window a person
                # works in, not the settings form.
                click_word(window, '08-done', 'Done', [(255, 60, 800, 120),
                                                       (255, 40, 800, 300)])
                window.see('09-white-transcript', 'Pick a session')
                closed = window.capture('10-white-sessions')
                # Measured with the sheet gone: this is the frame the restart
                # below is compared against (a sheet covers part of the sidebar).
                white_closed = region_mean(closed, SIDEBAR)
                print('ok white, sheet closed: sidebar %.4f' % white_closed, flush=True)

                # Narrow: the window's own minimum (main.go's MinWidth). The
                # screenshot is the window, not the 1280-point screen it sits
                # on, so the file really is a 640-point layout.
                desktop.run(['xdotool', 'search', '--name', 'roost', 'windowsize',
                             '640', '900'], env=window.env)
                time.sleep(0.8)
                narrow = window.capture('11-white-narrow')
                geometry = desktop.run(['xdotool', 'search', '--name', 'roost',
                                        'getwindowgeometry'], env=window.env)
                sizes = [int(line.split()[1].split('x')[0])
                         for line in geometry.splitlines()
                         if line.strip().startswith('Geometry:')
                         and 'x' in line.split()[1]
                         and int(line.split()[1].split('x')[0]) > 100]
                if 640 not in sizes:
                    raise RuntimeError('the window did not resize to 640 points: '
                                       + geometry.strip())
                desktop.run(['convert', str(narrow), '-crop', '640x900+0+0', '+repage',
                             str(window.args.output / '12-white-narrow-window.png')])
                print('ok narrow: the window is %d points wide; %s'
                      % (640, window.args.output / '12-white-narrow-window.png'),
                      flush=True)

            saved = json.loads((cfg / 'roost' / 'settings.json').read_text())
            theme = saved.get('ui', {}).get('theme')
            print('ok settings.json ui.theme = %r' % theme, flush=True)
            if theme != 'white':
                raise RuntimeError('the theme was not saved: %r' % theme)

            # A restart: same config dir, no clicks. It must open on white.
            with desktop.Window(args, env, token, args.url, 'restart') as window:
                window.see('12-restart-white', 'Pick a session')
                restart_side = region_mean(window.capture('12-restart-white'), SIDEBAR)
                print('ok restart: sidebar %.4f (white was %.4f)'
                      % (restart_side, white_closed), flush=True)
                if abs(restart_side - white_closed) > 0.02:
                    raise RuntimeError('the restart did not open on the saved theme: '
                                       '%.4f vs %.4f' % (restart_side, white_closed))

            # And a fresh config dir opens on black: the default is not whatever
            # the last window happened to use.
            with tempfile.TemporaryDirectory(prefix='roost-theme-default-') as fresh:
                fresh_env = dict(env, XDG_CONFIG_HOME=fresh)
                with desktop.Window(args, fresh_env, token, args.url, 'default') as window:
                    window.see('13-default-black', 'Pick a session')
                    default_side = region_mean(window.capture('13-default-black'), SIDEBAR)
                    print('ok fresh config: sidebar %.4f (black was %.4f)'
                          % (default_side, black_side), flush=True)
                    if abs(default_side - black_side) > 0.02:
                        raise RuntimeError('a fresh start is not on the default theme: '
                                           '%.4f vs %.4f' % (default_side, black_side))
        finally:
            desktop.stop(xvfb)

    print('DESKTOP_THEME_SMOKE=PASS; window, Xvfb stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
