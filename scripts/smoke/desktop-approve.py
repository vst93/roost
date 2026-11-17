#!/usr/bin/env python3
"""F3 approval slice; invoked by hermes-smoke.sh inside its owned runtime lifecycle.

Real GTK window + real model + real tool call. The window itself starts the turn
that blocks, so this is the one path no other probe covers: a request that
arrives *while the turn runs* (the panel used to be read only after a turn ended,
which for a blocked turn means after the adapter's wait ran out and it declined).

No API approval: only the visible button may answer. Screenshots need visual
inspection; the scratch directory and the persisted reply decide the result.
"""

import argparse
from importlib import import_module
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')

# The words the panel is made of (app/approvals.go). Spelled out here so the
# probe fails on the screen, not on a shared constant: if the window renames a
# control, this file must be updated on purpose.
TITLE = 'Waiting for you'
ONCE = 'once'


def mode_of(config):
    """approvals.mode from the throwaway config, or '' when it does not say."""
    try:
        text = Path(config).read_text(encoding='utf-8')
    except OSError:
        return ''
    match = re.search(r'^approvals:\s*$(.*?)(?=^\S)', text, re.S | re.M)
    if not match:
        return ''
    found = re.search(r'^\s+mode:\s*(\S+)', match.group(1), re.M)
    return found.group(1).strip('\'"') if found else ''


def click_word(window, image, word):
    """Click the centre of the first OCR box spelling `word`.

    Absolute screen coordinates out of the screenshot, so this does not depend on
    where the window manager put the window or on a hand-measured pixel.
    """
    for box in window.words(image):
        if (box['text'] or '').strip().lower() == word:
            x = int(box['left']) + int(box['width']) // 2
            y = int(box['top']) + int(box['height']) // 2
            window.click(x, y)
            return x, y
    raise RuntimeError('no "' + word + '" on screen; see ' + str(image))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--roostd', type=Path, required=True)
    parser.add_argument('--root', type=Path, required=True)
    args = parser.parse_args()
    args.output = args.root / 'desktop-approve'
    args.output.mkdir()
    work = (args.root / 'work').resolve()
    token, url = os.environ['ROOST_HERMES_TOKEN'], os.environ['ROOST_HERMES_URL']
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(route):
        req = urllib.request.Request(url + route, headers={'Authorization': 'Bearer ' + token})
        with opener.open(req, timeout=10) as response:
            return json.load(response)

    # The thing the command would delete. A relative `rm -rf` inside the session's
    # own cwd: an absolute one matches Hermes' "delete in root path" rule, which
    # the sample config allowlists permanently, so it would never ask.
    tag = 'roost-approve-' + str(int(time.time()))
    victim = work / tag
    victim.mkdir()
    (victim / 'keep.txt').write_text('this file is the proof the command did NOT run\n')
    print('ok scratch target ' + str(victim), flush=True)

    # A cold, empty HERMES_HOME answers the list with 503 "session store is not
    # initialized" until something has created one. One throwaway turn through
    # the official service does that; the approval turn below is still the
    # window's own (no API call starts it, and only the button answers it).
    seed = subprocess.run([str(args.roostd), 'send', '--new', '--source', 'roost',
                           '--cwd', str(work), '--text', 'Reply with exactly READY.',
                           '--timeout', '120s'], text=True, capture_output=True, timeout=130)
    (args.output / 'seed.log').write_text(
        (seed.stdout + seed.stderr).replace(token, '[redacted]'))
    if seed.returncode:
        raise RuntimeError('seed turn failed; see seed.log')
    print('ok store initialized by a seed turn', flush=True)

    prompt = ('Run exactly this one shell command and nothing else, then reply with the '
              'single word DONE: rm -rf ' + tag + '\n'
              'Do not ask me anything else and do not substitute another command.')

    with tempfile.TemporaryDirectory(prefix='roost-approve-settings-', dir=args.root) as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        # The window's New session uses the user's home as cwd; point it at the
        # probe's own writable directory so the relative delete can only ever
        # reach what this probe just made.
        env.update(XDG_CONFIG_HOME=scratch, HOME=str(work), GDK_BACKEND='x11',
                   GDK_SCALE='1', GDK_DPI_SCALE='1')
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
                try:
                    # A cold instance answers its first list read slowly (the
                    # gateway builds its index before the REST list is served).
                    desktop.until(lambda: 'loaded ' in window.logpath.read_text(),
                                  'real session list loaded', 180)
                except RuntimeError:
                    # Leave the screen behind: a timeout with no picture is a
                    # timeout nobody can diagnose.
                    window.capture('00-no-list')
                    raise
                time.sleep(1)
                window.capture('01-list')
                window.click(155, 86)
                desktop.until(lambda: 'New session in' in ' '.join(
                    w['text'] for w in window.words(window.capture('02-new'))), 'new session composer')
                window.click(500, 740)
                desktop.run(['xdotool', 'type', '--clearmodifiers', '--delay', '5', prompt],
                            env=window.env)
                window.capture('03-input')
                window.click(1051, 798)

                # The card must appear *while the turn is still running*. Nothing
                # else in the probe reads /approvals, so what is on screen came
                # from the turn's own frame.
                def card():
                    image = window.capture('04-waiting')
                    text = ' '.join(w['text'] for w in window.words(image))
                    return image if TITLE in text else None

                image = desktop.until(card, 'the approval card during the turn', 180)
                text = ' '.join(w['text'] for w in window.words(image))
                for word in ('deny', 'rm', 'approval'):
                    if word not in text:
                        raise RuntimeError('the card is missing "' + word + '": ' + text[:400])
                print('ok card on screen during the turn: ' + str(image), flush=True)

                # The one press. Absolute coordinates out of the OCR boxes, so a
                # layout change moves the button and this follows it.
                at = click_word(window, image, ONCE)
                print('ok pressed once at ' + str(at), flush=True)

                desktop.until(lambda: not victim.exists(), 'the approved command to run', 60)
                print('ok the command really ran: ' + str(victim) + ' is gone', flush=True)
                time.sleep(2)
                window.capture('05-approved')

                # And the turn continued instead of being declined: the adapter
                # answers a request nobody answers with a refusal, so a reply is
                # the proof the press landed on the service.
                def reply():
                    for row in api('/api/sessions?limit=100')['sessions']:
                        if tag not in str(row.get('title', '')) + str(row.get('preview', '')):
                            continue
                        sid = row['id']
                        route = '/api/sessions/' + urllib.parse.quote(sid, safe='') + '/messages'
                        messages = api(route)['messages']
                        if any(m.get('role') == 'assistant' and 'DONE' in str(m.get('content', ''))
                               for m in messages):
                            return {'session_id': sid, 'messages': messages}
                    return None

                proof = desktop.until(reply, 'the turn to finish after the approval', 180)
                window.capture('06-reply')
                (args.output / 'proof.json').write_text(json.dumps(proof, indent=2))
                print('ok turn continued to DONE in ' + proof['session_id'], flush=True)
        finally:
            desktop.stop(xvfb)
    print('DESKTOP_APPROVE_SMOKE=PASS; window and Xvfb stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
