#!/usr/bin/env python3
"""M237-U3: the four interaction states, photographed on the real window.

The round's claim is that touching a control now *shows* something, and that is
the one thing a unit test cannot see. Before it the window had four unrelated
answers to "what does this look like when I touch it": two views styled `hovered`
themselves, one styled a single key of it, and every other pressable surface drew
nothing at all until the press had landed. Nothing anywhere styled `pressed` or
`focusVisible`.

`app/theme/theme.asuka` now holds the states once (`tap` for hover/press/focus,
`chosen` for the row that is open) and `internal/ui/state_test.go` refuses a
second copy. This probe is the other half, on a real GTK window:

  * it opens the real binary on an Xvfb of its own, with a throwaway
    XDG_CONFIG_HOME, so nothing on this machine is read or written;
  * it drives the pointer with xdotool to make a real hover and a real press, and
    the keyboard to make a real focus, screenshotting each;
  * it *measures* the states rather than eyeballing them: the hovered control's
    region is compared pixel-wise against the same region at rest, and a state
    that changed nothing is a failure with a number in it;
  * it does this in both themes, because a border that only reads on black is
    half a border.

What it does not claim, and the one measured limit worth writing down:

  * that GTK blurs anything (it does not — a material there is a translucent
    surface), or that the states are pretty;
  * that the **pressed** state can be photographed here. It cannot, and this
    probe says so instead of passing on it. `pressed` is reported by GTK's
    `GtkGestureClick` `pressed` signal, and under Xvfb a synthetic button-down
    never produces it: a minimal Asuka app whose only control is a `View` with
    `pressed`/`hovered` variants and a `Ref` readout prints `hovered=true
    pressed=false` for a real `xdotool mousedown`, for a full click, and for
    Space on a focused view. Hover and focus do arrive, so the harness is not
    dead — the gesture's pressed half is what Xvfb does not deliver. The state is
    therefore gated where it *can* be read: `internal/ui/state_test.go` asserts
    `tap` declares it, and `asuka test` asserts the app's own handlers fire. This
    probe measures hover and focus on the real window and reports the press as
    unmeasurable rather than as zero.

Requires Xvfb, openbox, xdotool and ImageMagick, like the rest of scripts/smoke.
"""

import argparse
import json
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

from PIL import Image, ImageChops


def run(argv, env=None, check=True, timeout=60):
    return subprocess.run(argv, env=env, check=check, capture_output=True,
                          text=True, timeout=timeout)


class Window:
    """One real window on a throwaway config, with the pointer and keyboard."""

    def __init__(self, probe, binary, theme, name):
        self.probe, self.binary, self.theme, self.name = probe, binary, theme, name
        self.log = probe.out / (name + '.log')

    def __enter__(self):
        self.probe.write_settings(self.theme)
        # The windows already up, so the one this process draws is the difference
        # and not a leftover id from the previous round's window (measured: the
        # fourth window of a run grabbed a dead id, resized nothing and
        # photographed a blank root).
        self.before_ids = set(self.probe.windows())
        self.err = open(self.log, 'w')
        self.process = subprocess.Popen(
            ['dbus-run-session', '--', str(self.binary)], env=self.probe.env,
            stdout=self.err, stderr=subprocess.STDOUT, start_new_session=True)
        self.wid = self.probe.wait_for_window(self.process, self.log, self.before_ids)
        return self

    def __exit__(self, *_):
        if self.process.poll() is None:
            os.killpg(self.process.pid, signal.SIGTERM)
            try:
                self.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(self.process.pid, signal.SIGKILL)
                self.process.wait()
        self.err.close()
        # The dbus session the next window starts must not race this one's
        # teardown: measured, the second window of a run failed with "a
        # connection to the bus can't be made" and never drew (after-black ok,
        # after-white nothing for 40s).
        time.sleep(1.5)

    def shot(self, name):
        image = self.probe.out / ('%s-%s.png' % (self.name, name))
        run(['import', '-window', 'root', str(image)], env=self.probe.env)
        return image

    def pointer(self, x, y):
        run(['xdotool', 'mousemove', '--sync', str(x), str(y)], env=self.probe.env)

    def park(self):
        """Move the pointer somewhere that is not over a control."""
        self.pointer(4, 4)
        time.sleep(.6)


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
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        self.env.pop('DISPLAY', None)
        (config / 'roost').mkdir(parents=True, exist_ok=True)

    def write_settings(self, theme):
        path = Path(self.env['XDG_CONFIG_HOME']) / 'roost/settings.json'
        # A dead hub, so the window is the sidebar and the placeholder: the
        # criteria are about the states, and a hub that answered would put rows
        # of its own under the pointer.
        path.write_text(json.dumps({
            'hub': {'url': 'http://127.0.0.1:9', 'token': 'no-hub'},
            'ui': {'theme': theme, 'language': 'en'}}))
        os.chmod(path, 0o600)

    def windows(self):
        return run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                   env=self.env, check=False).stdout.split()

    def wait_for_window(self, process, log, before=()):
        deadline = time.monotonic() + 40
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise SystemExit('%s exited before it drew: %s' % (Path(log).stem, log))
            ids = [w for w in self.windows() if w not in before]
            if ids:
                wid = ids[0]
                run(['xdotool', 'windowsize', wid, '1300', '900'], env=self.env, check=False)
                run(['xdotool', 'windowmove', wid, '0', '0'], env=self.env, check=False)
                run(['xdotool', 'windowactivate', wid], env=self.env, check=False)
                time.sleep(2.5)
                # A window that resized to nothing is a window that is not there.
                size = run(['xdotool', 'getwindowgeometry', '--shell', wid],
                           env=self.env, check=False).stdout
                if 'WIDTH=0' in size or 'WIDTH=' not in size:
                    raise SystemExit('%s: the window %s has no geometry (%r)' % (Path(log).stem, wid, size))
                return wid
            time.sleep(.5)
        raise SystemExit('no window drawn in 40s: ' + str(log))


