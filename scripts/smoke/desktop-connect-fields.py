#!/usr/bin/env python3
"""V16: native connection inputs stay aligned with the in-flight request.

Isolated loopback fixtures only. Compare an exact parent build in both themes;
verify real request destinations and fixture credentials after attempted edits.
"""
import argparse
import csv
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib import import_module
import io
import json
from pathlib import Path
import threading
import time

from PIL import Image

ink = import_module('desktop-type-ink')
column = import_module('desktop-column')


class Hub(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        state = self.server.state
        path = self.path.split('?')[0]
        code = 200
        if path == '/api/v1/sessions':
            state['reads'].append(self.headers.get('Authorization', ''))
            held = state['hold']
            if held:
                state['entered'].set()
                if not state['release'].wait(30):
                    return
                code = state['code']
            body = {'error': 'unreachable'} if code == 503 else {'sessions': [
                {'id': 'one', 'agent': 'hermes', 'title': 'Input probe session',
                 'cwd': '', 'message_count': 2, 'updated_at': '', 'status': 'unknown'}], 'count': 1}
        elif path == '/api/v1/agents':
            body = {'agents': [], 'count': 0}
        elif path == '/api/v1/approvals':
            body = {'approvals': [], 'count': 0}
        else:
            code, body = 404, {}
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        try:
            self.wfile.write(data)
        except (BrokenPipeError, ConnectionResetError):
            pass


def server():
    hub = ThreadingHTTPServer(('127.0.0.1', 0), Hub)
    hub.state = dict(reads=[], hold=False, code=200,
                     entered=threading.Event(), release=threading.Event())
    threading.Thread(target=hub.serve_forever, daemon=True).start()
    return hub


def form(probe, wid, name):
    shot = probe.shot(wid, name)
    im = Image.open(shot)
    assert im.size == (1280, 900), im.size
    crop = shot.with_name(shot.stem + '-ocr.png')
    im.crop((400, 150, 1250, 850)).resize((1700, 1400)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '11', 'tsv']).stdout
    lines = {}
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].strip():
            key = tuple(row[k] for k in ('block_num', 'par_num', 'line_num'))
            lines.setdefault(key, []).append(row)
    for rows in lines.values():
        if ' '.join(r['text'].lower() for r in rows) == 'hub token':
            y = 150 + (int(rows[0]['top']) + int(rows[0]['height']) / 2) / 2
            # Native 44pt fields, with the unchanged labels/help between them.
            points = dict(url=(550, y-60), token=(550, y+38), connect=(500, y+112))
            print(f'{probe.label} {name} FORM_Y={y:.1f}', flush=True)
            return points
    raise AssertionError(('Hub token label missing', shot))


def click(probe, point):
    x, y = point
    ink.run(['xdotool', 'mousemove', str(round(x)), str(round(y)), 'click', '1'], env=probe.env)


def edit(probe, wid, points, url, token):
    for field, value in (('url', url), ('token', token)):
        click(probe, points[field])
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=probe.env)
        ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', value], env=probe.env)
        if field == 'url':
            # Editing can move the live form into its error layout. Locate the
            # next field again instead of typing into the old screen position.
            time.sleep(.1)
            points = form(probe, wid, 'after-url-edit')
    ink.run(['xdotool', 'mousemove', '1250', '850'], env=probe.env)
    return points


def capture(args, binary, label, theme, outcome):
    original, alternate = server(), server()
    p = ink.Probe(args.output, f'{label}-{theme}-{outcome}', binary)
    p.port = original.server_port
    p.token = 'original-fixture-token'
    cfg = p.write_settings(theme)
    doc = json.loads(cfg.read_text())
    doc['hermes'] = {'url': '', 'token': ''}
    cfg.write_text(json.dumps(doc))
    p.env['HERDR_SOCKET_PATH'] = str(args.output / 'absent-herdr.sock')
    p.env['DISPLAY'] = column.free_display()
    changed_url = f'http://127.0.0.1:{alternate.server_port}'
    try:
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output / (p.label + '-window.log'))
        points = form(p, wid, 'ready')
        original.state.update(hold=True, code=503 if outcome == 'failure' else 200)
        original.state['entered'].clear()
        click(p, points['connect'])
        assert original.state['entered'].wait(4), 'refresh never reached fixture'
        time.sleep(.3)
        points = edit(p, wid, points, changed_url, 'edited-fixture-token')
        p.shot(wid, 'pending-attempted-edit')
        original.state['hold'] = False
        original.state['release'].set()
        time.sleep(1)
        points = form(p, wid, 'finished')
        old_count, alt_count = len(original.state['reads']), len(alternate.state['reads'])
        click(p, points['connect'])
        time.sleep(1)
        if label == 'before':
            assert len(alternate.state['reads']) > alt_count, 'control did not expose URL edit'
            assert alternate.state['reads'][-1] == 'Bearer edited-fixture-token', 'control token edit missing'
            print(f'{p.label} PENDING_EDITS_ACCEPTED=YES', flush=True)
        else:
            assert len(original.state['reads']) > old_count, 'original URL was changed while pending'
            assert len(alternate.state['reads']) == alt_count, 'pending URL edit reached alternate hub'
            assert original.state['reads'][-1] == 'Bearer original-fixture-token', 'pending token edit leaked'
            print(f'{p.label} PENDING_EDITS_BLOCKED=YES', flush=True)
        # Completed requests, including 503, must unlock both fields again.
        # Trigger a second held response so the failed state is also checked
        # directly, before a recovery could conceal a failure-only lock.
        active = alternate if label == 'before' else original
        active.state.update(hold=True, code=503 if outcome == 'failure' else 200)
        active.state['release'].clear()
        active.state['entered'].clear()
        points = form(p, wid, 'retry-ready')
        click(p, points['connect'])
        assert active.state['entered'].wait(4)
        active.state['hold'] = False
        active.state['release'].set()
        time.sleep(1)
        points = form(p, wid, 'editable')
        points = edit(p, wid, points, changed_url, 'restored-fixture-token')
        p.shot(wid, 'edited-after-finish')
        alt_count = len(alternate.state['reads'])
        click(p, points['connect'])
        time.sleep(1)
        assert len(alternate.state['reads']) > alt_count, 'URL not editable after completion'
        assert alternate.state['reads'][-1] == 'Bearer restored-fixture-token', 'token not editable after completion'
        print(f'{p.label} EDITING_RESTORED=YES', flush=True)
    finally:
        for hub in (original, alternate):
            hub.state['hold'] = False
            hub.state['release'].set()
        p.stop()
        for hub in (original, alternate):
            hub.shutdown()
            hub.server_close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--after', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for label, binary in (('before', args.before), ('after', args.after)):
        for theme in ('black', 'white'):
            for outcome in ('success', 'failure'):
                capture(args, binary.resolve(), label, theme, outcome)
    print('DESKTOP_CONNECT_FIELDS=PASS', flush=True)


if __name__ == '__main__':
    main()
