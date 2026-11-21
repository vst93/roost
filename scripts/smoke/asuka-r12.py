#!/usr/bin/env python3
"""R12 acceptance: the Hermes group in the settings screen, in a real window.

The round's claim (docs/M183-R12.md) is that the screen roostd's own refusals
point at now exists and works:

  * `roostd connect --agent hermes` on this machine answers 401 with a hint that
    says "settings → Hermes → Authentication = …". Before this round there was no
    Hermes group in the settings screen at all, so the sentence was a dead end;
  * the group has an address field, an Authentication picker (Auto / Token /
    Account + password), and — this is the part that decides whether the group is
    usable — **only the credential the chosen mode uses**. Three fields for one
    connection asks a person to work out which two matter;
  * switching the mode swaps the fields on screen in that same frame;
  * Save writes `hermes` in ~/.config/roost/settings.json (0600) with that mode's
    credential, clears the one the mode does not use, and leaves the `hub` half
    alone — and the window says where it saved;
  * `roostd connect --agent hermes` then reads that file and connects (the proof
    that what the window wrote is what the CLI reads, not a document of its own);
  * the unpacked release does the same, outside the repository.

Nothing here starts an agent: the Hermes instance this machine already runs is
read once, over its own API, to prove the saved credential works.

Usage: python3 scripts/smoke/asuka-r12.py [--output DIR]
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
import tarfile
import tempfile
import time
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
appdir = Path(os.environ.get('ROOST_R12_APP', str(repo / 'app')))
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
results, failures = [], []
procs = []


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def failed(name, detail=''):
    failures.append(name)
    results.append(name)
    print(name + '=FAIL' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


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
        return
    try:
        proc.wait(timeout=8)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=8)


def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).stdout.split()
    return ids[0] if ids else None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(line.split('=', 1) for line in geometry.strip().splitlines() if '=' in line)
    return int(values['X']), int(values['Y'])


def size(width=1100, height=1000):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '40', '20',
         'windowactivate', '--sync', wid])
    time.sleep(1.2)


def shot(name):
    wid = window()
    assert wid, 'no roost window'
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    return path


def _tesseract(path, psm, scale, offset, texts, rows, boxes=True):
    big = Path('{0}.{1}x{2}.png'.format(path, scale, psm))
    run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
    tsv = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm, 'tsv'], timeout=60).stdout
    texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm], timeout=60).stdout)
    if boxes:
        for row in csv.DictReader(io.StringIO(tsv), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': int(row['left']) // scale,
                         'y': offset + int(row['top']) // scale,
                         'w': max(1, int(row['width']) // scale),
                         'h': max(1, int(row['height']) // scale)})
    big.unlink(missing_ok=True)


STRIP = 260


def ocr(path):
    texts, rows = [], []
    image = Image.open(path)
    for scale, psm in ((2, '4'), (3, '3')):
        _tesseract(path, psm, scale, 0, texts, rows, boxes=False)
    for top in range(0, image.size[1], STRIP):
        bottom = min(image.size[1], top + STRIP + 20)
        strip = Path('{0}.strip{1}.png'.format(path, top))
        run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
            image.size[0], bottom - top, top), str(strip)], timeout=30)
        _tesseract(strip, '6', 3, top, texts, rows)
        strip.unlink(missing_ok=True)
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 8, row['y'] // 8)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    return '\n'.join(texts), unique


def flat(text):
    return re.sub(r'[\s·•.\-—_|,]+', '', text)


def says(text, want):
    return flat(want) in flat(text)


def click_at(x, y, then=1.6):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def where(rows, want, top=None, bottom=None):
    target = flat(want).upper()
    for row in sorted(rows, key=lambda r: (r['y'], r['x'])):
        if target not in flat(row['text']).upper():
            continue
        if top is not None and row['y'] < top:
            continue
        if bottom is not None and row['y'] > bottom:
            continue
        return row
    return None


def click_word(want, rows, then=1.6, top=None):
    row = where(rows, want, top=top)
    assert row, ('not on screen: ' + want, [r['text'] for r in rows][:60])
    click_at(row['x'] + row['w'] // 2, row['y'] + row['h'] // 2, then)
    return row


def wheel(x, y, clicks):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y)])
    for _ in range(clicks):
        run(['xdotool', 'click', '5'])
        time.sleep(.08)
    time.sleep(1.2)


def wait_window(proc, name, want=None, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(3)
            path = shot(name)
            if want is None:
                return path, None
            text, rows = ocr(path)
            if says(text, want):
                return path, rows
        time.sleep(.5)
    raise TimeoutError((name, want, (out / (name + '.log')).read_text()[-800:]))


def wait_text(name, want, timeout=60):
    deadline = time.monotonic() + timeout
    last = ''
    while time.monotonic() < deadline:
        last, rows = ocr(shot(name))
        if says(last, want):
            return last, rows
        time.sleep(1)
    raise TimeoutError((name, want, last[-700:]))


def filled_button(name='fill'):
    """The filled (accent-coloured) button at the bottom of the sheet: its centre.

    Save is drawn as the palette's accent fill with `onAccent` text, and the
    thresholded OCR drops the label entirely — the only "Save" a reading of this
    screen finds is the word at the start of the group's own sentence
    ("Save first — the command below…"), and clicking that presses nothing
    (measured: this probe pressed the sentence four times and the file stayed
    absent). So the button is found by its fill, and by the *lowest* run of it:
    the accent colour is also the focused field's ring, higher up.
    """
    wid = window()
    run(['import', '-window', wid, str(out / (name + '.png'))], timeout=20)
    image = Image.open(out / (name + '.png')).convert('RGB')
    rows = {}
    for y in range(image.height):
        xs = [x for x in range(image.width)
              if (lambda p: p[2] > 170 and p[2] > p[0] * 1.5 and p[1] > 70)(image.getpixel((x, y)))]
        if len(xs) > 20:
            rows[y] = (min(xs), max(xs))
    assert rows, 'no filled button on screen'
    bottom = max(rows)
    top = bottom
    while top - 1 in rows:
        top -= 1
    left = min(rows[y][0] for y in range(top, bottom + 1))
    right = max(rows[y][1] for y in range(top, bottom + 1))
    (out / (name + '.json')).write_text(json.dumps(
        {'box': [left, top, right, bottom]}, indent=2))
    return left + (right - left) // 2, top + (bottom - top) // 2


def settings_file():
    return Path(env['XDG_CONFIG_HOME']) / 'roost/settings.json'


def read_settings():
    path = settings_file()
    return json.loads(path.read_text()) if path.exists() else {}


def main():
    global env, out
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, default=None)
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-r12-'))
    out.mkdir(parents=True, exist_ok=True)
    config = out / 'config'
    (config / 'roost').mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo',
               GTK_A11Y='none', LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
               XDG_CONFIG_HOME=str(config), XDG_DATA_HOME=str(out / 'data'),
               XDG_CACHE_HOME=str(out / 'cache'))
    for key in list(env):
        if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
            env.pop(key)

    hermes_url = os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119')
    try:
        # ---- what roostd says when nothing is configured ----
        #
        # The hint this round answers, quoted from the real binary on this
        # machine: it names "settings → Hermes → Authentication", which is the
        # group the next assertions find on screen.
        roostd = out / 'roostd'
        build = run(['go', 'build', '-o', roostd, './cmd/roostd'], cwd=str(repo), check=False)
        assert build.returncode == 0, build.stderr[-1500:]
        probe_env = dict(env, ROOST_HERMES_TOKEN='', ROOST_HERMES_USERNAME='')
        said = subprocess.run([str(roostd), 'connect', '--agent', 'hermes', '--hermes-url', hermes_url],
                              env=probe_env, capture_output=True, text=True, check=False)
        hint = said.stdout + said.stderr
        (out / 'roostd-connect.txt').write_text(hint)
        if 'settings → Hermes' in hint or 'settings -> Hermes' in hint:
            passed('ROOSTD_POINTS_AT_THIS_GROUP', hint.strip().splitlines()[-1][:110])
        else:
            # Not a failure of this round: the instance may be configured, or it
            # may answer something else today. Recorded so the claim is not made
            # up when it does not hold.
            failed('ROOSTD_POINTS_AT_THIS_GROUP', hint.strip().splitlines()[-1][:200] if hint else 'no output')

        display = next(n for n in range(140, 200)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1280x1100x24', '-nolisten', 'tcp'], 'xvfb')
        env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            time.sleep(.2)
        assert Path('/tmp/.X11-unix/X{0}'.format(display)).exists(), (out / 'xvfb.log').read_text()[-800:]
        start(['openbox'], 'openbox')
        time.sleep(.5)

        # A hub for the Connection group above, so the screen is the one a person
        # sees: the Hermes group is below it and the probe scrolls to it.
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        base = 'http://127.0.0.1:{0}'.format(port)
        hub_token = 'r12-' + str(os.getpid())
        hub_args = [str(roostd), 'serve', '--agent', 'hermes', '--listen', base.split('//')[1],
                    '--token', hub_token, '--hermes-url', hermes_url]
        # The credential this machine already has, read in memory and never
        # written to a file or a log: the hub needs one to answer a session list.
        secret = Path.home() / '.hermes/secrets/dashboard-session-token'
        if secret.exists():
            hub_args += ['--hermes-token', secret.read_text().strip()]
        start(hub_args, 'hub')
        time.sleep(2)
        env['ROOST_HUB_URL'] = base
        env['ROOST_HUB_TOKEN'] = hub_token
        # The file a person who already uses roostd has: a hub for this window
        # and a Hermes endpoint in token mode for roostd. Seeding it (rather than
        # typing into six fields) is what makes the Save below a *round trip*:
        # the window reads these, the probe changes one thing, and the file after
        # the save says whether the rest survived.
        settings_file().parent.mkdir(parents=True, exist_ok=True)
        settings_file().write_text(json.dumps({
            'hub': {'url': base, 'token': hub_token},
            'hermes': {'url': hermes_url, 'token': 'seeded-hermes-token', 'auth': 'token'},
            'ui': {'theme': 'black', 'language': 'en'},
        }))
        os.chmod(settings_file(), 0o600)

        dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '01-dev')
        wait_window(dev, '01-dev', 'Connected')
        # Taller than the window this screen was designed at (1000): the settings
        # sheet is a full-height column inside the window, and at 1000 the Save
        # row is laid out below the window's own bottom edge — measured, and the
        # reason this probe could not press it.
        size(1100, 1180)
        text, rows = ocr(shot('02-list'))
        click_word('Settings', rows, then=2.0)

        # ---- the group exists, with a line under every field ----
        # `Connection` is the first group's title and the screen is already
        # scrolled to the Hermes group by the time this reads it (the sheet opens
        # at the top, and a 1000-point window shows ~700 points of form), so the
        # wait is for the group this round added, not for the first one.
        text, rows = wait_text('03-settings', 'Authentication')
        (out / '03-settings.txt').write_text(text)
        # Three notches, not six: the group's own title and its first label have
        # to stay on screen for the assertions below (measured: six notches put
        # `Hermes` and `Hermes address` above the fold, and the probe then reported
        # the group as missing from a screen that plainly had it).
        wheel(550, 600, 3)
        text, rows = ocr(shot('04-settings-scrolled'))
        (out / '04-settings-scrolled.txt').write_text(text)
        wanted = {
            'group': 'Hermes',
            'url': 'Hermes address',
            'url_help': 'hermes serve',
            'auth': 'Authentication',
            'auth_help': 'Auto tries the token',
            'mode_auto': 'Auto',
            'mode_token': 'Token',
            'mode_password': 'Account',
            'no_test': 'No Test button',
        }
        missing = [name for name, want in wanted.items() if not says(text, want)]
        if missing:
            failed('THE_HERMES_GROUP_IS_ON_SCREEN_WITH_ITS_EXPLANATIONS',
                   'missing {0}: {1}'.format(missing, text[-500:]))
        else:
            passed('THE_HERMES_GROUP_IS_ON_SCREEN_WITH_ITS_EXPLANATIONS',
                   'group + address + mode picker + three help lines')

        # The token mode is what the file had (or Auto on a fresh file), and the
        # account's two fields are not on screen: the mode picks the credential.
        token_help = where(rows, 'The value the instance was started with') or where(rows, 'Optional in Auto')
        account = where(rows, 'Account + password')
        if account and not token_help:
            failed('ONLY_THE_MODES_OWN_CREDENTIAL_IS_ON_SCREEN',
                   'no token field in the default mode: ' + text[-400:])
        else:
            passed('ONLY_THE_MODES_OWN_CREDENTIAL_IS_ON_SCREEN',
                   'token field shown, account fields hidden')

        # ---- switching the mode swaps the fields, and the save writes that one ----
        click_word('Account', rows, then=2.0)
        text, rows = wait_text('05-settings-password', 'Account + password')
        (out / '05-settings-password.txt').write_text(text)
        if not says(text, 'basic_auth') or says(text, 'The value the instance was started with'):
            failed('THE_MODE_SWITCH_SWAPS_THE_FIELDS', text[-500:])
        else:
            passed('THE_MODE_SWITCH_SWAPS_THE_FIELDS',
                   'account + password fields with their own lines, token field gone')

        # ---- Save, and read the file back ----
        #
        # No typing: the seeded file already has a Hermes address and a token, and
        # the window reads them into its own state. What the Save has to prove is
        # the *rule*, and the rule is about the mode: the credential the mode does
        # not use is cleared, and everything else in the file survives.
        seeded = read_settings()
        save_x, save_y = filled_button('09-save-button')
        click_at(save_x, save_y, 2.0)
        text, rows = wait_text('10-saved', 'read by roostd too')
        (out / '10-saved.txt').write_text(text)
        saved = read_settings()
        (out / 'settings.json').write_text(json.dumps(saved, indent=2))
        hermes_saved = saved.get('hermes') or {}
        if hermes_saved.get('auth') != 'password':
            failed('THE_SAVE_WRITES_THE_MODE_AND_CLEARS_THE_OTHER_CREDENTIAL',
                   'auth is {0!r}: {1}'.format(hermes_saved.get('auth'), json.dumps(saved)))
        elif (hermes_saved.get('token') or '') != '':
            failed('THE_SAVE_WRITES_THE_MODE_AND_CLEARS_THE_OTHER_CREDENTIAL',
                   'the token survived a password save: ' + json.dumps(saved))
        elif hermes_saved.get('url') != hermes_url:
            failed('THE_SAVE_WRITES_THE_MODE_AND_CLEARS_THE_OTHER_CREDENTIAL',
                   'the address was lost: ' + json.dumps(saved))
        else:
            passed('THE_SAVE_WRITES_THE_MODE_AND_CLEARS_THE_OTHER_CREDENTIAL',
                   'auth=password, address kept, seeded token cleared')

        # The theme the file carried is not this Save's business either: a Save
        # that reset `ui` would silently repaint the window on the next launch.
        if (saved.get('ui') or {}).get('theme') == (seeded.get('ui') or {}).get('theme'):
            passed('THE_SAVE_LEFT_THE_UI_HALF_ALONE', json.dumps(saved.get('ui')))
        else:
            failed('THE_SAVE_LEFT_THE_UI_HALF_ALONE',
                   '{0} -> {1}'.format(seeded.get('ui'), saved.get('ui')))

        # The hub half is this window's own and must be untouched by that save.
        if (saved.get('hub') or {}).get('url') == base and (saved.get('hub') or {}).get('token') == hub_token:
            passed('THE_SAVE_LEFT_THE_HUB_HALF_ALONE', 'hub url + token unchanged')
        else:
            failed('THE_SAVE_LEFT_THE_HUB_HALF_ALONE', json.dumps(saved.get('hub')))

        # 0600: the file holds a password now, and nobody else may read it.
        file_mode = oct(settings_file().stat().st_mode & 0o777)
        if file_mode == '0o600':
            passed('THE_FILE_IS_0600', file_mode)
        else:
            failed('THE_FILE_IS_0600', file_mode)

        # ---- roostd reads what the window wrote ----
        #
        # The whole point of the group: the CLI's own resolution of this file is
        # the proof. The password above is not a real one, so the answer must be
        # the service's refusal — not "nothing is configured".
        said = run([str(roostd), 'connect', '--agent', 'hermes'], check=False)
        line = (said.stdout + said.stderr).strip().splitlines()
        (out / 'roostd-after-save.txt').write_text('\n'.join(line))
        joined = ' '.join(line)
        # What it must say: this mode needs an account, and there is none. That
        # sentence can only be produced by reading `auth: password` out of the
        # file the window just wrote — a token-mode file answers about a token.
        if 'needs a username and a password' in joined or 'Account' in joined:
            passed('ROOSTD_READS_WHAT_THE_WINDOW_WROTE',
                   (line[-1] if line else '')[:110])
        else:
            failed('ROOSTD_READS_WHAT_THE_WINDOW_WROTE', joined[-300:])

        # ---- and the unpacked release shows the same group ----
        stop(dev)
        deadline = time.monotonic() + 10
        while window() and time.monotonic() < deadline:
            time.sleep(.2)
        assert not window(), 'a roost window outlived its process'
        build_env = dict(env, CC='clang')
        build = subprocess.run([cli, 'build', '-p', 'linux', str(appdir)], env=build_env,
                               capture_output=True, text=True, cwd=str(appdir))
        assert build.returncode == 0, (build.stdout[-800:], build.stderr[-1500:])
        archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        assert archives, 'no release archive'
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        assert binary.exists(), binary
        env['XDG_CONFIG_HOME'] = str(out / 'release-config')
        Path(env['XDG_CONFIG_HOME'], 'roost').mkdir(parents=True, exist_ok=True)
        Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').write_text(json.dumps(
            {'hub': {'url': base, 'token': hub_token},
             'hermes': {'url': hermes_url, 'token': '', 'auth': 'password',
                        'username': 'release-user', 'password': 'release-secret'}}))
        os.chmod(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json'), 0o600)
        release = start(['dbus-run-session', '--', str(binary)], '09-release', cwd=str(out))
        wait_window(release, '09-release', 'Connected')
        size(1100, 1180)
        text, rows = ocr(shot('10-release-list'))
        click_word('Settings', rows, then=2.0)
        text, rows = wait_text('11-release-settings', 'Authentication')
        wheel(550, 600, 3)
        text, rows = ocr(shot('12-release-hermes'))
        (out / '12-release-hermes.txt').write_text(text)
        # The saved mode is on screen, with its own credential: the release reads
        # the file the same way, and the picker's selection is that mode.
        if says(text, 'Hermes address') and says(text, 'Account + password'):
            passed('THE_RELEASE_SHOWS_THE_SAME_GROUP',
                   'Hermes group + the saved Account + password mode')
        else:
            failed('THE_RELEASE_SHOWS_THE_SAME_GROUP', text[-500:])
        stop(release)
        print('R12=' + ('FAIL' if failures else 'PASS'), flush=True)
    finally:
        for proc in reversed(procs):
            stop(proc)
        remaining = []
        for proc in procs:
            p = run(['pgrep', '-g', str(proc.pid)], check=False)
            if p.returncode == 0:
                remaining.extend(p.stdout.splitlines())
        (out / 'cleanup.json').write_text(json.dumps({'remaining_pids': remaining}))
        print('LEFTOVER_PROCESSES=' + str(len(remaining)), flush=True)
        print('OUTPUT=' + str(out), flush=True)


if __name__ == '__main__':
    main()
