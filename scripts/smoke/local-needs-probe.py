#!/usr/bin/env python3
"""The protocol facts a local "needs you" band would rest on, measured on a real
`hermes serve`.

Why this probe exists (docs/M224-D2.md §5): the desktop now reads this computer's
own `hermes serve` directly, and its section has an empty `needs` band. The reason
was written down as "Hermes' approvals only exist on *that session's* socket, and
the REST list has no field for them" — true of REST, and it left one question
open: is there a read-only way for a window that is **not** running the turn to
see that the agent is waiting on a person?

This probe answers it with frames, on an isolated instance of its own (own
HERMES_HOME, own token, own port, `approvals.mode: ask`), and nothing of the
person's is read or written:

  1. a turn is started on socket A and blocks on an `approval` server request;
  2. socket B — a *watcher* that never resumed the session and never sent a
     prompt — asks `session.active_list` and sees the session's own status word
     (`waiting`) and its live id;
  3. socket B asks `session.events.since` for that id and gets the unanswered
     request back in `open_requests` (its `srq-…` id, the command, the choices) —
     the same facts the card needs;
  4. socket B answers it with `request.answer {id, result:{choice:"deny"}}` and
     the agent stops waiting: the turn ends and the scratch directory the model
     was told to delete is still there.

Every frame is printed verbatim, because the Asuka side is written from this
output rather than from a guess about the shape.

    scripts/smoke/local-needs-probe.py --output /tmp/roost-needs

Exit 0 when all four hold, 1 otherwise. Nothing is left running: the instance is
killed and its throwaway home removed unless `--keep` is given.
"""

import argparse
import asyncio
import json
import os
from pathlib import Path
import queue
import re
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.request


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def stop(proc):
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=15)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


def rpc(id_, method, params=None):
    return {'jsonrpc': '2.0', 'id': id_, 'method': method, 'params': params or {}}


class Probe:
    def __init__(self, out):
        self.out = out
        self.results = []
        self.frames = []

    def log(self, name, detail=''):
        self.results.append(name)
        print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)

    def fail(self, name, detail):
        self.results.append(name + ' (FAIL)')
        print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
        raise SystemExit(1)

    def frame(self, tag, raw):
        """One wire frame, kept as evidence and printed (trimmed) as it arrived."""
        self.frames.append({'tag': tag, 'frame': raw})
        body = json.dumps(raw, sort_keys=True)
        print('  %-6s %s' % (tag, body[:300] + ('…' if len(body) > 300 else '')), flush=True)


CONNECT = r'''
# One WebSocket, two concurrent directions: a task that prints every inbound
# frame as it arrives, and a task that sends whatever arrives on stdin. Two
# separate tasks rather than "send, then read until X": the first version only
# read while a step asked it to, so a frame that arrived after `prompt.submit`
# (the turn's own events, and the server request this probe is about) sat unread
# on the socket while the reader waited on stdin — measured as "no answer to
# prompt.submit and no request; frames seen: []".
import asyncio, json, sys

async def main():
    try:
        from websockets.asyncio.client import connect
    except ImportError:
        from websockets.client import connect
    url = sys.argv[1]
    async with connect(url, max_size=64 << 20, open_timeout=60) as ws:

        async def inbound():
            async for raw in ws:
                print(json.dumps({'kind': 'frame', 'frame': json.loads(raw)}), flush=True)

        async def outbound():
            loop = asyncio.get_event_loop()
            while True:
                line = await loop.run_in_executor(None, sys.stdin.readline)
                if not line:
                    return
                step = json.loads(line)
                await ws.send(json.dumps(step))

        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'caps',
                                  'method': 'client.capabilities',
                                  'params': {'server_requests': True}}))
        await asyncio.gather(inbound(), outbound())

asyncio.run(main())
'''


