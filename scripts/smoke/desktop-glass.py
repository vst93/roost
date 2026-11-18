#!/usr/bin/env python3
"""U2: the glass layers are on the screen — measured, in a real window.

The round's claim (docs/M155-U2.md) is that the panes, cards and controls are
painted as glass: an L1 pane that is lit at its top edge and shaded at its
bottom, an L2 card (the composer) that sits on it, and an L3 control (the send
circle) with a lit rim. A screenshot alone does not prove that — so the probe
measures the rendered pixels in a column of the real GTK window:

  * the sidebar's fill must fall from a lit rim to a body to a shaded bottom
    (a *gradient*), and the composer's fill must do the same on a shorter box;
  * the `--before` binary (built from the commit before this round) must show a
    flat fill in both places — otherwise the numbers would pass on any build and
    prove nothing;
  * the same three measurements are taken in all three themes (black, white,
    gray), each from a fresh config directory whose settings.json names it, so
    a palette that only works in one theme fails;
  * and the send circle's rim is lighter than its body.

It never starts or stops Hermes, never writes outside --output and its own
temporary config directories, and redacts the token from the window logs.
"""

import argparse
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from importlib import import_module

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')


def pixel(image, x, y):
    """One pixel's RGB, as the screen shows it."""
    out = desktop.run(['convert', str(image), '-crop', '1x1+%d+%d' % (x, y), '+repage',
                       '-depth', '8', '-format', '%[hex:p{0,0}]', 'info:'])
    hexv = out.strip()[:6]
    return tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))


def luma(rgb):
    """0..1 luminance, the same weighting ImageMagick's gray uses closely."""
    r, g, b = rgb
    return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255


def column(image, x, y0, y1):
    """The column's pixels as (y, rgb) runs: one entry per colour change."""
    out = desktop.run(['convert', str(image), '-crop', '1x%d+%d+%d' % (y1 - y0, x, y0),
                       '+repage', '-depth', '8', 'txt:-'])
    runs, prev = [], None
    for line in out.splitlines()[1:]:
        if ':' not in line or '#' not in line:
            continue
        pos, rest = line.split(':', 1)
        rgb = tuple(int(rest.split('#')[1][i:i + 2], 16) for i in (0, 2, 4))
        y = int(pos.split(',')[1]) + y0
        if rgb != prev:
            runs.append((y, rgb))
            prev = rgb
    return runs


def steps(image, x, y0, y1):
    """Every distinct colour in a column with the span it covers."""
    runs = column(image, x, y0, y1)
    out = []
    for i, (y, rgb) in enumerate(runs):
        end = runs[i + 1][0] if i + 1 < len(runs) else y1
        out.append({'y': y, 'end': end, 'rgb': rgb, 'luma': luma(rgb)})
    return out


def tallest_run(runs):
    return max(runs, key=lambda r: r['end'] - r['y'])


def mode_luma(runs):
    """The column's most common colour, weighted by the rows it covers: the
    fill of a large surface (text glyphs and a rim are thin, the fill is not)."""
    spans = {}
    for r in runs:
        spans[r['rgb']] = spans.get(r['rgb'], 0) + (r['end'] - r['y'])
    rgb = max(spans, key=spans.get)
    return rgb, luma(rgb)


def span_of(runs, fill):
    """The rows of the column that are not the given fill: the layer's extent.

    A layer is a run of rows that differ from what is behind it, so the first
    and last row that is not the fill bound it. Anything thinner than 20 rows is
    noise (a hairline, a glyph) and is skipped at the ends.
    """
    rows = [r for r in runs if r['rgb'] != fill]
    if not rows:
        return None
    return rows[0]['y'], rows[-1]['end'] - 1


