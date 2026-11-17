#!/usr/bin/env python3
"""F3 Stop slice; invoked by hermes-smoke.sh inside its owned runtime lifecycle.

Real GTK window + real model/tool process. No API interrupt: only the visible
Stop button may stop the turn. Uses the F1 driver's X11 window helpers; screenshots
need visual inspection, while process and REST assertions decide the probe result.
"""

import argparse
from importlib import import_module
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')


def sleep_processes(work):
    """Read only process metadata; restrict matches to this probe's workspace."""
    found = []
    for entry in Path('/proc').iterdir():
        if not entry.name.isdigit():
            continue
        try:
            if (entry / 'comm').read_text().strip() == 'sleep' and (entry / 'cwd').resolve() == work:
                found.append(int(entry.name))
        except (OSError, RuntimeError):
            pass
    return found


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--roostd', type=Path, required=True)
    parser.add_argument('--root', type=Path, required=True)
    args = parser.parse_args()
    args.output = args.root / 'desktop-stop'
    args.output.mkdir()
    work = (args.root / 'work').resolve()
    token, url = os.environ['ROOST_HERMES_TOKEN'], os.environ['ROOST_HERMES_URL']
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(route):
        req = urllib.request.Request(url + route, headers={'Authorization': 'Bearer ' + token})
        with opener.open(req, timeout=10) as response:
            return json.load(response)

    # Create the owned target through the official service, so the window never
    # sends into an existing user session and the shell cwd is sandbox-writable.
    marker = 'ROOSTSTOP' + str(int(time.time()))
    result = subprocess.run([str(args.roostd), 'send', '--new', '--source', 'roost',
                             '--cwd', str(work), '--text', marker + ' Reply with exactly READY.',
                             '--timeout', '120s'], text=True, capture_output=True, timeout=130)
    (args.output / 'seed.log').write_text((result.stdout + result.stderr).replace(token, '[redacted]'))
    if result.returncode:
        raise RuntimeError('seed turn failed; see seed.log')
    sid = re.search(r'session_id: (\S+)', result.stdout + result.stderr).group(1)
    print('ok real seeded session ' + sid, flush=True)

    with tempfile.TemporaryDirectory(prefix='roost-stop-settings-', dir=args.root) as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=scratch, GDK_BACKEND='x11', GDK_SCALE='1', GDK_DPI_SCALE='1')
        readfd, writefd = os.pipe()
        with (args.output / 'xvfb.log').open('w') as log:
            xvfb = subprocess.Popen(['Xvfb', '-displayfd', str(writefd), '-screen', '0',
                                     '1280x900x24', '-nolisten', 'tcp'], pass_fds=(writefd,),
                                    stdout=log, stderr=log, start_new_session=True)
        os.close(writefd)
        try:
            with os.fdopen(readfd) as pipe:
                env['DISPLAY'] = ':' + pipe.readline().strip()
            with desktop.Window(args, env, token, url, 'desktop') as window:
                desktop.until(lambda: 'loaded 1 sessions' in window.logpath.read_text(),
                              'real session list loaded')
                time.sleep(1)
                window.capture('01-list')
                window.click(140, 240)
                time.sleep(1)
                window.capture('02-transcript')
                prompt = 'Run terminal command sleep 90 in the foreground with timeout 120. After it finishes reply FINISHED.'
                window.click(500, 740)
                desktop.run(['xdotool', 'type', '--clearmodifiers', '--delay', '10', prompt], env=window.env)
                window.capture('03-input')
                window.click(1051, 798)
                pids = desktop.until(lambda: sleep_processes(work), 'real sleep process', 90)
                window.capture('04-working')
                window.capture('05-before-stop')
                started = time.monotonic()
                # Default 1100x800 window, loopback endpoint with four-digit
                # port and one session. The faint native button evades OCR.
                window.click(860, 74)
                desktop.until(lambda: not sleep_processes(work), 'sleep process exit after Stop', 20)

                def interrupted():
                    messages = api('/api/sessions/' + sid + '/messages')['messages']
                    return messages if any('[Command interrupted]' in str(m.get('content', ''))
                                           for m in messages if m.get('role') == 'tool') else None

                messages = desktop.until(interrupted, 'persisted interrupted tool result', 20)
                if any(m.get('role') == 'assistant' and m.get('content', '').strip() == 'FINISHED'
                       for m in messages):
                    raise RuntimeError('turn completed instead of being stopped')
                elapsed = round(time.monotonic() - started, 2)
                proof = {'session_id': sid, 'sleep_pids': pids, 'sleep_exited': True,
                         'seconds_after_click': elapsed, 'messages': messages}
                (args.output / 'proof.json').write_text(json.dumps(proof, indent=2))
                # Tool bodies are collapsed by default. Retain the actual
                # screen for inspection; REST above proves the result text.
                time.sleep(1)
                window.capture('06-stopped')
                print(f'ok Stop: sleep pids={pids} exited in {elapsed}s; persisted [Command interrupted]', flush=True)
        finally:
            desktop.stop(xvfb)
    print('DESKTOP_STOP_SMOKE=PASS; window and Xvfb stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
