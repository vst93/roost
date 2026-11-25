#!/usr/bin/env python3
"""V15: a real GTK connection action exposes and guards its pending state.

Uses an isolated, gated loopback fixture (regression evidence, not an agent).
Compare an exact parent build with the changed build in both desktop themes.
The fixture holds the response until clicks and screenshots have been recorded;
request counts, not a delay guessed from screenshots, decide duplicate presses.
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

from PIL import Image, ImageOps, ImageStat

ink = import_module('desktop-type-ink')
column = import_module('desktop-column')


class Hub(BaseHTTPRequestHandler):
    gate = threading.Event()
    entered = threading.Event()
    reads = 0
    gated = False
    fail = False

    def log_message(self, *_):
        pass

    def do_GET(self):
        code = 200
        path = self.path.split('?')[0]
        if path == '/api/v1/sessions':
            if Hub.gated:
                Hub.reads += 1
                Hub.entered.set()
                if not Hub.gate.wait(20):
                    return
            code = 503 if Hub.fail else 200
            body = {'error': 'unreachable'} if Hub.fail else {'sessions': [
                {'id': 'one', 'agent': 'hermes', 'title': 'Waiting probe session',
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


def words(probe, wid, name):
    shot = probe.shot(wid, name)
    image = Image.open(shot)
    assert image.size == (1280, 900), image.size
    crop = shot.with_name(shot.stem + '-ocr.png')
    image.crop((400, 40, 1280, 880)).resize((1760, 1680)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '11', 'tsv']).stdout
    rows = []
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].strip():
            rows.append((row['text'].lower(),
                         400 + (int(row['left']) + int(row['width']) / 2) / 2,
                         40 + (int(row['top']) + int(row['height']) / 2) / 2))
    # Whole-pane OCR misses the white lettering on the primary's light fill.
    # Locate its painted band, then normalize just the label's own surface.
    rgb = image.convert('RGB')
    bands, start = [], None
    for y in range(260, 700):
        filled = sum(abs(a-b) for a, b in zip(rgb.getpixel((468, y)), rgb.getpixel((700, y)))) > 30
        if filled and start is None:
            start = y
        if not filled and start is not None:
            if 40 <= y-start <= 48:
                bands.append((start, y))
            start = None
    assert len(bands) == 1, ('button paint bands', bands)
    top, bottom = bands[0]
    center = (top + bottom) // 2
    right = 470
    while right < 700 and sum(abs(a-b) for a, b in zip(rgb.getpixel((right, center)), rgb.getpixel((700, center)))) > 30:
        right += 1
    label = ImageOps.autocontrast(image.crop((473, top+3, right-10, top+24)).convert('L'))
    if ImageStat.Stat(label).mean[0] < 127:
        label = ImageOps.invert(label)
    label_path = shot.with_name(shot.stem + '-label.png')
    label.resize((label.width*4, label.height*4)).save(label_path)
    line = ink.run(['tesseract', str(label_path), 'stdout', '--psm', '7']).stdout.strip().lower()
    rows.append((line, 500, center))
    print(f'{p_label(probe, name)} HIT_PAINT={bottom-top} LABEL={line}', flush=True)
    return rows


def p_label(probe, name):
    return probe.label + '-' + name


def button(rows, word):
    candidates = [(x, y) for text, x, y in rows
                  if word in text and (word != 'connect' or 'connecting' not in text)]
    assert candidates, (word, rows)
    return max(candidates, key=lambda xy: xy[1])


def click(probe, point, repeats=1):
    x, y = point
    ink.run(['xdotool', 'mousemove', str(round(x)), str(round(y)),
             'click', '--repeat', str(repeats), '--delay', '120', '1'], env=probe.env)
    ink.run(['xdotool', 'mousemove', '1250', '850'], env=probe.env)


def capture(args, binary, label, theme, baseline=False):
    Hub.gated, Hub.fail = False, False
    Hub.gate.set()
    server = ThreadingHTTPServer(('127.0.0.1', 0), Hub)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    p = ink.Probe(args.output, label + '-' + theme, binary)
    p.port = server.server_port
    cfg = p.write_settings(theme)
    doc = json.loads(cfg.read_text())
    doc['hermes'] = {'url': '', 'token': ''}
    cfg.write_text(json.dumps(doc))
    p.env['HERDR_SOCKET_PATH'] = str(args.output / 'absent-herdr.sock')
    p.env['DISPLAY'] = column.free_display()
    try:
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output / (p.label + '-window.log'))
        current = words(p, wid, 'ready')
        for outcome in ('success', 'failure'):
            point = button(current, 'connect')
            Hub.reads, Hub.fail, Hub.gated = 0, outcome == 'failure', True
            Hub.gate.clear()
            Hub.entered.clear()
            click(p, point)
            assert Hub.entered.wait(4), 'click did not request the list'
            time.sleep(.25)
            pending = words(p, wid, outcome + '-pending')
            active_word = 'connect' if baseline else 'connecting'
            point = button(pending, active_word)
            if not baseline:
                assert not any(text == 'connect' for text, _, _ in pending), pending
            click(p, point, repeats=3)
            time.sleep(.4)
            count = Hub.reads
            Hub.gated = False
            Hub.gate.set()
            if baseline:
                assert count > 1, ('control must expose duplicate requests', count)
            else:
                assert count == 1, ('duplicate requests while loading', count)
            time.sleep(1)
            current = words(p, wid, outcome + '-finished')
            button(current, 'connect')
            if outcome == 'failure':
                assert any('offline' in text for text, _, _ in current), current
            print(f'{label} {theme} {outcome} REQUESTS={count} BUTTON_RESTORED=YES', flush=True)
        # A failed request also unlocks a real retry, not just its appearance.
        Hub.fail = False
        click(p, button(current, 'connect'))
        time.sleep(1)
        current = words(p, wid, 'recovered')
        button(current, 'connect')
        assert any('pick' in text for text, _, _ in current), current
    finally:
        Hub.gated = False
        Hub.gate.set()
        p.stop()
        server.shutdown()
        server.server_close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--before', required=True, type=Path)
    parser.add_argument('--after', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for label, binary in (('before', args.before), ('after', args.after)):
        for theme in ('black', 'white'):
            capture(args, binary.resolve(), label, theme, label == 'before')
    print('DESKTOP_CONNECT_WAIT=PASS', flush=True)


if __name__ == '__main__':
    main()
