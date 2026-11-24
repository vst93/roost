#!/usr/bin/env python3
"""M239-U5: the open row's 2pt accent bar, and the header's hairline, as pixels.

The round makes two claims that no unit test can see, because both are a colour
on a screen:

  * the row that is open carries a 2-point `accent` bar down its leading edge
    (docs/DESIGN.md §4: `selected` + a 2px accent bar, radius 1). Until now the
    open row differed from a hovered one only by one fill step, and
    `palette.accent` was read by the primary button alone;
  * the header row ends in a 1px `hairline` (same section). Before it the title
    and the glass under it were separated by 16 points of background only.

Both are *measured*, not eyeballed: the probe reads the real window's pixels and
looks for a solid vertical run of the accent colour (a bar) and a solid
horizontal run of the hairline colour (a rule). A glyph is not a solid column,
which is what makes "there is a bar" different from "there is text".

It also measures the **absence** on the previous build: the same probe run with
`--before` must find zero accent pixels in the sidebar, or the number after the
round says nothing. The selected row is opened with a real pointer click on the
row OCR read, so nothing here is driven by a test hook.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import os
import re
import signal
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image


def run(argv, env=None, check=True, timeout=90, cwd=None):
    return subprocess.run(argv, env=env, check=check, capture_output=True,
                          text=True, timeout=timeout, cwd=cwd)


class Probe:
    def __init__(self, args):
        self.args = args
        self.out = args.output
        self.out.mkdir(parents=True, exist_ok=True)
        self.token = 'chosen-probe-token'
        config = self.out / ('config-' + args.label)
        self.env = dict(os.environ, TMPDIR='/tmp', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none',
                        LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(config),
                        XDG_DATA_HOME=str(self.out / ('data-' + args.label)),
                        XDG_CACHE_HOME=str(self.out / ('cache-' + args.label)))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        self.env.pop('DISPLAY', None)
        (config / 'roost').mkdir(parents=True, exist_ok=True)
        self.procs = []

    def start(self, argv, name, env=None):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=env or self.env, stdout=log, stderr=log,
                                start_new_session=True)
        self.procs.append((proc, log))
        return proc

    def stop(self):
        for proc, log in reversed(self.procs):
            if proc.poll() is None:
                try:
                    os.killpg(proc.pid, signal.SIGTERM)
                    proc.wait(timeout=5)
                except Exception:
                    try:
                        os.killpg(proc.pid, signal.SIGKILL)
                    except Exception:
                        pass
            log.close()

    def write_settings(self, port, theme):
        path = Path(self.env['XDG_CONFIG_HOME']) / 'roost/settings.json'
        path.write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': self.token},
             'ui': {'theme': theme, 'language': 'en'}}))
        os.chmod(path, 0o600)

    def wait_window(self, proc, log, before=()):
        deadline = time.monotonic() + 45
        while time.monotonic() < deadline:
            if proc.poll() is not None:
                raise SystemExit('the window exited before it drew: ' + str(log))
            ids = [w for w in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                                  env=self.env, check=False).stdout.split() if w not in before]
            for wid in ids:
                geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid],
                               env=self.env, check=False).stdout
                values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
                if int(values.get('WIDTH', '0')) <= 100:
                    continue
                run(['xdotool', 'windowsize', wid, '1280', '1400'], env=self.env, check=False)
                run(['xdotool', 'windowmove', wid, '0', '0'], env=self.env, check=False)
                run(['xdotool', 'windowactivate', wid], env=self.env, check=False)
                time.sleep(3.0)
                return wid
            time.sleep(.5)
        raise SystemExit('no roost window in 45s: ' + str(log))

    def shot(self, wid, name):
        path = self.out / ('%s-%s.png' % (self.args.label, name))
        run(['import', '-window', wid, str(path)], env=self.env, timeout=60)
        return path

    def rows(self, image):
        """OCR the whole window at 2x, words with boxes in window pixels.

        The sidebar alone is not enough: the window's own furniture (the
        sections' headers, the "Hermes on this computer" band) is in the same
        column as the list, and a crop-and-guess picks the band. Reading the
        whole frame and then asking for a *session title* the hub actually
        listed is what makes the click land on a row.
        """
        big = self.out / ('%s-ocr.png' % self.args.label)
        run(['convert', str(image), '-resize', '200%', str(big)], env=self.env, timeout=60)
        raw = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  env=self.env, timeout=120).stdout
        words, header = [], None
        for line in raw.splitlines():
            cols = line.split('\t')
            if header is None:
                header = cols
                continue
            if len(cols) != len(header):
                continue
            row = dict(zip(header, cols))
            text = (row.get('text') or '').strip()
            if row.get('level') != '5' or not text:
                continue
            try:
                words.append({'text': text,
                              'x': int(row['left']) // 2, 'y': int(row['top']) // 2,
                              'w': max(1, int(row['width']) // 2),
                              'h': max(1, int(row['height']) // 2)})
            except (KeyError, ValueError):
                continue
        words.sort(key=lambda w: (w['y'], w['x']))
        lines, current, last = [], [], None
        for w in words:
            if last is not None and abs(w['y'] - last) > 12:
                lines.append(current)
                current = []
            current.append(w)
            last = w['y']
        if current:
            lines.append(current)
        return [{'text': ' '.join(w['text'] for w in ln),
                 'x': min(w['x'] for w in ln), 'y': min(w['y'] for w in ln),
                 'h': max(w['h'] for w in ln),
                 'right': max(w['x'] + w['w'] for w in ln)} for ln in lines]


def find_row(lines, title):
    """The OCR line whose text is `title`'s first few words, in the sidebar.

    The hub names the row; the probe looks for that name instead of for "the
    first line that is not furniture". A session called "deploy the staging
    build" is what a person clicks.

    The match is a bag of words, not a sequence: OCR writes this window's rows
    in a scrambled order ("i . deploy the build staging"), and an ordered match
    then finds nothing at all (measured). Two of the title's words in one line
    is a row with that name, and the list has no two rows that share one.
    """
    want = {w.lower().strip('.,:;') for w in title.split() if len(w) > 2}
    best, score = None, 0
    for line in lines:
        if line['x'] > 400:  # the list is the left column
            continue
        got = {w.lower().strip('.,:;') for w in line['text'].split()}
        hits = len(want & got)
        if hits > score:
            best, score = line, hits
    return best if score >= min(2, len(want)) else None


def colour(hexcode):
    return tuple(int(hexcode[i:i + 2], 16) for i in (1, 3, 5))


ACCENT = {'black': colour('#EDEDEF'), 'white': colour('#111111')}
HAIRLINE = {'black': colour('#26262B'), 'white': colour('#DFDFE2')}
TOLERANCE = 3


def close(pixel, want):
    return all(abs(p - w) <= TOLERANCE for p, w in zip(pixel[:3], want))


def vertical_run(image, x, y0, y1, want):
    """The longest run of `want` down column x between y0 and y1, and where it starts."""
    pixels = image.load()
    best, run, top = 0, 0, y0
    for y in range(y0, y1):
        if close(pixels[x, y], want):
            run += 1
            if run > best:
                best, top = run, y - run + 1
        else:
            run = 0
    return best, top


def find_bar(image, theme, x0=20, x1=90, y0=0, y1=None, least=40):
    """The accent bar: a column of `accent` at least `least` points tall.

    A bar is a *solid* column. Text is not — it has gaps between letters — so
    requiring a long unbroken run is what separates "the row is marked" from
    "there are white letters near the left edge".
    """
    want = ACCENT[theme]
    found = []
    y1 = y1 if y1 is not None else image.size[1]
    for x in range(x0, x1):
        height, top = vertical_run(image, x, y0, y1, want)
        if height >= least:
            found.append({'x': x, 'height': height, 'top': top})
    return found


def find_rule(image, theme, x0=24, x1=1256, y0=60, y1=240, least=800):
    """The hairline bands across the top of the window, as bands not rows.

    `y0=60` skips the window manager's title bar, whose grey is inside any
    tolerance that would still recognise the hairline (measured: #222226 read as
    #26262B at a tolerance of 6, and the probe called the title bar a rule).

    Two bands are expected once the header rule exists — the rule itself and the
    top border of the panes under it — and one band before it (the pane border
    alone). Counting bands is what separates "the header ends in a rule" from
    "there is a pane down there", which is the difference this round made.
    """
    want = HAIRLINE[theme]
    pixels = image.load()
    rows = []
    for y in range(y0, y1):
        count = sum(1 for x in range(x0, x1) if close(pixels[x, y], want))
        if count >= least:
            rows.append({'y': y, 'count': count})
    bands, current = [], []
    for row in rows:
        if current and row['y'] != current[-1]['y'] + 1:
            bands.append(current)
            current = []
        current.append(row)
    if current:
        bands.append(current)
    return [{'y': band[0]['y'], 'height': len(band), 'count': band[0]['count']} for band in bands]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--label', required=True, help='after or before')
    args = parser.parse_args()

    probe = Probe(args)
    repo = Path(__file__).resolve().parents[2]
    results = {}

    display = next(n for n in range(500, 600)
                   if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                   and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
    probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1500x24',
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
        run(['go', 'build', '-o', str(probe.out / 'fakehub'), './scripts/fakehub'],
            cwd=str(repo))
        # A port the kernel hands us: a fixed one collided with a leftover
        # fakehub from the previous run (measured: `bind: address already in
        # use`, and the probe then failed on "the hub never answered").
        import socket
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            port = s.getsockname()[1]
        probe.start([str(probe.out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '3'], 'fakehub')
        # The hub has to answer before the window opens: a list that arrives
        # after the first frame is a list this probe would photograph empty.
        import urllib.request
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                request = urllib.request.Request('http://127.0.0.1:%d/api/v1/sessions' % port,
                                                 headers={'Authorization': 'Bearer ' + probe.token})
                with urllib.request.urlopen(request, timeout=2) as r:
                    sessions = json.loads(r.read().decode())
                break
            except Exception:
                time.sleep(.3)
        else:
            raise SystemExit('the hub never answered')
        results['sessions'] = [s['id'] for s in sessions['sessions']]
        titles = [s['title'] for s in sessions['sessions'] if s.get('title')]
        results['titles'] = titles

        for binary, label in ((args.binary, args.label), (args.before, 'before')):
            if binary is None:
                continue
            for theme in ('black', 'white'):
                probe.write_settings(port, theme)
                before_ids = set(run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                                     env=probe.env, check=False).stdout.split())
                window = probe.start(['dbus-run-session', '--', str(binary)],
                                     '%s-%s-window' % (label, theme))
                wid = probe.wait_window(window, probe.out / ('%s-%s-window.log' % (label, theme)),
                                        before_ids)
                run(['xdotool', 'mousemove', '--sync', '1390', '990'], env=probe.env, check=False)
                time.sleep(1.2)
                rest = probe.shot(wid, theme + '-rest')
                image = Image.open(rest).convert('RGB')

                # The rule is measured on the screen the window opens on.
                results['%s/%s/rule' % (label, theme)] = find_rule(image, theme)

                lines = probe.rows(rest)
                (probe.out / ('%s-%s-rows.json' % (label, theme))).write_text(
                    json.dumps(lines, indent=2))
                # The row the hub named: a title from /api/v1/sessions, found on
                # the screen. Anything else — "the first line that is not
                # furniture" — clicked a section band in the first run.
                row = None
                for title in titles:
                    row = find_row(lines, title)
                    if row is not None:
                        break
                if row is None:
                    raise SystemExit('%s/%s: none of the hub\'s titles is on screen (%r); '
                                     'OCR read %r' % (label, theme, titles,
                                                      [l['text'] for l in lines]))

                # A real click on the row, in the middle of its text.
                run(['xdotool', 'mousemove', '--sync',
                     str(min(row['right'], 360)), str(row['y'] + row['h'] // 2)],
                    env=probe.env, check=False)
                time.sleep(.4)
                run(['xdotool', 'click', '1'], env=probe.env, check=False)
                time.sleep(2.5)
                run(['xdotool', 'mousemove', '--sync', '1390', '990'], env=probe.env, check=False)
                time.sleep(1.2)
                opened = probe.shot(wid, theme + '-open')
                opened_image = Image.open(opened).convert('RGB')

                bar = find_bar(opened_image, theme)
                # The bar is only a claim about *this* row: a column of accent
                # somewhere else on the screen would be some other control's.
                in_row = [b for b in bar if row['y'] - 60 <= b['top'] <= row['y'] + row['h'] + 60]
                results['%s/%s/bar' % (label, theme)] = bar
                results['%s/%s/bar-in-row' % (label, theme)] = in_row
                results['%s/%s/row' % (label, theme)] = row
                print('%s %s: row %r, bar %r, rule %r'
                      % (label, theme, row['text'], in_row,
                         results['%s/%s/rule' % (label, theme)]), flush=True)

                if probe.procs:
                    proc, log = probe.procs.pop()
                    if proc.poll() is None:
                        try:
                            os.killpg(proc.pid, signal.SIGTERM)
                            proc.wait(timeout=5)
                        except Exception:
                            pass
                    log.close()
                time.sleep(1.5)
    finally:
        probe.stop()

    (probe.out / 'chosen.json').write_text(json.dumps(results, indent=2, sort_keys=True))

    problems = []
    for theme in ('black', 'white'):
        bar = results.get('%s/%s/bar-in-row' % (args.label, theme)) or []
        bands = results.get('%s/%s/rule' % (args.label, theme)) or []
        if not bar:
            problems.append('%s: no accent bar on the open row — the row is not marked'
                            % theme)
        elif max(b['height'] for b in bar) < 40:
            problems.append('%s: the bar is only %d points tall'
                            % (theme, max(b['height'] for b in bar)))
        elif max(b['height'] for b in bar) > 4 * 48:
            problems.append('%s: the "bar" is %d points tall — that is not a row'
                            % (theme, max(b['height'] for b in bar)))
        # Two bands: the header rule, and the pane's own top border under it.
        if len(bands) < 2:
            problems.append('%s: %d hairline band(s) under the title — the header rule is '
                            'not drawn' % (theme, len(bands)))
        if args.before is not None:
            before_bar = results.get('before/%s/bar-in-row' % theme) or []
            if before_bar:
                problems.append('%s: the build before this round already drew a bar (%r); '
                                'this probe cannot tell the two apart' % (theme, before_bar))
            before_bands = results.get('before/%s/rule' % theme) or []
            if len(before_bands) >= 2:
                problems.append('%s: the build before this round already drew %d hairline '
                                'bands; this probe cannot tell the two apart'
                                % (theme, len(before_bands)))
    if problems:
        for problem in problems:
            print('FAIL ' + problem, file=sys.stderr)
        raise SystemExit(1)
    print('DESKTOP_CHOSEN=PASS bar %r/%r, rule %r/%r; screenshots in %s'
          % (results.get('%s/black/bar' % args.label), results.get('%s/white/bar' % args.label),
             results.get('%s/black/rule' % args.label), results.get('%s/white/rule' % args.label),
             probe.out))


if __name__ == '__main__':
    main()
