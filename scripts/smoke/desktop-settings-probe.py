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
    def __init__(self, outcome):
        self.outcome = outcome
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
                             started=time.monotonic())
                fixture.requests.append(entry)
                status, body = 200, {}
                if path == '/healthz':
                    body = {'ok': True}
                elif path == '/api/v1/agents':
                    body = {'agents': []}
                elif path == '/api/v1/sessions':
                    if entry['explicit']:
                        fixture.entered.set()
                        if not fixture.release.wait(15):
                            status = 504
                        elif fixture.outcome == '503':
                            status = 503
                    body = {'sessions': [], 'count': 7} if status == 200 else {
                        'error': {'code': 'unavailable', 'command': 'roostd serve --agent hermes'}}
                else:
                    status = 404
                entry.update(status=status, finished=time.monotonic())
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
        return sum(r['explicit'] and r['path'] == '/api/v1/sessions' for r in self.requests)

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


def status_text(shot, rect):
    # The native pane has a vertical glass gradient. Subtract the blank right
    # edge of each scanline; this isolates glyphs in either theme without
    # changing expected words or treating a low-contrast frame as a pass.
    source = Image.open(shot).convert('RGB')
    left, top, right, bottom = rect
    mask = Image.new('L', (right-left, bottom-top), 255)
    for y in range(top, bottom):
        background = source.getpixel((right-2, y))
        for x in range(left, right):
            px = source.getpixel((x, y))
            if max(abs(a-b) for a, b in zip(px, background)) > 30:
                mask.putpixel((x-left, y-top), 0)
    path = shot.with_name(shot.stem + f'-text-{top}.png')
    mask.resize((mask.width*3, mask.height*3)).save(path)
    text = ink.run(['tesseract', str(path), 'stdout', '--psm', '6']).stdout.lower()
    text = ' '.join(text.split())
    path.with_suffix('.txt').write_text(text+'\n')
    return text


def capture(args, theme, outcome):
    p = ink.Probe(args.output, f'{args.phase}-{theme}-{outcome}', args.binary)
    service = Fixture(outcome)
    result = dict(phase=args.phase, theme=theme, outcome=outcome, passed=False)
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'):
                p.env.pop(key)
        p.port, p.token = service.port, 'isolated-v31-token'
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
        y = round(test[1])
        label = (314, 498, 407, 513)
        row = (430, 495, 1005, 541)
        result['positions'] = dict(test=test, label=label, status=row)
        service.armed = True
        fields.click(p, test)
        assert service.entered.wait(3), 'Test never reached sessions endpoint'
        pending = screen(p, wid, 'pending')
        result['button_changed_pixels'] = changed(ready, pending, label)
        pending_text = status_text(pending, row)
        result['pending_text'] = pending_text
        assert 'connecting' in pending_text, pending_text
        if args.phase == 'after':
            assert result['button_changed_pixels'] > 0, result
        else:
            assert result['button_changed_pixels'] == 0, result
        # Click and keyboard paths each have their own ledger checkpoint.
        ink.run(['xdotool', 'mousemove', str(round(test[0])), str(round(test[1])),
                 'click', '--repeat', '3', '--delay', '100', '1'], env=p.env)
        time.sleep(.2)
        result['after_mouse'] = service.count()
        ink.run(['xdotool', 'key', '--clearmodifiers', 'space', 'Return', 'space'], env=p.env)
        time.sleep(.2)
        result['after_keyboard'] = service.count()
        screen(p, wid, 'repeated')
        if args.phase == 'after':
            assert result['after_mouse'] == result['after_keyboard'] == 1, result
        else:
            assert result['after_mouse'] > 1, result
            assert result['after_keyboard'] > result['after_mouse'], result
        service.release.set()
        time.sleep(.5)
        done = screen(p, wid, 'done')
        final = status_text(done, row)
        result['final_text'] = final
        if outcome == '200':
            assert '7' in final and 'sessions' in final and 'answered' in final, final
        else:
            assert 'the hub is up' in final and 'agent service is not answering' in final, final
            fix = status_text(done, (275, 550, 940, 603))
            result['fix_text'] = fix
            assert 'roostd serve --agent hermes' in fix, fix
        result['restored_pixels'] = changed(ready, done, label)
        assert result['restored_pixels'] == 0, result
        completed = service.count()
        service.release.clear()
        service.entered.clear()
        # A fresh click must start exactly one new probe after either outcome.
        fields.click(p, test)
        assert service.entered.wait(3), 'Test did not recover'
        wait_count(service, completed+1)
        time.sleep(.2)
        result['retry_added'] = service.count()-completed
        assert result['retry_added'] == 1, result
        screen(p, wid, 'retry-pending')
        service.release.set()
        time.sleep(.5)
        screen(p, wid, 'retry-done')
        result['total_requests'] = service.count()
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
            print(f'DESKTOP_SETTINGS_PROBE_{phase.upper()}=PASS', flush=True)
    finally:
        (args.output/'summary.json').write_text(json.dumps(rows, indent=2)+'\n')


if __name__ == '__main__':
    main()
