#!/usr/bin/env python3
"""V43: local first-turn questions and recovery in real GTK windows.

Only a loopback HTTP/WebSocket fixture is used; no agent is started. Requires
Python aiohttp/Pillow, Xvfb, openbox, xdotool, ImageMagick and tesseract.
"""
import argparse
import asyncio
import csv
from importlib import import_module
import io
import json
from pathlib import Path
import threading
import time

from aiohttp import web
from PIL import Image, ImageChops, ImageOps, ImageStat

fields = import_module('desktop-connect-fields')
ink, column = fields.ink, fields.column
FIRST, WHERE = 'Release notes', '/tmp/release'
EDIT, MOVED = 'Changed draft', '/tmp/changed'
STORED, RUNTIME = 'pending-fixture-session', 'fixture-runtime'


class Fixture:
    def __init__(self, outcome):
        self.outcome = outcome
        self.frames, self.reads = [], []
        self.entered, self.release, self.ready = (threading.Event() for _ in range(3))
        self.created = False
        self.loop = asyncio.new_event_loop()
        self.thread = threading.Thread(target=self.serve, daemon=True)
        self.thread.start()
        assert self.ready.wait(5), 'fixture did not start'

    def serve(self):
        asyncio.set_event_loop(self.loop)
        app = web.Application()
        app.router.add_get('/api/ws', self.websocket)
        app.router.add_get('/{path:.*}', self.get)
        self.runner = web.AppRunner(app)

        async def start():
            await self.runner.setup()
            site = web.TCPSite(self.runner, '127.0.0.1', 0)
            await site.start()
            self.port = site._server.sockets[0].getsockname()[1]
            self.ready.set()

        self.loop.run_until_complete(start())
        self.loop.run_forever()
        self.loop.close()

    async def websocket(self, request):
        ws = web.WebSocketResponse()
        await ws.prepare(request)
        await ws.send_json({'jsonrpc': '2.0', 'method': 'gateway.ready', 'params': {}})
        async for message in ws:
            if message.type != web.WSMsgType.TEXT:
                continue
            frame = json.loads(message.data)
            self.frames.append(frame)
            reply = {'jsonrpc': '2.0', 'id': frame['id'], 'result': {}}
            if frame['method'] == 'session.create':
                self.entered.set()
                if not await asyncio.to_thread(self.release.wait, 45):
                    await ws.close()
                    break
                if self.outcome == 'failure':
                    reply.pop('result')
                    reply['error'] = {'code': -32000, 'message': 'Fixture refused creation'}
                else:
                    self.created = True
                    reply['result'] = {'session_id': RUNTIME, 'stored_session_id': STORED}
            await ws.send_json(reply)
            if frame['method'] == 'prompt.submit':
                await ws.send_json({'jsonrpc': '2.0', 'method': 'event',
                                    'params': {'type': 'message.complete', 'session_id': RUNTIME}})
        return ws

    async def get(self, request):
        self.reads.append(request.path)
        if request.path == '/api/sessions':
            rows = [dict(id=STORED, title=FIRST, message_count=2)] if self.created else []
            return web.json_response({'sessions': rows, 'total': len(rows)})
        if request.path == f'/api/sessions/{STORED}/messages':
            return web.json_response({'session_id': STORED, 'messages': [
                {'id': 1, 'role': 'user', 'content': FIRST},
                {'id': 2, 'role': 'assistant', 'content': 'Fixture reply complete'}]})
        return web.json_response({}, status=404)

    def stop(self):
        self.release.set()
        asyncio.run_coroutine_threadsafe(self.runner.cleanup(), self.loop).result(timeout=10)
        self.loop.call_soon_threadsafe(self.loop.stop)
        self.thread.join(timeout=5)


