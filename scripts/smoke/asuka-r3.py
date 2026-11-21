#!/usr/bin/env python3
"""R3 acceptance: the settings screen against real hubs, in a real GTK window.

Nothing here starts an agent. The hubs are `roostd serve` (roost's own, one per
state); the person's already-running hub is never touched, and XDG_CONFIG_HOME
points at a temp directory, so the settings file this run writes is its own.

States: 200 (a real hub with a real agent behind it), 401 (wrong token), 503
(hub up, agent service down), unreachable (nothing listening).

Clicks are located from the screenshot's OCR boxes (scripts/asuka-v2-probe/
locate_row.py), never from guessed coordinates: 12-point labels move as soon as
a line of help text wraps differently.
"""
import json
import os
import select
import signal
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from PIL import Image

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R3_OUTPUT', tempfile.mkdtemp(prefix='roost-r3-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(repo / 'roostd'))
hub = os.environ['ROOST_HUB_URL']
token = os.environ['ROOST_HUB_TOKEN']
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
locate = repo / 'scripts' / 'asuka-v2-probe' / 'locate_row.py'

env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(config),
           XDG_DATA_HOME=str(out / 'data'), XDG_CACHE_HOME=str(out / 'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_HUB_'):
        env.pop(key)
procs = []
results = []


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=env, capture_output=True, text=True, **kwargs)


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=env, stdout=log, stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc


def stop(proc):
    try:
        os.killpg(proc.pid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    try:
        proc.wait(timeout=4)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=4)
    try:
        os.killpg(proc.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass


def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).stdout.split()
    return ids[0] if ids else None


def origin():
    """The window's place on the screen.

    `import -window <id>` gives a picture of the window, so OCR boxes are in the
    window's own coordinates, while xdotool's mousemove is in the screen's. A
    click that ignores the offset lands ~240 points left of the control (measured
    on the first run of this script).
    """
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(line.split('=', 1) for line in geometry.strip().splitlines() if '=' in line)
    return int(values['X']), int(values['Y'])


def shot(name):
    """Screenshot the app window and OCR it at twice the size.

    10–12 point labels are below tesseract's comfort at 100% (measured: "Use
    HTTPS for a remote hub" came back as "Use FTTPS far a remate hua"), so the
    same 2x upscale the locate step needs is what the assertions read.
    """
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / (name + '.png'))], timeout=20)
    run(['convert', str(out / (name + '.png')), '-resize', '200%', str(out / (name + '.ocr.png'))], timeout=20)
    words = run(['tesseract', str(out / (name + '.ocr.png')), 'stdout', '-l', 'eng', '--psm', '3'], timeout=25).stdout
    (out / (name + '.txt')).write_text(words)
    return words


def wheel(x, y, clicks, up=False):
    """Scroll the sheet: it is taller than the window now that it has five
    groups, and a group below the fold cannot be read off a screenshot. `up`
    scrolls back: the form's own fields are at the top, and a probe that left the
    sheet scrolled cannot type into them (measured: `Hub token` was above the
    fold and the next step clicked a session row behind the sheet)."""
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y)])
    for _ in range(clicks):
        run(['xdotool', 'click', '4' if up else '5'])
        time.sleep(.08)
    time.sleep(1.2)


