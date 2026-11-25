#!/usr/bin/env python3
"""V27: hub new-chat input locking in real GTK windows, with the real fakehub.

Build scripts/fakehub separately. A loopback gate holds only the creation
response; the hub still supplies its real routes, auth, sessions and transcript.
All settings, windows, request ledgers and OCR artifacts are isolated.
"""
import argparse
import asyncio
import http.client
from importlib import import_module
import json
from pathlib import Path
import threading
import time

from aiohttp import ClientError, ClientSession, ClientTimeout, web
from PIL import Image, ImageChops, ImageOps

local = import_module('desktop-local-newchat-pending')
ink, column, fields = local.ink, local.column, local.fields
screen, ocr, point = local.screen, local.ocr, local.point
type_into, field_text, assert_draft = local.type_into, local.field_text, local.assert_draft
FIRST, WHERE, EDIT, MOVED = local.FIRST, local.WHERE, local.EDIT, local.MOVED


def fixture_state(port):
    connection = http.client.HTTPConnection('127.0.0.1', port, timeout=3)
    try:
        connection.request('GET', '/__fake/state')
        response = connection.getresponse()
        assert response.status == 200, response.status
        return json.loads(response.read())
    finally:
        connection.close()


class Gate:
    def __init__(self, port, outcome):
        self.upstream, self.outcome = port, outcome
        self.requests = []
        self.closing = False
        self.entered, self.release, self.ready = (threading.Event() for _ in range(3))
        self.loop = asyncio.new_event_loop()
        self.thread = threading.Thread(target=self.serve, daemon=True)
        self.thread.start()
        assert self.ready.wait(5), 'gate did not start'

    def serve(self):
        asyncio.set_event_loop(self.loop)
        app = web.Application()
        app.router.add_route('*', '/{path:.*}', self.forward)
        self.runner = web.AppRunner(app, shutdown_timeout=1)

        async def start():
            self.client = ClientSession(timeout=ClientTimeout(total=180), trust_env=False)
            await self.runner.setup()
            site = web.TCPSite(self.runner, '127.0.0.1', 0)
            await site.start()
            self.port = site._server.sockets[0].getsockname()[1]
            self.ready.set()

        self.loop.run_until_complete(start())
        self.loop.run_forever()
        self.loop.close()

    async def forward(self, request):
        body = await request.read()
        entry = dict(method=request.method, path=request.path, query=request.query_string)
        if body:
            entry['body'] = json.loads(body)
        self.requests.append(entry)
        creating = request.method == 'POST' and request.path == '/api/v1/agents/fake/sessions'
        if creating:
            self.entered.set()
            if not await asyncio.to_thread(self.release.wait, 90):
                return web.json_response({'error': 'fixture gate timed out'}, status=504)
            if self.outcome == 'failure':
                entry['status'] = 503
                return web.json_response({'error': 'unavailable'}, status=503)
        url = f'http://127.0.0.1:{self.upstream}{request.rel_url}'
        headers = {key: request.headers[key] for key in ('Authorization', 'Content-Type')
                   if key in request.headers}
        async with self.client.request(request.method, url, data=body, headers=headers) as upstream:
            entry['status'] = upstream.status
            content_type = upstream.headers.get('Content-Type', 'application/json')
            if 'text/event-stream' in content_type:
                response = web.StreamResponse(status=upstream.status, headers={'Content-Type': content_type})
                await response.prepare(request)
                try:
                    async for chunk in upstream.content.iter_any():
                        await response.write(chunk)
                except (ConnectionError, asyncio.CancelledError):
                    pass
                except ClientError:
                    if not self.closing:
                        raise
                return response
            data = await upstream.read()
            if creating:
                entry['response'] = json.loads(data)
            return web.Response(status=upstream.status, body=data, headers={'Content-Type': content_type})

    def stop(self):
        self.release.set()

        async def close():
            await self.client.close()
            await self.runner.cleanup()

        asyncio.run_coroutine_threadsafe(close(), self.loop).result(timeout=8)
        self.loop.call_soon_threadsafe(self.loop.stop)
        self.thread.join(timeout=5)


def assert_form(shot, draft):
    # Measured hub form heading is ~149px above the first-message baseline.
    _, heading = ocr(shot, (55, round(draft[1])-180, 340, round(draft[1])-125))
    assert 'new conversation' in heading, (shot, 'new form disappeared', heading)