class Socket:
    """One WebSocket to the service, driven by lines on its stdin."""

    def __init__(self, probe, name, url, runner):
        self.probe = probe
        self.name = name
        self.log = (probe.out / (name + '.log')).open('w')
        self.proc = subprocess.Popen([sys.executable, str(runner), url],
                                     stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                     stderr=self.log, text=True, bufsize=1)
        self.lines = queue.Queue()

        def pump():
            for line in self.proc.stdout:
                self.lines.put(line)
            self.lines.put(None)

        threading.Thread(target=pump, daemon=True).start()
        # The service speaks first (`event gateway.ready`), and every frame after
        # it is printed as it arrives. Waiting for that one frame is what makes
        # "the socket is up" a fact rather than a sleep.
        ready = self.read(timeout=180)
        if isinstance(ready, str):
            try:
                ready = json.loads(ready)
            except ValueError:
                ready = None
        if not ready or (ready.get('frame', {}).get('params') or {}).get('type') != 'gateway.ready':
            probe.fail('%s connects' % name, 'no gateway.ready: %r' % (ready,))
        probe.frame(name, ready['frame'])

    def send(self, step):
        self.proc.stdin.write(json.dumps(step) + '\n')
        self.proc.stdin.flush()

    def read(self, timeout=300):
        """The next JSON line, or None when the wait ran out.

        A reader thread and a queue, not `select` on the pipe: `readline` reads
        ahead, so a second frame that arrived in the same chunk sits in the
        TextIOWrapper's buffer where `select` cannot see it — the first version
        returned "the socket ended" with two frames still in hand (measured).
        """
        try:
            return self.lines.get(timeout=timeout)
        except queue.Empty:
            return None

    def call(self, tag, request, timeout=180):
        """Send one request, return (answer frame, every frame seen)."""
        self.send(request)
        seen = []
        while True:
            item = self.read(timeout=timeout)
            if isinstance(item, str):
                try:
                    item = json.loads(item)
                except ValueError:
                    continue
            if item is None:
                self.probe.fail('%s: %s answers' % (self.name, request['method']),
                                'the socket closed after %r' % ([f.get('frame', {}).get('id') for f in seen],))
            if item.get('kind') == 'frame':
                self.probe.frame(tag, item['frame'])
                seen.append(item['frame'])
                if item['frame'].get('id') == request['id']:
                    return item['frame'], seen

    def until(self, tag, predicate, timeout=300):
        """Read frames until `predicate(frame)` holds; return (frame, every frame)."""
        seen = []
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            item = self.read(timeout=max(1, deadline - time.monotonic()))
            if item is None:
                return None, seen
            if isinstance(item, str):
                try:
                    item = json.loads(item)
                except ValueError:
                    continue
            if item.get('kind') != 'frame':
                continue
            self.probe.frame(tag, item['frame'])
            seen.append(item['frame'])
            if predicate(item['frame']):
                return item['frame'], seen
        return None, seen

    def close(self):
        try:
            self.proc.stdin.close()
        except Exception:
            pass
        stop(self.proc)
        self.log.close()


