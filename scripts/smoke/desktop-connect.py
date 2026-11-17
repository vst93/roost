#!/usr/bin/env python3
"""F6: the three ways a channel fails, in one real window, each with a fix you
can copy.

Real `roostd serve` processes, a real Xvfb, the real GTK window, and a real
closed port — no fakehub. The window is pointed at:

  down     a real hub whose Hermes backend is not running  (503 service_unavailable)
  refused  a real hub started with another token           (401)
  closed   a port nothing listens on                       (connection refused)

For each one the probe asserts what the screen says, then presses Copy and reads
the X11 clipboard: a command on screen that cannot be copied is the same as no
command. Screenshots go to --output for visual inspection; the assertions here
are OCR + clipboard, which decide the result.

Coordinates assume the app's default 1100x800 window at GDK scale 1.
"""

import argparse
import csv
from importlib import import_module
import io
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')


def wait_http(url, timeout=20):
    """Poll the hub's public /healthz so the probe never races a process it just
    started. A real answer, not a sleep."""
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with opener.open(url + '/healthz', timeout=2) as response:
                json.load(response)
                return
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(.2)
    raise RuntimeError('hub never came up at ' + url)


def free_port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


def start_hub(roostd, cfg, listen, hermes_url, token):
    log = (cfg / (listen.replace(':', '_') + '.log')).open('w')
    process = subprocess.Popen(
        [str(roostd), 'serve', '--agent', 'hermes', '--hermes-url', hermes_url,
         '--listen', listen, '--token', token],
        env=dict(os.environ, XDG_CONFIG_HOME=str(cfg)),
        stdout=log, stderr=log, start_new_session=True)
    return process, log


def clipboard(env):
    return desktop.run(['xclip', '-selection', 'clipboard', '-o'], env=env)


# The window's main area, in the default 1100x800 window: the title, the sentence,
# the command block and the two buttons all live here. Raw-screenshot OCR reads
# 15px text badly enough that "the agent's service is not running" comes back as
# "sery?ce is rlot running"; a 3x upscale of this region reads it. The box is
# generous on purpose: the 401 pane carries a two-line note and the 503 pane a
# three-line error, so the same words sit at different heights in each. Measured
# against both screenshots: this box reads every word of both, and a taller one
# (the whole 800pt window) makes tesseract drop the small lines entirely.
PANE = (60, 90, 1000, 620)