def status_text(shot, draft):
    # Hub failure status wraps below Start. Isolate its red glyphs from the
    # neutral glass gradient, which otherwise hides the last lines from OCR
    # on the white theme. Keep the entire message in both themes.
    top = round(draft[1]) + 74
    red, green, blue = Image.open(shot).crop((55, top, 345, top+60)).convert('RGB').split()
    crop = ImageOps.invert(ImageOps.autocontrast(ImageChops.subtract(red, ImageChops.lighter(green, blue))))
    path = shot.with_name(shot.stem + '-status.png')
    ImageOps.expand(crop.resize((crop.width*4, crop.height*4)), border=20, fill=255).save(path)
    text = ink.run(['tesseract', str(path), 'stdout', '--psm', '6']).stdout.lower()
    path.with_suffix('.txt').write_text(text)
    return text


def blocked_edits(p, wid, ready, where, draft, search, steps):
    type_into(p, search, 'Focus anchor  ')
    anchored = screen(p, wid, 'focus-anchor')
    assert 'focus anchor' in field_text(anchored, search, 52, 245)
    for name, pos, value in [('where', where, MOVED), ('draft', draft, EDIT)]:
        type_into(p, pos, value + '  ')
        shot = screen(p, wid, 'mouse-edit-' + name)
        assert_form(shot, draft)
        actual = assert_draft(shot, where, draft)
        retained = field_text(shot, search, 52, 245)
        assert value.lower() in retained, (shot, 'focus anchor lost', retained)
        steps.append(dict(step=shot.stem, fields=actual, focused_search=retained))
    words, _ = ocr(ready, (438, 275, 1100, 320))
    urls = [word for word in words if '127.0.0.1:' in word['text']]
    assert len(urls) == 1, ('hub URL not unique', words)
    hub = urls[0]['x'], urls[0]['y']
    for index in range(1, 9):
        ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab'], env=p.env)
        focused = screen(p, wid, f'tab-{index}-focus')
        assert_form(focused, draft)
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
        ink.run(['xdotool', 'type', '--clearmodifiers', 'keyprobe...'], env=p.env)
        shot = screen(p, wid, f'tab-{index}-edit')
        assert_form(shot, draft)
        actual = assert_draft(shot, where, draft)
        url = field_text(shot, hub, 445, 800)
        steps.append(dict(step=shot.stem, fields=actual, hub_url=url))
        if 'keyprobe' in url:
            print(f'{p.label} TAB_SKIPS_DISABLED_FIELDS={index}', flush=True)
            return
    raise AssertionError('Tab never reached the enabled hub URL')