def ocr(path, rect=None):
    image = Image.open(path)
    left, top, right, bottom = rect or (0, 0, image.width, image.height)
    crop = path.with_name(path.stem + f'-ocr-{left}-{top}.png')
    image.crop((left, top, right, bottom)).resize(((right-left)*3, (bottom-top)*3)).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '11', 'tsv']).stdout
    crop.with_suffix('.tsv').write_text(raw)
    words = []
    for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
        if row['text'].strip():
            words.append(dict(text=row['text'].lower(),
                              x=left+(int(row['left'])+int(row['width'])/2)/3,
                              y=top+(int(row['top'])+int(row['height'])/2)/3))
    text = ' '.join(w['text'] for w in words)
    crop.with_suffix('.txt').write_text(text)
    return words, text


def screen(probe, wid, name):
    ink.run(['xdotool', 'mousemove', '1250', '850'], env=probe.env)
    time.sleep(.15)
    shot = probe.shot(wid, name)
    assert Image.open(shot).size == (1280, 900)
    return shot


def point(words, needle):
    matches = [w for w in words if w['text'].strip('.,:;') == needle]
    assert matches, f'{needle} absent: {words}'
    word = matches[0]
    return word['x'], word['y']


def type_into(probe, pos, text):
    fields.click(probe, pos)
    ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=probe.env)
    ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', text], env=probe.env)


def field_text(shot, pos, left=66, right=275):
    y = round(pos[1])
    # Keep the GTK outline out of single-line OCR: it can turn '/' into 'f'.
    crop = shot.with_name(shot.stem + f'-field-{left}-{y}.png')
    inkline = ImageOps.autocontrast(Image.open(shot).crop((left, y-11, right, y+11)).convert('L'))
    if inkline.getpixel((0, 0)) < 128:
        inkline = ImageOps.invert(inkline)
    ImageOps.expand(inkline.resize((inkline.width*4, inkline.height*4)),
                    border=20, fill=255).save(crop)
    raw = ink.run(['tesseract', str(crop), 'stdout', '--psm', '7', 'tsv']).stdout
    crop.with_suffix('.tsv').write_text(raw)
    words = csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE)
    text = ' '.join(word['text'].strip().lower() for word in words if word['text'].strip())
    crop.with_suffix('.txt').write_text(text)
    return text


def start_point(shot, draft):
    # GTK's grey primary button confuses raw OCR. Extract its bright lettering
    # without its outline, then click the recognised word's actual bounds.
    left, top, right = 94, round(draft[1])+28, 128
    scale, border = 4, 20
    button = shot.with_name(shot.stem + '-start-label.png')
    mask = Image.open(shot).crop((left, top, right, top+25)).convert('L')
    # Both themes use bright glyphs, but white-theme text is dimmer. Derive the
    # split from this crop's button fill and highlight instead of a fixed 210.
    threshold = (ImageStat.Stat(mask).median[0] + mask.getextrema()[1]) / 2
    mask = mask.point(lambda value: 0 if value > threshold else 255)
    ImageOps.expand(mask.resize((mask.width*scale, mask.height*scale)),
                    border=border, fill=255).save(button)
    raw = ink.run(['tesseract', str(button), 'stdout', '--psm', '7', 'tsv']).stdout
    button.with_suffix('.tsv').write_text(raw)
    words = list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))
    matches = [word for word in words if word['text'].strip().lower() == 'start']
    assert len(matches) == 1, (button, [word['text'] for word in words])
    word = matches[0]
    pos = (left+(int(word['left'])+int(word['width'])/2-border)/scale,
           top+(int(word['top'])+int(word['height'])/2-border)/scale)
    print(f'{shot.stem} START_OCR={word["text"]} POSITION={pos} THRESHOLD={threshold}', flush=True)
    return pos


def assert_draft(shot, where, draft, expected_where=WHERE, expected_draft=FIRST):
    actual = {'where': field_text(shot, where), 'draft': field_text(shot, draft)}
    assert expected_where in actual['where'], (shot, actual)
    assert expected_draft.lower() in actual['draft'], (shot, actual)
    return actual