def tsv():
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'locate.png')], timeout=20)
    path = out / 'locate.tsv'
    run(['tesseract', str(out / 'locate.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25)
    data = run(['tesseract', str(out / 'locate.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout
    path.write_text(data)
    return path


def word_box(want, index=0):
    """The box of the one word that is exactly want.

    locate_row.py --word matches substrings ("save" finds "save." at the end of
    a sentence), and clicking that sentence instead of the button is a silent
    miss: the press does nothing and the screen keeps saying what it said.
    """
    data = tsv().read_text().splitlines()[1:]
    hits = []
    for row in data:
        c = row.split('\t')
        if len(c) < 12:
            continue
        text = c[11].strip().strip('.,:;()').lower()
        if text == want.lower():
            hits.append([int(c[6]), int(c[7]), int(c[8]), int(c[9])])
    assert len(hits) > index, (want, [r.split('\t')[11] for r in data if len(r.split('\t')) > 11][:60])
    return hits[index]


def box(want, index=0, word=False):
    args = ['python3', str(locate), str(tsv()), want, '--sidebar-width', '4000', '--loose', '--index', str(index)]
    if word:
        args.append('--word')
    r = run(args, check=False)
    assert r.returncode == 0 and r.stdout.strip(), (want, r.stderr[-500:], (out / 'locate.tsv').read_text()[:800])
    return [int(v) for v in r.stdout.split()]


def filled_button():
    """The filled (accent-coloured) button at the bottom: its box.

    Save is drawn as white text on the accent fill, which the thresholded OCR
    drops entirely — the only "Save" it found was the word at the end of the
    sentence "Nothing changed since the last save.", and clicking that sentence
    pressed nothing (measured: the file stayed unchanged through six clicks).
    So the button is found by its fill, and by the lowest run of it: the accent
    colour is also used by the focused field's ring higher up.
    """
    wid = window()
    run(['import', '-window', wid, str(out / 'fill.png')], timeout=20)
    im = Image.open(out / 'fill.png').convert('RGB')
    rows = {}
    for y in range(im.height):
        xs = [x for x in range(im.width)
              if (lambda p: p[2] > 170 and p[2] > p[0] * 1.5 and p[1] > 70)(im.getpixel((x, y)))]
        if len(xs) > 20:
            rows[y] = (min(xs), max(xs))
    assert rows, 'no filled button on screen'
    bottom = max(rows)
    top = bottom
    while top - 1 in rows:
        top -= 1
    left = min(rows[y][0] for y in range(top, bottom + 1))
    right = max(rows[y][1] for y in range(top, bottom + 1))
    return left + (right - left) // 2, top + (bottom - top) // 2


def click(want, index=0, word=False, then=.8):
    x, y, w, h = word_box(want, index) if word else box(want, index=index)
    ox, oy = origin()
    # The window is raised first: a press on an unfocused GTK window activates it
    # and the *button* does not see the click (measured on this screen: `Copy`
    # stayed `Copy` and the X11 clipboard stayed empty).
    run(['xdotool', 'windowactivate', '--sync', window()])
    run(['xdotool', 'mousemove', str(ox + x + w // 2), str(oy + y + h // 2), 'click', '1'])
    time.sleep(then)


def field_under(label):
    """The input under a field's label: its box, in window coordinates.

    The URL field's own text is a URL that OCR reads unreliably ("127.0.0.1:7798"
    comes back as "127.0.0.1PORT"), so the field is found from its label — which
    is also the inline-help contract this screen is built on: a label sits above
    its control.
    """
    x, y, w, h = box(label, word=False)
    return x + w // 2, y + h + 24


def type_field(label, text):
    x, y = field_under(label)
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(.4)
    run(['xdotool', 'key', 'ctrl+a'])
    run(['xdotool', 'type', '--delay', '15', text])
    time.sleep(.5)


def flat(text):
    """OCR's text with whitespace and underscores gone.

    A monospaced command in a 12-point label loses its underscores to tesseract
    ("HERMES_DASHBOARD_SESSION_TOKEN" comes back with spaces), so the command is
    compared on its characters that survive: a wrong command still differs.
    """
    return ''.join(text.replace('_', '').split())


def topmost(want):
    """The box of the highest word `want` on the screen.

    `Test` is on this screen twice since M183-R12: the Connection group's button,
    and the Hermes group's "No Test button here" sentence. The button is always
    the higher one — it is in the group above — so "the topmost" is the button,
    without the probe having to know where either group is.
    """
    data = tsv().read_text().splitlines()[1:]
    hits = []
    for row in data:
        c = row.split('\t')
        if len(c) < 12:
            continue
        if c[11].strip().strip('.,:;()').lower() != want.lower():
            continue
        hits.append([int(c[6]), int(c[7]), int(c[8]), int(c[9])])
    assert hits, want
    return min(hits, key=lambda h: h[1])


def press(label, expect, name, timeout=12, tabs=1):
    """Press a button and wait for the screen to say what the press did.

    A press is asynchronous (the probe is a real HTTP round trip), so the check
    polls the window instead of sleeping a fixed 2.5 s and hoping: a screenshot
    taken mid-flight shows the previous state and would be reported as a wrong
    answer rather than a slow one.
    """
    if label == 'Test':
        # The keyboard, not a click: `Test connection` is drawn as one button
        # whose label merges with the state line beside it (`Testconnection
        # cannot reach the hub` in one OCR row, measured), and the same screen
        # has a second `Test` in the Hermes group's "No Test button here". A
        # click aimed at either lands on a sentence. Tab moves from the field the
        # caller just typed into to the button (`tabs` says how many fields are
        # between them: from the token field it is one, from the address field
        # two), and Return presses it — the path a person without a mouse takes.
        run(['xdotool', 'windowactivate', '--sync', window()])
        for _ in range(tabs):
            run(['xdotool', 'key', '--clearmodifiers', 'Tab'])
            time.sleep(.2)
        run(['xdotool', 'key', '--clearmodifiers', 'Return'])
        time.sleep(.3)
    else:
        click(label, word=True, then=.3)
    deadline = time.monotonic() + timeout
    words = ''
    while time.monotonic() < deadline:
        words = shot(name)
        if expect in words:
            return words
        time.sleep(.5)
    raise AssertionError((label, expect, words))


def passed(name):
    results.append(name)
    print(name + '=PASS', flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def wait_window(proc, name, expected):
    deadline = time.monotonic() + 100
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(4)
            words = shot(name)
            assert expected in words.replace('·', '-'), words
            return
        time.sleep(.5)
    raise TimeoutError(name)


def size(width=1000, height=1180):
    """One window size for every shot: the app opens 900x900, and a screenshot of
    a window whose help lines wrapped differently is not comparable across runs.

    Taller than the 940 this probe used until M183-R12: the sheet gained the
    Hermes group and is now ~1150 points of form, so at 940 the bottom of it (and
    the Save row) was below the window's edge — measured, and the reason the
    503 step's press missed its button. The Xvfb screen is taller than the window
    for the same reason: a window cannot be resized past its display."""
    wid = window()
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '40', '20',
         'windowactivate', '--sync', wid])
    time.sleep(1)


def free_port():
    s = socket.socket()
    s.bind(('127.0.0.1', 0))
    port = s.getsockname()[1]
    s.close()
    return port


def settings_file():
    return config / 'roost' / 'settings.json'


def clipboard():
    return run(['xclip', '-selection', 'clipboard', '-o'], check=False, timeout=10).stdout


try:
    rd, wr = os.pipe()
    start(['Xvfb', '-displayfd', str(wr), '-screen', '0', '1280x1280x24', '-nolisten', 'tcp'], 'xvfb', pass_fds=(wr,))
    os.close(wr)
    assert select.select([rd], [], [], 10)[0]
    env['DISPLAY'] = ':' + os.read(rd, 32).decode().strip()
    os.close(rd)
    (out / 'display').write_text(env['DISPLAY'])
    start(['openbox'], 'openbox')
    time.sleep(.5)

    # ---- a hub that answers while its agent service is down (503) ----
    # free_port() only narrows the race: another process can take the port in
    # between, so the start is retried when the hub says "address already in use".
    dead = up = None
    for attempt in range(8):
        dead_port = free_port()
        dead = start([roostd, 'serve', '--agent', 'hermes', '--listen', f'127.0.0.1:{dead_port}',
                      '--hermes-url', 'http://127.0.0.1:1'], f'hub-503-{attempt}')
        deadline = time.monotonic() + 10
        up = False
        while time.monotonic() < deadline:
            if dead.poll() is not None:
                break
            try:
                urllib.request.urlopen(f'http://127.0.0.1:{dead_port}/healthz', timeout=2)
                up = True
                break
            except Exception:
                time.sleep(.2)
        if up:
            (out / 'hub-503.log').write_text((out / f'hub-503-{attempt}.log').read_text()[-4000:])
            break
        stop(dead)
    assert up, 'no hub could bind a port for the 503 case'
    dead_token = (config / 'roost' / 'token').read_text().strip()
    req = urllib.request.Request(f'http://127.0.0.1:{dead_port}/api/v1/sessions?limit=0',
                                headers={'Authorization': 'Bearer ' + dead_token})
    try:
        urllib.request.urlopen(req, timeout=5)
        raise AssertionError('the 503 hub answered 200')
    except urllib.error.HTTPError as e:
        assert e.code == 503, e.code
        envelope = json.load(e)
    assert envelope['error'].get('command'), envelope
    (out / 'hub-503.json').write_text(json.dumps({'status': 503, 'command': envelope['error']['command']}))
    passed('HUB_503_ANSWERS')

    # ---- the window opens on the saved hub (no environment at all) ----
    # The Hermes section is roostd's, and roostd reads it out of this same file:
    # a window that saved only its own fields would silently unconfigure the
    # command line. It is written here so the save can be checked against it.
    initial = {'hermes': {'url': 'http://127.0.0.1:9119', 'token': 'hermes-token', 'auth': 'token'},
               'hub': {'url': hub, 'token': token}, 'ui': {'theme': 'white'}}
    settings_file().write_text(json.dumps(initial))
    os.chmod(settings_file(), 0o600)
    with urllib.request.urlopen(urllib.request.Request(hub + '/api/v1/sessions?limit=0',
                                                       headers={'Authorization': 'Bearer ' + token}), timeout=15) as r:
        page = json.load(r)
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {page['count']}")
    size()
    passed('SAVED_HUB_OPENS_THE_LIST')

    # ---- the settings screen: groups, help under each field ----
    click('Settings', word=True, then=1.5)
    words = shot('02-settings')
    # The sheet grew a group in M183-R12 (Hermes, below Connection), so the last
    # group is no longer on screen at the top of the form — it is one scroll
    # down. What this asserts is unchanged: every group exists, and every field
    # has its explanation line under it, in the form.
    assert 'Connection' in words, words
    assert 'Use HTTPS for a remote hub' in words, words
    assert 'The token used to start roostd serve' in words, words
    # Twelve notches: the form is five groups tall now (Connection, Hermes,
    # Appearance, Language, About) and six only reached Appearance.
    wheel(550, 600, 12)
    words = shot('02b-settings-scrolled')
    assert 'About' in words, words
    assert 'settings.json' in words, words
    passed('SETTINGS_GROUPS_AND_INLINE_HELP')
    # Back to the top: the next steps type into Connection's fields.
    wheel(550, 400, 14, up=True)

    # ---- 401: the hub is up, the token is not the one it was started with ----
    type_field('Hub token', 'not-the-token')
    # `refused` alone is not a signal: the address help line above says
    # "Redirects are refused.", so waiting for that word returned before the hub
    # had answered (measured in M183-R12: the screenshot said "Connecting…").
    # The wait is for the state line's own words.
    words = press('Test', 'not the one it was started with', '03-refused')
    assert 'refused' in words, words
    assert 'the token is not the one it was started with' in words, words
    # The exact word, not the line: `box(..., --loose)` returns the whole run
    # `cat /tmp/…/token Copy`, whose centre is in the middle of the command text
    # and not on the button (measured in M183-R12: the press landed on the
    # sentence, `Copy` never became `Copied`, and the clipboard stayed empty).
    click('Copy', word=True, then=1.2)
    # The button's own word is the proof the press landed: `Copy` becomes
    # `Copied`. Reading the clipboard without it is reading a board the press may
    # never have written to (measured: an empty clipboard and a screenshot that
    # still said `Copy` — the press went somewhere else).
    shot('03b-copied')
    got = clipboard()
    want = f'cat {config}/roost/token'
    assert got == want, (got, want)
    run(['bash', '-n'], input=got)
    (out / 'clipboard-401.txt').write_text(got + '\n')
    passed('REFUSED_401_WITH_COPYABLE_FIX')

    # ---- unreachable: nothing listens there ----
    type_field('Hub address', 'http://127.0.0.1:1')
    words = press('Test', 'cannot reach the hub', '04-unreachable', tabs=2)
    assert 'cannot reach the hub' in words, words
    assert 'roostd serve --agent hermes --listen 127.0.0.1:7799' in words, words
    passed('UNREACHABLE_WITH_START_COMMAND')

    # ---- 503: the hub answers, its agent service does not ----
    # The form is scrolled back to the top before typing: the Copy above made the
    # fix block taller, and a field below the fold cannot be typed into.
    wheel(550, 400, 14, up=True)
    type_field('Hub address', f'http://127.0.0.1:{dead_port}')
    type_field('Hub token', dead_token)
    words = press('Test', 'its agent service is not answering', '05-unavailable')
    assert 'its agent service is not answering' in words, words
    assert flat(envelope['error']['command']) in flat(words), (envelope['error']['command'], words)
    passed('UNAVAILABLE_503_WITH_HUB_COMMAND')

    # ---- a save that works: the file, its mode, and the list it reloads ----
    wheel(550, 400, 14, up=True)
    type_field('Hub address', hub)
    type_field('Hub token', token)
    click('Save', then=2.5)
    ox, oy = origin()
    bx, by = filled_button()
    run(['xdotool', 'mousemove', str(ox + bx), str(oy + by), 'click', '1'])
    deadline = time.monotonic() + 15
    words = ''
    while time.monotonic() < deadline:
        words = shot('06-saved')
        if 'Saved' in words:
            break
        time.sleep(.5)
    assert 'Saved' in words, words
    saved = json.loads(settings_file().read_text())
    assert saved['hub']['url'] == hub and saved['hub']['token'] == token, saved
    # The fields this window does not show are kept, not dropped. The document
    # gains the empty members the schema declares (roostd reads "" as unset), so
    # the check is on the values, not on the exact object.
    for key, value in initial['hermes'].items():
        assert saved['hermes'][key] == value, (key, saved)
    assert saved['ui']['theme'] == 'white', saved
    mode = oct(settings_file().stat().st_mode & 0o777)
    assert mode == '0o600', mode
    (out / 'saved.json').write_text(json.dumps({'hub': saved['hub']['url'], 'mode': mode}))
    passed('SAVE_WRITES_0600_AND_REPORTS_IT')

    # ---- Done hands the saved document back, and the list reloads from it ----
    words = press('Done', f"Connected - {page['count']}", '07-after-save')
    passed('SAVE_RECONNECTS_THE_LIST')

    # ---- a restart reads the same file ----
    stop(dev)
    time.sleep(1)
    again = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '08-restart')
    wait_window(again, '08-restart', f"Connected - {page['count']}")
    size()
    passed('RESTART_KEEPS_THE_CONNECTION')
    stop(again)

    # ---- the unpacked release does the same, outside the repository ----
    import tarfile
    archive = repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    binary = out / 'unpacked/roost/bin/roost'
    release = start(['dbus-run-session', '--', str(binary)], '09-release', cwd=out)
    wait_window(release, '09-release', f"Connected - {page['count']}")
    size()
    click('Settings', word=True, then=1.5)
    words = shot('10-release-settings')
    # `Connection` is the first group and `settings.json` is in the last one: the
    # sheet is five groups tall since M183-R12, so the two are one scroll apart.
    assert 'Connection' in words, words
    wheel(550, 600, 12)
    words = shot('10b-release-settings-scrolled')
    assert 'settings.json' in words, words
    passed('UNPACKED_RELEASE_SETTINGS')
    stop(release)
finally:
    for proc in reversed(procs):
        stop(proc)
    remaining = []
    for proc in procs:
        p = run(['pgrep', '-g', str(proc.pid)], check=False)
        if p.returncode == 0:
            remaining.extend(p.stdout.splitlines())
    (out / 'cleanup.json').write_text(json.dumps({'remaining_pids': remaining}))
    assert not remaining, remaining
    print('OUTPUT=' + str(out), flush=True)
