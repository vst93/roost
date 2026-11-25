#!/usr/bin/env python3
"""V19: Clear cannot restore the list while a search still owns its response.

Compare real GTK windows in both themes, using only isolated settings and a
loopback fixture. The parent must reproduce the list/result jump; the fixed
build must keep Clear disabled until either success or failure completes.
"""
import argparse
import csv
from http.server import ThreadingHTTPServer
from importlib import import_module
import io
import json
from pathlib import Path
import threading
import time
from urllib.parse import parse_qs, urlsplit

from PIL import Image, ImageChops

fields = import_module('desktop-connect-fields')
ink, column = fields.ink, fields.column


class Hub(fields.Hub):
    def do_GET(self):
        path = urlsplit(self.path).path
        local = self.server.state['source'] == 'local'
        if local and path == '/api/sessions':
            code, body = 200, {'sessions': [dict(id='one', title='Input probe session',
                                               message_count=2)], 'total': 1}
        elif not local and path == '/api/v1/agents':
            code, body = 200, {'agents': [dict(name='hermes', primary=True, search=True)], 'count': 1}
        elif path == ('/api/sessions/search' if local else '/api/v1/search'):
            state = self.server.state
            state['queries'].append(self.path)
            held = state['hold']
            if held:
                state['entered'].set()
                if not state['release'].wait(30):
                    return
            code = state['code'] if held else 200
            body = {'hits': [dict(session_id='one', message_id=1, role='assistant',
                                 snippet='Fresh result sentinel' if held else 'Search result sentinel')],
                    'count': 1} if code == 200 else {'error': 'unavailable'}
            if local and code == 200:
                body = {'results': [dict(session_id='one', title='Matched conversation',
                                        snippet='Fresh result sentinel' if held else 'Search result sentinel',
                                        message_count=2)]}
        elif local:
            code, body = 404, {}
        else:
            return super().do_GET()
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        try:
            self.wfile.write(data)
        except (BrokenPipeError, ConnectionResetError):
            pass


def screen(probe, wid, name):
    # Keep captures and label pixel comparisons in the same hover state.
    ink.run(['xdotool', 'mousemove', '1250', '850'], env=probe.env)
    time.sleep(.15)
    shot = probe.shot(wid, name)
    assert Image.open(shot).size == (1280, 900), 'probe expects a 1280x900 window'
    crop = shot.with_name(shot.stem + '-ocr.png')
    Image.open(shot).crop((0, 40, 390, 900)).resize((780, 1720)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '11', 'tsv']).stdout
    words = []
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].strip():
            words.append(dict(text=row['text'].lower(),
                              x=(int(row['left']) + int(row['width']) / 2) / 2,
                              y=40 + (int(row['top']) + int(row['height']) / 2) / 2))
    return shot, words, ' '.join(w['text'] for w in words)


def search_action(shot, words):
    # GTK's focus outline makes full-sidebar OCR swallow this label as a box.
    # At the enforced 1280px window size, crop only its text, above the scope
    # hint; Clear search is below that hint and cannot enter this crop.
    hints = [w['y'] for w in words if w['text'] == 'searches']
    assert hints, 'search scope hint missing'
    left, top = 292, round(min(hints) - 64)
    crop = shot.with_name(shot.stem + '-action.png')
    Image.open(shot).crop((left, top, 345, top + 30)).resize((212, 120)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '7', 'tsv']).stdout
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].lower().strip('.,:;') == 'search':
            return (left + (int(row['left']) + int(row['width']) / 2) / 4,
                    top + (int(row['top']) + int(row['height']) / 2) / 4)
    raise AssertionError(f'Search action not readable in {crop}')


def point(words, text):
    matches = [w for w in words if w['text'].strip('.,:;') == text]
    assert matches, (text, words)
    word = max(matches, key=lambda w: w['x'])
    return word['x'], word['y']


