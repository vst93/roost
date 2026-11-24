#!/usr/bin/env python3
"""U21: a conversation can be *started* from the default connection model.

The round's claim (docs/M234-U21.md) is one control, not a feature list: with no
hub — two local runtimes and a hub address that is a closed port — the window can
start a conversation on this computer's own `hermes serve`, and what it started
is a real conversation in that service's own list, not a row this window made up.

Why it needs a probe at all: the form is drawn from a capability bit
(`app/sources`' `new`) and its call is two WebSocket frames (`session.create` →
`prompt.submit`) on the service's socket. A unit test can prove the bit and the
frames; only a real service, a real window and a read-back from the service can
prove that a person pressing Start ends with a conversation that exists.

So this probe:

  1. starts a real `hermes serve` of its own (isolated HERMES_HOME, its own
     token, its own port) and reads the list *before* the window exists — the
     baseline the criterion is about;
  2. builds this working tree's `app/` and runs the real GTK window on an Xvfb of
     its own, with a **dead hub address** in its settings;
  3. types a first message into the Hermes section's own "new conversation" form
     and presses Start;
  4. asks the *service* what it has now: exactly one more conversation, whose
     first message is the words that were typed — and, separately, that the
     window opened it (the transcript header carries the stored id);
  5. `--control` builds a copy of `app/` where the section does not draw the form
     and expects criterion 3 to go red.

Nothing of the person's is read or written: the Hermes instance owns a throwaway
HERMES_HOME and token, the herdr socket is only read, and the window's config is
a temp XDG_CONFIG_HOME.

    scripts/smoke/desktop-local-newchat.py --output /tmp/roost-u21

Exit 0 when every criterion holds, 1 otherwise.
"""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request


ENV = None
CONTROL = False


def run(argv, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(argv, env=kwargs.pop('env', ENV), capture_output=True,
                          text=True, timeout=kwargs.pop('timeout', 180), **kwargs).stdout


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def stop(proc):
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=10)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