def read_pane(window, name):
    """The pane's words, and where its buttons are on the screen.

    Two readings of one screenshot, because tesseract loses a different part of
    this screen at each scale: the whole window at 1x reads the 34px title and
    drops the 15px body, and a 3x crop of the body reads every sentence and drops
    the title. Both are the same pixels, so the probe reads both and believes the
    union — a sentence is on screen if either reading found it.

    Coordinates come from the crop, mapped back to window pixels, so a press lands
    on the button OCR actually found rather than on a number typed here.
    """
    image = window.capture(name)
    whole = desktop.run(['tesseract', str(image), 'stdout', '--psm', '6'])
    crop = window.args.output / (name + '-pane.png')
    box = '%dx%d+%d+%d' % (PANE[2], PANE[3], PANE[0], PANE[1])
    desktop.run(['convert', str(image), '-crop', box, '+repage',
                 '-resize', '200%', '-colorspace', 'gray', '-auto-level', str(crop)])
    raw = desktop.run(['tesseract', str(crop), 'stdout', '--psm', '6', 'tsv'])
    words = list(csv.DictReader(io.StringIO(raw), delimiter='\t',
                                quoting=csv.QUOTE_NONE))
    places, body = {}, []
    for word in words:
        text = (word.get('text') or '').strip()
        if not text:
            continue
        body.append(text)
        x, y = int(word['left']) // 2 + PANE[0], int(word['top']) // 2 + PANE[1]
        w, h = int(word['width']) // 2, int(word['height']) // 2
        places.setdefault(text, (x + w // 2, y + h // 2))
    return ' '.join([whole] + body), places


def pane_with(window, name, phrase, timeout=40):
    """Wait until the pane's OCR actually reads `phrase`, then return the pane.

    The first frames of a GTK window are blank, and read_pane would happily return
    an empty tuple for one: a probe that took the first answer would assert
    against a screenshot of nothing and call it a missing sentence.
    """
    found = []

    def ready():
        text, places = read_pane(window, name)
        found.append((text, places))
        return (text, places) if phrase in text else None

    return desktop.until(ready, 'the pane to read %r' % phrase, timeout)


def hub_window(args, env, url, token, name):
    """A window on the hub channel, not on the direct Hermes one.

    desktop.Window is the F1 driver and points the app straight at a Hermes
    service; every case here is about the hub, so its two variables are replaced
    with the hub's. ROOST_HUB wins over the settings file (resolveHubConfig), so
    the window really is on the hub with no file written.
    """
    window = desktop.Window(args, env, token, url, name)
    for key in ('ROOST_HERMES_URL', 'ROOST_HERMES_TOKEN', 'ROOST_HERMES_AUTH'):
        window.env.pop(key, None)
    window.env['ROOST_HUB'] = url
    window.env['ROOST_TOKEN'] = token
    return window


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--roostd', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    args.roostd = args.roostd.resolve()
    args.output = args.output.resolve()
    for executable in ['Xvfb', 'xdotool', 'import', 'convert', 'tesseract', 'xclip']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    args.output.mkdir(parents=True, exist_ok=False)

    hub_port, dead_port = free_port(), free_port()
    hub_url = 'http://127.0.0.1:%d' % hub_port
    dead_url = 'http://127.0.0.1:%d' % dead_port
    token = 'roostf6-' + str(int(time.time()))
    hubs = []

    with tempfile.TemporaryDirectory(prefix='roost-connect-') as scratch:
        scratch = Path(scratch)
        cfg = scratch / 'cfg'
        cfg.mkdir()
        # A real hub whose backend is a port nothing listens on: 503 + repair.
        down, down_log = start_hub(args.roostd, cfg, '127.0.0.1:%d' % hub_port,
                                   dead_url, token)
        hubs.append((down, down_log))
        wait_http(hub_url)
        print('ok real hub on %s with a dead backend at %s' % (hub_url, dead_url), flush=True)

        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=str(scratch / 'window-cfg'), GDK_BACKEND='x11',
                   GDK_SCALE='1', GDK_DPI_SCALE='1')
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

            # ── 503: the hub answered, the agent behind it is not running ──
            #
            # The proof is threefold and all of it is real: the pane names the
            # cause, the bare command is on screen, and pressing Copy puts that
            # command — not the sentence around it — on the X11 clipboard, where a
            # person would paste it into a shell.
            with hub_window(args, env, hub_url, token, 'down') as window:
                text, places = pane_with(window, '01-down', "service is not running")
                for phrase in ['The agent\'s service is not running', 'cannot reach',
                               'HERMES_DASHBOARD_SESSION_TOKEN=', 'Copy', 'Retry']:
                    if phrase not in text:
                        raise RuntimeError('503 pane is missing %r; read %r' % (phrase, text))
                if 'Connect to a hub' in text:
                    raise RuntimeError('the 503 pane offered the connect guidance: ' + text)
                window.capture('02-down-full')
                window.click(*places['Copy'])
                command = clipboard(window.env)
                (args.output / 'down-clipboard.txt').write_text(command + '\n')
                if command != ("HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve "
                               "--skip-build --port %d" % dead_port):
                    raise RuntimeError('Copy gave %r, want the bare command' % command)
                desktop.run(['bash', '-n'], input=command)
                print('ok 503: pane names the cause, Copy → ' + command, flush=True)

            # ── 401: the hub refused this token ──
            #
            # The fix here is not "start the hub" — the hub answered, so it is
            # running. It is the token the hub itself wrote, so that is what the
            # command says, and Copy has to hand back exactly that.
            with hub_window(args, env, hub_url, 'stale-' + token, 'refused') as window:
                text, places = pane_with(window, '03-refused', "Connect to a hub")
                for phrase in ['Connect to a hub', 'rejected the token', 'Copy']:
                    if phrase not in text:
                        raise RuntimeError('401 pane is missing %r; read %r' % (phrase, text))
                if 'roostd serve' in text:
                    raise RuntimeError('the 401 pane offered the start-the-hub command: ' + text)
                window.capture('04-refused-full')
                window.click(*places['Copy'])
                command = clipboard(window.env)
                (args.output / 'refused-clipboard.txt').write_text(command + '\n')
                if not command.startswith('cat ') or not command.endswith('/token'):
                    raise RuntimeError('Copy gave %r, want the token file' % command)
                print('ok 401: Copy → ' + command, flush=True)

            # ── nothing listening ──
            #
            # This is the one state where starting the hub *is* the answer, and
            # the command under the sentence has to say so.
            closed = 'http://127.0.0.1:%d' % free_port()
            with hub_window(args, env, closed, token, 'closed') as window:
                text, places = pane_with(window, '05-closed', "Connect to a hub")
                for phrase in ['Connect to a hub', 'Copy']:
                    if phrase not in text:
                        raise RuntimeError('closed-port pane is missing %r; read %r' % (phrase, text))
                window.capture('06-closed-full')
                window.click(*places['Copy'])
                command = clipboard(window.env)
                (args.output / 'closed-clipboard.txt').write_text(command + '\n')
                if command != 'roostd serve --agent hermes':
                    raise RuntimeError('Copy gave %r, want the hub start command' % command)
                print('ok closed: Copy → ' + command, flush=True)
        finally:
            desktop.stop(xvfb)
            for process, log in hubs:
                desktop.stop(process)
                log.close()

    print('DESKTOP_CONNECT_SMOKE=PASS; window, Xvfb and hubs stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    import signal
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