class AskFixture(Fixture):
    def __init__(self):
        self.mode, self.serial, self.creates = 'questions', 0, 0
        super().__init__('success')
    async def websocket(self, request):
        ws = web.WebSocketResponse(); await ws.prepare(request)
        self.serial += 1; socket = self.serial; step = 0
        await ws.send_json(dict(jsonrpc='2.0', method='gateway.ready', params={}))
        async def ask():
            kind = ('approval', 'clarify', 'secret')[min(step, 2)]
            params = dict(prompt='ASK_'+str(step), command='ASK_'+str(step), choices=['once', 'deny']) if step == 0 else dict(questions=[dict(qid='q1', question='ASK_1')]) if step == 1 else dict(prompt='ASK_'+str(step))
            await ws.send_json(dict(jsonrpc='2.0', id='srq-reused', method=kind, params=params))
        async for message in ws:
            if message.type != web.WSMsgType.TEXT: continue
            frame = json.loads(message.data); self.frames.append(dict(socket=socket, **frame)); method = frame.get('method', '')
            reply = dict(jsonrpc='2.0', id=frame['id'], result={})
            if method == 'session.create':
                self.creates += 1
                if self.mode == 'refuse': reply = dict(jsonrpc='2.0', id=frame['id'], error=dict(code=-32000, message='CREATE_REFUSED'))
                else: self.created = True; reply['result'] = dict(session_id=RUNTIME, stored_session_id=STORED)
            if method == 'session.resume': reply['result'] = dict(session_id=RUNTIME)
            if method: await ws.send_json(reply)
            if method == 'prompt.submit':
                if self.mode == 'complete': await ws.send_json(dict(jsonrpc='2.0', method='event', params=dict(type='message.complete')))
                else: await ask()
            if not method:
                expected = ({'choice':'once'}, {'answers':{'q1':'STAGING'}}, {'value':'VALUE_A '}, {'value':'VALUE_B'})[step]
                assert frame['id'] == 'srq-reused' and frame.get('result') == expected, frame
                step += 1
                if step < 4: await ask()
                else: await ws.send_json(dict(jsonrpc='2.0', method='event', params=dict(type='message.complete')))
            if self.mode == 'disconnect' and method == 'prompt.submit': await ws.close()
            if self.mode == 'fail' and method == 'prompt.submit':
                await ws.send_json(dict(jsonrpc='2.0', method='event', params=dict(type='turn.failed', payload=dict(message='TURN_REFUSED'))))
        return ws


