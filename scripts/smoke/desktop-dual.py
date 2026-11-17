#!/usr/bin/env python3
"""C4: one window, one hub, both herdr runtimes — and the screen says which.

Milestone C4 (docs/M152-C4.md). The window has no adapter of its own: it shows
what a hub serves, and a hub can serve `herdr` (the TUI's newline-delimited
JSON-RPC socket) and `herdr-core` (the `hc` OpenRPC core) at the same time. The
two are separate programs with separate state, so "which one am I typing into?"
is a question the window has to answer without being asked twice.

This probe starts both runtimes for real, one hub over both, and one window, and
checks the four things C4 promises from the place a person would see them:

  1. the sidebar names each adapter *and* its runtime ("herdr · tui",
     "herdr-core · core") — the names differ by a suffix, the programs not at all;
  2. the header's channel tag names the adapter on screen, so the answer survives
     the narrow layout that collapses the sidebar (D0 rule 8);
  3. a prompt typed into the window reaches a herdr-core terminal, and the
     core's own screen is the second opinion (not the hub's echo);
  4. a prompt typed into the window reaches a herdr TUI pane, with the pane's own
     transcript as the second opinion.

Everything the two runtimes write lives in a temp tree (XDG config/state/runtime
and HERDR_SOCKET_PATH / HC_SOCKET), so the user's own ~/.config/herdr,
~/.config/herdr-core and /run/user/<uid>/herdr-core are never touched. roost
starts neither runtime's programs: `hc run` and `herdr agent start` do, which is
their job, not roost's (D0 rule 7).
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
                          timeout=kwargs.pop('timeout', 60), **kwargs).stdout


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


def plain(text):
    """Text as OCR-comparison fodder: lowercase alphanumerics only."""
    return re.sub(r'[^a-z0-9]', '', text.lower())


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

    def crop(self, image, box, name, level='8%,50%', scale='500%'):
        """A region of a screenshot, enlarged and contrast-stretched.

        The sidebar's headings are 11px in the third text colour and the header
        tag is 11px in the same one: both are below what tesseract's sparse pass
        picks out of a whole-window screenshot, and neither is changed by the
        crop — the pixels are the same pixels.
        """
        out = self.args.output / (name + '.png')
        x, y, w, h = box
        run(['convert', str(image), '-crop', f'{w}x{h}+{x}+{y}', '+repage',
             '-colorspace', 'Gray', '-level', level, '-resize', scale, str(out)], env=self.env)
        return out

    def sidebar(self, name):
        image = self.capture(name)
        return run(['tesseract', str(self.crop(image, (0, 140, 264, 560), name + '-sidebar')),
                    'stdout', '--psm', '6'], env=self.env)

    def header(self, name):
        image = self.capture(name)
        return run(['tesseract', str(self.crop(image, (264, 52, 836, 40), name + '-header')),
                    'stdout', '--psm', '6'], env=self.env)

    def sidebar_rows(self, image, name):
        """The sidebar's words with their coordinates in the screenshot.

        The same crop-and-stretch that makes the 11px headings legible (see
        crop) also moves the boxes: tesseract reports them in the enlarged image,
        so they are scaled back here. Reading the row's position instead of
        hard-coding a y is what keeps the probe honest — the list is grouped by
        status, and a row moves the moment a status changes.
        """
        box = (0, 140, 264, 560)
        scale = 5
        enlarged = self.crop(image, box, name + '-rows', scale=f'{scale * 100}%')
        raw = run(['tesseract', str(enlarged), 'stdout', '--psm', '6', 'tsv'])
        rows = []
        for word in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = plain(word['text'] or '')
            if not text:
                continue
            rows.append((text,
                         box[0] + int(word['left']) // scale,
                         box[1] + int(word['top']) // scale,
                         int(word['width']) // scale,
                         int(word['height']) // scale))
        return rows

    def click_row(self, name, phrase, ymin=0, ymax=900):
        """Click the row whose text is `phrase`, found in the sidebar itself."""
        image = self.capture(name)
        wanted = plain(phrase)
        hits = [r for r in self.sidebar_rows(image, name)
                if r[0] == wanted and ymin <= r[2] <= ymax]
        if not hits:
            return None
        _, left, top, width, height = hits[0]
        x, y = left + width // 2, top + height // 2
        run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)
        return x, y

    def session_selected(self, name):
        """Whether the transcript pane is showing a session, not "Pick a session".

        A row press that misses (an off-by-one in the row's box, a list that
        re-sorted between the screenshot and the click) leaves the empty state on
        screen, and a probe that went on to type would report a send failure that
        is really a missed click.
        """
        image = self.capture(name)
        body = run(['tesseract', str(self.crop(image, (264, 95, 836, 640), name + '-body',
                                              level='0%,100%', scale='150%')),
                    'stdout', '--psm', '11'], env=self.env)
        return plain('pick a session') not in plain(body)

    def composer_box(self, image):
        """The composer's own rectangle, found by its fill colour.

        The composer is the one large raised surface at the bottom of the
        transcript column (theme.Elevated), so it is found by its colour rather
        than by a coordinate: the pane above it changes height with the window,
        and a hard-coded y would type into the transcript the first time it did.
        """
        from PIL import Image  # noqa: PLC0415 - only the probe needs it
        picture = Image.open(image).convert('RGB')
        px = picture.load()
        width, height = picture.size
        rows, lefts, rights = [], [], []
        for y in range(int(height * .6), height):
            # The composer's own run, not the extremes of the row: a stray pixel
            # of the same colour elsewhere would stretch the box across the whole
            # window, and the field's left edge is what the read-back crops from.
            best, start, previous = (0, 0), None, None
            for x in range(width + 1):
                inside = x < width and px[x, y] == (23, 23, 26)
                if inside and start is None:
                    start = x
                elif not inside and start is not None:
                    if x - start > best[0]:
                        best = (x - start, start)
                    start = None
                previous = x
            if best[0] > width * .5:
                rows.append(y)
                lefts.append(best[1])
                rights.append(best[1] + best[0])
        if len(rows) < 20:
            return None
        return (min(lefts), min(rows), max(rights), max(rows))

    def focus_composer(self, name):
        """Put the caret in the composer's text field and return its box."""
        box = self.composer_box(self.capture(name))
        if box is None:
            raise SystemExit('the composer is not on screen; see ' + str(self.args.output / (name + '.png')))
        x0, y0, x1, y1 = box
        run(['xdotool', 'mousemove', str(x0 + 40), str(y0 + 26), 'click', '1'], env=self.env)
        time.sleep(.4)
        return box

    def field_text(self, name, box):
        """What the composer's field currently holds, read out of the pixels."""
        image = self.capture(name)
        x0, y0, x1, y1 = box
        crop = self.crop(image, (x0, y0 + 8, x1 - x0, max(24, y1 - y0 - 40)),
                         name + '-field', level='0%,100%', scale='300%')
        return run(['tesseract', str(crop), 'stdout', '--psm', '6'], env=self.env)

    def type_prompt(self, name, prompt):
        """Put one prompt in the field, replacing whatever was there.

        The field keeps its text until a turn succeeds, so a second prompt has to
        clear the first — otherwise the probe would send both and the assertion
        would be about a string nobody typed on purpose. The text is read back
        before anything is sent: a click that missed the field would otherwise
        look like a channel that cannot send.
        """
        box = self.focus_composer(name)
        run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=self.env)
        time.sleep(.2)
        run(['xdotool', 'key', '--clearmodifiers', 'Delete'], env=self.env)
        time.sleep(.2)
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '20', prompt], env=self.env)
        time.sleep(.8)
        seen = self.field_text(name + '-typed', box)
        if plain(prompt) not in plain(seen):
            raise SystemExit('the prompt did not land in the composer: ' + repr(seen[:200]))

    def controls_text(self, name, box):
        """The composer's control row as words: the chip, "Sending…", Cancel, Send."""
        image = self.capture(name)
        x0, y0, x1, y1 = box
        crop = self.crop(image, (x0, y1 - 46, x1 - x0, 44), name + '-controls',
                         level='0%,100%', scale='250%')
        return run(['tesseract', str(crop), 'stdout', '--psm', '6'], env=self.env)

    def wait_idle(self, name, box, timeout=240):
        """Wait for the window's own "Sending…" to go away.

        The window runs one turn at a time and disables the composer while it
        does, so typing during a turn lands nowhere. "Sending…" is the window's
        statement that a turn is running; the probe waits for it rather than
        sleeping a guess.
        """
        def idle():
            return 'sending' not in plain(self.controls_text(name, box))

        until(idle, 'the window to finish its turn', timeout)

    def submit(self, name, box):
        """Press the composer's Send button.

        The field is multiline, so Return inserts a newline instead of sending;
        the button is the control that sends. It is found as the rightmost run of
        bright pixels on the composer's control row — the chip is on the left and
        the two buttons on the right, so the last cluster is Send. Its label is
        too small for OCR at this size, and a hard-coded coordinate would be a
        guess about a box whose height follows the pane above it.
        """
        from PIL import Image  # noqa: PLC0415 - only the probe needs it
        picture = Image.open(self.capture(name)).convert('L')
        px = picture.load()
        width, _ = picture.size
        x0, y0, x1, y1 = box
        band = range(y1 - 40, y1 - 4)
        columns = sorted({x for y in band for x in range(x0, x1)
                          if px[x, y] > 150
                          and sum(1 for r in band if px[x, r] > 150) < len(band) * .7})
        if not columns:
            raise SystemExit('the composer has no controls; see '
                             + str(self.args.output / (name + '.png')))
        cluster = [columns[-1]]
        for x in reversed(columns[:-1]):
            if cluster[-1] - x > 20:
                break
            cluster.append(x)
        left, right = min(cluster), max(cluster)
        ys = [y for y in band for x in range(left, right + 1) if px[x, y] > 150]
        x, y = (left + right) // 2, (min(ys) + max(ys)) // 2
        run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)
        return x, y

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True, help='the desktop roost binary under test')
    parser.add_argument('--roostd', type=Path, required=True, help='the roostd built from this tree')
    parser.add_argument('--hc', type=Path, required=True, help='the herdr-core binary (hc)')
    parser.add_argument('--herdr', type=Path, required=True, help='the herdr TUI binary')
    parser.add_argument('--output', type=Path, required=True, help='a new directory for screenshots and proof')
    parser.add_argument('--port', type=int, default=7896, help='the hub port to bind on loopback')
    args = parser.parse_args()
    for executable in ['Xvfb', 'xdotool', 'import', 'tesseract']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    args.binary = args.binary.resolve()
    args.roostd = args.roostd.resolve()
    args.hc = args.hc.resolve()
    args.herdr = args.herdr.resolve()
    args.output = args.output.resolve()
    args.output.mkdir(parents=True, exist_ok=False)
    real_home = pwd.getpwuid(os.getuid()).pw_dir
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    token = 'dual-window-token'
    args.token = token  # the Window redacts it from the app log on exit
    failures = []

    def check(name, ok, detail=''):
        print(('PASS ' if ok else 'FAIL ') + name + (('  ' + str(detail)) if detail else ''), flush=True)
        if not ok:
            failures.append(name)

    provider = os.environ.get('ROOST_DUAL_PROVIDER', 'magpie')
    model = os.environ.get('ROOST_DUAL_MODEL', 'group/dsv41')
    # `pi` is what both runtimes start, and it lives outside the base PATH of a
    # stripped environment: the runtime that starts it is given the directory it
    # was found in, not a guess. A missing pi is a skipped model turn, not a
    # silent one.
    pi = shutil.which('pi')
    if pi is None:
        parser.error('pi is not on PATH (both runtimes start a real model turn)')
    pi_dir = str(Path(pi).resolve().parent)

    with tempfile.TemporaryDirectory(prefix='roost-dual-window-') as scratch:
        for d in ('tui', 'core-config', 'core-state', 'core-run', 'work', 'appconfig'):
            os.makedirs(os.path.join(scratch, d), mode=0o700, exist_ok=True)
        work = os.path.join(scratch, 'work')
        tui_env = {
            'PATH': str(args.herdr.parent) + ':' + pi_dir + ':/usr/local/bin:/usr/bin:/bin',
            'HOME': real_home,
            'XDG_CONFIG_HOME': os.path.join(scratch, 'tui'),
            'HERDR_SOCKET_PATH': os.path.join(scratch, 'tui', 'herdr', 'herdr.sock'),
            'TERM': 'xterm-256color',
        }
        core_env = {
            'PATH': str(args.hc.parent) + ':' + pi_dir + ':/usr/local/bin:/usr/bin:/bin',
            'HOME': real_home,
            'XDG_CONFIG_HOME': os.path.join(scratch, 'core-config'),
            'XDG_STATE_HOME': os.path.join(scratch, 'core-state'),
            'XDG_RUNTIME_DIR': os.path.join(scratch, 'core-run'),
            'HC_SOCKET': os.path.join(scratch, 'core-run', 'herdr-core', 'default.sock'),
            'TERM': 'xterm-256color',
        }

        # 1. the TUI runtime, headless, in its own tree
        tui = subprocess.Popen([str(args.herdr), 'server'], env=tui_env, cwd=work,
                               stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                               text=True, start_new_session=True)
        try:
            until(lambda: 'running' in run([str(args.herdr), 'status'], env=tui_env, timeout=20),
                  'the herdr server to start', 40)
            print('ok herdr TUI server running at ' + tui_env['HERDR_SOCKET_PATH'], flush=True)
            created = json.loads(run([str(args.herdr), 'workspace', 'create',
                                      '--cwd', work, '--label', 'dual'], env=tui_env))
            pane = created['result']['root_pane']['pane_id']
            workspace = created['result']['workspace']['workspace_id']
            started = json.loads(run([str(args.herdr), 'agent', 'start', 'dualpi', '--kind', 'pi',
                                      '--pane', pane, '--', '--provider', provider, '--model', model],
                                     env=tui_env, timeout=120))
            if not started['result']['agent']['interactive_ready']:
                raise RuntimeError('the TUI agent is not ready: ' + json.dumps(started)[:200])
            print(f'ok TUI pane {pane} in workspace {workspace} has a real pi', flush=True)

            # 2. the core runtime, in its own tree
            # `hc server start --json` answers with the running core's state; the
            # version is on the envelope, the identity inside `core`.
            started_core = json.loads(run([str(args.hc), 'server', 'start', '--json'], env=core_env))
            core_version = started_core.get('version') or started_core.get('core', {}).get('version', '?')
            core_shell = json.loads(run([str(args.hc), 'run', '--bg', '--name', 'dualsh',
                                         '--label', 'roost-workspace=ws-dual', 'sh'],
                                        env=core_env, cwd=work))
            core_pi = json.loads(run([str(args.hc), 'run', '--bg', '--name', 'corepi',
                                      '--label', 'roost-workspace=ws-dual', 'pi',
                                      '--provider', provider, '--model', model],
                                     env=core_env, cwd=work, timeout=120))
            print(f'ok core {core_version} with terminals '
                  f'{core_shell["address"]} (sh) and {core_pi["address"]} (pi)', flush=True)
            time.sleep(10)  # let pi paint before anything types into it

            # 3. one hub over both runtimes
            hub_env = {k: v for k, v in os.environ.items() if not k.startswith(('ROOST_', 'HC_', 'HERDR_'))}
            hub_env['HC_SOCKET'] = core_env['HC_SOCKET']
            hub_env['HERDR_SOCKET_PATH'] = tui_env['HERDR_SOCKET_PATH']
            hub = subprocess.Popen(
                [str(args.roostd), 'serve', '--agent', 'herdr', '--agent', 'herdr-core',
                 '--herdr-probe-workspace', workspace,
                 '--herdr-core-probe-workspace', 'ws-dual',
                 '--listen', f'127.0.0.1:{args.port}', '--token', token],
                env=hub_env, cwd=work, stdout=(args.output / 'hub.log').open('w'),
                stderr=subprocess.STDOUT, start_new_session=True)
            hub_url = f'http://127.0.0.1:{args.port}'
            try:
                def api(path):
                    request = urllib.request.Request(hub_url + path,
                                                     headers={'Authorization': 'Bearer ' + token})
                    with opener.open(request, timeout=30) as response:
                        return json.load(response)

                def listed():
                    if hub.poll() is not None:
                        raise SystemExit('the hub exited; see ' + str(args.output / 'hub.log'))
                    try:
                        return api('/api/v1/sessions')['sessions']
                    except OSError:
                        return None

                tui_sessions = until(listed, 'the hub to list the TUI pane', 40)
                agents = api('/api/v1/agents')['agents']
                runtimes = {a['name']: a.get('runtime') for a in agents}
                check('the hub puts each adapter\'s runtime on the wire',
                      runtimes == {'herdr': 'tui', 'herdr-core': 'core'}, json.dumps(runtimes))
                check('both runtimes are writable here',
                      all(a.get('send') is True for a in agents), json.dumps(agents))
                core_sessions = api('/api/v1/agents/herdr-core/sessions')['sessions']
                check('one hub serves both runtimes\' sessions',
                      len(tui_sessions) >= 1 and len(core_sessions) >= 2,
                      f'{len(tui_sessions)} tui, {len(core_sessions)} core')
                (args.output / 'hub-proof.json').write_text(json.dumps(
                    {'agents': agents, 'tui': tui_sessions, 'core': core_sessions,
                     'pane': pane, 'workspace': workspace,
                     'core_terminals': [core_shell, core_pi]}, indent=2))

                # 4. the real window
                env = {k: v for k, v in os.environ.items() if not k.startswith(('ROOST_', 'HC_', 'HERDR_'))}
                env.update(ROOST_HUB=hub_url, ROOST_TOKEN=token,
                           XDG_CONFIG_HOME=os.path.join(scratch, 'appconfig'),
                           GDK_BACKEND='x11', GDK_SCALE='1', GDK_DPI_SCALE='1')
                # A display number picked by us, not by Xvfb: `-displayfd` hands
                # back the lowest free number, and a *stale* /tmp/.X11-unix/X<n>
                # socket makes it hand back a display whose GTK client then exits
                # instantly. The number is chosen only where neither the socket
                # nor the lock file exists, which is the pair Xvfb checks.
                display = next(':%d' % n for n in range(90, 200)
                               if not os.path.exists('/tmp/.X11-unix/X%d' % n)
                               and not os.path.exists('/tmp/.X%d-lock' % n))
                env['DISPLAY'] = display
                with (args.output / 'xvfb.log').open('w') as log:
                    xvfb = subprocess.Popen(['Xvfb', display, '-screen', '0', '1280x900x24',
                                             '-nolisten', 'tcp'],
                                            stdout=log, stderr=log, start_new_session=True)
                try:
                    # The socket appearing is not the same fact as the server
                    # accepting connections: a client started in between exits
                    # instantly, and the probe would report "the window exited"
                    # about a display that was half up. xdpyinfo is the question
                    # a client asks, so it is the one asked here.
                    until(lambda: subprocess.run(['xdpyinfo', '-display', display],
                                                 stdout=subprocess.DEVNULL,
                                                 stderr=subprocess.DEVNULL).returncode == 0,
                          'Xvfb to accept connections', 30)
                    with Window(args, env) as window:
                        # (a) both adapters, each with its runtime, in the sidebar.
                        def agents_named():
                            text = window.sidebar('01-agents')
                            return plain('herdr · tui') in plain(text) and plain('herdr-core · core') in plain(text)

                        until(agents_named, 'the sidebar to name both runtimes', 120)
                        print('ok screenshot ' + str(args.output / '01-agents.png'), flush=True)

                        # (b) the header says which one is on screen, and it says
                        # the primary first: the TUI.
                        addr = f'127.0.0.1:{args.port}'
                        until(lambda: plain(f'hub · {addr} · herdr') in plain(window.header('02-tag-tui')),
                              'the header tag to name the adapter on screen', 60)
                        tag = window.header('02-tag-tui')
                        check('the header names the adapter and not the other one',
                              plain(f'hub · {addr} · herdr-core') not in plain(tag),
                              tag.strip())
                        print('ok screenshot ' + str(args.output / '02-tag-tui.png'), flush=True)

                        # (c) switch to the core: the same tag now says so, and the
                        # sidebar lists the core's terminals.
                        point = window.click_row('03-switch', 'core')
                        if point is None:
                            raise SystemExit('could not find the herdr-core agent row')
                        until(lambda: plain(f'hub · {addr} · herdr-core') in plain(window.header('04-tag-core')),
                              'the header tag to follow the switch', 60)
                        print('ok clicked the core agent row at ' + str(point)
                              + '; screenshot ' + str(args.output / '04-tag-core.png'), flush=True)
                        until(lambda: plain('corepi') in plain(window.sidebar('05-core-list')),
                              'the sidebar to list the core\'s terminals', 60)

                        # (d) a prompt typed into the window reaches a core
                        # terminal, and the core's own screen is the witness.
                        # The core's pi terminal, not its shell: a shell never
                        # reports a finished turn, so `terminal.send --wait` on
                        # one can only time out — and a model's answer is the
                        # evidence that matters anyway.
                        window.click_row('06-select', 'corepi')
                        until(lambda: window.session_selected('06b-selected'),
                              'the core terminal to open in the transcript pane', 60)
                        box = window.focus_composer('07-core-typed')
                        window.type_prompt('07-core-typed', 'reply with exactly: DUAL_CORE_OK')
                        window.submit('07-core-submit', box)
                        window.wait_idle('07-core-idle', box)
                        # The turn is synchronous: the window's send does not
                        # return until the core's own wait ends, so the field
                        # still holds the prompt while the shell runs it. The
                        # delivery is therefore checked on the terminal itself,
                        # and the field's contents are the diagnosis if it never
                        # arrives.
                        def ran():
                            return 'DUAL_CORE_OK' in run([str(args.hc), 'read', core_pi['address'],
                                                          '--lines', '40'], env=core_env)

                        try:
                            until(ran, 'the core terminal to answer the prompt the window sent', 300)
                        except RuntimeError:
                            raise SystemExit('the prompt never reached the core terminal; the composer '
                                             'still says ' + repr(window.field_text('07-core-sent', box)[:120]))
                        print('ok the core terminal ran the prompt typed in the window', flush=True)
                        window.capture('08-core-reply')

                        # (e) back to the TUI: the tag flips back, and a prompt
                        # typed into the window reaches the pane itself.
                        window.click_row('09-back', 'tui')
                        until(lambda: plain(f'hub · {addr} · herdr-core') not in plain(window.header('10-tag-tui')),
                              'the header tag to follow the switch back', 60)
                        window.click_row('11-select', 'work')
                        until(lambda: window.session_selected('11b-selected'),
                              'the TUI pane to open in the transcript pane', 60)
                        box = window.focus_composer('12-tui-typed')
                        window.type_prompt('12-tui-typed', 'reply with exactly: DUAL_TUI_OK')
                        window.submit('12-tui-submit', box)
                        # The pane is a full-screen TUI: its *screen* is the last
                        # painted frame, and the answer scrolls out of it. The
                        # pane's own session file is the log, so that is what the
                        # assertion reads — through the hub, the same route the
                        # window uses (pi's jsonl, not the hub's echo).
                        def answered():
                            # Read with a cursor of 0 every time: the transcript
                            # route is incremental, and this poll wants the whole
                            # log each round rather than the tail since the last
                            # one.
                            events = api(f'/api/v1/sessions/{pane}/transcript')['events']
                            return [e for e in events
                                    if e.get('type') == 'assistant_text'
                                    and 'DUAL_TUI_OK' in (e.get('text') or '')]

                        try:
                            until(answered, 'the pane to hold the answer to the prompt the window sent', 240)
                        except RuntimeError:
                            events = api(f'/api/v1/sessions/{pane}/transcript')['events']
                            raise SystemExit('the pane never answered; its transcript is '
                                             + json.dumps(events)[:600])
                        # The prompt really arrived in the pane, not only in the
                        # hub's own transcript: the pane's session file has it as
                        # a user message.
                        events = api(f'/api/v1/sessions/{pane}/transcript')['events']
                        sent = [e for e in events if e.get('type') == 'user_message'
                                and 'DUAL_TUI_OK' in (e.get('text') or '')]
                        check('the pane received the prompt the window typed', len(sent) == 1,
                              f'{len(sent)} user messages')
                        print('ok the TUI pane answered the prompt typed in the window', flush=True)
                        window.capture('13-tui-reply')

                        # The two tags are one address and two different words,
                        # and the window is on the TUI one again: that is the
                        # whole point of C4 — the same hub, both runtimes, and
                        # the screen says which.
                        final = window.header('14-final')
                        core_tag = (args.output / '04-tag-core-header.png')
                        tui_tag = (args.output / '14-final-header.png')
                        check('the two channels are distinguishable in the header',
                              plain(f'hub · {addr} · herdr') in plain(final)
                              and plain('herdr-core') not in plain(final),
                              final.strip())
                        check('the header read differently on each channel',
                              plain('herdr-core') in plain(run(['tesseract', str(core_tag), 'stdout',
                                                                '--psm', '6'], env=env))
                              and plain('herdr-core') not in plain(run(['tesseract', str(tui_tag), 'stdout',
                                                                        '--psm', '6'], env=env)),
                              str(core_tag) + ' / ' + str(tui_tag))
                finally:
                    stop(xvfb)
            finally:
                stop(hub)
                run([str(args.hc), 'server', 'stop', '--json'], env=core_env)
        finally:
            stop(tui)

    print(('DUAL_WINDOW_SMOKE=PASS' if not failures else 'DUAL_WINDOW_SMOKE=FAIL '
           + ', '.join(failures)) + '; both runtimes, the hub, the window and Xvfb stopped', flush=True)
    return 0 if not failures else 1


if __name__ == '__main__':
    try:
        sys.exit(main())
    except Exception as error:  # noqa: BLE001 - a probe reports, it does not raise
        print(f'DUAL_WINDOW_SMOKE=FAIL {error}', file=sys.stderr)
        sys.exit(1)