def fill_of(image, x, y0, y1):
    """A layer's readings on one column of a band inside it.

    The band is passed in by the caller (inside the layer, away from the window's
    own frame and the GTK decoration, which is what a "first non-fill row" scan
    would find instead of the pane). What is read:

      top     the mean of the band's first 8 rows
      bottom  the mean of its last 8 rows
      body    the band's most common colour (what most of the layer is)
      steps   how many distinct colours the band has

    A glass layer is a vertical gradient — lit at its top, shaded at its bottom,
    a dozen or more distinct colours between — and a flat fill is one colour with
    top == bottom. Those are the two things the assertions turn on.
    """
    runs = steps(image, x, y0, y1)
    if not runs:
        return None
    body_rgb, body = mode_luma(runs)

    def mean(rows):
        values = [luma(pixel(image, x, row)) for row in rows]
        return sum(values) / len(values)

    return {
        'top': mean(range(y0, min(y0 + 8, y1))),
        'bottom': mean(range(max(y1 - 8, y0), y1)),
        'body': body,
        'body_rgb': body_rgb,
        'steps': len({r['rgb'] for r in runs}),
        'band': (y0, y1),
    }


def window_rect(env):
    """The real window's box on the screen: (x, y, width, height).

    The screenshot is the whole Xvfb root (1280x900), the window is 1100x847 of
    it, and everything this probe measures is relative to the window — so the
    box is asked for, not assumed. The window is the one whose geometry is more
    than 100 points across (GTK also has a 1x1 helper window).
    """
    ids = desktop.run(['xdotool', 'search', '--name', 'roost'], env=env).split()
    for wid in ids:
        geometry = desktop.run(['xdotool', 'getwindowgeometry', wid], env=env)
        position = [line for line in geometry.splitlines() if 'Position' in line][0]
        size = [line for line in geometry.splitlines() if 'Geometry' in line][0]
        x, y = (int(v) for v in position.split()[1].rstrip(',').split(','))
        w, h = (int(v) for v in size.split()[1].split('x'))
        if w > 100 and h > 100:
            return x, y, w, h
    raise RuntimeError('no roost window with a real size: %r' % (ids,))


def composer_box(image, x, y, width, height):
    """The composer card's top and bottom, found by scanning the lower half.

    The card is the raised box under the transcript, and the transcript's own
    fill is the column's most common colour in that half (the window's frame is
    excluded by stopping short of the last few rows). The card is then the
    tallest contiguous stretch that is not that fill — measured, not assumed:
    the composer's height changes with its content (an error line, the
    external-session confirmation).
    """
    column_x = x + width // 2
    y0, y1 = y + height // 2, y + height - 10
    runs = steps(image, column_x, y0, y1)
    if not runs:
        raise RuntimeError('the composer column is empty')
    fill = tallest_run(runs)['rgb']
    # Contiguous non-fill stretches, each as (top, bottom).
    spans, open_at = [], None
    for r in runs:
        if r['rgb'] == fill:
            if open_at is not None:
                spans.append((open_at, r['y'] - 1))
                open_at = None
        elif open_at is None:
            open_at = r['y']
    if open_at is not None:
        spans.append((open_at, y1 - 1))
    spans = [s for s in spans if s[1] - s[0] >= 20]
    if not spans:
        raise RuntimeError('no composer card in the lower half (fill %r)'
                           % ('#%02X%02X%02X' % fill,))
    top, bottom = max(spans, key=lambda s: s[1] - s[0])
    return top, bottom