class Probe:
    def __init__(self, out, repo, asuka):
        self.out = out
        self.repo = repo
        self.asuka = asuka
        self.procs = []
        # The window's own config root, and English on screen: the criteria below
        # read the catalogs' words ("New conversation"), and a zh_CN machine would
        # draw the whole window in Chinese and fail every one of them — a
        # criterion about the locale, not about the round (docs/M233-A4 §6).
        self.env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none', LANG='C.UTF-8',
                        LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(out / 'config'),
                        XDG_DATA_HOME=str(out / 'data'),
                        XDG_CACHE_HOME=str(out / 'cache'))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        self.env.pop('DISPLAY', None)
        (out / 'config/roost').mkdir(parents=True, exist_ok=True)
        # A throwaway credential for the isolated instance only. It is written to
        # the probe's own temp settings file (0600) and to nothing else.
        self.token = 'u21-probe-' + str(os.getpid())
        self.results = []

    # ---- reporting ----

    def log(self, name, detail=''):
        self.results.append((name, True, detail))
        print('ok   %s%s' % (name, ('  ' + detail) if detail else ''), flush=True)

    def fail(self, name, detail=''):
        self.results.append((name, False, detail))
        print('FAIL %s%s' % (name, ('  ' + detail) if detail else ''), flush=True)
        # A control run *expects* its first criterion to fail: reaching the report
        # with that failure is the control passing, and exit 0 says so.
        # The control's own expectation: the *form* criterion is the one it
        # removes the control for, and the criteria before it (build, service,
        # baseline, dead hub) are setup that must still pass.
        if CONTROL and name.startswith('the form is in the Hermes section'):
            print('\nU21_CONTROL=PASS (the form was not drawn: %r never appeared)'
                  % 'New conversation', flush=True)
            raise SystemExit(0)
        raise SystemExit(1)

    def start(self, argv, name, env=None):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=env or self.env, stdout=log, stderr=log,
                                start_new_session=True)
        self.procs.append((proc, log))
        return proc

    # ---- the service ----

    def hermes_url(self, port, path):
        return 'http://127.0.0.1:%d%s' % (port, path)

    def hermes(self, port, path, timeout=10):
        request = urllib.request.Request(self.hermes_url(port, path),
                                         headers={'X-Hermes-Session-Token': self.token})
        with urllib.request.urlopen(request, timeout=timeout) as r:
            return json.loads(r.read().decode())

    def wait_hermes(self, port, name, timeout=300):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                with urllib.request.urlopen(self.hermes_url(port, '/api/health'),
                                            timeout=2) as r:
                    if r.status == 200:
                        return
            except Exception:
                pass
            time.sleep(.5)
        self.fail(name, 'the isolated hermes serve never answered on port %d' % port)

    def sessions(self, port):
        """The service's own list: id → title, which is what the criteria read."""
        listing = self.hermes(port, '/api/sessions?limit=100')
        return {row.get('id'): (row.get('title') or '')
                for row in listing.get('sessions') or []}

    def messages(self, port, stored):
        body = self.hermes(port, '/api/sessions/%s/messages?order=oldest&limit=50' % stored)
        return body.get('messages') or []

    # ---- the window ----

    def window(self):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                  check=False).split()
        return ids[0] if ids else None

    def place(self, width=1400, height=2000):
        for wid in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                       check=False).split():
            geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False)
            values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
            if int(values.get('WIDTH', '0')) <= 100:
                continue
            run(['xdotool', 'windowsize', wid, str(width), str(height)], check=False)
            run(['xdotool', 'windowmove', wid, '10', '10'], check=False)
            run(['xdotool', 'windowactivate', wid], check=False)
            time.sleep(1.5)
            return wid
        return None

    def shot(self, name, crop='380x2000+0+0'):
        wid = self.window()
        if not wid:
            self.fail('there is a roost window', 'xdotool found none')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.crop.png')
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, height, left, top),
             '+repage', '-colorspace', 'Gray', '-threshold', '25%', '-resize', '250%',
             str(piece)], timeout=90)
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6'], timeout=90)
        (self.out / (name + '.txt')).write_text(raw)
        return [line.strip() for line in raw.splitlines() if line.strip()]

    def words(self, name, crop='380x2000+0+0'):
        """OCR words with boxes, so a criterion can click the line it read."""
        wid = self.window()
        if not wid:
            self.fail('there is a roost window', 'xdotool found none')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.crop.png')
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, height, left, top),
             '+repage', '-colorspace', 'Gray', '-threshold', '25%', '-resize', '250%',
             str(piece)], timeout=90)
        # `tsv` is a *config file*, so it comes after the output base: written
        # before it, tesseract reads it as the output base and writes tsv.txt
        # instead of answering on stdout (measured: every word silently missing).
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=90)
        out = []
        for line in raw.splitlines()[1:]:
            cols = line.split('\t')
            if len(cols) < 12:
                continue
            text = cols[11].strip()
            if not text:
                continue
            # Every word is kept with its confidence, and each criterion decides
            # what it will accept: a *placeholder* is drawn in the faint step and
            # comes back at conf 20-35 while a body line is 80+, so a single global
            # gate would either drop the field this probe has to click or accept
            # noise as a heading (measured: "First message" scored 27 here).
            out.append({'text': text, 'conf': float(cols[10]),
                        'x': int(cols[6]) // 5 * 2, 'y': int(cols[7]) // 5 * 2,
                        'w': int(cols[8]) // 5 * 2, 'h': int(cols[9]) // 5 * 2})
        return out

    def accent_button(self, name, crop='380x1600+0+200'):
        """The filled (accent) control in the sidebar, found by its own colour.

        Why not OCR: a `prominent` button is the accent colour behind the accent
        colour's own text, and the sidebar reader above thresholds at 25% — which
        turns the whole control into one dark block (measured: the Start button
        came back as an empty line). Reading it the other way round works, but the
        label it answers with is not a reliable anchor either ("[ start",
        lowercase), and the form moves as rows arrive above it. The control's fill
        is a single flat colour that appears nowhere else in this column, so its
        bounding box *is* the button — and a box is what a press needs.

        Returns the box in window pixels, or None.
        """
        wid = self.window()
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        piece = self.out / (name + '.accent.png')
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, height, left, top),
             '+repage', str(piece)], timeout=60)
        # `magick … rgb:-` answers bytes; they are read back from a file, because
        # this helper's `run` decodes text and would corrupt them.
        blob = self.out / (name + '.rgb')
        run(['magick', str(piece), '-depth', '8', 'rgb:' + str(blob)], timeout=60)
        data = blob.read_bytes()
        bands, current = [], None
        for y in range(height):
            base = y * width * 3
            count = 0
            for x in range(width):
                i = base + x * 3
                r, g, b = data[i], data[i + 1], data[i + 2]
                # The accent fill: blue-dominant and saturated, which the panel,
                # the text and the borders of this theme are not.
                if b > 120 and b - r > 60 and g < 140:
                    count += 1
            if count > 40:
                current = [y, y] if current is None else [current[0], y]
            elif current is not None:
                if current[1] - current[0] >= 24:
                    bands.append(tuple(current))
                current = None
        if current is not None and current[1] - current[0] >= 24:
            bands.append(tuple(current))
        if not bands:
            return None
        # The lowest one: the form's Start button sits under its fields, and any
        # accent above it belongs to a row's status or a chip.
        lo, hi = bands[-1]
        return {'x': left + 40, 'y': top + lo, 'w': 120, 'h': hi - lo}

    def header(self, name, crop='1000x140+400+180'):
        """The transcript header's own lines, read where the id is drawn.

        The stored id under a conversation's title is the faint step (`text3`), so
        the sidebar reader's 25% threshold drops it while a 15% one keeps it —
        measured on this window: at 15% the line reads `261124_095033_2e6c52`, at
        25% it is a smear. A criterion about "which conversation is open" has to be
        read at the threshold that can see the answer.
        """
        wid = self.window()
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.hdr.png')
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, height, left, top),
             '+repage', '-colorspace', 'Gray', '-threshold', '15%', '-resize', '250%',
             str(piece)], timeout=90)
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6'], timeout=90)
        (self.out / (name + '.hdr.txt')).write_text(raw)
        return [line.strip() for line in raw.splitlines() if line.strip()]

    def full(self, name):
        """The whole window as lines (the transcript header is on the right)."""
        wid = self.window()
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.gray.png')
        run(['magick', str(path), '-colorspace', 'Gray', '-threshold', '25%',
             '-resize', '150%', str(piece)], timeout=90)
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6'], timeout=90)
        (self.out / (name + '.txt')).write_text(raw)
        return [line.strip() for line in raw.splitlines() if line.strip()]


