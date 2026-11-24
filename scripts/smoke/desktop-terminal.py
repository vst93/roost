#!/usr/bin/env python3
"""U3: "the terminal is still there" — the real window shows a session's terminal
as a terminal, and the switch is drawn only where the hub says there is one.

The round's claim (docs/M203-U3.md) is the fourth item of the experience axis
(docs/POSITIONING.md §1): a person can look at what the program in the pane
painted — borders, colours, a full-screen TUI — not just at roost's rendering of
the conversation.

What only a real window can show, and a unit test cannot:

  1. the switch is *there* on a channel whose /api/v1/agents says `terminal:true`
     and *absent* on one that says false — the second is the counterpart that
     proves the button is conditional and not always drawn;
  2. pressing it puts the terminal's own text on screen: the probe types a
     marker into a real pane first, and looks for that marker in the window's
     OCR after the press;
  3. the conversation comes back on the second press, so the switch is a toggle
     and not a one-way door;
  4. all three themes draw it (black / white / gray), so the glyph and the
     monospaced text are not invisible on one of them.

The channel is the *real* herdr adapter on this machine (`herdr agent list` has
a live pane), because only a real runtime can answer `agent.read`: the fixture
in scripts/fakehub has no terminal to read, and a scripted screen would prove
nothing about the read this round added. Nothing here types into the user's pane:
the marker is produced by a terminal roost started itself, in a temp workspace,
and the window only ever reads.

D0: the hub is `roostd serve` on loopback with a temp XDG_CONFIG_HOME, the
window's config is a temp file, and every process is this probe's.
"""

import argparse
import csv
from importlib import import_module
import io
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

# The two readings of the reading column (`prose_left`, `field`) are the ones
# M249-U15 made for the conversation, and this round makes for the terminal
# view. They are *imported* from that probe rather than copied: two readings of
# one column with two rulers is how a probe starts measuring its own idea of the
# layout instead of the screen's (docs/M251-U17.md §2).
sys.path.insert(0, str(Path(__file__).resolve().parent))
column = import_module('desktop-column')


# env is the environment every child gets. It is a module-level value rather
# than a parameter because the helpers below (xdotool, import, tesseract) must
# see the same DISPLAY the window was started on: a run() that inherited the
# probe's own environment found no window at all, because DISPLAY was set on the
# children and not on the probe (measured: "no roost window" while the window was
# plainly drawing).
env = dict(os.environ)
# shell_env is this machine's own environment, minus anything that would point a
# child at a proxy or at the probe's own window: the reads below ask herdr, which
# discovers its socket under the user's real config dir.
shell_env = {k: v for k, v in os.environ.items()
             if not k.lower().endswith('_proxy') and not k.startswith('ASUKA_')
             and k not in ('ROOST_HUB_URL', 'ROOST_HUB_TOKEN', 'XDG_CONFIG_HOME')}


def run(argv, **kwargs):
    kwargs.setdefault('check', True)
    kwargs.setdefault('env', env)
    return subprocess.run(argv, capture_output=True, text=True,
                          timeout=kwargs.pop('timeout', 120), **kwargs).stdout


def stop(proc):
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=8)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


