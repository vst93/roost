#!/usr/bin/env python3
"""A local section keeps itself current: freshness, and the failure that keeps rows.

The round it belongs to (docs/M224-D2.md) added a cadence to the two local
sections of the default connection model (docs/POSITIONING.md §1, "本地直连优先").
Until then a section read once, on mount — `desktop-local.py`'s own comment at its
criterion 5 said so ("a fresh window is how a section re-reads without a refresh
button of its own") — so every one of its criteria moved the world and then started
a *new window*. A criterion about whether a section is still reading cannot be
written that way: it needs one window, and nobody touching it.

Three claims, in one window:

  1. a conversation the service creates after the window opened appears on its own
     (nothing pressed, no window restarted);
  2. a re-read that fails keeps the rows on screen and says they are the last read
     — the rule this round needed, because a cadence without it would blank a good
     list every time a service restarted;
  3. a runtime that comes back is listed again without a new window.

`--control` builds a copy of `app/` whose cadence is 0 (one read, then never again)
and requires claim 1 to go red: without that, a window that happened to be re-read
for some other reason would pass all three.

The setup is `desktop-local.py`'s own (its `Probe`, its isolated `hermes serve`, its
Xvfb + OCR), imported rather than copied so the two probes cannot drift apart.

Nothing here touches the person's machine: the Hermes instance owns a throwaway
HERMES_HOME and token (a copy of the config, never a write to it), the herdr socket
is not read by these criteria, and the window's config is a temp XDG_CONFIG_HOME.
"""

import argparse
import importlib.util
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time


HERE = Path(__file__).resolve().parent


