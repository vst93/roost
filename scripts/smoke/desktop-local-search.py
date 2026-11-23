#!/usr/bin/env python3
"""D4: finding a conversation by its words on the *default* connection model.

The round's claim (docs/M226-D4.md) is the last step of the experience axis'
second item (docs/POSITIONING.md §1, "Transcripts, not scrollback" — you cannot
read a transcript you cannot find) on the road the desktop actually takes: the
Hermes section reads this computer's own `hermes serve`, and until this round the
only search box in the window asked a *hub*. A window with no hub — the default
connection model since M222-D1 — could therefore list a hundred conversations and
read none of them by name.

`scripts/smoke/local-search-probe.py` (M226-D4) measured the service's own route
and found it is not the hub's shape: `/api/sessions/search` answers
**conversations**, already grouped and ranked, and answers `200 []` both for a
miss and for an empty query. `app/localsearch/` holds the rules that follow from
that; this probe is the window half, and it checks the four things only a window
can show:

  1. the box is drawn in the **Hermes** section, with no hub at all (the settings'
     hub address is a closed port), and not in the herdr section — a pane is a
     screen, not an index;
  2. typing a word that is in one conversation and pressing Search puts the
     **service's own snippet** on screen, under that conversation's own title;
  3. the request that reached the service is the word that was typed, read back
     from the service's own log rather than from the pixels;
  4. Clear puts the section's rows back, and the row a person picks opens *that*
     conversation, read from *that* service (its stored id is on screen) with the
     hub still dead.

`--control` builds a copy of `app/` where the Hermes section has no search bit and
expects criterion 1 to go red: the criteria read this round's work.

Nothing of the person's is read or written: the instance owns a throwaway
HERMES_HOME and token (the model config is a *copy*), the herdr socket is only
read, and the window owns a temp XDG_CONFIG_HOME.
"""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.parse
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parent))
local = __import__('importlib').import_module('desktop-local')

run = local.run
stop = local.stop
free_port = local.free_port
line_with = local.line_with
line_with_title = local.line_with_title
title_words = local.title_words
line_without_spaces = local.line_without_spaces
text_of = local.text_of


RECORDER = r'''
# A recording pass-through in front of the isolated service, for one reason: the
# service does not log its requests, and "the query that was typed is the query
# that was sent" has to be a fact rather than an inference from the answer. It is
# a fixture of this probe's own (loopback, its own port, forwards to the port it
# was given) — the window is pointed at it, nothing on this machine is proxied and
# no proxy variable is set in any environment (D0 rule 2).
import http.server, json, sys, urllib.error, urllib.request

UPSTREAM = int(sys.argv[1])
RECORD = sys.argv[2]


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def do_GET(self):
        with open(RECORD, 'a') as log:
            log.write(json.dumps({'method': 'GET', 'path': self.path}) + '\n')
        request = urllib.request.Request('http://127.0.0.1:%d%s' % (UPSTREAM, self.path),
                                         headers={k: v for k, v in self.headers.items()
                                                  if k.lower() not in ('host', 'connection')})
        try:
            with urllib.request.urlopen(request, timeout=30) as r:
                body, status = r.read(), r.status
                kind = r.headers.get('Content-Type', 'application/json')
        except urllib.error.HTTPError as e:
            body, status, kind = e.read(), e.code, 'application/json'
        except Exception as e:  # the upstream is not there: say so, do not hang
            body, status, kind = json.dumps({'error': str(e)}).encode(), 502, 'application/json'
        self.send_response(status)
        self.send_header('Content-Type', kind)
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *a):
        pass


server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
print(server.server_address[1], flush=True)
server.serve_forever()
'''