def diff_pixels(a, b, box=None):
    """How many pixels differ between two screenshots, optionally in one box."""
    with Image.open(a) as ia, Image.open(b) as ib:
        if box is not None:
            ia, ib = ia.crop(box), ib.crop(box)
        ia, ib = ia.convert('RGB'), ib.convert('RGB')
        return sum(1 for p in ImageChops.difference(ia, ib).getdata() if p != (0, 0, 0))


SCALE = 3  # tesseract reads this window's 12-point labels at 1x as garbage ("gs")


def find_text_box(image, word):
    """The OCR box of a word on screen, as (x, y, w, h) in screen pixels.

    The probe uses this to put the pointer *on a control* rather than at a
    guessed coordinate: a hover test that moves the mouse over empty glass is a
    test that passes on a window with no states at all.

    The image is upscaled before the read, because at 1x the white theme's
    "Settings" came back as "gs" and the probe fell back to the window title —
    measuring the titlebar instead of the control (measured in the round's
    first run: `before/white/target` was the title's box, 100 points from any
    control).
    """
    big = Path(str(image.with_suffix('')) + '-big.png')
    run(['convert', str(image), '-resize', '%d%%' % (SCALE * 100), str(big)], check=False)
    raw = run(['tesseract', str(big), 'stdout', '--psm', '11', 'tsv'], check=False).stdout
    lines = raw.splitlines()
    if not lines:
        return None
    header = lines[0].split('\t')
    for line in lines[1:]:
        cols = line.split('\t')
        if len(cols) != len(header):
            continue
        row = dict(zip(header, cols))
        if row.get('level') != '5':
            continue
        if (row.get('text') or '').strip().lower() != word.lower():
            continue
        try:
            return (int(row['left']) // SCALE, int(row['top']) // SCALE,
                    int(row['width']) // SCALE, int(row['height']) // SCALE)
        except (KeyError, ValueError):
            continue
    return None


def centre(box):
    """The middle of a box given as (left, top, right, bottom)."""
    left, top, right, bottom = box
    return (left + right) // 2, (top + bottom) // 2


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path,
                        help='the window to drive (app/dist/linux-amd64/roost/bin/roost)')
    parser.add_argument('--before', type=Path,
                        help='the previous build, to compare against (a state it did not draw)')
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--label', required=True, help='after or before')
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
                name = '%s-%s' % (label, theme)
                with Window(probe, binary, theme, name) as window:
                    window.park()
                    rest = window.shot('rest')

                    # The control the probe drives: the "Settings" glyph-and-word
                    # button in the sidebar. It is the one pressable row that is
                    # on screen with no hub, no conversation and no list.
                    # The one pressable control on a window with no hub: the
                    # Settings button in the header. No fallback to another word
                    # — a fallback would measure whatever it found, and the first
                    # version of this probe measured the window title in the
                    # white theme (it had fallen back to `roost`).
                    box = find_text_box(rest, 'Settings')
                    if box is None:
                        raise SystemExit('%s/%s: the Settings control is not on screen; '
                                         'the probe has nothing to drive' % (label, theme))
                    # The box is the word; the control is the row it sits in.
                    left, top, width, height = box
                    target = (max(0, left - 24), max(0, top - 12),
                              left + width + 48, top + height + 24)
                    results['%s/%s/target' % (label, theme)] = list(target)

                    # 1. hover: the pointer is on the control, nothing is pressed.
                    window.pointer(*centre(target))
                    time.sleep(.9)
                    hovered = window.shot('hover')
                    results['%s/%s/hover-px' % (label, theme)] = diff_pixels(rest, hovered, target)

                    # 2. press: photographed mid-press, and expected to change
                    # nothing. See the module docstring: GTK's gesture `pressed`
                    # signal does not arrive under Xvfb (measured on a minimal
                    # app: `hovered=true pressed=false`), so the number is
                    # recorded rather than asserted, and the state is gated by
                    # internal/ui/state_test.go and the app's own tests instead.
                    run(['xdotool', 'mousedown', '1'], env=probe.env)
                    time.sleep(.5)
                    pressed = window.shot('pressed')
                    results['%s/%s/press-px' % (label, theme)] = diff_pixels(hovered, pressed, target)
                    run(['xdotool', 'mouseup', '1'], env=probe.env)
                    time.sleep(1.2)
                    # Back out of whatever the press opened, so the next state is
                    # measured on the same screen as the rest.
                    run(['xdotool', 'key', 'Escape'], env=probe.env, check=False)
                    time.sleep(1.0)
                    window.park()
                    time.sleep(.8)

                    # 3. focus: the keyboard's own state, which nothing on this
                    # window drew before the round. Tab walks to the first stop
                    # and the ring is what a person follows.
                    run(['xdotool', 'key', 'Tab'], env=probe.env, check=False)
                    time.sleep(1.0)
                    focused = window.shot('focus')
                    # The ring is somewhere on the screen, not necessarily on the
                    # control the pointer was on: the whole frame is compared,
                    # and a window that drew no ring changes no pixel at all.
                    results['%s/%s/focus-px' % (label, theme)] = diff_pixels(rest, focused)
                    print('%s %s: %s' % (label, theme, rest), flush=True)
    finally:
        openbox.terminate()
        xvfb.terminate()
        openbox.wait()
        xvfb.wait()

    print(json.dumps(results, indent=2, sort_keys=True))
    (probe.out / 'states.json').write_text(json.dumps(results, indent=2, sort_keys=True))

    problems = []
    for theme in ('black', 'white'):
        hover = results.get('%s/%s/hover-px' % (args.label, theme))
        press = results.get('%s/%s/press-px' % (args.label, theme))
        focus = results.get('%s/%s/focus-px' % (args.label, theme))
        if hover is None:
            problems.append('%s: no hover measurement' % theme)
            continue
        # A hover that changed nothing is the defect this round is about. Ten
        # pixels is the floor for a 1px border around a control this size, and
        # it is low enough not to be a claim about anti-aliasing.
        if hover < 10:
            problems.append('%s: hovering the control changed %d pixels — it draws no hover state'
                            % (theme, hover))
        # `press` is recorded, never asserted: the harness cannot deliver the
        # event (module docstring). A number here is evidence of a change, not a
        # pass condition.
        if focus is not None and focus < 10:
            problems.append('%s: Tab changed %d pixels — the focus ring is not drawn'
                            % (theme, focus))
        if args.before is not None:
            before = results.get('before/%s/hover-px' % theme)
            # The claim is that the state did not exist before, and it is worth
            # asserting: a probe that would pass on the old binary measures the
            # pointer, not the window.
            if before is not None and before >= 10:
                problems.append('%s: the build before this round already changed %d pixels on '
                                'hover; this probe cannot tell the two apart' % (theme, before))
    if problems:
        for problem in problems:
            print('FAIL ' + problem, file=sys.stderr)
        raise SystemExit(1)
    print('DESKTOP_STATES=PASS hover %s/%s px, press %s/%s px, focus %s/%s px; screenshots in %s'
          % (results.get('%s/black/hover-px' % args.label), results.get('%s/white/hover-px' % args.label),
             results.get('%s/black/press-px' % args.label), results.get('%s/white/press-px' % args.label),
             results.get('%s/black/focus-px' % args.label), results.get('%s/white/focus-px' % args.label),
             probe.out))


if __name__ == '__main__':
    main()