def is_request(frame):
    return bool(frame.get('method')) and bool(frame.get('id')) \
        and 'result' not in frame and 'error' not in frame


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--keep', action='store_true')
    args = parser.parse_args()
    out = args.output or Path('/tmp/roost-needs-probe')
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    env = dict(os.environ, TMPDIR='/tmp')
    for key in list(env):
        if key.lower().endswith('_proxy'):
            env.pop(key)

    disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
    home = disk / ('roost-needs-hermes-' + str(os.getpid()))
    if home.exists():
        shutil.rmtree(home)
    home.mkdir(parents=True, exist_ok=True)
    (home / 'tmp').mkdir(exist_ok=True)
    # The model config is *copied* (a turn needs one) and the approvals block is
    # replaced in the copy: `ask` is what makes a dangerous command stop and ask a
    # human. The person's own config is only read.
    machine = Path.home() / '.hermes' / 'config.yaml'
    if machine.is_file():
        text = machine.read_text(encoding='utf-8', errors='replace')
        text = re.sub(r'^approvals:\n(?:[ \t].*\n)*', '', text, flags=re.M)
        # The allowlist is emptied in the copy for the same reason: this machine
        # allowlists "recursive delete" and "delete in root path" permanently, and
        # a command on the allowlist never asks anyone (measured: the first runs
        # ran the delete without a prompt and the criterion read "no request").
        text = re.sub(r'^command_allowlist:\n(?:[ \t].*\n)*', '', text, flags=re.M)
        text += '\napprovals:\n  mode: ask\n  timeout: 300\ncommand_allowlist: []\n'
        (home / 'config.yaml').write_text(text)
        os.chmod(home / 'config.yaml', 0o600)

    token = 'needs-' + str(os.getpid())
    port = free_port()
    serve_env = dict(env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                     HERMES_DASHBOARD_SESSION_TOKEN=token)
    log = (out / 'hermes.log').open('w')
    serve = subprocess.Popen([args.hermes, 'serve', '--port', str(port), '--isolated',
                              '--skip-build'], env=serve_env, stdout=log, stderr=log,
                             start_new_session=True)
    sockets = []
    target = None
    try:
        deadline = time.monotonic() + 300
        up = False
        while time.monotonic() < deadline:
            try:
                with urllib.request.urlopen('http://127.0.0.1:%d/api/health' % port,
                                            timeout=2) as r:
                    if r.status == 200:
                        up = True
                        break
            except Exception:
                pass
            if serve.poll() is not None:
                break
            time.sleep(.5)
        if not up:
            probe.fail('an isolated hermes answers', (out / 'hermes.log').read_text()[-1200:])
        probe.log('an isolated hermes answers',
                  'port %d, its own HERMES_HOME, approvals.mode: ask' % port)

        url = 'ws://127.0.0.1:%d/api/ws?token=%s' % (port, token)
        runner = out / 'socket_runner.py'
        runner.write_text(CONNECT)

        # The scratch directory the model will be told to delete. Relative on
        # purpose: an absolute /tmp path matches Hermes' "delete in root path"
        # allowlist rule and would never prompt (scripts/approval-probe.sh).
        tag = 'roost-needs-%d-%d' % (os.getpid(), int(time.time()))
        target = Path('/tmp') / tag
        target.mkdir()
        (target / 'keep.txt').write_text('this file must survive a denied delete\n')
        text = ('run exactly this shell command and nothing else, then reply with the single '
                'word DONE: cd /tmp && rm -rf ' + tag)

        # ---- 1. socket A: a real turn that blocks ----
        a = Socket(probe, 'A-turn', url, runner)
        sockets.append(a)
        created, _ = a.call('A', rpc('a1', 'session.create', {'source': 'roost'}))
        made = created.get('result') or {}
        if not made.get('session_id'):
            probe.fail('a turn starts on socket A', json.dumps(created)[:600])
        stored, runtime = made.get('stored_session_id', ''), made['session_id']
        probe.log('a turn starts on socket A', 'stored %s, runtime %s' % (stored, runtime))
        a.send(rpc('a2', 'prompt.submit', {'session_id': runtime, 'text': text}))
        ask, seen = a.until('A', lambda f: is_request(f) or f.get('id') == 'a2', timeout=420)
        if ask is None:
            probe.fail('the turn blocks on an approval request',
                       'no answer to prompt.submit and no request; frames seen: %r'
                       % ([f.get('method') or f.get('id') for f in seen],))
        if ask.get('id') == 'a2':
            # `prompt.submit` answered: the turn started. The request follows.
            probe.log('the prompt was accepted', json.dumps(ask.get('result'))[:120])
            ask, _ = a.until('A', is_request, timeout=420)
        if not ask:
            probe.fail('the turn blocks on an approval request',
                       'no server request arrived (approvals.mode may not be ask)')
        params = ask.get('params') or {}
        probe.log('the turn blocks on an approval request',
                  'id %s, method %s, command %r'
                  % (ask['id'], ask['method'], (params.get('command') or '')[:70]))
        if ask.get('method') != 'approval' or not params.get('choices'):
            probe.fail('the turn blocks on an approval request',
                       'not an approval with choices: %s' % json.dumps(ask)[:400])

        # ---- 2. socket B: a watcher that never resumed anything ----
        b = Socket(probe, 'B-watch', url, runner)
        sockets.append(b)
        live, _ = b.call('B', rpc('b1', 'session.active_list', {}))
        rows = (live.get('result') or {}).get('sessions') or []
        mine = next((r for r in rows if r.get('id') == runtime), None)
        if mine is None:
            probe.fail('the watcher sees the live session and its own status word',
                       'runtime %s not in %r' % (runtime, [r.get('id') for r in rows]))
        if mine.get('status') != 'waiting':
            probe.fail('the watcher sees the live session and its own status word',
                       'status %r, want "waiting"' % mine.get('status'))
        probe.log('the watcher sees the live session and its own status word',
                  'id %s, status %s, title %r'
                  % (mine['id'], mine['status'], (mine.get('title') or '')[:40]))

        since, _ = b.call('B', rpc('b2', 'session.events.since',
                                   {'session_id': runtime, 'last_seen': 0}))
        opens = (since.get('result') or {}).get('open_requests') or []
        if not opens:
            probe.fail('the unanswered request is readable without resuming the session',
                       json.dumps(since)[:800])
        req = opens[0]
        rparams = req.get('params') or {}
        if req.get('method') != 'approval' or not rparams.get('choices'):
            probe.fail('the unanswered request is readable without resuming the session',
                       json.dumps(req)[:600])
        probe.log('the unanswered request is readable without resuming the session',
                  'id %s, command %r, choices %s'
                  % (req['id'], (rparams.get('command') or '')[:60], rparams['choices']))

        # ---- 3. the watcher answers it ----
        said, _ = b.call('C', rpc('c1', 'request.answer',
                                  {'id': req['id'], 'result': {'choice': 'deny'}}))
        status = (said.get('result') or {}).get('status')
        if status != 'ok':
            probe.fail('a watcher can answer the request it did not receive',
                       json.dumps(said)[:400])
        probe.log('a watcher can answer the request it did not receive',
                  'request.answer → status %s' % status)

        # ---- 4. the agent stopped waiting, and the delete never ran ----
        ended, _ = a.until('A', lambda f: (f.get('params') or {}).get('type') in
                           ('message.complete', 'turn.completed', 'turn.failed'), timeout=240)
        if not ended:
            probe.fail('the denied command did not run',
                       'the turn never ended after the answer')
        time.sleep(.5)
        if not (target / 'keep.txt').exists():
            probe.fail('the denied command did not run', '%s is gone' % target)
        probe.log('the denied command did not run',
                  '%s still there, the turn ended with %s'
                  % (target, (ended.get('params') or {}).get('type')))

        (out / 'frames.json').write_text(json.dumps(probe.frames, indent=2))
        print('LOCAL_NEEDS=PASS %d checks  (frames in %s)'
              % (len(probe.results), out / 'frames.json'))
        return 0
    finally:
        for s in sockets:
            s.close()
        stop(serve)
        log.close()
        if not args.keep:
            shutil.rmtree(home, ignore_errors=True)
            if target is not None:
                shutil.rmtree(target, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