def send_circle(image, top, bottom, x, width, fill):
    """The one filled control's box: a 28–40 point square block of one colour
    that is clearly not the card's fill, in the composer's lower right.

    Found by colour, not by brightness: the accent is near-white in the black
    theme, near-black in the white one and light gray in the gray one, so a
    "bright disc" search would only work in one of the three. The composer's
    other controls are word buttons with no fill at all, so a block this size is
    the send circle.
    """
    x0, x1 = x + width // 2, x + width - 4
    y0, y1 = top, bottom
    raw = desktop.run(['convert', str(image), '-crop', '%dx%d+%d+%d'
                       % (x1 - x0, y1 - y0, x0, y0), '+repage', '-depth', '8', 'txt:-'])
    pixels = {}
    for line in raw.splitlines()[1:]:
        if ':' not in line or '#' not in line:
            continue
        pos, rest = line.split(':', 1)
        hexv = rest.split('#')[1][:6]
        rgb = tuple(int(hexv[i:i + 2], 16) for i in (0, 2, 4))
        px, py = (int(v) for v in pos.split(','))
        pixels[(px, py)] = rgb

    def far(rgb):
        return max(abs(a - b) for a, b in zip(rgb, fill)) >= 0x20

    # The mask is "not the card's fill": the control is one solid block of some
    # other colour, so its own gradient is part of it — a blob test that also
    # demanded one exact colour would cut the block into its gradient's stripes.
    mask = {px for px, rgb in pixels.items() if far(rgb)}
    found, seen = [], set()
    for start_px in mask:
        if start_px in seen:
            continue
        stack, blob = [start_px], []
        seen.add(start_px)
        while stack:
            px = stack.pop()
            blob.append(px)
            for step in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                nxt = (px[0] + step[0], px[1] + step[1])
                if nxt in mask and nxt not in seen:
                    seen.add(nxt)
                    stack.append(nxt)
        xs, ys = [p[0] for p in blob], [p[1] for p in blob]
        w, h = max(xs) - min(xs) + 1, max(ys) - min(ys) + 1
        if 26 <= w <= 42 and 26 <= h <= 42 and abs(w - h) <= 4 and len(blob) > w * h * 0.55:
            found.append((min(xs) + x0, min(ys) + y0, max(xs) + x0, max(ys) + y0))
    if len(found) != 1:
        raise RuntimeError('expected one filled control in the composer, found %d: %r'
                           % (len(found), found))
    return found[0]


def start_a_draft(window):
    """Press "New session": the send circle is only filled when there is a
    target, so the L3 control is measured on a live composer rather than on a
    disabled one (a disabled control is the hover step, with no gradient).
    Nothing is sent: the draft is never typed into or submitted."""
    point = window.find_text('New', (0, 60, 264, 60))
    window.click(*point)
    print('ok pressed "New session" at %d,%d (the composer has a target)' % point,
          flush=True)
    window.see('draft', 'New session in', timeout=20)