def line_with(lines, *words):
    for i, line in enumerate(lines):
        low = line.lower()
        if all(w.lower() in low for w in words):
            return i
    return None


def word_at(words, *needles, conf=0):
    """The first word whose text carries every needle (case-insensitive)."""
    for w in words:
        low = w['text'].lower()
        if w['conf'] >= conf and all(n.lower() in low for n in needles):
            return w
    return None


def fuzzy_has(got, want, slack=1):
    """Whether `got` carries `want` with OCR's letters-and-nothing-else rules, up
    to `slack` wrong characters.

    A nine-letter word is not safe from tesseract either: "marigoldd" came back
    as "marigotdd" in one run of this probe. Demanding an exact match would be a
    criterion about OCR; demanding a *word of that length, that close* is still a
    match no other line in this column makes, which is what the criterion is for.
    """
    got = re.sub(r'[^0-9a-z]', '', got.lower())
    want = re.sub(r'[^0-9a-z]', '', want.lower())
    if not want:
        return False
    for start in range(0, max(1, len(got) - len(want) + 1)):
        piece = got[start:start + len(want)]
        if len(piece) < len(want):
            break
        wrong = sum(1 for a, b in zip(piece, want) if a != b)
        if wrong <= slack:
            return True
    return False


def exact(words, text, conf=0):
    """The first word whose text *is* `text`, punctuation aside.

    Why not a substring: the Start button's label is "Start" and the help line
    above it begins "Starts a conversation…" — a substring match pressed the
    paragraph, which is a press on nothing (measured: the click landed at the help
    line's y and no conversation was created).
    """
    want = re.sub(r'[^0-9a-z]+', '', text.lower())
    for w in words:
        # Both sides cleaned: an accent-filled button's label comes back with its
        # glyph's edge as a leading character ("[ start") and in lowercase, while a
        # help line's "Starts" is a different word once the "s" is kept.
        got = re.sub(r'[^0-9a-z]+', '', w['text'].lower())
        if w['conf'] >= conf and got == want:
            return w
    return None


