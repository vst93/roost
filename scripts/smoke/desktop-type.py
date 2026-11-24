#!/usr/bin/env python3
"""M235-U1: the type scale, measured on the real window in both themes.

The round's claim is a *hierarchy*, which is the one thing a screenshot is for and
a unit test cannot see: the window had 87 `Font(size:)` literals, 70 of them 12, so
the session title, the timestamp under it and the help paragraph were one size and
one weight. `app/theme/theme.asuka` now holds five steps (34 / 20 / 15 / 12 / 11)
and every view asks it for one; `internal/ui/type_test.go` refuses a sixth.

This probe is the other half of that gate, on a real GTK window:

  * it opens the real binary on an Xvfb of its own, once per theme (black, white),
    with a throwaway XDG_CONFIG_HOME, so nothing on this machine is read or written;
  * it screenshots the whole window for a person to look at (--output);
  * it *measures* the tallest run of ink in two places — the placeholder's own
    title in the right-hand pane, and the sidebar's tallest line — because "the
    heading is bigger than the row" has to be a number, not a claim;
  * with --before it compares a second binary (the last commit's build) against
    this one, so the report can say what changed rather than what exists.

It asserts the hierarchy (title taller than a row's line, and strictly taller after
than before); it does not assert a pixel count, because the font's hinting is the
platform's business.

Requires Xvfb, openbox, xdotool, ImageMagick and dbus-run-session, like the rest of
scripts/smoke.
"""

import argparse
import json
import os
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image


def run(argv, env=None, check=True, timeout=60):
    return subprocess.run(argv, env=env, check=check, capture_output=True,
                          text=True, timeout=timeout)


class Window:
    """One real window on a throwaway config, its screenshots and its one metric."""

    def __init__(self, probe, binary, theme, name):
        self.probe, self.binary, self.theme, self.name = probe, binary, theme, name
        self.log = probe.out / (name + '.log')

    def __enter__(self):
        self.probe.write_settings(self.theme)
        self.process = subprocess.Popen(
            ['dbus-run-session', '--', str(self.binary)], env=self.probe.env,
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        self.probe.wait_for_window(self.process, self.log)
        return self

    def __exit__(self, *_):
        if self.process.poll() is None:
            os.killpg(self.process.pid, signal.SIGTERM)
            try:
                self.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(self.process.pid, signal.SIGKILL)
                self.process.wait()

    def shot(self):
        image = self.probe.out / (self.name + '.png')
        run(['import', '-window', 'root', str(image)], env=self.probe.env)
        return image


class Probe:
    def __init__(self, args):
        self.args = args
        self.out = args.output
        self.out.mkdir(parents=True, exist_ok=True)
        config = self.out / ('config-' + args.label)
        self.env = dict(os.environ, TMPDIR='/tmp', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none',
                        LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(config),
                        XDG_DATA_HOME=str(self.out / ('data-' + args.label)),
                        XDG_CACHE_HOME=str(self.out / ('cache-' + args.label)))
        # D0: the window reads this machine's herdr socket, but nothing on it is
        # written, and no proxy is handed to the app (it must not inherit one).
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        self.env.pop('DISPLAY', None)
        (config / 'roost').mkdir(parents=True, exist_ok=True)

    def write_settings(self, theme):
        path = Path(self.env['XDG_CONFIG_HOME']) / 'roost/settings.json'
        # A dead hub: the criteria are about the type, so the hub must not be able
        # to dress the sidebar up with rows of its own.
        path.write_text(json.dumps({
            'hub': {'url': 'http://127.0.0.1:9', 'token': 'no-hub'},
            'ui': {'theme': theme, 'language': 'en'}}))
        os.chmod(path, 0o600)

    def wait_for_window(self, process, log):
        deadline = time.monotonic() + 40
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise SystemExit('%s exited before it drew: %s' % (self.name_of(log), log))
            ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                      env=self.env, check=False).stdout.split()
            if ids:
                wid = ids[0]
                run(['xdotool', 'windowsize', wid, '1300', '900'], env=self.env, check=False)
                run(['xdotool', 'windowmove', wid, '0', '0'], env=self.env, check=False)
                run(['xdotool', 'windowactivate', wid], env=self.env, check=False)
                time.sleep(2.5)
                return
            time.sleep(.5)
        raise SystemExit('no window drawn in 40s: ' + str(log))

    @staticmethod
    def name_of(log):
        return Path(log).stem


