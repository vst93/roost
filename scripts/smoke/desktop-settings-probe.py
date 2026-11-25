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
        p.port, p.token = service.port, 'isolated-v32-token'
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc['hermes'] = {'url': '', 'token': ''}
        cfg.write_text(json.dumps(doc))
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display())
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
        # GTK custom buttons activate with Space; Return is tested below as a
        # blocked key while waiting, not assumed to be the activation binding.
        rounds = [('initial', outcome, 'mouse'), ('mouse-retry', '200', 'mouse'),
                  ('keyboard-initial', outcome, 'space'), ('keyboard-retry', '200', 'space')]
        for index, (name, response, activation) in enumerate(rounds):
            stage = dict(name=name, response=int(response), activation=activation)
            result['rounds'].append(stage)
            service.outcome = response
            service.session_count = (7, 11, 13, 17)[index]
            stage['expected_visible_count'] = service.session_count if response == '200' else None
            service.release.clear()
            service.entered.clear()
            completed = service.count()
            stage['focus_frame'] = str(screen(p, wid, name+'-focus'))
            if activation == 'mouse':
                fields.click(p, test)
            else:
                ink.run(['xdotool', 'key', '--clearmodifiers', activation], env=p.env)
            assert service.entered.wait(3), ('Test did not activate', name)
            pending = screen(p, wid, name+'-pending')
            stage['pending_frame'] = review_frame(pending)
            stage['button_changed_pixels'] = changed(ready, pending, label)
            if args.phase == 'after':
                assert stage['button_changed_pixels'] > 0, stage
            else:
                assert stage['button_changed_pixels'] == 0, stage
            ink.run(['xdotool', 'mousemove', str(round(test[0])), str(round(test[1])),
                     'click', '--repeat', '3', '--delay', '100', '1'], env=p.env)
            time.sleep(.2)
            stage['after_mouse'] = service.count()-completed
            ink.run(['xdotool', 'key', '--clearmodifiers', 'space', 'Return', 'space'], env=p.env)
            time.sleep(.2)
            stage['after_keyboard'] = service.count()-completed
            if args.phase == 'after':
                assert stage['after_mouse'] == stage['after_keyboard'] == 1, stage
            else:
                assert stage['after_mouse'] > 1, stage
                assert stage['after_keyboard'] > stage['after_mouse'], stage
            service.release.set()
            time.sleep(.5)
            done = screen(p, wid, name+'-done')
            stage['done_frame'] = review_frame(done)
            entries = [r for r in service.requests if r['explicit'] and
                       r['path'] == failure_path][completed:]
            assert entries and all(r.get('status') == int(response) for r in entries), entries
            stage['response_statuses'] = [r['status'] for r in entries]
            stage['restored_pixels'] = changed(ready, done, label)
            assert stage['restored_pixels'] == 0, stage
            # Copy is tested after the first failure. The next mouse retry
            # restores focus to Test before keyboard-only activation is tried.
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
        print(json.dumps(result, ensure_ascii=False), flush=True)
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