def desktop_local():
    """`desktop-local.py` as a module: its Probe, its hermes, its OCR."""
    spec = importlib.util.spec_from_file_location('desktop_local', HERE / 'desktop-local.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--control', action='store_true',
                        help='build a copy of app/ whose sections never re-read (pollMS → 0) '
                             'and expect claim 1 to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-fresh-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]

    dl = desktop_local()
    probe = dl.Probe(out, repo, args.asuka)
    dl.ENV = probe.env
    hermes_proc = None
    try:
        # ---- the window, from this tree (or from the control copy) ----
        appdir = repo / 'app'
        if args.control:
            control = out / 'no-poll-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            if 'fresh.pollMS()' not in text:
                probe.fail('the control can be built', 'the cadence is not where it was')
            (control / 'app.asuka').write_text(text.replace('fresh.pollMS()', '0'))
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

        # ---- a real hermes serve of this probe's own ----
        disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
        home = disk / ('roost-fresh-hermes-' + str(os.getpid()))
        if home.exists():
            shutil.rmtree(home)
        home.mkdir(parents=True, exist_ok=True)
        probe.hermes_home = home
        machine_config = Path.home() / '.hermes' / 'config.yaml'
        if machine_config.is_file():
            shutil.copy2(machine_config, home / 'config.yaml')
            os.chmod(home / 'config.yaml', 0o600)
        port = dl.free_port()
        hermes_env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                          HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        (home / 'tmp').mkdir(exist_ok=True)
        hermes_log = (out / 'hermes.log').open('w')
        hermes_proc = subprocess.Popen(
            [args.hermes, 'serve', '--port', str(port), '--isolated', '--skip-build'],
            env=hermes_env, stdout=hermes_log, stderr=hermes_log, start_new_session=True)
        probe.procs.append((hermes_proc, hermes_log))
        probe.wait_hermes(port, 'the isolated hermes answers')
        probe.log('the isolated hermes answers', 'port %d, its own HERMES_HOME' % port)

        created = probe.make_conversation(port, 'D2 the first conversation')
        listing = probe.hermes(port, '/api/sessions?limit=5')
        title = (listing.get('sessions') or [{}])[0].get('title') or ''
        if not title:
            probe.fail('a real conversation exists to read', json.dumps(listing)[:400])
        probe.log('a real conversation exists to read', '%r' % title)

        # ---- the window's own settings: a hermes on this computer, a dead hub ----
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            dead_port = s.getsockname()[1]
        settings = {'hermes': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token,
                               'auth': 'token'},
                    'hub': {'url': 'http://127.0.0.1:%d' % dead_port, 'token': 'no-hub'},
                    'ui': {'theme': 'black', 'language': 'en'}}
        path = out / 'config/roost/settings.json'
        path.write_text(json.dumps(settings))
        os.chmod(path, 0o600)
        probe.log('the hub address is dead',
                  'nothing listens on %d (the sections must not need it)' % dead_port)

        # ---- a display of its own ----
        display = next(n for n in range(250, 350)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1600x2200x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = dl.ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)
        window_env = dict(probe.env, HERDR_SOCKET_PATH='/tmp/roost-fresh-no-herdr.sock')
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window', env=window_env)
        time.sleep(9)
        probe.place()
        probe.to_top()

        # ---- 1. it lists what it opened with ----
        first = probe.quick('before')
        (out / 'before.txt').write_text('\n'.join(first))
        if dl.line_with_title(first, title) is None:
            probe.fail('a window that keeps itself current lists what it opened with',
                       'the conversation is not on screen: %r' % (first,))
        probe.log('a window that keeps itself current lists what it opened with',
                  first[dl.line_with_title(first, title)])

        # ---- 2. a conversation the service makes afterwards appears by itself ----
        #
        # Nothing is pressed and no window is restarted: the only way its title can
        # reach the screen is a read the section made on its own cadence.
        second = probe.make_conversation(port, 'D2 arrives on its own')
        listing = probe.hermes(port, '/api/sessions?limit=5')
        fresh_title = ''
        for row in listing.get('sessions') or []:
            if row.get('id') == (second.get('stored') or ''):
                fresh_title = row.get('title') or ''
        if not fresh_title:
            probe.fail('a conversation started after the window opened appears by itself',
                       'the service did not list it back: %s'
                       % json.dumps(listing.get('sessions'))[:400])
        deadline = time.monotonic() + 30
        both = None
        while time.monotonic() < deadline:
            lines = probe.quick('poll')
            if (dl.line_with_title(lines, title) is not None
                    and dl.line_with_title(lines, fresh_title) is not None):
                both = lines
                break
            time.sleep(2)
        if both is None:
            later = probe.quick('poll-late')
            if args.control:
                print('DESKTOP_FRESH_CONTROL=PASS (no cadence: %r never appeared in 30 s, '
                      '%r did)' % (fresh_title, title), flush=True)
                raise SystemExit(0)
            probe.fail('a conversation started after the window opened appears by itself',
                       '%r never showed up beside %r in 30 s: %r'
                       % (fresh_title, title, later))
        if args.control:
            probe.fail('the freshness criterion has teeth',
                       'the no-cadence build put the new row on screen anyway: %r' % (both,))
        probe.log('a conversation started after the window opened appears by itself',
                  both[dl.line_with_title(both, fresh_title)])

        # ---- 3. a failed re-read keeps the rows and says they are the last read ----
        dl.stop(hermes_proc)
        hermes_log.close()
        hermes_proc = None
        deadline = time.monotonic() + 30
        stale = None
        while time.monotonic() < deadline:
            lines = probe.quick('stale')
            column = dl.text_of(lines)
            if ('showing' in column and 'read' in column
                    and dl.line_with_title(lines, fresh_title) is not None):
                stale = lines
                break
            time.sleep(2)
        if stale is None:
            probe.fail('a failed re-read keeps the rows and says they are the last read',
                       'the rows or the sentence are missing: %r' % (probe.quick('stale-late'),))
        (out / 'stale.txt').write_text('\n'.join(stale))
        probe.log('a failed re-read keeps the rows and says they are the last read',
                  dl.text_of(stale)[:150])

        # ---- 4. a runtime that comes back is listed again, same window ----
        hermes_log = (out / 'hermes-again.log').open('w')
        hermes_proc = subprocess.Popen(
            [args.hermes, 'serve', '--port', str(port), '--isolated', '--skip-build'],
            env=hermes_env, stdout=hermes_log, stderr=hermes_log, start_new_session=True)
        probe.procs.append((hermes_proc, hermes_log))
        probe.wait_hermes(port, 'the hermes comes back for the last claim')
        deadline = time.monotonic() + 40
        back = None
        while time.monotonic() < deadline:
            lines = probe.quick('back')
            column = dl.text_of(lines)
            if ('showing' not in column
                    and dl.line_with_title(lines, fresh_title) is not None
                    and dl.line_with_title(lines, title) is not None):
                back = lines
                break
            time.sleep(2)
        if back is None:
            probe.fail('a runtime that comes back is listed again without a new window',
                       'still stale after 40 s: %r' % (probe.quick('back-late'),))
        probe.log('a runtime that comes back is listed again without a new window',
                  back[dl.line_with_title(back, fresh_title)])

        print('DESKTOP_FRESH=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            dl.stop(proc)
            try:
                log.close()
            except Exception:
                pass
        home = getattr(probe, 'hermes_home', None)
        if home is not None and home.is_dir():
            shutil.rmtree(home, ignore_errors=True)


if __name__ == '__main__':
    main()
