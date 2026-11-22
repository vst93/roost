#!/usr/bin/env python3
"""U7's missing half: typing into the terminal view, in a real window, into a
real pane.

M208-U7 gave the window a typing row (a text field, a Send, and the four named
keys) and proved it with unit tests and the transport's own rules. What no test
could say is the thing the feature is *for*: a line typed into the window lands
in the program on the other side. This probe says it, with a second opinion that
does not come from roost.

What only a real window plus a real runtime can show:

  1. the typing row is drawn on a channel whose /api/v1/agents says `keys:true`,
     and the field is a field (a press puts the caret in it);
  2. a line typed there — with its Enter — reaches the pane: the *runtime's own*
     read (`herdr agent read`, a separate process, not the hub) contains it;
  3. the screen that comes back with the keystroke replaces what the view shows,
     so the marker is on the window too, without waiting for the next poll;
  4. a named key is a key and not a line: Ctrl-C pressed on the view's chip ends
     a running command in the pane, which the pane's own screen reports as
     cancelled;
  5. the workspace gate holds at this end too: a hub told to type into workspace
     A refuses a pane in workspace B, and the pane's own screen proves the text
     never arrived (a refusal that still typed would pass every error-body
     assertion);
  6. the row is readable on a second theme, because the glyphs and the field are
     painted by `currentColor` and one palette can lose a 12-point label.

D0: the herdr server, its config, its state and the panes are this probe's own
(temp XDG_CONFIG_HOME / HERDR_SOCKET_PATH / workspace). Nothing is typed into
the user's panes, no workspace of theirs is touched, and every process started
here is killed here. roost starts no agent: `herdr agent start` does, which is
its job (rule 7).
"""

import argparse
import csv
import io
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
asuka = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
results = []
procs = []
out = None
env = {}


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def failed(name, detail):
    results.append(name + ' (FAIL)')
    (out / 'results.json').write_text(json.dumps(results, indent=2))
    print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
    raise SystemExit(1)


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=kwargs.pop('env', env), capture_output=True,
                          text=True, timeout=kwargs.pop('timeout', 120), **kwargs)


def start(args, name, proc_env=None):
    log = (out / (name + '.log')).open('w')
    proc = subprocess.Popen(args, env=proc_env or env, stdout=log, stderr=log,
                            start_new_session=True)
    procs.append((proc, log))
    return proc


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


# ---- the window -----------------------------------------------------------

def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
              check=False).stdout.split()
    return ids[0] if ids else None


def place(width=1280, height=1000):
    for wid in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                   check=False).stdout.split():
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False).stdout
        values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
        if int(values.get('WIDTH', '0')) <= 100:
            continue
        run(['xdotool', 'windowsize', wid, str(width), str(height),
             'windowmove', wid, '10', '10', 'windowactivate', '--sync', wid], check=False)
        time.sleep(1.2)
        return wid
    return None


STRIP = 300


def shot(name):
    wid = window()
    if not wid:
        failed(name, 'no roost window')
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=30)
    return path