# The two regions the hierarchy is read in, in the 1300x900 window this probe
# places: the right-hand pane's placeholder title, and the sidebar's rows.
PANE = (380, 300, 900, 300)
SIDEBAR = (0, 90, 360, 500)


def ink_rows(image, box):
    """How tall the tallest run of text is in `box`, in pixels.

    The background is the region's most common color; a row of the crop counts as
    text when at least three pixels differ from it by more than the theme's own
    contrast (a hairline is one pixel tall and one wide, a glyph is not). The
    answer is the longest unbroken run of such rows: one line of the largest text
    in the box, which is what "the title is bigger than the row" means.
    """
    crop = image.crop((box[0], box[1], box[0] + box[2], box[1] + box[3])).convert('RGB')
    pixels = crop.load()
    width, height = crop.size
    counts = {}
    for y in range(height):
        for x in range(width):
            counts[pixels[x, y]] = counts.get(pixels[x, y], 0) + 1
    background = max(counts, key=counts.get)
    rows = []
    for y in range(height):
        differing = sum(1 for x in range(width)
                        if sum(abs(pixels[x, y][i] - background[i]) for i in range(3)) > 90)
        rows.append(differing >= 3)
    best = current = 0
    for row in rows:
        current = current + 1 if row else 0
        best = max(best, current)
    return best


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path,
                        help='the window to measure (app/dist/linux-amd64/roost/bin/roost)')
    parser.add_argument('--before', type=Path,
                        help='the previous build, to compare against')
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--label', required=True, help='before or after')
    args = parser.parse_args()

    probe = Probe(args)

    display = next(n for n in range(400, 500)
                   if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                   and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
    xvfb = subprocess.Popen(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1000x24',
                             '-nolisten', 'tcp'], stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL)
    probe.env['DISPLAY'] = ':{0}'.format(display)
    deadline = time.monotonic() + 20
    while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
        if time.monotonic() > deadline:
            raise SystemExit('no X socket for :%d' % display)
        time.sleep(.2)
    openbox = subprocess.Popen(['openbox'], env=probe.env,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(.8)

    results = {}
    try:
        for binary, label in ((args.binary, args.label), (args.before, 'before')):
            if binary is None:
                continue
            for theme in ('black', 'white'):
                name = '%s-%s-%s' % (label, theme, 'window')
                with Window(probe, binary, theme, name) as window:
                    image = window.shot()
                    with Image.open(image) as opened:
                        results['%s/%s/pane' % (label, theme)] = ink_rows(opened, PANE)
                        results['%s/%s/sidebar' % (label, theme)] = ink_rows(opened, SIDEBAR)
                print('%s %s: %s' % (label, theme, image), flush=True)
    finally:
        openbox.terminate()
        xvfb.terminate()
        openbox.wait()
        xvfb.wait()

    print(json.dumps(results, indent=2, sort_keys=True))
    (probe.out / 'type.json').write_text(json.dumps(results, indent=2, sort_keys=True))

    problems = []
    for theme in ('black', 'white'):
        pane = results.get('after/%s/pane' % theme)
        sidebar = results.get('after/%s/sidebar' % theme)
        if not pane or not sidebar:
            problems.append('the %s window drew no text in one of the two regions' % theme)
            continue
        # The hierarchy: the pane's own title is taller than a row's line.
        if pane <= sidebar:
            problems.append('%s: the pane title is %dpx, the sidebar line %dpx — no hierarchy'
                            % (theme, pane, sidebar))
        before = results.get('before/%s/pane' % theme)
        if before:
            if pane <= before:
                problems.append('%s: the pane title was %dpx before and %dpx now'
                                % (theme, before, pane))
    if problems:
        for problem in problems:
            print('FAIL ' + problem, file=sys.stderr)
        raise SystemExit(1)
    print('PASS the pane title leads the sidebar line in both themes, and grew')


if __name__ == '__main__':
    main()