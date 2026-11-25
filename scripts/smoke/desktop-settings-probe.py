#!/usr/bin/env python3
"""Hub Test lifecycle in real GTK windows; isolated config and loopback only.

The fixture gates only requests made after Settings opens, separating startup
reads from explicit tests. Both request and response ledgers survive failures.
"""
import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib import import_module
import json
from pathlib import Path
import threading
import time

from PIL import Image, ImageChops

local = import_module('desktop-local-newchat-pending')
ink, column, fields = local.ink, local.column, local.fields
screen, ocr, point = local.screen, local.ocr, local.point


class Fixture:
    def __init__(self, outcome, failure_path='/api/v1/sessions'):
        self.outcome = outcome
        self.failure_path = failure_path
        self.session_count = 7
        self.armed = False
        self.requests = []
        self.entered, self.release = threading.Event(), threading.Event()
        fixture = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                path = self.path.split('?')[0]
                entry = dict(path=path, explicit=fixture.armed,
                             endpoint=self.headers.get('Host'), started=time.monotonic())
                fixture.requests.append(entry)
                status, body = 200, {}
                if path == '/healthz':
                    body = {'ok': True}
                elif path == '/api/v1/agents':
                    body = {'agents': []}
                elif path == '/api/v1/sessions':
                    body = {'sessions': [], 'count': fixture.session_count}
                else:
                    status = 404
                if entry['explicit'] and path == fixture.failure_path:
                    fixture.entered.set()
                    if not fixture.release.wait(30):
                        status = 504
                    else:
                        status = int(fixture.outcome)
                if status != 200:
                    body = {'error': {'code': 'unavailable',
                                      'command': 'roostd serve --agent hermes'}}
                entry.update(status=status, response_count=body.get('count'),
                             finished=time.monotonic())
                data = json.dumps(body).encode()
                self.send_response(status)
                self.send_header('Content-Type', 'application/json')
                self.send_header('Content-Length', str(len(data)))
                self.end_headers()
                try:
                    self.wfile.write(data)
                except (BrokenPipeError, ConnectionResetError):
                    entry['disconnected'] = True

        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.port = self.server.server_port
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def count(self):
        return sum(r['explicit'] and r['path'] == self.failure_path for r in self.requests)

    def stop(self):
        self.release.set()
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=3)


def wait_count(service, count):
    for _ in range(40):
        if service.count() >= count:
            return
        time.sleep(.05)
    raise AssertionError(('request missing', count, service.requests))


def changed(before, after, rect):
    delta = ImageChops.difference(Image.open(before).convert('RGB').crop(rect),
                                 Image.open(after).convert('RGB').crop(rect))
    return sum(p != (0, 0, 0) for p in delta.getdata())


def review_frame(shot):
    """Save actual UI pixels for visual review, never infer text from a response.

    Long status sentences deliberately have no OCR assertion. The matrix only
    certifies request/response, input and pixel checks; a separate review record
    must identify the visible status, count and presence/absence of the fix.
    """
    path = shot.with_name(shot.stem + '-hub.png')
    Image.open(shot).crop((260, 485, 1020, 640)).save(path)
    return str(path)


def native_frame(p, name):
    """Read GTK's actual focus widget and UI text, without synthesizing input."""
    shot = p.out / (p.label+'-'+name+'-native.png')
    dump = Path(str(shot)+'.txt')
    commands = Path(p.env['ASUKA_COMMANDS'])/'asuka-commands.txt'
    temporary = commands.with_suffix('.tmp')
    temporary.write_text('snap '+str(shot)+'\n')
    temporary.replace(commands)
    deadline = time.monotonic()+5
    while not dump.exists() and time.monotonic() < deadline:
        time.sleep(.05)
    assert dump.is_file(), ('native snapshot missing', dump)
    tree = dump.read_text()
    lines = tree.splitlines()
    labels = [i for i, line in enumerate(lines) if 'Text ' in line and
              line.endswith('"Test connection"') and 'unmapped' not in line]
    assert len(labels) == 1, labels
    buttons = [line.strip() for line in lines[:labels[0]] if 'a11y(role=button)' in line]
    assert buttons, 'native Test button missing'
    focused = [line.strip() for line in tree.splitlines() if ' focused' in line]
    return dict(tree=str(dump), button=buttons[-1], focused=focused), tree