def capture(args, phase, binary, theme, outcome):
    p = ink.Probe(args.output, f'{phase}-{theme}-{outcome}', binary)
    for key in list(p.env):
        if key.startswith('ROOST_'):
            p.env.pop(key)
    upstream = ink.free_port()
    p.token = 'v27-fixture-token'
    service = None
    measurement = dict(phase=phase, theme=theme, outcome=outcome, passed=False)
    try:
        p.start([str(args.fakehub), '--listen', f'127.0.0.1:{upstream}', '--token', p.token,
                 '--indexed', '--no-pending'], 'fakehub')
        for _ in range(30):
            try:
                fixture_state(upstream)
                break
            except OSError:
                time.sleep(.1)
        else:
            raise AssertionError('fakehub did not start')
        service = Gate(upstream, outcome)
        p.port = service.port
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc['hermes'] = {'url': '', 'token': ''}
        cfg.write_text(json.dumps(doc))
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display())
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x1000x24', '-nolisten', 'tcp'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(binary)], 'window')
        wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'mousemove', '200', '700', 'click', '--repeat', '12', '--delay', '50', '5'], env=p.env)
        empty = screen(p, wid, 'empty')
        words, _ = ocr(empty, (55, 505, 340, 600))
        where, draft = point(words, 'directory'), point(words, 'message')
        words, _ = ocr(empty, (48, 305, 250, 340))
        search = point(words, 'search')
        assert_form(empty, draft)
        type_into(p, where, WHERE)
        type_into(p, draft, FIRST)
        fields.click(p, (600, 298))
        ready = screen(p, wid, 'ready')
        assert_draft(ready, where, draft)
        start = local.start_point(ready, draft)
        measurement['positions'] = dict(where=where, draft=draft, search=search, start=start)
        fields.click(p, start)
        assert service.entered.wait(4), 'create did not reach loopback gate'
        pending = screen(p, wid, 'pending')
        changed = {}
        for name, pos in [('where', where), ('draft', draft)]:
            y = round(pos[1])
            rect = (66, y-12, 275, y+12)
            diff = ImageChops.difference(Image.open(ready).crop(rect), Image.open(pending).crop(rect))
            changed[name] = sum(pixel != (0, 0, 0) for pixel in diff.convert('RGB').getdata())
        measurement['input_changed_pixels'] = changed
        if phase == 'after':
            measurement['focus_steps'] = []
            blocked_edits(p, wid, ready, where, draft, search, measurement['focus_steps'])
            assert all(value > 0 for value in changed.values()), changed
        else:
            type_into(p, where, MOVED)
            type_into(p, draft, EDIT)
        fields.click(p, start)
        fields.click(p, start)
        attempted = screen(p, wid, 'attempted-edit')
        expected = (MOVED, EDIT) if phase == 'before' else (WHERE, FIRST)
        measurement['attempted_fields'] = assert_draft(attempted, where, draft, *expected)
        creates = [r for r in service.requests if r['method'] == 'POST' and r['path'] == '/api/v1/agents/fake/sessions']
        assert len(creates) == 1, creates
        assert creates[0]['body'] == {'cwd': WHERE, 'text': FIRST}, creates
        print(f'{p.label} INPUT_CHANGED_PIXELS={changed} PENDING_EDITS={"BLOCKED" if phase == "after" else "REPRODUCED"}', flush=True)
        service.release.set()
        time.sleep(1.5)
        completed = screen(p, wid, 'completed')
        if outcome == 'failure':
            status = status_text(completed, draft)
            measurement['failure_status'] = status
            expected_status = ("the hub's agent connection is unavailable. "
                               'check the independently running agent service, then refresh.')
            assert '503' in status and expected_status in ' '.join(status.split()), (completed, status)
            measurement['preserved_fields'] = assert_draft(completed, where, draft)
            type_into(p, where, MOVED)
            type_into(p, draft, EDIT)
            restored = screen(p, wid, 'editing-restored')
            measurement['restored_fields'] = assert_draft(restored, where, draft, MOVED, EDIT)
        else:
            _, transcript = ocr(completed, (390, 40, 1280, 900))
            assert 'fixture-created' in transcript, transcript
            _, title = ocr(completed, (410, 230, 1200, 270))
            measurement['opened_title'] = title
            expected_title = EDIT if phase == 'before' else FIRST
            assert expected_title.lower() in title, (completed, title)
            assert any('/transcript' in r['path'] and '-new' in r['path'] for r in service.requests), service.requests
        state = fixture_state(upstream)
        calls = [c for c in state['calls'] if c['kind'] == 'create']
        assert len(calls) == (1 if outcome == 'success' else 0), calls
        if calls:
            assert calls[0]['cwd'] == WHERE and calls[0]['text'] == FIRST and calls[0]['agent'] == 'fake', calls
        assert not any(r['path'].endswith('/search') for r in service.requests), service.requests
        creates = [r for r in service.requests if r['method'] == 'POST' and r['path'] == '/api/v1/agents/fake/sessions']
        assert len(creates) == 1, creates
        measurement.update(passed=True, create_requests=len(creates), fixture_creates=len(calls), fixture=state)
        print(f'{p.label} CREATE_REQUESTS=1 COMPLETED=PASS', flush=True)
    finally:
        if service:
            service.closing = True
            service.release.set()
        p.stop()
        if service:
            service.stop()
            (args.output/(p.label+'-requests.json')).write_text(json.dumps(service.requests, indent=2))
        (args.output/(p.label+'-measurements.json')).write_text(json.dumps(measurement, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--after-only', action='store_true')
    parser.add_argument('--fakehub', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if not args.after_only and args.before is None:
        parser.error('--before required unless --after-only is set')
    args.output.mkdir(parents=True, exist_ok=True)
    args.fakehub = args.fakehub.resolve()
    phases = [('after', args.binary)] if args.after_only else [('before', args.before), ('after', args.binary)]
    for phase, binary in phases:
        for theme in ('black', 'white'):
            for outcome in (('success',) if phase == 'before' else ('success', 'failure')):
                capture(args, phase, binary.resolve(), theme, outcome)
        print(f'DESKTOP_HUB_NEWCHAT_PENDING_{phase.upper()}=PASS', flush=True)


if __name__ == '__main__':
    main()
