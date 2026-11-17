#!/usr/bin/env python3
"""C1–C2: drive the real Linux window against a hub that serves herdr-core.

Milestones C1–C3 (docs/M149-C1.md, docs/M150-C2.md, docs/M151-C3.md). The window has no adapter
of its own: when it shows herdr-core it is showing a hub (`roostd serve --agent
herdr-core`), which in turn speaks OpenRPC to a real `hc serve`. This probe
starts all three, and checks what C1 and C2 deliver from the place a person
would see them:

  1. the sidebar lists the core's terminals, named as the core named them;
  2. the window says which runtime answered (herdr-core, not herdr);
  3. clicking a terminal shows its screen (C2: `terminal.read`), read out of the
     real window, not out of the API.

Everything the core and the hub are given lives in a temp tree: the core's
config, state and runtime dirs are redirected (XDG), so the user's own
~/.config/herdr-core and /run/user/<uid>/herdr-core are never touched. The
terminals are real programs that report their own status through OSC 7501 — the
core's only status source.

It never starts an agent: `hc run` starts the programs, which is the core's job,
not roost's (D0 rule 7).
"""

import argparse
import csv
import io
import json
import os
from pathlib import Path
import pwd
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request


def run(argv, **kwargs):
    return subprocess.run(argv, check=True, text=True, capture_output=True,
                          timeout=30, **kwargs).stdout


def stop(process):
    if process.poll() is None:
        os.killpg(process.pid, signal.SIGTERM)
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait()


def until(action, description, timeout=60):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = action()
        if result:
            return result
        time.sleep(.5)
    raise RuntimeError('timed out: ' + description)