def capture(args, binary, phase, theme, code):
    hub = ThreadingHTTPServer(('127.0.0.1', 0), Hub)
    hub.state = dict(reads=[], queries=[], hold=False, code=code, source=args.source,
                     entered=threading.Event(), release=threading.Event())
    threading.Thread(target=hub.serve_forever, daemon=True).start()
    p = ink.Probe(args.output, f'{phase}-{theme}-{code}', binary)
    p.port, p.token = hub.server_port, 'search-clear-fixture-token'
    for key in list(p.env):
        if key.startswith('ROOST_'):
            p.env.pop(key)
    cfg = p.write_settings(theme)
    doc = json.loads(cfg.read_text())
    if args.source == 'local':
        doc['hermes'] = {'url': f'http://127.0.0.1:{hub.server_port}', 'token': p.token}
        doc['hub'] = {'url': '', 'token': ''}
    else:
        doc['hermes'] = {'url': '', 'token': ''}
    cfg.write_text(json.dumps(doc))
    p.env.update(HERDR_SOCKET_PATH=str(args.output / 'absent-herdr.sock'),
                 DISPLAY=column.free_display())
    try:
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output / (p.label + '-window.log'))
        if args.source == 'hub':
            ink.run(['xdotool', 'mousemove', '200', '700', 'click', '--repeat', '12', '--delay', '50', '5'], env=p.env)
        time.sleep(.3)
        shot, words, _ = screen(p, wid, 'ready')
        search = search_action(shot, words)
        fields.click(p, (70, search[1]))
        ink.run(['xdotool', 'type', '--clearmodifiers', 'deploy'], env=p.env)
        fields.click(p, search)
        time.sleep(.6)
        ready, words, text = screen(p, wid, 'result')
        assert 'search result sentinel' in text, text
        clear = point(words, 'clear')
        search = search_action(ready, words)
        print(f'{p.label} SECOND_SEARCH_POINT={search} CLEAR_POINT={clear}', flush=True)
        hub.state['hold'] = True
        fields.click(p, search)
        assert hub.state['entered'].wait(4), 'second search did not reach fixture'
        time.sleep(.2)
        pending, _, _ = screen(p, wid, 'pending')
        # The label itself must visibly dim. Ignore all unrelated pixels.
        x, y = clear
        rect = (int(x-20), int(y-10), int(x+20), int(y+10))
        diff = ImageChops.difference(Image.open(ready).crop(rect), Image.open(pending).crop(rect))
        changed = sum(pixel != (0, 0, 0) for pixel in diff.convert('RGB').getdata())
        fields.click(p, clear)
        time.sleep(.2)
        _, _, text = screen(p, wid, 'pending-click')
        if phase == 'before':
            assert 'sentinel' not in text and 'input probe session' in text, text
        else:
            assert 'search result sentinel' in text, text
            assert changed > 0, 'Clear label did not visibly dim'
        print(f'{p.label} CLEAR_LABEL_CHANGED_PIXELS={changed}', flush=True)
        hub.state['hold'] = False
        hub.state['release'].set()
        time.sleep(.6)
        _, words, text = screen(p, wid, 'completed')
        if code == 200:
            assert 'fresh result sentinel' in text, text
        else:
            assert 'sentinel' not in text and 'search could not run' in text and '503' in text, text
        if phase == 'before':
            print(f'{p.label} CLEARED_LIST_REPLACED_BY_LATE_RESULT=YES', flush=True)
        else:
            fields.click(p, point(words, 'clear'))
            time.sleep(.2)
            _, _, text = screen(p, wid, 'cleared')
            assert 'sentinel' not in text and 'input probe session' in text, text
            print(f'{p.label} PENDING_CLEAR_BLOCKED_AND_RESTORED=PASS', flush=True)
        assert len(hub.state['queries']) == 2, hub.state['queries']
        expected_path = '/api/sessions/search' if args.source == 'local' else '/api/v1/search'
        for query in hub.state['queries']:
            assert urlsplit(query).path == expected_path, query
            assert parse_qs(urlsplit(query).query)['q'] == ['deploy'], query
        (args.output / f'{p.label}-requests.json').write_text(json.dumps(hub.state['queries'], indent=2))
        print(f'{p.label} SEARCH_PATH={expected_path}', flush=True)
        print(f'{p.label} SEARCH_REQUESTS={len(hub.state["queries"])}', flush=True)
    finally:
        hub.state['release'].set()
        p.stop()
        hub.shutdown()
        hub.server_close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--source', choices=('hub', 'local'), default='hub')
    parser.add_argument('--phase', choices=('before', 'after'), required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for theme in ('black', 'white'):
        for code in ((200,) if args.phase == 'before' else (200, 503)):
            capture(args, args.binary.resolve(), args.phase, theme, code)
    prefix = 'LOCAL_' if args.source == 'local' else ''
    print(f'DESKTOP_{prefix}SEARCH_CLEAR_{args.phase.upper()}=PASS', flush=True)


if __name__ == '__main__':
    main()