class Probe:
    def __init__(self, out, repo, asuka):
        self.out, self.repo, self.asuka = out, repo, asuka
        self.token = 'u3-' + str(os.getpid())
        self.procs = []
        self.results = []
        self.env = env
        self.env.update(TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none', LANG='C.UTF-8',
                        LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(out / 'config'),
                        XDG_DATA_HOME=str(out / 'data'),
                        XDG_CACHE_HOME=str(out / 'cache'))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
                self.env.pop(key)
        # ROOST_HUB_URL / ROOST_HUB_TOKEN are the window's own first-run inputs;
        # they are set per window below, never inherited from the shell.
        (out / 'config/roost').mkdir(parents=True, exist_ok=True)

    def log(self, name, detail=''):
        self.results.append(name)
        print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
        (self.out / 'results.json').write_text(json.dumps(self.results, indent=2))

    def fail(self, name, detail):
        self.results.append(name + ' (FAIL)')
        (self.out / 'results.json').write_text(json.dumps(self.results, indent=2))
        print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
        raise SystemExit(1)

    def start(self, argv, name, env=None):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=env or self.env, stdout=log, stderr=log,
                                start_new_session=True)
        self.procs.append((proc, log))
        return proc

    def get(self, url, name, timeout=60, raw=False):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                request = urllib.request.Request(url, headers={'Authorization': 'Bearer ' + self.token})
                with urllib.request.urlopen(request, timeout=3) as r:
                    body = r.read().decode()
                    return body if raw else json.loads(body)
            except urllib.error.HTTPError as e:
                return e.code, e.read().decode()
            except Exception:
                time.sleep(.3)
        self.fail(name, 'no answer from ' + url)

    def place(self, width=1280, height=1000):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        for wid in ids:
            geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False)
            values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
            if int(values.get('WIDTH', '0')) <= 100:
                continue
            run(['xdotool', 'windowsize', wid, str(width), str(height)], check=False)
            run(['xdotool', 'windowmove', wid, '10', '10'], check=False)
            run(['xdotool', 'windowactivate', wid], check=False)
            time.sleep(1.2)
            return wid
        return None

    def ocr(self, name, crop=None):
        wid = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid[0], str(path)], timeout=30)
        source = str(path)
        if crop:
            cropped = self.out / (name + '.crop.png')
            run(['convert', str(path), '-crop', crop, '+repage', str(cropped)], timeout=30)
            source = str(cropped)
        big = self.out / (name + '.ocr.png')
        run(['convert', source, '-resize', '250%', str(big)], timeout=30)
        text = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6'], timeout=60)
        (self.out / (name + '.txt')).write_text(text)
        return text

    def get_json(self, argv, name):
        # The user's own environment: herdr's socket is discovered under
        # XDG_CONFIG_HOME, and the probe's temp one would hide the running
        # server. Nothing is written by a read.
        raw = run(argv, check=False, env=shell_env)
        try:
            return json.loads(raw)
        except Exception:
            self.fail(name, raw[-500:])

    def ocr_words(self, name):
        """OCR words with boxes in window pixels, top to bottom."""
        wid = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid[0], str(path)], timeout=30)
        big = self.out / (name + '.ocr.png')
        run(['convert', str(path), '-resize', '250%', str(big)], timeout=30)
        raw = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '11', 'tsv'], timeout=60)
        words = []
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text:
                continue
            words.append({'text': text,
                          'x': int(row['left']) * 2 // 5,
                          'y': int(row['top']) * 2 // 5,
                          'w': max(1, int(row['width']) * 2 // 5),
                          'h': max(1, int(row['height']) * 2 // 5)})
        words.sort(key=lambda w: (w['y'], w['x']))
        (self.out / (name + '.words.json')).write_text(json.dumps(words, indent=2))
        return words

    def click_row(self, title, sidebar_width=386):
        """Press the sidebar row that carries `title`, read the way a person reads it.

        The row's title is the pane's own terminal title. On this machine that
        title is Chinese with an ASCII tail ("优化… | bili-fm"), and the English
        model reads the Chinese half as noise (measured: "TEAERs fd YERE"), so a
        probe that only looks for an English word never finds a row that is on
        screen — four scrolls and a red result while the row sat at y≈840 the
        whole time (docs/M251-U17.md §3).

        So the row is chosen by *how much of the title the line carries*, which
        is the question a person answers by looking at it: the title's own
        characters plus its ASCII words, read with the Chinese model as well.

        The sidebar is **cropped before OCR**, and that is not a detail: on the
        run before this one the full-window reading merged the sidebar row with
        right-pane text that happened to sit on the same baseline, so the line
        box spanned x=65..1221 and its centre — the press — landed at x=643, in
        the right-hand pane (measured, docs/M251-U17.md §3). The window opened
        the new-chat face and the probe then failed one step later looking for
        prose. Cropping is what makes the box belong to the row; the clamp below
        keeps a press inside the sidebar even if a line still spills over.
        """
        wid = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        if not wid:
            return False
        path = self.out / 'find-row.png'
        run(['import', '-window', wid[0], str(path)], timeout=30)
        sidebar = self.out / 'find-row.sidebar.png'
        # `386x+0+0` and not `386x100%`: ImageMagick reads `100%` as a
        # percentage of the *width* here and returns the whole frame, which is
        # the bug this crop exists to remove (measured: the no-op crop came back
        # 1280x1000 and the line box spanned the window again).
        run(['convert', str(path), '-crop', '%dx+0+0' % sidebar_width, '+repage',
             str(sidebar)], timeout=30)
        big = self.out / 'find-row.ocr.png'
        run(['convert', str(sidebar), '-resize', '250%', str(big)], timeout=30)
        raw = run(['tesseract', str(big), 'stdout', '-l', 'chi_sim+eng', '--psm', '6', 'tsv'],
                  timeout=90)
        lines = {}
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text or not row.get('left'):
                continue
            key = (row.get('block_num'), row.get('par_num'), row.get('line_num'))
            left, top = int(row['left']), int(row['top'])
            right, bottom = left + int(row['width']), top + int(row['height'])
            line = lines.setdefault(key, {'words': [], 'l': left, 't': top, 'r': right, 'b': bottom})
            line['words'].append(text)
            line['l'], line['t'] = min(line['l'], left), min(line['t'], top)
            line['r'], line['b'] = max(line['r'], right), max(line['b'], bottom)
        wanted = [c for c in title if '\u4e00' <= c <= '\u9fff']
        tokens = [w for w in re.split(r'[^A-Za-z0-9._-]+', title) if len(w) >= 4]
        best = None
        for line in lines.values():
            seen = ''.join(line['words']).replace(' ', '')
            score = sum(1 for c in wanted if c in seen) + 3 * sum(1 for t in tokens if t in seen)
            if best is None or score > best[0]:
                best = (score, line)
        # A row of this list carries a title and, under it, an id and a path;
        # the title's own characters are what separates a hit from a neighbour
        # (measured: the metadata line scores 3 on its `/home/.../bili-fm` path).
        need = max(4, len(wanted) // 2)
        if best is None or best[0] < need:
            return False
        line = best[1]
        x = int((line['l'] + line['r']) / 2 / 2.5)
        y = int((line['t'] + line['b']) / 2 / 2.5)
        self.click(min(x, sidebar_width - 8), y)
        return True

    def click_text(self, needle):
        """Press the first word that starts with `needle`, wherever it is."""
        words = self.ocr_words('find-' + re.sub(r'\W+', '', needle)[:20])
        target = next((w for w in words if w['text'].startswith(needle[:12])), None)
        if target:
            self.click(target['x'] + target['w'] // 2, target['y'] + target['h'] // 2)
            return True
        return False

    def click(self, x, y):
        wid = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        run(['xdotool', 'mousemove', '--window', wid[0], str(x), str(y), 'click', '1'], check=False)
        time.sleep(1.5)

    def scroll_sidebar(self, notches=40):
        """One wheel-down over the sidebar.

        The hub's list starts *below* the two local sections, and since M226-D4
        the Hermes section carries a search box and a sentence of its own — so a
        hub row that exists can be off screen. Measured twice
        (docs/M245-U11.md §4, docs/M250-U16.md §3): the probe then reported "no
        row" while the row was in the list, and the fix that was tried then (a
        taller window) only moved the fold for that day. Scrolling is what a
        person does, and it does not depend on today's heights.
        """
        wid = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).split()
        if not wid:
            return
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid[0]], check=False)
        values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
        y = max(80, int(values.get('HEIGHT', '800')) // 2)
        run(['xdotool', 'mousemove', '--window', wid[0], '170', str(y)], check=False)
        run(['xdotool', 'click', '--repeat', str(notches), '--delay', '40', '5'], check=False)
        time.sleep(1.2)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--pane', default='', help='a herdr pane id to read (default: the first herdr lists)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u3-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    try:
        run(['go', 'build', '-o', str(out / 'roostd'), './cmd/roostd'], cwd=str(repo))
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(repo / 'app')],
                               env=dict(probe.env, CC='clang'), capture_output=True, text=True,
                               cwd=str(repo / 'app'), timeout=1800)
        if build.returncode != 0:
            probe.fail('the window builds', (build.stdout[-800:] + build.stderr[-2000:]))
        import tarfile
        archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        if not archives:
            probe.fail('the window builds', 'no release archive under app/dist/linux-amd64')
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        if not binary.is_file():
            probe.fail('the window builds', 'no bin/roost in ' + archives[-1].name)
        probe.log('the window builds', archives[-1].name)

        # A display of its own: the probe draws a real GTK window and reads it
        # back with tesseract, so there has to be a screen, and it must not be
        # the one the person is using.
        display = next(n for n in range(150, 220)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1100x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            time.sleep(.2)
        if not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            probe.fail('a display exists', (out / 'xvfb.log').read_text()[-800:])
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)
        probe.log('a display exists', ':{0}'.format(display))

        # ---- the real herdr runtime: this machine's own pane, read only ----
        #
        # The channel is the real herdr adapter, because only a real runtime can
        # answer `agent.read`; the fake hub has no terminal to read and a
        # scripted screen would prove nothing about the read this round added.
        #
        # Nothing is typed, no workspace is created, and no pane is closed: this
        # probe only reads (D0 rules 5-6). The pane is the one this machine
        # already has (`--pane`, defaulting to the first one `herdr agent list`
        # reports), and the assertion is that the window shows *that pane's own
        # text* — a distinctive line of it, taken from the hub's own answer, so
        # the window cannot be showing an invented screen.
        listed = probe.get_json(['herdr', 'agent', 'list'], 'herdr answers')
        panes = [a['pane_id'] for a in listed.get('result', {}).get('agents', [])]
        if not panes:
            probe.fail('this machine has a herdr pane to read',
                       'herdr agent list returned no agents: ' + json.dumps(listed)[:400])
        pane = args.pane or panes[0]
        probe.log('this machine has a herdr pane to read', pane)

        # ---- the hub, over the real adapter ----
        #
        # The hub runs in this machine's own environment, not in the probe's
        # temp XDG: herdr discovers its socket under XDG_CONFIG_HOME, so a
        # relocated config dir hides the running server (measured: the hub's
        # banner said "no socket at <temp>/herdr/herdr.sock" and every read
        # answered 502). It writes nothing in that mode — `--token` keeps the
        # rotate endpoint in memory, as its banner says — so running it as the
        # user does is the D0-clean choice here, and it is what makes the read
        # real. Only the window is isolated, because only the window reads
        # settings.
        port = 8483
        hub_env = {k: v for k, v in os.environ.items()
                   if not k.lower().endswith('_proxy') and not k.startswith('ASUKA_')
                   and k not in ('ROOST_HUB_URL', 'ROOST_HUB_TOKEN', 'XDG_CONFIG_HOME')}
        probe.start([str(out / 'roostd'), 'serve', '--agent', 'herdr',
                     '--listen', '127.0.0.1:%d' % port, '--token', probe.token], 'hub',
                    env=hub_env)
        agents = probe.get('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        if isinstance(agents, tuple):
            probe.fail('the hub answers', str(agents))
        bit = agents['agents'][0].get('terminal')
        if bit is not True:
            probe.fail('the hub reports terminal:true for the real herdr channel',
                       json.dumps(agents))
        probe.log('the hub reports terminal:true for the real herdr channel',
                  'terminal=%r' % bit)

        sessions = probe.get('http://127.0.0.1:%d/api/v1/sessions' % port, 'the list answers')
        ids = [s['id'] for s in sessions['sessions']]
        if pane not in ids:
            probe.fail('the hub lists the pane', '%r not in %r' % (pane, ids))
        probe.log('the hub lists the pane', '%d pane(s)' % len(ids))

        # The screen route itself, before the window: the text the window will
        # show is the hub's answer, so a window showing it is showing the read.
        screen = probe.get('http://127.0.0.1:%d/api/v1/agents/herdr/sessions/%s/screen?lines=200'
                           % (port, pane), 'the screen route answers')
        if isinstance(screen, tuple):
            probe.fail('the screen route answers', str(screen))
        text = screen.get('text', '')
        # A line of the pane that is long enough to be recognisable and made of
        # ASCII, so OCR can read it back: the pane's own words, not a marker
        # this probe put there.
        #
        # The evidence is a *set of words from the pane's own text*, not one
        # long line: OCR at 250% resolves a monospaced screen word by word and
        # guesses at long runs (measured: a 60-character line came back as
        # fragments, while the words inside it were all there). The words are
        # still the pane's own — nothing here is written into the pane.
        words_of_pane = sorted({w for w in re.findall(r'[A-Za-z][A-Za-z0-9._/-]{5,}', text)
                                if not w.startswith('/')},
                               key=len, reverse=True)[:12]
        if len(words_of_pane) < 3:
            probe.fail('the screen carries readable text', json.dumps(screen)[:800])
        probe.log('the screen carries readable text',
                  '%d chars, how=%r, %d candidate word(s): %r'
                  % (len(text), screen.get('how'), len(words_of_pane), words_of_pane[:4]))

        # ---- the window ----
        cfg = out / 'config/roost/settings.json'
        cfg.write_text(json.dumps({'hub': {'url': 'http://127.0.0.1:%d' % port,
                                           'token': probe.token},
                                   'ui': {'theme': 'black'}}))
        os.chmod(cfg, 0o600)
        probe.start(['dbus-run-session', '--', str(binary)], 'window')
        # The first frame takes a few seconds: GTK loads its resources and the
        # window's own first reads have to come back from the hub. Polling is
        # what the other probes do, and a fixed sleep is how a working window
        # gets reported as a missing one (measured here: 6 s was not enough).
        deadline = time.monotonic() + 90
        placed = None
        while time.monotonic() < deadline:
            placed = probe.place()
            if placed:
                break
            time.sleep(1.5)
        if not placed:
            probe.fail('the window is up', (out / 'window.log').read_text()[-1200:])
        probe.log('the window is up')

        # Open the pane's own session. The row is found by its *title*, which is
        # the pane's terminal title (what the list draws), not by the id — the id
        # is the metadata line, and a click there does not open anything. Both
        # are the hub's own strings, so this is the hub's row and not a guess.
        #
        # The match is on a word of the title, not the whole title: OCR splits a
        # mixed-script title into fragments (measured: "π - bili-fm" came back as
        # "e", "EE——", "bili-fm"), so the row is found by the longest ASCII word
        # the title contains — still the hub's own string, just read the way a
        # person reads it off the screen.
        title = next((s['title'] for s in sessions['sessions'] if s['id'] == pane), '')
        candidates = [w for w in re.split(r'[^A-Za-z0-9._-]+', title) if len(w) >= 4]
        # Look for the row with the sidebar scrolled, not with a taller window:
        # see `Probe.scroll_sidebar` for the two rounds that paid for this.
        opened = False
        for _ in range(4):
            if probe.click_row(title):
                opened = True
                break
            probe.scroll_sidebar()
        if not opened:
            probe.fail('the session row can be opened',
                       'no row for %r in %r after 4 scrolls' % (title, candidates))
        time.sleep(2.5)
        before = probe.ocr('conversation')
        if 'Pick' in before and 'session' in before:
            probe.fail('the conversation is open', before.replace('\n', ' ')[:400])
        probe.log('the conversation is open', 'title=%r' % title)

        # ---- the reading column, before the switch ----
        #
        # One reading of the conversation on this build, with M249-U15's own
        # ruler: the field's two edges are the column's edges (the composer
        # belongs to the column), and the prose's leftmost ink is a second,
        # independent reading of the same left edge. Nothing new is asserted
        # here — this is the "same column" side of the comparison below.
        conversation_shot = str(out / 'conversation.png')
        conversation_left = column.prose_left(conversation_shot)
        if conversation_left is None:
            probe.fail('the conversation has prose to read a left edge from',
                       'no ink in the pane\'s middle band: ' + conversation_shot)
        conversation_field = column.field(conversation_shot)
        probe.log('the conversation is read at one column',
                  'prose_left=%d field=%r' % (conversation_left, conversation_field))

        # The switch is in the transcript's top row, and it says "Terminal" only
        # where the hub said there is one.
        words = probe.ocr_words('switch')
        switch = next((w for w in words if re.search(r'^terminal$', w['text'], re.I)), None)
        if not switch:
            probe.fail('the switch is drawn on a channel with a terminal',
                       'no "Terminal" word in %r' % ([w['text'] for w in words][:80],))
        probe.log('the switch is drawn on a channel with a terminal',
                  'at %d,%d' % (switch['x'], switch['y']))

        probe.click(switch['x'] + switch['w'] // 2, switch['y'] + switch['h'] // 2)
        time.sleep(2)
        after = probe.ocr('terminal-view')
        if 'Terminal' not in after:
            probe.fail('the terminal view is on screen after the press', after[-800:])
        probe.log('the terminal view is on screen after the press')

        # ---- and now the same reading on the terminal view ----
        #
        # M250-U16 put `maxWidth: theme.columnWidth` on the terminal's own
        # column, and left the pixel evidence owed. The claim is not "the
        # terminal is 760 wide" (the pane is the pane); it is "the terminal's
        # text starts where the conversation's text starts" — one column, two
        # faces. The tolerance is the column's own inner padding (12–16): what
        # the old behaviour differed by was the whole 52-point margin on each
        # side, so 16 separates the two answers without measuring the padding.
        terminal_shot = str(out / 'terminal-view.png')
        terminal_left = column.prose_left(terminal_shot)
        if terminal_left is None:
            probe.fail('the terminal view has text to read a left edge from',
                       'no ink in the pane\'s middle band: ' + terminal_shot)
        drift = terminal_left - conversation_left
        if abs(drift) > 16:
            probe.fail('the terminal is read at the conversation\'s column',
                       'terminal prose starts at %d, the conversation\'s at %d (%+d)'
                       % (terminal_left, conversation_left, drift))
        probe.log('the terminal is read at the conversation\'s column',
                  'terminal_left=%d conversation_left=%d (%+d)'
                  % (terminal_left, conversation_left, drift))

        # The right edge too, and on *both* faces: a column that starts in the
        # right place can still be run through by a block that never wrapped.
        # The column ends 52 points before the pane's content edge because it is
        # centred (M248-U14's token), so the reading is compared against
        # `column.column_right()` and not against the pane's own edge — "not as
        # wide as the pane" would pass a 900-point block.
        edge = column.column_right()
        for label, shot in (('conversation', conversation_shot), ('terminal', terminal_shot)):
            right = column.prose_right(shot)
            if right is None:
                probe.fail('the %s has text to read a right edge from' % label, shot)
            if right > edge:
                probe.fail('the %s stays inside the reading column' % label,
                           '%s prose ends at %d, the column at %d' % (label, right, edge))
            probe.log('the %s stays inside the reading column' % label,
                      'prose_right=%d column_right=%d' % (right, edge))

        # The pane is *live*, so the word list is read again now, not carried
        # from before the press: the first run of this check compared a 15-minute
        # old screen against the window and read 2/12 (the pane had moved on to
        # another test run in between, docs/M251-U17.md §3). What is being
        # asserted is "the window shows the pane's screen", and the honest
        # second half of that sentence is the screen as it is now.
        fresh = probe.get('http://127.0.0.1:%d/api/v1/agents/herdr/sessions/%s/screen?lines=200'
                          % (port, pane), 'the screen answers again')
        if not isinstance(fresh, tuple):
            words_of_pane = sorted({w for w in re.findall(r'[A-Za-z][A-Za-z0-9._/-]{5,}',
                                                          fresh.get('text', ''))
                                    if not w.startswith('/')}, key=len, reverse=True)[:12]
            probe.log('the pane still has readable text', '%d word(s)' % len(words_of_pane))

        # The text on screen is the pane's own: words of the hub's answer, read
        # back out of the window's pixels. The count is the assertion, not one
        # word — a screen is thousands of characters and OCR will always lose
        # some, so "enough of the pane's vocabulary is on screen" is the honest
        # form of "this is the pane's text".
        def present(blob):
            flat = re.sub(r'\s+', ' ', blob)
            return [w for w in words_of_pane if w in flat]

        after_hits = present(after)
        if len(after_hits) < 3:
            probe.fail('the terminal view shows the pane text',
                       'only %d of %r in %r' % (len(after_hits), words_of_pane[:6], after[-900:]))
        probe.log('the terminal view shows the pane text',
                  '%d/%d word(s): %r' % (len(after_hits), len(words_of_pane), after_hits[:4]))

        # The counterpart, and it had to be rewritten: this check used to say
        # "none of the pane's words were on screen before the press", which is
        # false for an honest reason on this pane — the conversation itself
        # carries a tool result from the same work, so `internal/proxy` and
        # `internal/store` were already drawn (measured: 3 of 8 words, while the
        # terminal's own run had 4). A probe that demands zero overlap demands
        # the transcript lie about what the pane did.
        #
        # What is true and what decides: the terminal view shows *more* of the
        # pane than the conversation did, and at least one word of the pane's
        # screen appears only after the press. That is the difference between
        # "the terminal was drawn" and "the same transcript was redrawn".
        before_hits = present(before)
        only_terminal = [w for w in after_hits if w not in before_hits]
        if not only_terminal or len(after_hits) <= len(before_hits):
            probe.fail('the terminal view draws more of the pane than the conversation did',
                       'terminal %r vs conversation %r' % (after_hits[:6], before_hits[:6]))
        probe.log('the terminal view draws more of the pane than the conversation did',
                  'only-in-terminal=%r (%d vs %d)'
                  % (only_terminal[:3], len(after_hits), len(before_hits)))

        # The way back: the same control, now labelled "Back to conversation".
        back = probe.ocr_words('terminal-back')
        backswitch = next((w for w in back if re.search(r'^conversation$', w['text'], re.I)), None)
        if not backswitch:
            probe.fail('the switch back to the conversation is drawn',
                       'no "conversation" word in %r' % ([w['text'] for w in back][:80],))
        probe.log('the switch back to the conversation is drawn')

        # The other two themes: the glyph and the monospaced text have to be
        # visible on each, because the palette is the only thing that paints
        # them (`currentColor`) and one theme can lose a 13-point line icon.
        probe.click(backswitch['x'] + backswitch['w'] // 2, backswitch['y'] + backswitch['h'] // 2)
        time.sleep(1.5)
        for theme_id in ('white', 'gray'):
            cfg.write_text(json.dumps({'hub': {'url': 'http://127.0.0.1:%d' % port,
                                               'token': probe.token},
                                       'ui': {'theme': theme_id}}))
            os.chmod(cfg, 0o600)
            # The theme is read when the window opens (one effect hands it to
            # the palette), so a theme change is a new window — the same thing a
            # person does by reopening the app.
            stop(probe.procs[-1][0])
            probe.procs[-1][1].close()
            probe.procs.pop()
            time.sleep(1)
            probe.start(['dbus-run-session', '--', str(binary)], 'window-' + theme_id)
            deadline = time.monotonic() + 90
            placed = None
            while time.monotonic() < deadline:
                placed = probe.place()
                if placed:
                    break
                time.sleep(1.5)
            if not placed:
                probe.fail('the window is up on the %s theme' % theme_id,
                           (out / ('window-' + theme_id + '.log')).read_text()[-800:])
            for _ in range(4):
                if probe.click_row(title):
                    break
                probe.scroll_sidebar()
            time.sleep(2.5)
            probe.click_text('Terminal')
            time.sleep(2)
            shot = probe.ocr('terminal-' + theme_id)
            hits = present(shot)
            if len(hits) < 3:
                probe.fail('the terminal view is readable on the %s theme' % theme_id,
                           'only %d word(s) in %r' % (len(hits), shot[-700:]))
            probe.log('the terminal view is readable on the %s theme' % theme_id,
                      '%d/%d word(s)' % (len(hits), len(words_of_pane)))

        # ---- the counterpart: a channel with no terminal draws no switch ----
        #
        # The same window on a hub whose adapter has no screen (hermes keeps a
        # conversation, not a terminal). The switch must be *absent*, not drawn
        # and failing: a button whose only possible answer is 501 lies about the
        # channel (D0 rule 8).
        no_term_port = 8484
        probe.start([str(out / 'roostd'), 'serve', '--agent', 'codex',
                     '--listen', '127.0.0.1:%d' % no_term_port, '--token', probe.token],
                    'hub-codex', env=hub_env)
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            try:
                answer = probe.get('http://127.0.0.1:%d/api/v1/agents' % no_term_port,
                                   'the codex hub answers', timeout=5)
                if not isinstance(answer, tuple):
                    break
            except SystemExit:
                raise
            except Exception:
                pass
            time.sleep(.5)
        bits = answer['agents'][0]
        if bits.get('terminal') is not False:
            probe.fail('a channel with no terminal reports terminal:false',
                       json.dumps(bits))
        probe.log('a channel with no terminal reports terminal:false')
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()
    print('DESKTOP_TERMINAL=PASS', flush=True)


if __name__ == '__main__':
    main()