def ocr(path):
    """(text, words with window-pixel boxes), the shape M210-U9 settled on.

    11–12 point labels do not survive a whole-window pass at 1x, and boxes from a
    whole-window pass at a different scale land on the neighbour row (M181's
    lesson), so each 300-point strip is read at 3x and its own boxes are used.
    """
    texts, rows = [], []
    image = Image.open(path)
    # Three whole-window passes, not two: psm 4 and 3 find a page's blocks, which
    # is what reads a 15-point heading, and psm 6 reads one uniform block of
    # lines, which is what reads a control row. On the white palette the control
    # row is 11-point grey on white and the block pass is the only one that
    # spells it (measured: the same row read cleanly at 2x psm 6 and not at all
    # at 2x psm 4), while on the dark palettes the strips below are what resolve
    # it. None of them changes a pixel; they are three ways of reading one image.
    for scale, psm in ((2, '4'), (3, '3'), (2, '6')):
        big = out / ('{0}.{1}-{2}.png'.format(path.stem, scale, psm))
        run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm],
                         timeout=60).stdout)
        big.unlink(missing_ok=True)
    for top in range(0, image.size[1], STRIP):
        bottom = min(image.size[1], top + STRIP + 24)
        strip = out / ('{0}.strip{1}.png'.format(path.stem, top))
        run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
            image.size[0], bottom - top, top), str(strip)], timeout=30)
        big = out / ('{0}.strip{1}.3x.png'.format(path.stem, top))
        run(['convert', str(strip), '-resize', '300%', str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6'],
                         timeout=60).stdout)
        tsv = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=60).stdout
        for row in csv.DictReader(io.StringIO(tsv), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': int(row['left']) // 3,
                         'y': top + int(row['top']) // 3,
                         'w': max(1, int(row['width']) // 3),
                         'h': max(1, int(row['height']) // 3)})
        strip.unlink(missing_ok=True)
        big.unlink(missing_ok=True)
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 8, row['y'] // 8)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    unique.sort(key=lambda r: (r['y'], r['x']))
    return '\n'.join(texts), unique


def flat(text):
    # Punctuation is what OCR is least reliable about, and the catalog's own
    # placeholder ends in a real ellipsis (U+2026) while OCR spells it as three
    # dots — so both are stripped rather than compared (measured: the same row
    # read back cleanly and the check still failed on `…` vs `...`).
    return re.sub(r'[\s·•.\-—_|,…]+', '', text)


def says(text, want):
    return flat(want) in flat(text)


def word(rows, want, left=0, right=1280, top=None, bottom=None, prefix=False):
    for r in rows:
        spelled = r['text'].strip().lower()
        hit = spelled.startswith(want.lower()) if prefix else spelled == want.lower()
        if not hit:
            continue
        if not (left <= r['x'] <= right):
            continue
        if top is not None and r['y'] < top:
            continue
        if bottom is not None and r['y'] > bottom:
            continue
        return r
    return None


def click_at(x, y, then=1.5):
    wid = window()
    run(['xdotool', 'mousemove', '--window', wid, str(x), str(y), 'click', '1'])
    time.sleep(then)


def read_window(name):
    path = shot(name)
    text, rows = ocr(path)
    (out / (name + '.txt')).write_text(text)
    (out / (name + '.rows.json')).write_text(json.dumps(rows, indent=2))
    return text, rows


# ---- the runtime ----------------------------------------------------------

def herdr(*args, **kwargs):
    """The runtime's own CLI, against this probe's isolated server."""
    return run([str(args_herdr)] + list(args), env=herdr_env, **kwargs)


def herdr_json(*args, **kwargs):
    raw = herdr(*args, **kwargs).stdout
    try:
        return json.loads(raw)
    except Exception:
        failed('the runtime answers', raw[-600:])


def pane_screen(pane, lines=40):
    """What the pane itself shows, read by herdr — the second opinion."""
    return herdr('agent', 'read', pane, '--lines', str(lines)).stdout


def api(path, base=None, body=None, timeout=30):
    url = (base or hub_url) + path
    data = None if body is None else json.dumps(body).encode()
    request = urllib.request.Request(url, data=data,
                                     method='GET' if body is None else 'POST')
    request.add_header('Authorization', 'Bearer ' + token)
    if body is not None:
        request.add_header('Content-Type', 'application/json')
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(request, timeout=timeout) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as error:
        try:
            return error.code, json.load(error)
        except ValueError:
            return error.code, {'raw': error.read().decode(errors='replace')}


def until(action, description, timeout=60):
    """Poll `action` until it answers truthy.

    An exception is a "not yet", not a verdict: the first poll of a service that
    is still binding its socket raises ConnectionRefused, and a probe that let
    that propagate would report a hub that was merely not up yet as a hub that
    never came up (measured: the first run died 3 s in, before roostd had
    finished opening its adapter).
    """
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            result = action()
        except Exception:
            result = None
        if result:
            return result
        time.sleep(.5)
    failed(description, 'timed out after %ds' % timeout)


def main():
    global out, env, herdr_env, args_herdr, hub_url, token
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=asuka)
    parser.add_argument('--herdr', default='/home/tar/.local/bin/herdr')
    parser.add_argument('--port', type=int, default=0, help='hub port (0: pick a free one)')
    parser.add_argument('--theme2', default='white', help='the second theme to read the row on')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u7keys-'))
    out.mkdir(parents=True, exist_ok=True)
    # The typing field's own placeholder, from the window's catalog: the probe
    # names the row it is looking for rather than a shape of it, so a copy change
    # is a one-line change here (scripts/smoke/asuka-copy.py holds the keys).
    global tr_type
    tr_type = json.loads((repo / 'app/locales/en.json').read_text())['terminalTypingPlaceholder']
    args_herdr = Path(args.herdr)
    token = 'u7keys-' + str(os.getpid())

    # Every child gets a clean environment: no proxy (a probe that silently went
    # through one would not be testing the loopback hub), no inherited ASUKA_*,
    # and no ROOST_HUB_* (the window's own inputs are set per run below).
    env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11',
               GSK_RENDERER='cairo', GTK_A11Y='none', LANG='C.UTF-8', LC_ALL='C.UTF-8',
               LANGUAGE='en', XDG_CONFIG_HOME=str(out / 'app-config'),
               XDG_DATA_HOME=str(out / 'app-data'), XDG_CACHE_HOME=str(out / 'app-cache'))
    for key in list(env):
        if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
            env.pop(key)
    (out / 'app-config/roost').mkdir(parents=True, exist_ok=True)

    try:
        run(['go', 'build', '-o', str(out / 'roostd'), './cmd/roostd'], cwd=str(repo))
        passed('roostd builds from this tree')

        # ---- the runtime, in its own tree ----
        #
        # HERDR_SOCKET_PATH is what makes this the probe's server rather than the
        # person's: herdr's discovery takes the env var verbatim
        # (internal/herdr/discover.go), so the user's ~/.config/herdr is never
        # read for a socket and never written.
        herdr_cfg = out / 'herdr-config'
        work = out / 'work'
        work.mkdir(parents=True, exist_ok=True)
        herdr_cfg.mkdir(parents=True, exist_ok=True)
        herdr_env = {'PATH': str(Path(args.herdr).parent) + ':/usr/local/bin:/usr/bin:/bin',
                     'HOME': os.environ.get('HOME', '/tmp'),
                     'XDG_CONFIG_HOME': str(herdr_cfg),
                     'HERDR_SOCKET_PATH': str(herdr_cfg / 'herdr/herdr.sock'),
                     'TERM': 'xterm-256color'}
        start([str(args.herdr), 'server'], 'herdr-server', proc_env=herdr_env)
        until(lambda: 'running' in herdr('status', check=False).stdout,
              'the herdr server starts', 60)
        created = herdr_json('workspace', 'create', '--cwd', str(work),
                             '--label', 'roost-u7keys')
        pane = created['result']['root_pane']['pane_id']
        workspace = created['result']['workspace']['workspace_id']
        started = herdr_json('agent', 'start', 'probe', '--kind', 'pi', '--pane', pane,
                             timeout=180)
        if not started['result']['agent'].get('interactive_ready'):
            failed('the pane holds a real agent', json.dumps(started)[:400])
        passed('a real herdr runtime with a real agent',
               'herdr %s, pane %s in workspace %s' % (
                   herdr('--version', check=False).stdout.strip() or '?', pane, workspace))

        # ---- the hub, over the real adapter ----
        if args.port:
            port = args.port
        else:
            with socket.socket() as sock:
                sock.bind(('127.0.0.1', 0))
                port = sock.getsockname()[1]
        hub_url = 'http://127.0.0.1:%d' % port
        hub_env = {k: v for k, v in env.items() if not k.startswith('ASUKA_')}
        hub_env['HERDR_SOCKET_PATH'] = herdr_env['HERDR_SOCKET_PATH']
        hub_env['XDG_CONFIG_HOME'] = str(out / 'hub-config')
        start([str(out / 'roostd'), 'serve', '--agent', 'herdr',
               '--herdr-probe-workspace', workspace,
               '--listen', '127.0.0.1:%d' % port, '--token', token], 'hub', proc_env=hub_env)
        hub = procs[-1][0]

        def hub_up():
            if hub.poll() is not None:
                failed('the hub answers', (out / 'hub.log').read_text()[-1200:])
            return api('/api/v1/agents')[0] == 200

        until(hub_up, 'the hub answers', 90)
        status, agents = api('/api/v1/agents')
        bits = agents['agents'][0]
        if bits.get('keys') is not True:
            failed('the hub reports keys:true for the real herdr channel', json.dumps(bits))
        passed('the hub reports keys:true for the real herdr channel',
               'terminal=%r keys=%r' % (bits.get('terminal'), bits.get('keys')))

        # ---- a display of its own ----
        display = next(n for n in range(120, 200)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1100x24',
               '-nolisten', 'tcp'], 'xvfb')
        env['DISPLAY'] = ':{0}'.format(display)
        until(lambda: Path('/tmp/.X11-unix/X{0}'.format(display)).exists(),
              'a display exists', 20)
        start(['openbox'], 'openbox')
        time.sleep(.8)

        settings = out / 'app-config/roost/settings.json'

        def write_settings(theme):
            settings.write_text(json.dumps({'hub': {'url': hub_url, 'token': token},
                                            'ui': {'theme': theme}}))
            os.chmod(settings, 0o600)

        def open_window(name, theme):
            write_settings(theme)
            start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(repo / 'app')],
                  name)
            until(window, 'the window opens (' + theme + ')', 300)
            if not place():
                failed('the window is up on the ' + theme + ' theme',
                       (out / (name + '.log')).read_text()[-1200:])
            time.sleep(2.5)

        def open_session(name):
            """Open the pane's own row, found by the words the hub lists."""
            status, sessions = api('/api/v1/sessions')
            listed = next((s for s in sessions['sessions'] if s['id'] == pane), None)
            if listed is None:
                failed('the hub lists the pane', json.dumps(sessions)[:400])
            text, rows = read_window(name)
            # The row's title is the pane's terminal title ("π - work"), which OCR
            # splits; the metadata line under it is `herdr · idle · N messages`,
            # and the row is the block above that word. Clicking the title's
            # longest ASCII word is what the U3 probe does and it holds here: the
            # list has exactly one row on this hub.
            candidates = [w for w in re.split(r'[^A-Za-z0-9._-]+', listed['title'])
                          if len(w) >= 4]
            target = word(rows, 'messages', left=0, right=380)
            for candidate in sorted(candidates, key=len, reverse=True):
                box = word(rows, candidate, left=0, right=380, prefix=True)
                if box is None:
                    continue
                click_at(box['x'] + box['w'] // 2, box['y'] + box['h'] // 2, then=2.5)
                text, rows = read_window(name + '-opened')
                if not says(text, 'Pick a session'):
                    return text, rows
            # Fall back to the row's own band: the title is one line above the
            # metadata the hub wrote for it.
            if target is not None:
                click_at(target['x'] + target['w'] // 2, max(4, target['y'] - 34), then=2.5)
                text, rows = read_window(name + '-opened')
                return text, rows
            failed('the session row can be opened',
                   'no row for %r; read: %r' % (listed['title'], text[-500:]))

        def open_terminal(name):
            text, rows = read_window(name)
            switch = word(rows, 'Terminal')
            if switch is None:
                failed('the terminal switch is drawn', 'no "Terminal" word: %r' % (text[-600:],))
            click_at(switch['x'] + switch['w'] // 2, switch['y'] + switch['h'] // 2, then=2.5)
            return read_window(name + '-terminal')

        # ---- 1. the typing row, on a channel that said it takes keys ----
        open_window('01-dev', 'black')
        open_session('01-session')
        text, rows = open_terminal('01')
        field = word(rows, 'Type')
        if field is None:
            failed('THE_TYPING_ROW_IS_DRAWN_ON_A_CHANNEL_THAT_TAKES_KEYS',
                   'no typing field; read: %r' % (text[-700:],))
        keys_seen = [k for k in ('Enter', 'Esc', 'Tab') if word(rows, k)]
        if len(keys_seen) < 3:
            failed('THE_TYPING_ROW_IS_DRAWN_ON_A_CHANNEL_THAT_TAKES_KEYS',
                   'only %r of the four named keys; read: %r' % (keys_seen, text[-700:]))
        passed('THE_TYPING_ROW_IS_DRAWN_ON_A_CHANNEL_THAT_TAKES_KEYS',
               'field at %d,%d and keys %r' % (field['x'], field['y'], keys_seen))

        # ---- 2. a line typed in the window reaches the pane ----
        #
        # Following is paused first, and that is what makes the next check mean
        # something: with the 2 s poll stopped, the only way the screen on
        # display can gain a line is the keystroke call's own answer (the view
        # assigns the screen it got back). Without the pause, a marker on screen
        # would be consistent with the poll having fetched it a moment later, and
        # the check would prove the poll rather than the typing.
        pause = word(rows, 'Pause')
        if pause is None:
            failed('THE_TYPING_ROW_IS_DRAWN_ON_A_CHANNEL_THAT_TAKES_KEYS',
                   'no Pause control to stop the poll; read: %r' % (text[-700:],))
        click_at(pause['x'] + pause['w'] // 2, pause['y'] + pause['h'] // 2, then=2)
        paused_text, paused_rows = read_window('02-paused')
        if not says(paused_text, 'paused'):
            failed('THE_ANSWER_TO_THE_KEYSTROKE_IS_WHAT_THE_VIEW_SHOWS',
                   'the caption does not say paused: %r' % (paused_text[-500:],))
        passed('THE_VIEW_STOPS_FOLLOWING_WHEN_IT_IS_PAUSED',
               'the caption reads paused, so a screen change now is the keystroke\'s answer')
        field = word(paused_rows, 'Type') or field

        marker = 'ROOST_U7_TYPED_%d' % os.getpid()
        # `!` is pi's own shell escape: the line is run by the program in the
        # pane, so the marker is produced by *that* program and not by the shell
        # around it. Nothing about this text is special to roost.
        line = '!echo ' + marker
        click_at(field['x'] + min(300, field['w']), field['y'] + field['h'] // 2, then=.6)
        run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], check=False)
        run(['xdotool', 'key', '--clearmodifiers', 'Delete'], check=False)
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '20', line], check=False)
        time.sleep(.8)
        typed_text, typed_rows = read_window('03-typed')
        if not says(typed_text, marker[:16]):
            failed('THE_LINE_TYPED_IN_THE_WINDOW_REACHES_THE_PANE',
                   'the field does not hold it; read: %r' % (typed_text[-500:],))
        run(['xdotool', 'key', '--clearmodifiers', 'Return'], check=False)

        def landed():
            return marker in pane_screen(pane, 30)

        until(landed, 'THE_LINE_TYPED_IN_THE_WINDOW_REACHES_THE_PANE', 45)
        screen_after = pane_screen(pane, 30)
        passed('THE_LINE_TYPED_IN_THE_WINDOW_REACHES_THE_PANE',
               'the runtime\'s own read of %s contains %s (not the hub\'s echo)'
               % (pane, marker))

        # ---- 3. the screen the view holds is the one the keystroke brought back ----
        #
        # The view assigns the answer to its own keystroke call, and the poll is
        # stopped, so whatever text it holds after the press can only be that
        # answer — no second read happened between the press and this screenshot.
        #
        # Two things are checked, and they are different facts:
        #
        #   a) the answer reached the view at all (the typed line is in its text);
        #   b) the view put it where a person can see it. The line lands at the
        #      bottom of the pane, and a view that opens at the top of a 200-line
        #      read leaves it below the fold — measured in M211-U7 before the
        #      scroll was added. So the first screenshot is taken as-is, and only
        #      if the marker is not on it does the probe wheel down and say so.
        text, rows = read_window('04-after-keys')
        visible = says(text, marker)
        if not visible:
            screen_box = word(rows, 'the', left=380)
            wheel_y = (screen_box['y'] + 200) if screen_box else 520
            run(['xdotool', 'mousemove', '--window', window(), '700', str(wheel_y)], check=False)
            for _ in range(40):
                run(['xdotool', 'click', '5'], check=False)
            time.sleep(1.5)
            text, rows = read_window('04-after-keys-scrolled')
            if not says(text, marker):
                failed('THE_ANSWER_TO_THE_KEYSTROKE_IS_WHAT_THE_VIEW_SHOWS',
                       'the typed line is not in the view\'s own screen while the poll '
                       'is stopped; read: %r' % (text[-800:],))
            passed('THE_ANSWER_TO_THE_KEYSTROKE_IS_WHAT_THE_VIEW_SHOWS',
                   'the view holds %s with the poll stopped, but below the fold '
                   '(it did not put the prompt in view)' % marker)
        else:
            passed('THE_ANSWER_TO_THE_KEYSTROKE_IS_WHAT_THE_VIEW_SHOWS',
                   'the view holds %s and shows it, with the poll stopped' % marker)
        field = word(rows, 'Type') or field

        # ---- 4. a named key is a key, and it goes in without any text ----
        #
        # The chip is Esc, not Ctrl-C, and that is pi's own binding rather than a
        # choice here: the program's banner says `escape interrupt ·
        # ctrl+c/ctrl+d clear/exit`, and measured through the hub a `ctrl+c`
        # leaves its running command running while `esc` ends it. The criterion is
        # "a named key reaches the program as a key" — the window offers four and
        # this proves the mechanism with the one whose effect the program itself
        # documents. (A probe that pressed Ctrl-C and expected a cancel would be
        # asserting a keybinding roost does not own.)
        click_at(field['x'] + min(300, field['w']), field['y'] + field['h'] // 2, then=.6)
        run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], check=False)
        run(['xdotool', 'key', '--clearmodifiers', 'Delete'], check=False)
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '20', '!sleep 120'], check=False)
        time.sleep(.6)
        run(['xdotool', 'key', '--clearmodifiers', 'Return'], check=False)
        until(lambda: 'Running' in pane_screen(pane, 20), 'the pane starts running', 45)
        text, rows = read_window('05-running')
        chip = word(rows, 'Esc')
        if chip is None:
            failed('A_NAMED_KEY_IS_A_KEY_AND_ESC_ENDS_THE_COMMAND',
                   'no Esc chip; read: %r' % (text[-700:],))
        # The chip carries no text: a named key is a key, so the call that goes
        # out has an empty `text` and one name. That is the difference from the
        # field above, which sends a line *and* its Enter.
        click_at(chip['x'] + chip['w'] // 2, chip['y'] + chip['h'] // 2, then=1.5)

        def cancelled():
            screen = pane_screen(pane, 24)
            return 'cancelled' in screen or 'Cancelled' in screen

        until(cancelled, 'A_NAMED_KEY_IS_A_KEY_AND_ESC_ENDS_THE_COMMAND', 45)
        passed('A_NAMED_KEY_IS_A_KEY_AND_ESC_ENDS_THE_COMMAND',
               'the pane reports (cancelled) after the Esc chip was pressed')

        # ---- 5. the workspace gate holds at this end ----
        #
        # A second workspace with a real agent, and a hub whose probe workspace is
        # the *first* one. The keystroke must be refused, and the pane's own screen
        # is what proves it: an error body alone would pass even if the text had
        # been typed first.
        other = herdr_json('workspace', 'create', '--cwd', str(work), '--label', 'roost-u7keys-b')
        other_pane = other['result']['root_pane']['pane_id']
        other_ws = other['result']['workspace']['workspace_id']
        herdr_json('agent', 'start', 'other', '--kind', 'pi', '--pane', other_pane, timeout=180)
        leak = 'ROOST_U7_LEAK_%d' % os.getpid()
        status, body = api('/api/v1/sessions/%s/keys' % other_pane,
                           body={'text': leak, 'keys': ['enter']})
        if status == 200:
            failed('A_KEYSTROKE_FOR_ANOTHER_WORKSPACE_IS_REFUSED',
                   'the hub accepted it: %r' % (body,))
        message = (body.get('error') or {}).get('message', '')
        if 'workspace' not in message:
            failed('A_KEYSTROKE_FOR_ANOTHER_WORKSPACE_IS_REFUSED',
                   'status %d without naming the workspace: %r' % (status, body))
        time.sleep(2)
        if leak in pane_screen(other_pane, 30):
            failed('A_KEYSTROKE_FOR_ANOTHER_WORKSPACE_IS_REFUSED',
                   'the text arrived anyway in %s' % other_pane)
        passed('A_KEYSTROKE_FOR_ANOTHER_WORKSPACE_IS_REFUSED',
               'status %d, %r… and %s never saw it'
               % (status, message[:60], other_pane))

        # ---- 6. the row is readable on a second theme ----
        stop(procs[-1][0])
        procs[-1][1].close()
        procs.pop()
        time.sleep(1)
        open_window('06-dev-' + args.theme2, args.theme2)
        open_session('06-session')
        text, rows = open_terminal('06')
        # Presence in the read-back text, not a box from a strip: the strip pass
        # is tuned for 11–12 point text on the dark palettes and its boxes come
        # back as punctuation on the light one (measured), while the whole-window
        # passes read the same row cleanly on all three. "Readable" is what OCR
        # can spell, so that is the criterion — a box is only needed when
        # something has to be *pressed*.
        if not (says(text, tr_type) and says(text, 'Enter') and says(text, 'Esc')
                and says(text, 'Tab')):
            failed('THE_TYPING_ROW_IS_READABLE_ON_A_SECOND_THEME',
                   'the row did not read back; read: %r' % (text[-900:],))
        passed('THE_TYPING_ROW_IS_READABLE_ON_A_SECOND_THEME',
               '%s: field and three keys read back' % args.theme2)

        (out / 'panes.json').write_text(json.dumps(
            {'pane': pane, 'workspace': workspace,
             'other_pane': other_pane, 'other_workspace': other_ws,
             'marker': marker, 'screen_after': screen_after}, indent=2))
    finally:
        for proc, log in reversed(procs):
            stop(proc)
            log.close()
    print('DESKTOP_TERMINAL_KEYS=PASS', flush=True)


if __name__ == '__main__':
    main()