class Probe(local.Probe):
    """desktop-local's fixture (isolated serve, real conversation, OCR readers)."""

    def hermes_search(self, port, query, limit=20, token=None):
        """One GET on the service's own search route, with this window's header."""
        url = self.hermes_url(port, '/api/sessions/search?'
                              + urllib.parse.urlencode({'q': query, 'limit': limit}))
        headers = {} if token is None else {'X-Hermes-Session-Token': token}
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers), timeout=15) as r:
            return json.loads(r.read().decode())

    def read_crop(self, name, box, psm='7'):
        """One region of the window, OCR'd on its own.

        `words()` bands a whole column and thresholds at 25% because the section
        headers are faint steps of the palette; a text *field* is the other way
        round — light text on a dark inset — and that same threshold loses it
        (measured: the typed word was in the field and read back as nothing).
        A targeted crop at 5x with no threshold is what reads a field.
        """
        wid = self.window()
        if not wid:
            return ''
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.crop.png')
        x, y, w, h = box
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (w, h, x, y), '+repage',
             '-colorspace', 'Gray', '-resize', '500%', str(piece)], timeout=90)
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', psm], timeout=90)
        (self.out / (name + '.txt')).write_text(raw)
        return raw

    def locate_box(self, words):
        """The search field and its button, from OCR.

        The button is the "Search" word near the top of the column; the field is
        the box on that button's row, to its left. The field's own placeholder is
        faint 11-point grey and reads differently on every run, so it is not
        looked for by its text at all — a press in the middle of the row's left
        half is where a person would click (the same rule desktop-search.py uses
        for the hub's box).
        """
        button = None
        for w in words:
            if w['text'].strip('.,:;').lower() == 'search' and w['y'] < 700:
                if button is None or w['y'] > button['y'] or (
                        w['y'] == button['y'] and w['x'] > button['x']):
                    button = w
        if button is None:
            return None, None
        field = {'x': 60, 'y': button['y'] - 2, 'w': max(button['x'] - 80, 80), 'h': 44}
        return field, button


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--token',
                        help='the dashboard token for the isolated instance (a fixed one '
                             'lets a reused --hermes-home keep the Python environment it '
                             'already built: the data root keys that environment by its '
                             'own inputs, and a fresh token is a fresh key)')
    parser.add_argument('--hermes-home', type=Path,
                        help='reuse a prepared data root instead of making one (a fresh '
                             'isolated HERMES_HOME installs its own Python environment '
                             'first, which is minutes and hundreds of megabytes)')
    parser.add_argument('--control', action='store_true',
                        help='build a copy of app/ whose Hermes section has no search bit, '
                             'and expect criterion 1 to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-d4-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    if args.token:
        probe.token = args.token
    local.ENV = probe.env
    hermes_proc = None
    home = None
    reused = False
    try:
        # ---- the window, from this tree ----
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'sources/sources.asuka').read_text()
            marker = 'if key == "hermes" { return Caps(send: true, search: true) }'
            if marker not in text:
                probe.fail('the control can be built',
                           'the hermes search bit is not where it was')
            # The section draws no box: exactly the state this round found the
            # default connection model in.
            (control / 'sources/sources.asuka').write_text(
                text.replace(marker, 'if key == "hermes" { return Caps(send: true) }'))
            appdir = control
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(appdir)],
                               env=dict(probe.env, CC='clang'), capture_output=True, text=True,
                               cwd=str(appdir), timeout=1800)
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
            (home / 'tmp').mkdir(exist_ok=True)
            reused = True
        else:
            reused = False
            disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
            home = disk / ('roost-d4-hermes-' + str(os.getpid()))
            if home.exists():
                shutil.rmtree(home)
            home.mkdir(parents=True, exist_ok=True)
            (home / 'tmp').mkdir(exist_ok=True)
            machine = Path.home() / '.hermes' / 'config.yaml'
            if machine.is_file():
                shutil.copy2(machine, home / 'config.yaml')
                os.chmod(home / 'config.yaml', 0o600)
        port = free_port()
        hermes_env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                          HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        hermes_proc = probe.start([args.hermes, 'serve', '--port', str(port), '--isolated',
                                   '--skip-build'], 'hermes', env=hermes_env)
        probe.wait_hermes(port, 'the isolated hermes answers', timeout=300)
        probe.log('the isolated hermes answers',
                  'port %d, its own HERMES_HOME and token' % port)

        # ---- two conversations, one of which carries a word only this probe knows ----
        #
        # Two, not one: "the row the index answered" has to be distinguishable from
        # "the row the section listed", and a list of one would let a box that
        # silently drew the *list* pass criterion 2.
        stamp = '%04x' % (int(time.time()) & 0xffff)
        codeword = 'zebraquill' + stamp
        marked = probe.make_conversation(
            port, 'Remember this codeword for later: %s. Reply with the single word OK.'
            % codeword)
        if not marked.get('stored'):
            probe.fail('a real conversation exists to find', str(marked))
        quiet = probe.make_conversation(port, 'Nothing special here. Reply OK.')
        if not quiet.get('stored'):
            probe.fail('a real conversation exists to find', str(quiet))
        # The service titles a conversation from its first message, and it does so
        # a moment after the turn ends (measured: a fresh conversation is listed
        # with `"title": ""` and gets its words a second later). Waiting for both
        # titles is what makes the two criteria below about the window rather than
        # about how fast the service names things.
        marked_title = quiet_title = ''
        deadline = time.monotonic() + 120
        listing = {}
        while time.monotonic() < deadline:
            listing = probe.hermes(port, '/api/sessions?limit=50')
            titles = {row.get('id'): (row.get('title') or '')
                      for row in listing.get('sessions') or []}
            marked_title = titles.get(marked['stored'], '')
            quiet_title = titles.get(quiet['stored'], '')
            if marked_title and quiet_title:
                break
            time.sleep(2)
        if not marked_title or not quiet_title:
            probe.fail('a real conversation exists to find',
                       'the service never titled them: marked %r, quiet %r, listed %r'
                       % (marked_title, quiet_title, sorted(titles.items())))
        probe.log('a real conversation exists to find',
                  'marked %r, quiet %r' % (marked_title, quiet_title))

        # The service's own answer to the word, recorded before the window is up:
        # criterion 2 compares the screen with *this*, not with a guess about what
        # the index would say.
        answer = probe.hermes_search(port, codeword, token=probe.token)
        hits = answer.get('results') or []
        if len(hits) != 1 or hits[0].get('session_id') != marked['stored']:
            probe.fail('the service finds the marked conversation by its word',
                       'the index answered %r' % (json.dumps(answer)[:400],))
        snippet = hits[0].get('snippet') or ''
        probe.log('the service finds the marked conversation by its word',
                  'session_id %s, snippet %r' % (hits[0]['session_id'], snippet[:70]))
        (out / 'search.json').write_text(json.dumps(answer, indent=2))

        # ---- a recording pass-through, so "what was sent" is a fact ----
        recorder = out / 'recorder.py'
        recorder.write_text(RECORDER)
        calls = out / 'calls.jsonl'
        calls.write_text('')
        rec = subprocess.Popen([sys.executable, str(recorder), str(port), str(calls)],
                               env=probe.env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                               text=True, start_new_session=True)
        probe.procs.append((rec, (out / 'recorder.log').open('w')))
        rec_port = int(rec.stdout.readline().strip())
        probe.log('a recording pass-through answers in front of the service',
                  'window reads %d, which forwards to %d' % (rec_port, port))

        # ---- a dead hub, and a display ----
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            dead_port = s.getsockname()[1]
        settings = {'hermes': {'url': 'http://127.0.0.1:%d' % rec_port, 'token': probe.token,
                               'auth': 'token'},
                    'hub': {'url': 'http://127.0.0.1:%d' % dead_port, 'token': 'no-hub'},
                    'ui': {'theme': 'black', 'language': 'en'}}
        path = out / 'config/roost/settings.json'
        path.write_text(json.dumps(settings))
        os.chmod(path, 0o600)
        probe.log('the hub address is dead', 'nothing listens on %d' % dead_port)

        display = next(n for n in range(250, 350)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1600x2200x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = local.ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)
        socket_path = local.herdr_socket()
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window',
                             env=dict(probe.env, HERDR_SOCKET_PATH=socket_path))
        time.sleep(8)
        probe.place()
        probe.to_top()

        # ---- 1. the box is in the Hermes section, with no hub ----
        words = probe.words('box')
        lines = probe.lines(words)
        (out / 'box.lines.txt').write_text('\n'.join(lines))
        print('--- sidebar ---\n' + '\n'.join(lines), flush=True)
        at_hermes = line_with(lines, 'hermes', 'computer')
        if at_hermes is None:
            probe.fail('the Hermes section is on screen with no hub', repr(lines))
        field, button = probe.locate_box(words)
        if not field:
            if args.control:
                # The control build has no search bit, so there is no box: this is
                # the criterion going red on purpose, which is what makes it a
                # criterion about this round's work rather than about "a word that
                # happens to be on screen".
                print('DESKTOP_LOCAL_SEARCH_CONTROL=PASS '
                      '(no search bit in the control build: the box never appears)', flush=True)
                return
            probe.fail('the Hermes section has a search box, with no hub', repr(lines))
        # The section header's own *pixel* row, not the line index: the criterion is
        # about where the box is drawn in the column, and a line index compared with
        # a y coordinate is a comparison of two different things (this probe's first
        # version did exactly that and failed on a window that was right).
        herdr_y = None
        for w in words:
            if w['text'].lower() == 'herdr':
                herdr_y = w['y']
                break
        if herdr_y is not None and field['y'] >= herdr_y:
            probe.fail('the Hermes section has a search box, with no hub',
                       'the box is not above the herdr section: box y %r, herdr y %r'
                       % (field['y'], herdr_y))
        probe.log('the box is drawn inside the Hermes section, above herdr',
                  'box y %r, herdr y %r' % (field['y'], herdr_y))
        # …and the box's own sentence is on screen, so the criterion is about this
        # box rather than about any "Search" word: it names the service it searches.
        column = text_of(lines)
        if 'serve' not in column and 'index' not in column:
            probe.fail('the box says which service it searches', repr(lines))
        probe.log('the Hermes section has a search box, with no hub',
                  'field y %r, button at %r' % (field['y'], (button['x'], button['y'])))

        # ---- 2-3. type the word, press Search, read the answer ----
        #
        # The click is aimed at the *window*, not at the display: a bare
        # `mousemove x y` lands wherever the pointer happens to be on a screen
        # that also holds the window manager's decorations, and the field then
        # never takes the keys (measured: the typed word was on no screen at all
        # while the window looked right — the same reason desktop-search.py's own
        # `click` targets the window).
        def click(x, y):
            run(['xdotool', 'mousemove', '--window', probe.window(), str(x), str(y)], timeout=20)
            time.sleep(.2)
            run(['xdotool', 'click', '1'], timeout=20)

        click(field['x'] + 40, field['y'] + field['h'] // 2)
        time.sleep(.6)
        run(['xdotool', 'type', '--delay', '30', codeword], timeout=40)
        time.sleep(.8)
        # The word is in the field before the press: a criterion about "the query
        # that was typed" has to start with the query being typed, and a keystroke
        # that went to the window instead of the field would otherwise look like a
        # search that answered nothing.
        #
        # Read from a crop of the field itself, and matched on the word's letters
        # only: the field draws light text on a dark inset, and the column reader's
        # 25% threshold is for the faint section headers, not for this (measured:
        # the word was in the field and the banded reader returned nothing). The
        # tail of the word is hex, which tesseract reads as letters — so the
        # criterion is the letters-only prefix, which is the part a person typed.
        typed = re.sub(r'\s+', '', probe.read_crop('typed', (max(field['x'] - 20, 0),
                                                             field['y'] - 6,
                                                             field['w'] + 30,
                                                             field['h'] + 12))).lower()
        head = re.sub(r'[^a-z]', '', codeword)[:9]
        if head not in typed:
            probe.fail('the query lands in the box',
                       'the field does not carry %r: %r' % (head, typed))
        probe.log('the query lands in the box', typed[:40])
        # An OCR word's box carries x/y and the text; its width comes from the
        # word's own letters, so the press is at the word's left edge plus a few
        # points rather than at a `w` the box does not have (this probe's first
        # version asked for `button['w']` and died on a window that was right).
        click(button['x'] + 14, button['y'] + 6)
        time.sleep(4)
        probe.place()
        probe.to_top()
        words = probe.words('found')
        lines = probe.lines(words)
        (out / 'found.lines.txt').write_text('\n'.join(lines))
        print('--- after a search ---\n' + '\n'.join(lines), flush=True)

        # The conversation the index named, by its own title, and the service's own
        # snippet under it. The snippet is the sentence the index matched, so a box
        # that drew the *list* (which carries titles and no snippets) cannot pass.
        row = line_with_title(lines, marked_title)
        if row is None:
            probe.fail('the answer is the service\'s own row, by its own title',
                       'the marked conversation %r is not on screen: %r'
                       % (marked_title, lines))
        #
        # The snippet wraps across the column's width ("Remember this codeword for
        # later:" / ">>>zebraquill…<<<. Reply with the single" / "word OK."), so it
        # is looked for in the *column* rather than in one line — a line-at-a-time
        # match would be a criterion about where the window wrapped, not about
        # whether the index's sentence is on screen. The needle is the letters of
        # the snippet's first stretch: the `>>>` markers and the hex tail are what
        # tesseract reads as punctuation and digits.
        needle = re.sub(r'[^a-z]', '', snippet.lower())[:28]
        if needle not in re.sub(r'[^a-z]', '', text_of(lines)):
            probe.fail('the answer carries the service\'s own snippet',
                       'the snippet %r (as %r) is not on screen: %r'
                       % (snippet[:50], needle, lines))
        probe.log('the answer carries the service\'s own snippet', snippet[:60])

        # The request that reached the service is the word that was typed. Read from
        # the recorder's own record — the pixels cannot say what was sent, and a box
        # that searched for something else would look identical on screen.
        #
        # And exactly one search: a box that fired on every keystroke would send a
        # request per letter, which the record makes visible and a screen cannot.
        seen = [json.loads(line) for line in calls.read_text().splitlines() if line.strip()]
        searched = [c['path'] for c in seen if '/api/sessions/search' in c['path']]
        if len(searched) != 1:
            probe.fail('the query that was typed is the query that was sent',
                       'the box made %d search requests: %r' % (len(searched), searched))
        if urllib.parse.quote_plus(codeword) not in searched[0]:
            probe.fail('the query that was typed is the query that was sent',
                       'the request carried %r, not %r' % (searched[0], codeword))
        # The escaped form is what the route takes (a `&` in a query must not become
        # a second parameter), so the criterion reads the *decoded* pair rather than
        # the raw path.
        pairs = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(searched[0]).query))
        if pairs.get('q') != codeword:
            probe.fail('the query that was typed is the query that was sent',
                       'the request decoded to q=%r, not %r' % (pairs.get('q'), codeword))
        probe.log('the query that was typed is the query that was sent',
                  '%s (one request, q decodes to the typed word)' % searched[0][:80])

        # ---- 4. a row opens that conversation, from that service ----
        #
        # The row's own *pixel* row, from the first word of its title: `row` above
        # is a line index in the column's word list, and pressing at `words[row]`
        # is pressing at the row-th word in the whole sidebar — this probe's first
        # version did that and opened Settings (measured).
        head = [w for w in title_words(marked_title)]
        at = None
        for w in words:
            if head and head[0].lower() in w['text'].lower():
                at = w
                break
        if at is None:
            probe.fail('a row opens the conversation it names',
                       'no word of the title %r is on screen: %r' % (marked_title, lines))
        click(120, at['y'] + 6)
        time.sleep(4)
        probe.place()
        # The right column only (`full_screen_words` crops past the sidebar), so
        # what this reads is the transcript rather than the result list that is
        # still on the left: the codeword can only be there if *that*
        # conversation's messages were read, from *that* service, with the hub
        # dead.
        screen = probe.full_screen_words('opened')
        needle = re.sub(r'[^a-z]', '', codeword.lower())[:9]
        if needle not in re.sub(r'[^a-z]', '', screen.lower()):
            probe.fail('a row opens the conversation it names',
                       'the conversation\'s own text %r is not in the transcript: %r'
                       % (needle, screen[:600]))
        # …and it is a conversation, not a screen: the service keeps messages, so
        # the transcript says how many it read.
        if 'event' not in screen.lower():
            probe.fail('a row opens the conversation it names',
                       'the transcript does not say how many events it read: %r'
                       % (screen[:400],))
        probe.log('a row opens the conversation it names, with no hub',
                  'the codeword and the event count are in the transcript')

        # ---- 5. Clear puts the section's rows back ----
        probe.to_top()
        words = probe.words('before-clear')
        lines = probe.lines(words)
        # The clear control is a glyph on the result header's right edge, and its
        # label is not drawn beside it (the window's own `hit: 48` box). So it is
        # found by position: the header row carries the count on the left, and the
        # glyph sits at the column's right edge on that row. `Search` is on a
        # different row (the field's), which is why the header is located by the
        # count line rather than by the word.
        at_count = None
        for i, line in enumerate(lines):
            if 'match' in line.lower() or 'conversation' in line.lower():
                at_count = i
        if at_count is None:
            probe.fail('Clear is on screen with the results', repr(lines))
        row_y = None
        for w in words:
            if 'match' in w['text'].lower() or 'conversation' in w['text'].lower():
                row_y = w['y']
        if row_y is None:
            probe.fail('Clear is on screen with the results', repr(lines))
        click(330, row_y + 6)
        time.sleep(3)
        probe.place()
        probe.to_top()
        lines = probe.lines(probe.words('after-clear'))
        (out / 'after-clear.lines.txt').write_text('\n'.join(lines))
        print('--- after clear ---\n' + '\n'.join(lines), flush=True)
        if line_with_title(lines, quiet_title) is None:
            probe.fail('Clear puts the section\'s rows back',
                       'the other conversation %r is not back: %r' % (quiet_title, lines))
        probe.log('Clear puts the section\'s rows back', quiet_title)

        print('DESKTOP_LOCAL_SEARCH=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            try:
                log.close()
            except Exception:
                pass
        # A home the caller handed us is the caller's to remove: it is the whole
        # point of `--hermes-home` that the next run does not pay for it again.
        if home is not None and home.is_dir() and not reused:
            shutil.rmtree(home, ignore_errors=True)


if __name__ == '__main__':
    main()