def capture(args, theme, outcome, failure_path='/api/v1/sessions'):
    suffix = '-health' if failure_path == '/healthz' else ''
    p = ink.Probe(args.output, f'{args.phase}-{theme}-{outcome}{suffix}', args.binary)
    service = Fixture(outcome, failure_path)
    result = dict(phase=args.phase, theme=theme, outcome=outcome,
                  failure_path=failure_path, passed=False, visual_review='required', rounds=[])
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'):
                p.env.pop(key)
        p.port, p.token = service.port, 'isolated-v33-token'
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc['hermes'] = {'url': '', 'token': ''}
        cfg.write_text(json.dumps(doc))
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display())
        commands = args.output/(p.label+'-commands')
        commands.mkdir()
        p.env.update(ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24', '-nolisten', 'tcp'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(args.binary)], 'window')
        wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        boot = screen(p, wid, 'boot')
        words, _ = ocr(boot)
        fields.click(p, point(words, 'settings'))
        time.sleep(.5)
        ready = screen(p, wid, 'ready')
        words, text = ocr(ready, (245, 50, 1040, 500))
        assert 'address' in text, ('settings absent', text)
        # Measured on the retained 1280x900 native screenshot. The gate
        # proves activation; do not repeatedly tune OCR to locate this button.
        test = (359, 505)
        # Read only the hub row: the Hermes group has its own Test below it.
        label = (314, 498, 407, 513)
        row = (430, 495, 1005, 541)
        result['positions'] = dict(test=test, label=label, status=row)
        service.armed = True
        # Each case exercises both recovery methods after its original result.
        # The second and fourth rounds must display success, clearing any fix.
        # Use Space for the keyboard path; Return is also tested below while
        # waiting. A visible outline alone does not prove native key focus.
        rounds = [('initial', outcome, 'mouse'), ('mouse-retry', '200', 'mouse'),
                  ('keyboard-initial', outcome, 'space'), ('keyboard-retry', '200', 'space')]
        if args.phase == 'before':
            rounds = rounds[:1]
        for index, (name, response, activation) in enumerate(rounds):
            stage = dict(name=name, response=int(response), activation=activation)
            result['rounds'].append(stage)
            service.outcome = response
            service.session_count = (7, 11, 13, 17)[index]
            stage['expected_visible_count'] = service.session_count if response == '200' else None
            service.release.clear()
            service.entered.clear()
            completed = service.count()
            if activation == 'mouse':
                fields.click(p, test)
            else:
                # Navigate from a known field, then prove the real GTK focus.
                # A pointer click in the token field makes the next Tab stable
                # even when a failure inserted Copy below Test.
                fields.click(p, (550, 439))
                stage['field_focus'], _ = native_frame(p, name+'-field')
                assert any('TextField' in s for s in stage['field_focus']['focused']), stage
                stage['tab_focus'] = []
                for step in range(3):
                    ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab'], env=p.env)
                    focus, _ = native_frame(p, name+'-tab-'+str(step+1))
                    stage['tab_focus'].append(focus)
                    if ' focused-visible' in focus['button']:
                        break
                stage['activation_focus'] = focus
                assert ' focused-visible' in stage['activation_focus']['button'], stage
                stage['focus_frame'] = str(screen(p, wid, name+'-focus'))
                ink.run(['xdotool', 'key', '--clearmodifiers', activation], env=p.env)
            assert service.entered.wait(3), ('Test did not activate', name)
            pending = screen(p, wid, name+'-pending')
            stage['pending_frame'] = review_frame(pending)
            stage['pending_focus'], pending_tree = native_frame(p, name+'-pending')
            assert (' focused' in stage['pending_focus']['button']) == (args.phase == 'after'), stage
            assert 'roostd serve --agent hermes' not in pending_tree, pending_tree
            stage['button_changed_pixels'] = changed(ready, pending, label)
            assert stage['button_changed_pixels'] > 0, stage
            ink.run(['xdotool', 'mousemove', str(round(test[0])), str(round(test[1])),
                     'click', '--repeat', '3', '--delay', '100', '1'], env=p.env)
            time.sleep(.2)
            stage['after_mouse'] = service.count()-completed
            ink.run(['xdotool', 'key', '--clearmodifiers', 'space', 'Return', 'space'], env=p.env)
            time.sleep(.2)
            stage['after_keyboard'] = service.count()-completed
            assert stage['after_mouse'] == stage['after_keyboard'] == 1, stage
            service.release.set()
            time.sleep(.5)
            done = screen(p, wid, name+'-done')
            stage['done_frame'] = review_frame(done)
            stage['done_focus'], done_tree = native_frame(p, name+'-done')
            assert (' focused' in stage['done_focus']['button']) == (args.phase == 'after'), stage
            if response == '200':
                expected = 'answered · '+str(service.session_count)+' sessions'
                assert expected in done_tree, expected
                assert 'roostd serve --agent hermes' not in done_tree
            else:
                expected = str(response)
                assert any('Text ' in line and expected in line for line in done_tree.splitlines())
                assert 'roostd serve --agent hermes' in done_tree
            stage['native_status'] = expected
            entries = [r for r in service.requests if r['explicit'] and
                       r['path'] == failure_path][completed:]
            assert entries and all(r.get('status') == int(response) for r in entries), entries
            stage['response_statuses'] = [r['status'] for r in entries]
            stage['restored_pixels'] = changed(ready, done, label)
            assert stage['restored_pixels'] == 0, stage
            # The isolated X server owns the clipboard used by the real Copy.
            if name == 'initial' and response != '200':
                fields.click(p, (962, 574))
                time.sleep(.15)
                copied = ink.run(['xclip', '-selection', 'clipboard', '-o'],
                                 env=p.env, timeout=3).stdout
                stage['clipboard'] = copied
                assert copied == 'roostd serve --agent hermes', copied
                screen(p, wid, name+'-copied')
            stage['total_requests'] = service.count()
        result['total_requests'] = service.count()
        endpoints = {r['endpoint'] for r in service.requests if r['explicit']}
        assert endpoints == {f'127.0.0.1:{service.port}'}, endpoints
        result['endpoints'] = sorted(endpoints)
        result['expected_total_requests'] = 4 if args.phase == 'after' else result['total_requests']
        assert result['total_requests'] == result['expected_total_requests'], result
        if args.phase == 'after':
            expected_paths = []
            for _, response, _ in rounds:
                expected_paths.append('/healthz')
                if failure_path != '/healthz' or response == '200':
                    expected_paths.append('/api/v1/sessions')
            paths = [r['path'] for r in service.requests if r['explicit']]
            assert paths == expected_paths, paths
            result['request_paths'] = paths
        result['passed'] = True
        print(f"CASE={p.label} PASS rounds={len(rounds)} requests={result['total_requests']}", flush=True)
        return result
    finally:
        service.release.set()
        p.stop()
        service.stop()
        (args.output/(p.label+'-requests.json')).write_text(json.dumps(service.requests, indent=2)+'\n')
        (args.output/(p.label+'-measure.json')).write_text(json.dumps(result, indent=2)+'\n')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--phase', required=True, choices=['before', 'after', 'both'])
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--before', type=Path)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    if args.phase != 'both':
        assert args.binary.is_file(), args.binary
    else:
        assert args.before and args.before.is_file(), args.before
    args.output.mkdir(parents=True, exist_ok=False)
    rows = []
    phases = ('before', 'after') if args.phase == 'both' else (args.phase,)
    after_binary = args.binary
    try:
        for phase in phases:
            args.phase = phase
            args.binary = args.before.resolve() if phase == 'before' and args.before else after_binary
            if phase == 'after' and len(phases) == 2:
                manifest = after_binary.parents[2]/'build.json'
                deadline = time.monotonic()+660
                while time.monotonic() < deadline:
                    if manifest.is_file() and json.loads(manifest.read_text()).get('status') == 'passed':
                        break
                    time.sleep(.5)
                else:
                    raise AssertionError('after build did not pass within 660 seconds')
            for theme in ('black', 'white'):
                for outcome in (('200',) if phase == 'before' else ('200', '503')):
                    rows.append(capture(args, theme, outcome))
            if phase == 'after':
                rows.append(capture(args, 'black', '503', '/healthz'))
                rows.append(capture(args, 'white', '502'))
            print(f'DESKTOP_SETTINGS_PROBE_{phase.upper()}_AUTOMATION=PASS', flush=True)
            print('VISUAL_REVIEW=REQUIRED (status/count/fix in *-hub.png)', flush=True)
    finally:
        (args.output/'summary.json').write_text(json.dumps(rows, indent=2)+'\n')


if __name__ == '__main__':
    main()