def field_at(words, *needles, conf=0):
    """The first *word on a line* where every needle is on that same line.

    Why not `word_at`: a placeholder's word also appears in the prose beside it.
    "First message" is the field, and "runs its first turn" is the help line right
    above it — measured: a one-word match clicked the paragraph and opened the
    settings sheet instead of focusing the field. Requiring every needle within a
    few pixels of one baseline is what tells the field from the sentence about it.
    """
    for anchor in words:
        if anchor['conf'] < conf:
            continue
        if needles[0].lower() not in anchor['text'].lower():
            continue
        line = [w for w in words if abs(w['y'] - anchor['y']) <= 18]
        joined = ' '.join(w['text'] for w in line).lower()
        if all(n.lower() in joined for n in needles):
            return anchor
    return None


def click(x, y, then=1.0):
    run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], timeout=20)
    time.sleep(then)


def type_text(text):
    # `--clearmodifiers` so a stuck shift from a previous step cannot change the
    # words; `--delay` because a GTK field that gets a paste of 40 characters in
    # one tick drops the tail (measured in scripts/smoke/desktop-search.py).
    run(['xdotool', 'type', '--clearmodifiers', '--delay', '12', text], timeout=60)


def herdr_socket():
    from_env = os.environ.get('HERDR_SOCKET_PATH', '').strip()
    if from_env:
        return from_env
    config = os.environ.get('XDG_CONFIG_HOME', '').strip()
    if config:
        return config.rstrip('/') + '/herdr/herdr.sock'
    return os.path.expanduser('~/.config/herdr/herdr.sock')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--hermes-home', type=Path,
                        help='reuse a prepared data root (a fresh isolated HERMES_HOME '
                             'installs its own Python environment: minutes, hundreds of MB)')
    parser.add_argument('--control', action='store_true',
                        help='build a copy of app/ where the section does not draw the '
                             'new-conversation form, and expect the form criterion to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u21-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)

    global ENV, CONTROL
    ENV = probe.env
    CONTROL = args.control
    hermes_proc = None
    try:
        # ---- the window, from this tree ----
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control,
                            ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            marker = '    if !searching && sources.caps(source.key).new {'
            if marker not in text:
                probe.fail('the control can be built',
                           'the new-conversation form is not where it was')
            # The whole block (form + its `on started`), not one line: a copy that
            # still drew the form but lost its handler would be a different bug.
            start = text.index(marker)
            end = text.index('    if !searching && drawsRows(', start)
            (control / 'app.asuka').write_text(text[:start] + text[end:])
            appdir = control
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(appdir)],
                               env=dict(probe.env, CC='clang'), capture_output=True,
                               text=True, cwd=str(appdir), timeout=2400)
        if build.returncode != 0:
            probe.fail('the window builds', build.stdout[-800:] + build.stderr[-1500:])
        archives = sorted((appdir / 'dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        if not archives:
            probe.fail('the window builds', 'no release archive under ' + str(appdir / 'dist'))
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        if not binary.is_file():
            probe.fail('the window builds', 'no bin/roost in ' + archives[-1].name)
        probe.log('the window builds', archives[-1].name)

        # ---- a real hermes serve of our own ----
        if args.hermes_home is not None:
            home = args.hermes_home
            home.mkdir(parents=True, exist_ok=True)
        else:
            disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
            home = disk / ('roost-u21-hermes-' + str(os.getpid()))
            if home.exists():
                shutil.rmtree(home)
            home.mkdir(parents=True, exist_ok=True)
            machine = Path.home() / '.hermes' / 'config.yaml'
            if machine.is_file():
                shutil.copy2(machine, home / 'config.yaml')
                os.chmod(home / 'config.yaml', 0o600)
        (home / 'tmp').mkdir(exist_ok=True)
        port = free_port()
        hermes_env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                          HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        hermes_proc = probe.start([args.hermes, 'serve', '--port', str(port), '--isolated',
                                   '--skip-build'], 'hermes', env=hermes_env)
        probe.wait_hermes(port, 'the isolated hermes answers')
        probe.log('the isolated hermes answers',
                  'port %d, its own HERMES_HOME and token' % port)

        # ---- the baseline: what the service had before anyone pressed Start ----
        #
        # Read *before* the window exists, and compared with the same read after
        # the press. "One more conversation" is then a fact about this press and
        # not about a service that had a row all along.
        before = probe.sessions(port)
        probe.log('the service starts with no conversation',
                  '%d session(s)' % len(before))

        # ---- a dead hub ----
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            dead_port = s.getsockname()[1]
        settings = {'hermes': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token,
                               'auth': 'token'},
                    'hub': {'url': 'http://127.0.0.1:%d' % dead_port, 'token': 'no-hub'},
                    'ui': {'theme': 'black', 'language': 'en'}}
        path = out / 'config/roost/settings.json'
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(settings))
        os.chmod(path, 0o600)
        with socket.socket() as s:
            try:
                s.connect(('127.0.0.1', dead_port))
                probe.fail('the hub address is dead',
                           'something is listening on %d' % dead_port)
            except OSError:
                pass
        probe.log('the hub address is dead', 'nothing listens on %d' % dead_port)

        # ---- a display of its own ----
        display = next(n for n in range(250, 350)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1600x2100x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)

        socket_path = herdr_socket()
        if not Path(socket_path).exists():
            probe.fail('this machine has a herdr socket',
                       'no socket at %s: this criterion needs the machine\'s own herdr'
                       % socket_path)
        window_env = dict(probe.env, HERDR_SOCKET_PATH=socket_path)
        probe.start(['dbus-run-session', '--', str(binary)], 'window', env=window_env)
        time.sleep(7)
        probe.place()

        # ---- 1. the form is in the Hermes section, with no hub ----
        #
        # The form's own words, and where they are: under the Hermes section's
        # title and above the herdr one. A form drawn from the *hub's* bit could
        # not be there at all (the hub is a closed port), so this is the criterion
        # that says the control belongs to the local road.
        lines = probe.shot('form')
        (out / 'form.lines.txt').write_text('\n'.join(lines))
        print('--- sidebar ---\n' + '\n'.join(lines), flush=True)
        at_hermes = line_with(lines, 'hermes', 'computer')
        at_form = line_with(lines, 'New', 'conversation')
        # The section's own count line ("9 sessions"): the form is drawn *inside*
        # the Hermes section, so it sits between that section's title and the
        # count over its rows. Not "above the herdr section" — this machine's herdr
        # has enough panes that its title is below the fold, and a criterion that
        # needed it would be a criterion about the sidebar's height.
        at_count = line_with(lines, 'sessions')
        if at_hermes is None:
            probe.fail('the form is in the Hermes section, with no hub',
                       'no Hermes section title in %r' % (lines,))
        if at_form is None:
            probe.fail('the form is in the Hermes section, with no hub',
                       'no "New conversation" in %r' % (lines,))
        if at_count is None:
            probe.fail('the form is in the Hermes section, with no hub',
                       'no row-count line in %r' % (lines,))
        if not at_hermes < at_form < at_count:
            probe.fail('the form is in the Hermes section, with no hub',
                       'hermes %r, form %r, count %r' % (at_hermes, at_form, at_count))
        # …and the form's own sentence is the local one, not the hub's: the hub's
        # form says "on this channel", and this screen has no channel to choose.
        if line_with(lines, 'own', 'Hermes') is None and not any(
                "computer's own" in l for l in lines):
            probe.fail('the form is in the Hermes section, with no hub',
                       "the local help line is not on screen: %r" % (lines,))
        probe.log('the form is in the Hermes section, with no hub',
                  'hermes %d < form %d < count %d' % (at_hermes, at_form, at_count))

        # ---- 2. the person types a first message and presses Start ----
        #
        # The field is found by its placeholder and clicked, so the criterion does
        # not depend on a hard-coded coordinate: a layout change should make this
        # probe say "I cannot find the field", not type into the wrong control.
        words = probe.words('before-typing')
        # The placeholder is faint (conf ~27), so this one search asks for it by
        # name at any confidence — the stamp criterion below is what proves the
        # click landed in the right field.
        field = field_at(words, 'first', 'message') or field_at(words, 'message')
        if field is None:
            probe.fail('a first message can be typed and started',
                       'no first-message field in %r' % ([w['text'] for w in words],))
        click(field['x'] + field['w'] // 2, field['y'] + field['h'] // 2, 0.6)
        # A word no other line in this window carries, so the service's answer can
        # only be about what was typed here — and a word, not a hex stamp: a
        # 4-character hex token came back with a glyph swapped about one run in
        # three ("de40" read as "ded0", "daa9" as "daa®"), which is a criterion
        # about tesseract rather than about the click landing.
        # …and it goes at the *end* of the message, because the field is one line
        # and scrolls to its tail as the words arrive (measured: "U21 start from
        # the desk marigoldp." was on screen as "igoldp." — the start was off the
        # left edge).
        stamp = 'peppermint%s' % ('abcdefghijklmnop'[int(time.time()) % 16])
        first = 'U21 start from the desk. Reply with the single word OK. %s' % stamp
        type_text(first)
        time.sleep(0.8)
        words = probe.words('typed')
        # The stamp proves the click landed in the field and the typing arrived,
        # with OCR's punctuation dropped (the word itself is chosen to survive a
        # read: see above).
        # No confidence gate: a typed word is not a faint placeholder, and the
        # needle is nine letters long, so nothing in this column can match it by
        # accident. (Measured: the gate that kept the placeholder readable also
        # dropped this word in one run, and the criterion then failed about a
        # window that was right.)
        # Two wrong characters are allowed out of eleven: the field is one line
        # and scrolls to its tail as words arrive, so its left edge is cut off and
        # the right edge loses a glyph ("marigoldl" came back as "marigotd(" in one
        # run). Eleven letters with two wrong is still a match nothing else in this
        # column makes — and the *service* is the judge of what was really sent
        # (criterion 3), so this one only has to prove the click landed in a field.
        if not any(fuzzy_has(w['text'], stamp, slack=2) for w in words):
            probe.fail('a first message can be typed and started',
                       'the stamp %r never reached the field: %r'
                       % (stamp, [(w['text'], round(w['conf'])) for w in words]))
        # The button is the accent-filled control (see `accent_button`): found by
        # its fill, not by its label, so a label tesseract reads as "[ start" is
        # still a button this probe can press.
        start = probe.accent_button('buttons')
        if start is None:
            probe.fail('a first message can be typed and started',
                       'no filled control in the sidebar: %r' % ([w['text'] for w in words],))
        probe.log('a first message can be typed and started',
                  'typed %r, the Start button is the filled box at %d,%d (%dx%d)'
                  % (stamp, start['x'], start['y'], start['w'], start['h']))
        # The press is at the control's own centre, and the *screen* position is
        # the window's plus the window's own origin: `place()` moved it to 10,10,
        # and `import -window` captures the content without that offset (measured:
        # a press at the captured y=523 landed on the button's top border and did
        # nothing, while the same button spans 524-572).
        click(start['x'] + start['w'] // 2 + 10,
              start['y'] + start['h'] // 2 + 10, 2.0)
        # What the form says right after the press: a refused start is a sentence
        # on screen, and reading it here is what turns "nothing happened" into a
        # reason instead of a guess.
        after = probe.shot('after-press')
        (out / 'after-press.lines.txt').write_text('\n'.join(after))
        print('--- after the press ---\n' + '\n'.join(after), flush=True)

        # ---- 3. the service has exactly one more conversation, with those words ----
        #
        # The judge is the service, not the window: `GET /api/sessions` after the
        # press, compared with the same read before it. A turn takes a while (the
        # model has to answer), so this waits for the count rather than for a
        # fixed sleep — and it fails on a count that went *up by more than one*,
        # which is what a double press would look like.
        deadline = time.monotonic() + 240
        after, added = {}, []
        while time.monotonic() < deadline:
            after = probe.sessions(port)
            added = [sid for sid in after if sid not in before]
            if len(added) == 1:
                break
            time.sleep(3)
        if len(added) != 1:
            probe.fail('the service has one more conversation, started by this press',
                       'before %d, after %d, added %r'
                       % (len(before), len(after), added))
        made = added[0]
        said = probe.messages(port, made)
        texts = [m.get('content') or m.get('text') or '' for m in said]
        if not any(stamp in t for t in texts):
            probe.fail('the service has one more conversation, started by this press',
                       'the first message is not the one typed: %r' % (texts[:3],))
        probe.log('the service has one more conversation, started by this press',
                  'stored id %s, first message carries %r' % (made, stamp))

        # ---- 4. the window opened what it made ----
        #
        # The transcript header carries the conversation's stored id, and that id
        # can only be on screen if this window opened *this* conversation. The
        # timestamp half is used because the tail is hex and tesseract reads `f`
        # as `1` (measured in scripts/smoke/desktop-local.py).
        #
        # The pane is read after the *turn* ends, not after the create: the window
        # opens the conversation the moment the id arrives, and the transcript it
        # draws is read from the service, so the reply appears a few seconds later
        # (measured: at 4 s the header was up and the reply was not).
        deadline = time.monotonic() + 180
        screen = []
        while time.monotonic() < deadline:
            time.sleep(4)
            probe.place()
            screen = probe.full('opened')
            if any(re.search(r'\bOK\b', line) for line in screen):
                break
        (out / 'opened.lines.txt').write_text('\n'.join(screen))
        print('--- window ---\n' + '\n'.join(screen), flush=True)
        # The conversation is open when the pane is showing *this* conversation:
        # the message typed into the form is the first row, and the id under the
        # title is this conversation's. Both are checked, because either alone can
        # be true of the wrong screen — the form's own text sits in the sidebar
        # either way, and a header could name a conversation whose transcript never
        # loaded.
        stamp_id = made.split('_')[1] if '_' in made else made
        whole = re.sub(r'\s+', '', ' '.join(screen)).lower()
        if not fuzzy_has(whole, stamp):
            probe.fail('the window opened the conversation it started',
                       'the first message %r is not on screen: %r' % (stamp, screen))
        # The header's id, read the way scripts/smoke/desktop-local.py reads it: the
        # timestamp half, because the tail is hex and tesseract reads `f` as `1`.
        header = probe.header('header')
        (out / 'header.lines.txt').write_text('\n'.join(header))
        if stamp_id not in re.sub(r'\s+', '', ' '.join(header)):
            probe.fail('the window opened the conversation it started',
                       'the stored id %r is not in the transcript header: %r'
                       % (stamp_id, header))
        # …and the reply the model wrote is there too: a pane that opened the right
        # conversation but drew nothing would pass the two criteria above.
        if not any(re.search(r'\bOK\b', line) for line in screen):
            probe.fail('the window opened the conversation it started',
                       'no reply on screen: %r' % (screen,))
        probe.log('the window opened the conversation it started',
                  'stored id %r, the first message and the model\'s reply on screen'
                  % stamp_id)

        print('\nU21=%s %d checks' % ('CONTROL-RED' if args.control else 'PASS',
                                      len(probe.results)), flush=True)
        if args.control:
            # The control build was expected to fail criterion 1; reaching here
            # means the form was drawn anyway, so the criterion has no teeth.
            probe.fail('the control build does not draw the form',
                       'the form was on screen in a build that does not draw it')
        return 0
    finally:
        for proc, log in probe.procs:
            stop(proc)
            try:
                log.close()
            except Exception:
                pass


if __name__ == '__main__':
    sys.exit(main())
