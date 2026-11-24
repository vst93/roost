#!/usr/bin/env python3
"""M240-U6: the lines that never named a font now move on the glass.

The round's claim is a size: twenty-one `Text(` blocks in app/ said no `font:`
at all, so they drew at the platform default (11pt on Linux GTK) — smaller than
the 12pt metadata beside them. The most visible of them are the window's own
channel label, the Settings button's label and the help sentence under "Pick a
session".

A size is not a colour, so there is no pixel colour to count, and tesseract's
word boxes quantise to about a point (measured: the same line reads 14pt on one
build and 15pt on the other, and 13 vs 14 in the light theme). What decides is
the reading that needs no threshold: **the same crop of the same pane from the
two builds, diffed.** Text that grew cannot leave those pixels where they were,
and text that did not touch stays byte-identical — which is what makes the three
bands below a statement about the font rather than about the display.

The OCR heights are still printed, as a "these are the two lines" check and as
the record of why they are not the deciding number.

Requires Xvfb, openbox, xdotool, ImageMagick and tesseract, like the rest of
scripts/smoke.
"""

import argparse
import json
import os
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image, ImageChops


def run(argv, env=None, check=True, timeout=120):
    return subprocess.run(argv, env=env, check=check, capture_output=True,
                          text=True, timeout=timeout)


def free_port():
    s = socket.socket()
    s.bind(('127.0.0.1', 0))
    port = s.getsockname()[1]
    s.close()
    return port


class Probe:
    def __init__(self, out, label, binary):
        self.out = out
        self.label = label
        self.binary = binary
        self.token = '{{SECRET_m240tok}}'
        self.port = free_port()
        config = out / ('config-' + label)
        (config / 'roost').mkdir(parents=True, exist_ok=True)
        self.config = config
        self.env = dict(os.environ, TMPDIR='/tmp', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none',
                        LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(config),
                        XDG_DATA_HOME=str(out / ('data-' + label)),
                        XDG_CACHE_HOME=str(out / ('cache-' + label)))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        self.env.pop('DISPLAY', None)
        self.procs = []

    def start(self, argv, name, env=None):
        log = (self.out / ('%s-%s.log' % (self.label, name))).open('w')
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

    def write_settings(self, theme):
        path = self.config / 'roost/settings.json'
        path.write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % self.port, 'token': self.token},
             'ui': {'theme': theme, 'language': 'en'}}))
        os.chmod(path, 0o600)
        # The window reads the same file the settings page writes; a stale one
        # from the previous theme would make this probe measure the wrong theme.
        return path

    def wait_window(self, proc, log, before=()):
        deadline = time.monotonic() + 60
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
                run(['xdotool', 'windowsize', wid, '1280', '900'], env=self.env, check=False)
                run(['xdotool', 'windowmove', wid, '0', '0'], env=self.env, check=False)
                run(['xdotool', 'windowactivate', wid], env=self.env, check=False)
                time.sleep(3.0)
                return wid
            time.sleep(.5)
        raise SystemExit('no roost window in 60s: ' + str(log))

    def shot(self, wid, name):
        path = self.out / ('%s-%s.png' % (self.label, name))
        run(['import', '-window', wid, str(path)], env=self.env, timeout=60)
        return path

    def words(self, image):
        """OCR the right-hand pane at 2x; words with boxes in window points.

        The crop is the pane, not the window: the sidebar's own text shares a y
        band with these two lines, and a whole-window read merges them into one
        line (measured: the first attempt read "RGOSR AT The list the left is
        this hub's …" and reported the same height for both builds).
        """
        shot = Image.open(image)
        pane = shot.crop((PANE_LEFT, 40, shot.width, min(shot.height, 620)))
        big = self.out / ('%s-ocr.png' % self.label)
        crop = self.out / ('%s-pane.png' % self.label)
        pane.save(crop)
        run(['convert', str(crop), '-resize', '200%', str(big)], env=self.env, timeout=60)
        raw = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  env=self.env, timeout=180).stdout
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
        for w in words:
            w['x'] += PANE_LEFT
        return words


# The two sentences are named by words tesseract reliably reads, and by where
# they are: the hero is the tallest line in the right-hand pane, the help
# sentence is the line directly under it (M235-U1 gave it 15pt; M240-U6 gave it
# a font at all).
# The help sentence is named by its own words, taken one at a time: `Text(` at
# 15pt in the right-hand pane, the line a person reads under "Pick a session".
# Its **ink height** is what a size change moves; the tallest word above it
# (the hero) is the control, because a 34pt hero OCRs as "Ic a seSSIon" and so
# cannot be found by its words.
PANE_LEFT = 360
HELP_WORDS = {'list', 'left', 'hub', "hub's", 'stays'}


def norm(word):
    return ''.join(c for c in word.lower() if c.isalnum() or c == "'")