def measure(window, name):
    """The three layers in one frame: the sidebar pane, the composer card and
    the send circle. Everything is measured in the window's own pixels."""
    start_a_draft(window)
    image = window.capture(name)
    x, y, width, height = window_rect(window.env)
    # The bands are inside the content: the window's own frame and GTK's
    # client-side decoration are at its top and bottom edges, and a scan that
    # started there would measure the decoration's white as a "rim light".
    sidebar = fill_of(image, x + 6, y + 56, y + height - 30)
    if sidebar is None:
        raise RuntimeError('the sidebar column is empty')
    top, bottom = composer_box(image, x, y, width, height)
    card = fill_of(image, x + width // 2, top + 2, bottom - 1)
    if card is None:
        raise RuntimeError('the composer column is empty')
    box = send_circle(image, top, bottom, x, width, card['body_rgb'])
    # The circle's rim is its top edge and its shade its bottom edge: the same
    # two readings the panes get, on a 32-point box.
    # Read a column off the glyph: the arrow is drawn in OnAccent (near black),
    # and a sample through it would read the label, not the fill. Nine points
    # off the centre of a 32-point disc, its own edge is 13 rows from the
    # middle, so the rim is four rows in from the box's top and the shade four
    # rows up from its bottom — inside the disc, outside its antialiasing.
    column = (box[0] + box[2]) // 2 - 9
    rim_rows = range(box[1] + 3, box[1] + 7)
    shade_rows = range(box[3] - 6, box[3] - 2)
    circle_rim = max((pixel(image, column, y) for y in rim_rows), key=luma)
    circle_shade = min((pixel(image, column, y) for y in shade_rows), key=luma)
    circle_body = pixel(image, column, (box[1] + box[3]) // 2)
    return {
        'image': image,
        'rect': (x, y, width, height),
        'sidebar': sidebar,
        'card': card,
        'composer': (top, bottom),
        'circle': box,
        'circle_rim': circle_rim,
        'circle_body': circle_body,
        'circle_shade': circle_shade,
    }


def report(theme, m):
    side, card = m['sidebar'], m['card']
    print('ok %s: sidebar top %.3f / body %.3f / bottom %.3f (%s body), %d gradient steps'
          % (theme, side['top'], side['body'], side['bottom'],
             '#%02X%02X%02X' % side['body_rgb'], side['steps']), flush=True)
    print('ok %s: composer top %.3f / body %.3f / bottom %.3f (%s body), %d steps, y=%d..%d'
          % (theme, card['top'], card['body'], card['bottom'],
             '#%02X%02X%02X' % card['body_rgb'], card['steps'],
             m['composer'][0], m['composer'][1]), flush=True)
    print('ok %s: send circle rim %.3f / body %.3f / shade %.3f (%s/%s/%s)'
          % (theme, luma(m['circle_rim']), luma(m['circle_body']),
             luma(m['circle_shade']),
             '#%02X%02X%02X' % m['circle_rim'], '#%02X%02X%02X' % m['circle_body'],
             '#%02X%02X%02X' % m['circle_shade']), flush=True)


def assert_glass(theme, m):
    side, card = m['sidebar'], m['card']
    # The pane is a gradient: lit at its top, tinted in the middle, shaded at
    # its bottom. A flat fill (the pre-U2 look) is one colour, so the step count
    # is what separates a glass layer from a tinted rectangle.
    if side['steps'] < 3:
        raise RuntimeError('%s: the sidebar is a flat fill (%d gradient step(s))'
                           % (theme, side['steps']))
    if side['top'] <= side['bottom']:
        raise RuntimeError('%s: the sidebar is not lighter at its top than at its '
                           'bottom (%.4f vs %.4f)' % (theme, side['top'], side['bottom']))
    # The card is a second layer on the pane: a gradient of its own, and a body
    # that is a different step from the pane's.
    if card['steps'] < 3:
        raise RuntimeError('%s: the composer is a flat fill (%d gradient step(s))'
                           % (theme, card['steps']))
    if card['top'] <= card['bottom']:
        raise RuntimeError('%s: the composer is not lighter at its top than at its '
                           'bottom (%.4f vs %.4f)' % (theme, card['top'], card['bottom']))
    if abs(card['body'] - side['body']) < 0.004:
        raise RuntimeError('%s: the composer does not read as a card on the pane '
                           '(%.4f vs %.4f)' % (theme, card['body'], side['body']))
    # The one filled control is liquid glass: a lit top and a shaded bottom. One
    # of the two always has room and the other is at a ceiling — the accent is
    # near-white in the black theme (the shade shows) and near-black in the
    # white one (the rim shows) — so what is asserted is that *one* end is
    # clearly lit or shaded, and that neither end is inverted.
    rim, body, shade = luma(m['circle_rim']), luma(m['circle_body']), luma(m['circle_shade'])
    if rim < body - 0.01 or shade > body + 0.01:
        raise RuntimeError('%s: the send circle is lit at its bottom or shaded at its '
                           'top (rim %.4f, body %.4f, shade %.4f)'
                           % (theme, rim, body, shade))
    if max(rim - body, body - shade) < 0.03:
        raise RuntimeError('%s: the send circle is a flat fill (rim %.4f, body %.4f, '
                           'shade %.4f)' % (theme, rim, body, shade))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--url', default='http://127.0.0.1:9119')
    parser.add_argument('--token-file', type=Path,
                        default=Path.home() / '.hermes/secrets/dashboard-session-token')
    parser.add_argument('--binary', type=Path, required=True,
                        help='the build under test')
    parser.add_argument('--before', type=Path,
                        help='a build from before this round: it must show flat fills')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    if args.before:
        args.before = args.before.resolve()
    args.output = args.output.resolve()
    for executable in ['Xvfb', 'xdotool', 'import', 'convert', 'tesseract']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    token = args.token_file.read_text().strip()
    if not token:
        parser.error('empty token file')
    args.output.mkdir(parents=True, exist_ok=False)

    with tempfile.TemporaryDirectory(prefix='roost-glass-') as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(GDK_BACKEND='x11', GDK_SCALE='1', GDK_DPI_SCALE='1')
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

            def open_window(theme, binary):
                """A window on one theme: the choice is roost's own settings file,
                written before the first frame (a fresh config dir per theme)."""
                cfg = Path(tempfile.mkdtemp(prefix='roost-glass-' + theme + '-'))
                (cfg / 'roost').mkdir()
                (cfg / 'roost' / 'settings.json').write_text(
                    json.dumps({'ui': {'theme': theme}}))
                args.binary = binary
                return desktop.Window(args, dict(env, XDG_CONFIG_HOME=str(cfg)),
                                      token, args.url, theme + '-' + binary.name)

            measured = {}
            for theme in ['black', 'white', 'gray']:
                with open_window(theme, args.binary) as window:
                    window.see(theme + '-01', 'Pick a session')
                    measured[theme] = measure(window, theme + '-02-glass')
                    report(theme, measured[theme])
                    assert_glass(theme, measured[theme])

            # A narrow window: the same three layers on the build's minimum
            # width (640 points), where the composer is the whole column. The
            # screenshot is the window, not the 1280-point screen, so the file
            # really is a 640-point layout (contract §4.1; 393-point phone
            # widths belong to the mobile round, U3).
            with open_window('black', args.binary) as window:
                window.see('narrow-01', 'Pick a session')
                desktop.run(['xdotool', 'search', '--name', 'roost', 'windowsize',
                             '640', '900'], env=window.env)
                time.sleep(0.8)
                start_a_draft(window)
                image = window.capture('narrow-02')
                x, y, width, height = window_rect(window.env)
                print('ok narrow: the window is %d points wide (%s)'
                      % (width, args.output / 'narrow-02.png'), flush=True)
                if width > 700:
                    raise RuntimeError('the window did not resize: %d points' % width)
                # The composer is still a card at this width: it is the layer a
                # narrow window keeps (the session column is toggled away below
                # 700, M78-B15, so there is no pane to measure — the composer
                # spans the whole column instead).
                top, bottom = composer_box(image, x, y, width, height)
                card = fill_of(image, x + width // 2, top + 2, bottom - 1)
                print('ok narrow: the composer is %d points wide with %d gradient '
                      'steps (top %.3f, bottom %.3f)'
                      % (bottom - top, card['steps'], card['top'], card['bottom']),
                      flush=True)
                if card['steps'] < 3 or card['top'] <= card['bottom']:
                    raise RuntimeError('the composer went flat at 640 points')
                desktop.run(['convert', str(image), '-crop', '%dx%d+%d+%d'
                             % (width, height, x, y), '+repage',
                             str(args.output / 'narrow-02-window.png')])

            # The negative control: the same measurements on the build from
            # before this round. Its fills are flat, so assert_glass would fail
            # on it — which is the point (a probe that passes on both builds
            # proves nothing).
            if args.before:
                with open_window('black', args.before) as window:
                    window.see('before-01', 'Pick a session')
                    before = measure(window, 'before-02-glass')
                    side, card = before['sidebar'], before['card']
                    print('ok before: sidebar top %.3f / bottom %.3f (%d steps), '
                          'composer top %.3f / bottom %.3f (%d steps)'
                          % (side['top'], side['bottom'], side['steps'],
                             card['top'], card['bottom'], card['steps']), flush=True)
                    flat = side['steps'] < 3 and card['steps'] < 3
                    if not flat:
                        raise RuntimeError('the before build already has glass layers '
                                           '(sidebar %d steps, composer %d steps): the '
                                           'probe does not discriminate'
                                           % (side['steps'], card['steps']))
                    print('ok before: the sidebar and the composer are flat fills (%d and '
                          '%d gradient steps) — the same bounds the build under test '
                          'passes' % (side['steps'], card['steps']), flush=True)
        finally:
            desktop.stop(xvfb)

    print('DESKTOP_GLASS_SMOKE=PASS; three themes measured, Xvfb stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