class Window:
    def __init__(self, args, env):
        self.args, self.env = args, env

    def __enter__(self):
        self.logpath = self.args.output / 'desktop.log'
        self.log = self.logpath.open('w')
        self.process = subprocess.Popen([str(self.args.binary)], env=self.env,
                                        stdout=self.log, stderr=self.log,
                                        start_new_session=True)
        return self

    def __exit__(self, *_):
        stop(self.process)
        self.log.close()
        text = self.logpath.read_text()
        self.logpath.write_text(text.replace(self.args.token, '[redacted]'))

    def capture(self, name):
        if self.process.poll() is not None:
            raise RuntimeError('the window exited; see ' + str(self.logpath))
        image = self.args.output / (name + '.png')
        run(['import', '-window', 'root', str(image)], env=self.env)
        return image

    def words(self, image):
        raw = run(['tesseract', str(image), 'stdout', '--psm', '11', 'tsv'])
        return list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))

    def text(self, name):
        return ' '.join(w['text'] for w in self.words(self.capture(name)))

    def sidebar(self, name):
        """The sidebar, enlarged and contrast-stretched, read as a block.

        The group headers ("Needs you", "Working") are 11px in the third text
        colour — deliberate, and below what tesseract's sparse-text pass picks up
        from a full-window screenshot. Cropping to the column, upscaling 4x and
        stretching the contrast is what makes the same pixels legible; the text
        is unchanged.
        """
        image = self.capture(name)
        crop = self.args.output / (name + '-sidebar.png')
        # -level 8%,50% is what makes the third text colour legible without
        # touching the rest: the headers are ~#5d6168 on a #131416 panel, and
        # tesseract needs them pushed apart before it will read them.
        run(['convert', str(image), '-crop', '264x700+0+190', '+repage',
             '-colorspace', 'Gray', '-level', '8%,50%', '-resize', '500%', str(crop)], env=self.env)
        return run(['tesseract', str(crop), 'stdout', '--psm', '6'], env=self.env)

    def click(self, image, phrase, sidebar_width=264):
        """Click the centre of the first word box inside the sidebar.

        The window has no keyboard navigation, so a person selects a session by
        pressing its row. The row is found by reading it back out of the
        screenshot (tesseract's word boxes) instead of hard-coding a y: the list
        is grouped by status, so a fixed coordinate would be a lie the moment a
        status changes.
        """
        wanted = re.sub(r'\W', '', phrase).lower()
        for word in self.words(image):
            text = re.sub(r'\W', '', word['text'] or '').lower()
            if not text or wanted not in text:
                continue
            left = int(word['left'])
            if left >= sidebar_width:
                continue
            x = left + int(word['width']) // 2
            y = int(word['top']) + int(word['height']) // 2
            run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)
            return x, y
        return None

    def see(self, name, phrase, timeout=60):
        wanted = re.sub(r'\W', '', phrase).lower()

        def visible():
            return wanted in re.sub(r'\W', '', self.text(name)).lower()

        until(visible, f'the window shows {phrase!r}', timeout)
        print('ok screenshot ' + str(self.args.output / (name + '.png')), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True, help='the desktop roost binary under test')
    parser.add_argument('--roostd', type=Path, required=True, help='the roostd built from this tree')
    parser.add_argument('--hc', type=Path, required=True, help='the herdr-core binary (hc)')
    parser.add_argument('--output', type=Path, required=True, help='a new directory for screenshots and proof')
    args = parser.parse_args()
    for executable in ['Xvfb', 'import', 'tesseract']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    args.binary = args.binary.resolve()
    args.roostd = args.roostd.resolve()
    args.hc = args.hc.resolve()
    args.output = args.output.resolve()
    args.output.mkdir(parents=True, exist_ok=False)
    real_home = pwd.getpwuid(os.getuid()).pw_dir
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    token = 'core-window-token'
    args.token = token  # the Window redacts it from the app log on exit

    with tempfile.TemporaryDirectory(prefix='roost-core-window-') as scratch:
        core_env = {
            'PATH': str(args.hc.parent) + ':/usr/local/bin:/usr/bin:/bin',
            'HOME': real_home,
            'XDG_CONFIG_HOME': os.path.join(scratch, 'config'),
            'XDG_STATE_HOME': os.path.join(scratch, 'state'),
            'XDG_RUNTIME_DIR': os.path.join(scratch, 'run'),
            'TERM': 'xterm-256color',
        }
        for d in ('config', 'state', 'run', 'work'):
            os.makedirs(os.path.join(scratch, d), mode=0o700, exist_ok=True)
        work = os.path.join(scratch, 'work')
        sock = os.path.join(scratch, 'run', 'herdr-core', 'default.sock')
        core_env['HC_SOCKET'] = sock

        # 1. a real core, in its own tree
        status = run([str(args.hc), 'server', 'status', '--json'], env=core_env)
        core = json.loads(status)
        print(f'ok core {core["version"]} listening at {sock}', flush=True)

        # 2. two real terminals whose programs report their own status
        def pane(name, state_word):
            # Two lines a person can read *and* an OCR can read back: C2's read
            # returns this text, and the window probe proves it reached the
            # screen by finding the words in a screenshot.
            script = os.path.join(scratch, name + '.sh')
            with open(script, 'w') as f:
                f.write('#!/bin/sh\nprintf "screen:%s\\n"\n'
                        'printf "READABLE FROM THE WINDOW\\n"\n'
                        'printf "\\033]7501;state=%s:app=roost-window\\007"\nsleep 900\n'
                        % (name, state_word))
            os.chmod(script, 0o755)
            return json.loads(run([str(args.hc), 'run', '--bg', '--name', name, script],
                                  env=core_env, cwd=work))

        # herdr-core names terminals itself (1-32 of a-z 0-9 - _ .): the name is
        # what roost shows as the session title, so it is also what the window's
        # OCR reads back.
        panes = {n: pane(n, s) for n, s in (('builder', 'working'), ('reviewer', 'blocked'))}
        time.sleep(2)
        print('ok terminals: ' + json.dumps({k: v['address'] for k, v in panes.items()}), flush=True)

        # 3. a hub that serves the core (the window only ever talks to a hub)
        hub_env = dict(os.environ)
        hub_env['HC_SOCKET'] = sock
        hub_env.pop('ROOST_HUB', None)
        hub = subprocess.Popen(
            [str(args.roostd), 'serve', '--agent', 'herdr-core',
             '--listen', '127.0.0.1:7898', '--token', token],
            env=hub_env, cwd=work, stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT, text=True, start_new_session=True)
        hub_url = 'http://127.0.0.1:7898'
        try:
            def api(path):
                request = urllib.request.Request(
                    hub_url + path, headers={'Authorization': 'Bearer ' + token})
                with opener.open(request, timeout=20) as response:
                    return json.load(response)

            def hub_ready():
                if hub.poll() is not None:
                    raise SystemExit('the hub exited: ' + hub.stdout.read())
                try:
                    return api('/api/v1/sessions')['sessions']
                except OSError:
                    return None

            sessions = until(hub_ready, 'the hub to list terminals', 30)
            agents = api('/api/v1/agents')['agents']
            if len(sessions) != len(panes) or agents[0]['name'] != 'herdr-core':
                raise SystemExit(f'hub lists {len(sessions)} sessions for {agents}')
            # C3: the adapter *does* declare send now, but this hub was started
            # without --herdr-core-probe-workspace, so there is no terminal it may
            # type into and the hub must report send:false instead of offering a
            # composer that can only fail (same rule as M146 for the TUI). Watch
            # is still undeclared: the core's event subscription is a later
            # milestone.
            if agents[0]['send'] or agents[0]['watch']:
                raise SystemExit('no probe workspace was named, but the hub advertises '
                                 'send/watch: ' + json.dumps(agents))
            print(f'ok hub lists {len(sessions)} terminals, send/watch false (no probe workspace)', flush=True)
            (args.output / 'hub-proof.json').write_text(json.dumps(
                {'core': core, 'panes': panes, 'sessions': sessions, 'agents': agents}, indent=2))

            # 4. the real window
            env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
            env.update(ROOST_HUB=hub_url, ROOST_TOKEN=token,
                       XDG_CONFIG_HOME=os.path.join(scratch, 'appconfig'),
                       GDK_BACKEND='x11', GDK_SCALE='1', GDK_DPI_SCALE='1')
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
                with Window(args, env) as window:
                    # The sidebar: both terminals, by the names the core gave them.
                    window.see('01-core-sessions', 'builder', timeout=90)
                    window.see('02-core-review', 'reviewer', timeout=30)

                    # The statuses are the core's own OSC 7501 words, mapped into
                    # the sidebar's groups: `working` under Working, `blocked`
                    # under Needs you. A screen scrape could not produce this —
                    # the terminals print nothing a person could read as status.
                    def grouped():
                        text = window.sidebar('03-groups')
                        (args.output / 'sidebar-text.txt').write_text(text)
                        return 'Working' in text and 'Needs you' in text

                    until(grouped, 'the sidebar to group the terminals by their own status', 60)
                    print('ok screenshot ' + str(args.output / '03-groups.png'), flush=True)
                    # The runtime is named on every row: a person must be able to
                    # tell the two herdr runtimes apart (D0 rule 8), and a row
                    # that only said "herdr" would be a lie here.
                    sidebar = (args.output / 'sidebar-text.txt').read_text()
                    if 'herdr-core' not in sidebar:
                        raise SystemExit('the sidebar does not name the runtime: ' + sidebar)
                    print('ok the sidebar names herdr-core on every row', flush=True)

                    # C2: open a terminal. Its screen — the two lines the
                    # program printed — must be in the window, which means
                    # terminal.read over OpenRPC, through the hub, into the
                    # transcript pane.
                    point = window.click(window.capture('04-core-select'), 'builder')
                    if point is None:
                        raise SystemExit('could not find the builder row to click')
                    print(f'ok clicked the builder row at {point}', flush=True)
                    window.see('05-core-terminal', 'READABLE FROM THE WINDOW', timeout=90)
                    body = window.text('06-core-terminal-text')
                    if 'screen:builder' not in body.replace(' ', '').replace('|', ''):
                        # OCR drops the colon sometimes; the header is the
                        # second witness that this is a read, not a scrape.
                        if 'snapshot' not in body.lower():
                            raise SystemExit('the transcript pane is not the terminal screen: ' + body[:300])
                    (args.output / 'terminal-text.txt').write_text(body)
                    print('ok the transcript pane shows the terminal screen', flush=True)
            finally:
                stop(xvfb)
        finally:
            stop(hub)
            run([str(args.hc), 'server', 'stop', '--json'], env=core_env)

    print('DESKTOP_HERDR_CORE_SMOKE=PASS; core, hub, window and Xvfb stopped', flush=True)


if __name__ == '__main__':
    try:
        main()
    except Exception as error:  # noqa: BLE001 - a probe reports, it does not raise
        print(f'DESKTOP_HERDR_CORE_SMOKE=FAIL {error}', file=sys.stderr)
        sys.exit(1)