def pick(words):
    """(hero, help) ink heights, from word boxes in the right-hand pane.

    The help sentence is found as a **band** of words on one y, not as a set of
    loose hits: `Hub` in the window's own header is one of its words too, and
    the first attempt read that header word and reported 14pt for both builds
    while the line it meant sat 200 points lower.
    """
    words = [w for w in words if w['h'] > 4]
    bands, current = [], []
    for w in sorted(words, key=lambda w: w['y']):
        if current and w['y'] - current[-1]['y'] > 6:
            bands.append(current)
            current = []
        current.append(w)
    if current:
        bands.append(current)
    best, hits = None, 0
    for band in bands:
        found = len({norm(w['text']) for w in band} & HELP_WORDS)
        if found > hits:
            best, hits = band, found
    if best is None or hits < 3:
        return None, None
    help_h = max(w['h'] for w in best)
    help_y = min(w['y'] for w in best)
    above = [w for w in words if w['y'] < help_y - 8]
    hero_h = max((w['h'] for w in above), default=None)
    return hero_h, help_h


def one(args, label, binary, theme):
    probe = Probe(args.output, label + '-' + theme, binary)
    probe.write_settings(theme)
    xvfb = probe.start(['Xvfb', ':99', '-screen', '0', '1400x1000x24'], 'xvfb')
    probe.env['DISPLAY'] = ':99'
    time.sleep(1.5)
    probe.start(['openbox'], 'openbox')
    hub = args.output / 'fakehub'
    probe.start([str(hub), '--listen', '127.0.0.1:%d' % probe.port,
                 '--token', probe.token, '--no-pending'], 'hub')
    time.sleep(1.0)
    proc = probe.start([str(binary)], 'window')
    try:
        wid = probe.wait_window(proc, probe.out / ('%s-window.log' % probe.label))
        shot = probe.shot(wid, 'main')
        hero_h, help_h = pick(probe.words(shot))
        if hero_h is None or help_h is None:
            raise SystemExit('the right-hand pane did not read: hero=%r help=%r'
                             % (hero_h, help_h))
        return {'theme': theme, 'hero': hero_h, 'help': help_h,
                'pane': str(probe.out / ('%s-pane.png' % probe.label))}
    finally:
        probe.stop()
        xvfb.poll()
        time.sleep(1.0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--before', type=Path,
                        help='the previous build; without it the probe only reports')
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    run(['go', 'build', '-o', str(args.output / 'fakehub'), './scripts/fakehub'])

    results, problems = {}, []
    for theme in ('black', 'white'):
        after = one(args, 'after', args.binary, theme)
        results['after-' + theme] = after
        print('after/%s: hero=%dpt help=%dpt' % (theme, after['hero'], after['help']))
        if not args.before:
            problems.append('no --before: this run reports sizes only')
            continue
        before = one(args, 'before', args.before, theme)
        results['before-' + theme] = before
        print('before/%s: hero=%dpt help=%dpt' % (theme, before['hero'], before['help']))
        # A size change is not a colour, and tesseract's word boxes quantise to
        # about a point (measured: 14pt vs 15pt for the same line, both builds)
        # — so the reading that decides is the one that does not need a
        # threshold: the same crop of the same pane, diffed. Text that grew
        # cannot leave those pixels where they were.
        a = Image.open(after['pane']).convert('RGB')
        b = Image.open(before['pane']).convert('RGB')
        if a.size != b.size:
            problems.append('%s: the two runs cropped different panes (%s vs %s)'
                            % (theme, a.size, b.size))
            continue
        d = ImageChops.difference(a, b).convert('L')
        px = d.load()
        rows = [y for y in range(d.height)
                if sum(1 for x in range(d.width) if px[x, y] > 30) >= 2]
        bands = []
        for y in rows:
            if bands and y - bands[-1][1] <= 2:
                bands[-1][1] = y
            else:
                bands.append([y, y])
        moved = sum(1 for y in rows for x in range(d.width) if px[x, y] > 30)
        results['diff-' + theme] = {'pixels': moved, 'bands': bands}
        print('%s: %d pixels differ between the two builds, in %d bands %s'
              % (theme, moved, len(bands), bands))
        # The header row moves (the channel label and the Settings label got
        # steps too), and so does the sentence under the title. What must not
        # happen is "nothing moved": that would mean the font never reached the
        # screen.
        if moved < 1000:
            problems.append('%s: only %d pixels differ — the font did not reach '
                            'the screen' % (theme, moved))
        if not any(b0 > 120 for b0, _ in bands):
            problems.append('%s: nothing changed below the header — the body '
                            'sentence did not move' % theme)

    (args.output / 'readings.json').write_text(json.dumps(results, indent=2) + '\n')
    if problems:
        print('DESKTOP_TYPE_DIFF=FAIL')
        for p in problems:
            print('  - ' + p)
        sys.exit(1)
    print('DESKTOP_TYPE_DIFF=PASS (deep + light, before + after)')


if __name__ == '__main__':
    main()