def capture(args, phase, binary, theme):
    native = import_module('desktop-settings-probe')
    import re
    service = AskFixture(); p = ink.Probe(args.output, phase+'-'+theme, binary)
    result = dict(phase=phase, theme=theme, passed=False)
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        cfg = p.write_settings(theme); doc = json.loads(cfg.read_text())
        doc.update(hermes=dict(url=f'http://127.0.0.1:{service.port}', token=''), hub=dict(url='', token=''))
        cfg.write_text(json.dumps(doc)); commands = args.output/(p.label+'-commands'); commands.mkdir()
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display(), ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1700x24'], 'xvfb'); time.sleep(1)
        p.start(['openbox'], 'openbox'); time.sleep(.5)
        proc = p.start([str(binary)], 'window'); wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'windowsize', wid, '1280', '1600'], env=p.env); time.sleep(.4)
        p.test_label, p.expected_fields = 'Settings', []
        tree = ''
        def snap(name):
            nonlocal tree
            state, tree = native.native_frame(p, name)
            return state
        snap('boot'); w, h = map(int, re.search(r'\[0,0 (\d+)x(\d+)\]', tree).groups())
        sw, sh = Image.open(p.shot(wid, 'boot')).size; p.offset = ((sw-w)//2, sh-h-(sw-w)//2)
        def click(label):
            x, y, r, b = native.native_rect(p, tree, label); fields.click(p, ((x+r)//2, (y+b)//2))
        def edit(index, text):
            click(('TextField', index)); ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
            ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', text], env=p.env); snap('edited')
        def count(method): return sum(f.get('method') == method for f in service.frames)
        edit(1, WHERE); edit(2, FIRST); click('Start'); snap('first-ask')
        assert count('session.create') == 1 and count('prompt.submit') == 1
        if phase == 'before':
            assert 'ASK_0' not in tree; result.update(passed=True, invisible_first_ask=True); return result
        assert 'ASK_0' in tree
        for index in (1, 2):
            assert 'focusable' not in [line for line in tree.splitlines() if 'TextField ' in line][index]
        def answer_chain(prefix):
            for step in range(4):
                assert 'ASK_'+str(step) in tree, (prefix, step)
                if step:
                    # The new-chat fields come first; its card's answer field is next.
                    field = 3 if prefix == 'new' else tree.count('TextField ')-3
                    edit(field, ('STAGING', 'VALUE_A ', 'VALUE_B')[step-1])
                click('once' if step == 0 else 'Answer' if step == 1 else 'Reply'); snap(prefix+'-answered-'+str(step))
            assert 'ASK_' not in tree
        answer_chain('new')
        assert f'/api/sessions/{STORED}/messages' in service.reads
        # A resumed turn owns the original card even after a busy new-chat press.
        edit(tree.count('TextField ')-1, 'EXISTING'); click('Send'); snap('existing-ask'); assert 'ASK_0' in tree
        edit(2, 'BUSY_DRAFT'); before = service.creates; click('Start'); snap('busy-refused')
        assert service.creates == before and 'ASK_0' in tree and 'already running' in tree
        p.expected_fields = ['', WHERE, 'BUSY_DRAFT']; assert all(snap('busy-draft')['draft_matches']); p.expected_fields = []
        answer_chain('existing')
        answers = [f for f in service.frames if 'result' in f]
        assert len(answers) == 8 and len({f['socket'] for f in answers}) == 2
        for mode in ('refuse', 'disconnect', 'fail'):
            service.mode = mode; before = service.creates; click('Start'); snap(mode+'-finished')
            assert service.creates == before+1 and 'ASK_' not in tree
            assert ('CREATE_REFUSED' if mode == 'refuse' else 'TURN_REFUSED' if mode == 'fail' else 'unreachable') in tree
            p.expected_fields = ['', WHERE, 'BUSY_DRAFT' if mode == 'refuse' else '']
            assert all(snap(mode+'-draft')['draft_matches']); p.expected_fields = []
            time.sleep(.5); assert service.creates == before+1
            if mode != 'refuse':
                p.expected_fields = ['', WHERE, '', '', 'BUSY_DRAFT']; assert all(snap(mode+'-recovery-input')['draft_matches']); p.expected_fields = []
                service.mode = 'complete'; click('Send'); snap(mode+'-resumed'); assert service.creates == before+1
                assert service.frames[-1]['method'] == 'prompt.submit' and service.frames[-1]['params']['text'] == 'BUSY_DRAFT'
                edit(2, 'BUSY_DRAFT')
        result.update(passed=True, answer_count=len(answers), sockets=2, busy_preserved=True, failure_recovery=True)
        return result
    finally:
        p.stop(); service.stop()
        (args.output/(p.label+'-requests.json')).write_text(json.dumps(dict(frames=service.frames, reads=service.reads), indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(result, indent=2))
        print('CASE='+p.label+' '+json.dumps(result), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True); parser.add_argument('--before', type=Path)
    parser.add_argument('--after-only', action='store_true'); parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args(); args.output.mkdir(parents=True, exist_ok=False); rows = []
    try:
        for phase, binary in ([('after', args.binary)] if args.after_only else [('before', args.before), ('after', args.binary)]):
            if phase == 'after':
                manifest = binary.resolve().parents[2]/'build.json'; deadline = time.monotonic()+660
                while not (manifest.exists() and json.loads(manifest.read_text()).get('status') == 'passed'):
                    assert time.monotonic() < deadline, 'after build missing'; time.sleep(.5)
            for theme in ('black', 'white'): rows.append(capture(args, phase, binary.resolve(), theme))
        print('DESKTOP_LOCAL_NEWCHAT_ASKS=PASS', flush=True)
    finally: (args.output/'summary.json').write_text(json.dumps(rows, indent=2))


if __name__ == '__main__': main()
