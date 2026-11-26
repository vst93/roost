#!/usr/bin/env python3
"""Hub and Hermes Test lifecycles in real GTK windows; isolated config and loopback only.

The fixture gates only requests made after Settings opens, separating startup
reads from explicit tests. Both request and response ledgers survive failures.
"""
import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib import import_module
import json
import re
from pathlib import Path
import threading
import socketserver
import subprocess
import time

from PIL import Image, ImageChops

local = import_module('desktop-local-newchat-pending')
ink, column, fields = local.ink, local.column, local.fields
screen, ocr, point = local.screen, local.ocr, local.point


class Fixture:
    def __init__(self, outcome, failure_path='/api/v1/sessions', title=''):
        self.title = title
        self.outcome = outcome
        self.failure_path = failure_path
        self.session_count = 7
        self.token = 'isolated-v34-token'
        self.armed = False
        self.conversations, self.busy, self.feed, self.write_gate = False, True, [], None
        self.requests = []
        self.entered, self.release = threading.Event(), threading.Event()
        fixture = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                path = self.path.split('?')[0]
                entry = dict(path=path, explicit=fixture.armed,
                             endpoint=self.headers.get('Host'), started=time.monotonic(),
                             credential_matches=(self.headers.get('X-Hermes-Session-Token', '') == fixture.token)
                             if path == '/api/sessions' else (self.headers.get('Authorization', '') ==
                                                 'Bearer '+fixture.token) if path == '/api/v1/sessions' else None)
                if getattr(fixture, 'creation', False): entry['credential_matches'] = self.headers.get('Authorization', '') == 'Bearer '+fixture.token
                fixture.requests.append(entry)
                status, body = 200, {}
                if path == '/healthz':
                    body = {'ok': True}
                elif path == '/api/v1/agents':
                    body = {'agents': [dict(name=n, send=True, terminal=True, keys=getattr(fixture, 'keys', True)) for n in ('fake', 'other')] if getattr(fixture, 'terminal', False) else [dict(name='fake', send=getattr(fixture, 'send_allowed', True), interrupt=getattr(fixture, 'interrupt_allowed', fixture.conversations))] if fixture.title else []}
                    if getattr(fixture, 'inline', False): body = {'agents': [dict(name=n, send=True, interrupt=True, search=True) for n in ('fake', 'other')]}
                    if getattr(fixture, 'creation', False): body = {'agents': [dict(name=n, primary=n == 'fake', send=True, new=True, search=True) for n in ('fake', 'other')]}
                elif path.endswith('/search'):
                    body = {'hits': [], 'count': 0}
                elif path == '/api/v1/sessions':
                    body = {'sessions': [dict(id=local.STORED, agent='fake', title=fixture.title, cwd='/tmp', message_count=1, status='idle')] if fixture.title else [], 'count': 1 if fixture.title else fixture.session_count}
                    if fixture.conversations: body['count'] = 2; body['sessions'].append(dict(id=local.STORED if getattr(fixture, 'terminal', False) else 'other-session', agent='other' if getattr(fixture, 'terminal', False) or getattr(fixture, 'inline', False) else 'fake', title='Chat B', cwd='/tmp', message_count=1, status='idle'))
                elif fixture.conversations and path == '/api/v1/events':
                    time.sleep(.2)
                    body = ''.join(f'id: {i+1}\nevent: {e[0]}\ndata: '+json.dumps(dict(type=e[0], session_id=e[1], text='turn'))+'\n\n' for i, e in enumerate(fixture.feed) if i+1 > int(self.headers.get('Last-Event-ID', '0')))
                elif getattr(fixture, 'terminal', False) and path.endswith('/screen'):
                    body = dict(text=getattr(fixture, 'screen_text', 'SCREEN_B' if '/other/' in path else 'SCREEN_A'), lines=200); status = getattr(fixture, 'screen_status', 200)
                    entry['screen_text'] = body['text']
                    gate = getattr(fixture, 'screen_gate', None)
                    if gate: gate[0].set(); gate[1].wait(30)
                elif fixture.title and path.endswith('/transcript'):
                    body = dict(events=[dict(id=1, role='user', type='user_message', text=('Chat B' if 'other-session' in path or '/other/' in path else fixture.title)+' transcript')])
                elif fixture.title and path == '/api/v1/approvals':
                    rows = [dict(request_id='old-request', session_id=local.STORED, kind='approval', prompt=fixture.pending_prompt, choices=['once', 'deny'])] if getattr(fixture, 'pending_prompt', '') else []
                    rows = getattr(fixture, 'pending_rows', rows)
                    body = dict(approvals=rows, count=len(rows)); entry['pending_count'] = len(rows)
                    status = getattr(fixture, 'approval_status', 200)
                    gate = getattr(fixture, 'approval_gate', None)
                    if gate:
                        fixture.approval_gate = None; gate[0].set(); gate[1].wait(30)
                elif path == '/api/sessions':
                    body = {'sessions': [dict(id=f'fixture-{i}', title=f'Session {i}')
                                         for i in range(fixture.session_count)], 'total': fixture.session_count}
                else:
                    status = 404
                if path == '/api/v1/agents':
                    status = getattr(fixture, 'cap_status', 200)
                    gate = getattr(fixture, 'cap_gate', None)
                    if gate: fixture.cap_gate = None; gate[0].set(); gate[1].wait(60)
                    if status == 0: self.connection.shutdown(2); self.connection.close(); entry['network_failure'] = True; return
                if entry['explicit'] and (path == fixture.failure_path or (fixture.title and path == '/api/v1/approvals')):
                    fixture.entered.set()
                    if not fixture.release.wait(30):
                        status = 504
                    else:
                        status = int(fixture.outcome)
                if fixture.title:
                    entry['credential_matches'] = self.headers.get('Authorization', '') == 'Bearer '+fixture.token
                    if not entry['credential_matches']: status = 401
                if status != 200:
                    body = {'error': {'code': 'unavailable',
                                      'command': 'roostd serve --agent hermes'}}
                if path == '/api/v1/agents' and status != 200: body['error']['message'] = 'CAPABILITY_ORIGINAL_REFUSAL'
                entry.update(status=status, response_count=body.get('count', body.get('total')) if isinstance(body, dict) else None,
                             finished=time.monotonic())
                data = body.encode() if isinstance(body, str) else json.dumps(body).encode()
                self.send_response(status)
                self.send_header('Content-Type', 'text/event-stream' if path == '/api/v1/events' else 'application/json')
                self.send_header('Content-Length', str(len(data)))
                self.end_headers()
                try:
                    self.wfile.write(data)
                except (BrokenPipeError, ConnectionResetError):
                    entry['disconnected'] = True

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers.get('Content-Length', '0'))) or b'{}')
                matched = self.headers.get('Authorization', '') == 'Bearer '+fixture.token
                entry = dict(path=self.path, method='POST', cwd=body.get('cwd'), text=body.get('text'), keys=body.get('keys'), credential_matches=matched, answer_body=body.get('answers'), answer_kind=next((k for k in ('choice', 'answers', 'value') if k in body), ''), answer_matches=body in ({'choice': 'once'}, {'answers': {'q1': 'STAGING'}}, {'answers': {'q2': 'NEXT'}}, {'value': 'VALUE_A'}))
                fixture.requests.append(entry)
                gate = fixture.write_gate
                if gate: gate[0].set(); gate[1].wait(30)
                status = (503 if body.get('text') == 'FAIL_A' else 502 if body.get('text') == 'QUEUE_A' and fixture.busy else 200) if matched else 401
                if getattr(fixture, 'queue_mode', False): status = (502 if fixture.busy else fixture.send_status) if matched else 401
                if getattr(fixture, 'reply_mode', False): status = fixture.send_status
                if self.path.endswith('/keys'): status = getattr(fixture, 'key_status', 200)
                if '/approvals/' in self.path:
                    status = getattr(fixture, 'answer_status', 200)
                    if status == 404: fixture.pending_rows = []
                entry['status'] = status
                data = json.dumps({'error': {'message': 'a turn is already running'}} if status == 502 else ({'screen': {'text': getattr(fixture, 'key_screen', 'KEYS_A'), 'lines': 200}} if status == 200 else {'error': {'message': 'workspace mismatch'}}) if self.path.endswith('/keys') else {}).encode()
                if getattr(fixture, 'reply_mode', False) and status != 200:
                    if status == 0: self.connection.shutdown(2); self.connection.close(); entry['network_failure'] = True; return
                    data = json.dumps({'error': {'message': getattr(fixture, 'reply_error', 'REPLY_ORIGINAL_REFUSAL')}}).encode()
                if '/approvals/' in self.path and status != 200: data = json.dumps({'error': {'message': 'Original refusal'}}).encode()
                if getattr(fixture, 'creation', False) and self.path.split('?')[0].endswith('/sessions'):
                    status = getattr(fixture, 'create_status', 201) if matched else 401
                    entry['status'] = status
                    if status == 0: self.connection.shutdown(2); self.connection.close(); entry['network_failure'] = True; return
                    data = json.dumps({'session_id': local.STORED, 'events': []} if status == 201 else {'error': {'message': 'CREATE_REFUSED'}}).encode()
                self.send_response(status); self.send_header('Content-Length', str(len(data))); self.end_headers()
                try: self.wfile.write(data)
                except (BrokenPipeError, ConnectionResetError): entry['disconnected'] = True


        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.port = self.server.server_port
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def count(self):
        return sum(r['explicit'] and r['path'] == self.failure_path for r in self.requests)

    def stop(self):
        self.release.set()
        if self.write_gate: self.write_gate[1].set()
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
    barrier = commands.parent/'asuka-dump.txt'
    barrier.unlink(missing_ok=True)
    # snap writes the tree BEFORE sleeping 400ms in GTK's main loop. The next
    # dump calls settle() after that sleep, acknowledging processed input.
    time.sleep(.15)
    temporary.write_text('snap '+str(shot)+'\ndump\n')
    temporary.replace(commands)
    deadline = time.monotonic()+5
    while not barrier.exists() and time.monotonic() < deadline:
        time.sleep(.05)
    assert dump.is_file() and barrier.is_file(), ('native snapshot missing', dump)
    tree = dump.read_text()
    inputs = [line.strip() for line in tree.splitlines() if 'TextField ' in line]
    credential_matches = len(inputs) > 1 and inputs[1].endswith(json.dumps(p.token))
    # GTK debugging prints secure fields in plaintext. Retain the URL only;
    # credential checks are boolean and every other input is redacted on disk.
    barrier.unlink()  # plain-text dump is only an acknowledgement, not evidence
    for path in (dump,):
        rows, first = path.read_text().splitlines(), True
        for i, line in enumerate(rows):
            if 'TextField ' in line:
                if not first:
                    rows[i] = line.split(' "')[0]+' "[REDACTED]"'
                first = False
        path.write_text('\n'.join(rows)+'\n')
    tree = dump.read_text()
    lines = tree.splitlines()
    labels = [i for i, line in enumerate(lines) if 'Text ' in line and
              line.endswith(json.dumps(getattr(p, 'test_label', 'Test connection'), ensure_ascii=False)) and 'unmapped' not in line]
    assert len(labels) == 1, labels
    buttons = [line.strip() for line in lines[:labels[0]] if 'a11y(role=button)' in line]
    assert buttons, 'native Test button missing'
    focused = [line.strip() for line in tree.splitlines() if ' focused' in line]
    return dict(tree=str(dump), button=buttons[-1], focused=focused,
                url=inputs[0].split(' "')[-1].removesuffix('"') if inputs else '',
                credential_matches=credential_matches,
                draft_matches=[(json.loads(line[line.index(' "')+1:]) if ' "' in line else '') == value for line, value in
                               zip(inputs[-(3 if getattr(p, "queue_edit_label", "") and json.dumps(p.queue_edit_label, ensure_ascii=False) in tree else 2):] if getattr(p, "composer_inputs", False) else inputs, getattr(p, "expected_fields", []))]), tree


def capture(args, theme, outcome, failure_path='/api/v1/sessions'):
    suffix = '-health' if failure_path == '/healthz' else ''
    p = ink.Probe(args.output, f'{args.phase}-{theme}-{outcome}{suffix}', args.binary)
    service = Fixture(outcome, failure_path)
    services = [service, Fixture('200', failure_path)]
    result = dict(phase=args.phase, theme=theme, outcome=outcome,
                  failure_path=failure_path, passed=False, visual_review='required', rounds=[])
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'):
                p.env.pop(key)
        p.port, p.token = service.port, service.token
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
        original_url = f'http://127.0.0.1:{service.port}'
        service.armed = True
        # Each case exercises both recovery methods after its original result.
        # The second and fourth rounds must display success, clearing any fix.
        # Use Space for the keyboard path; Return is also tested below while
        # waiting. A visible outline alone does not prove native key focus.
        rounds = [('initial', outcome, 'mouse'), ('mouse-retry', '200', 'mouse'),
                  ('keyboard-initial', outcome, 'space'), ('keyboard-retry', '200', 'space'),
                  ('new-address', '200', 'mouse')]
        if args.phase == 'before':
            rounds = rounds[:1]
        for index, (name, response, activation) in enumerate(rounds):
            if index == 4:
                service = services[1]
                service.armed = True
            stage = dict(name=name, response=int(response), activation=activation)
            result['rounds'].append(stage)
            service.outcome = response
            service.session_count = (7, 11, 13, 17, 19)[index]
            stage['expected_visible_count'] = service.session_count if response == '200' else None
            service.release.clear()
            service.entered.clear()
            completed = service.count()
            if activation == 'mouse':
                fields.click(p, test)
            else:
                # Begin at the observed native focus, never a presumed click.
                stage['back_tab_focus'] = []
                for step in range(4):
                    ink.run(['xdotool', 'key', '--clearmodifiers', 'shift+Tab'], env=p.env)
                    focus, _ = native_frame(p, name+'-back-'+str(step))
                    stage['back_tab_focus'].append(focus)
                    if any('TextField' in s for s in focus['focused']):
                        break
                assert any('TextField' in s for s in focus['focused']), stage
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
            assert ' focused' in stage['pending_focus']['button'], stage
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
            if index == 0:
                stage['edit_attempts'] = []
                for field, y in (('url', 341), ('token', 439)):
                    fields.click(p, (550, y))
                    ink.run(['xdotool', 'type', '--clearmodifiers', 'BLOCKED'], env=p.env)
                    focus, _ = native_frame(p, name+'-attempt-'+field)
                    stage['edit_attempts'].append(focus)
                held = stage['edit_attempts'][-1]
                assert (held['url'] == original_url and held['credential_matches']) == (args.phase == 'after'), stage
                stage['fields_frame'] = str(screen(p, wid, name+'-fields'))
                fields.click(p, test)
                if args.phase == 'after':
                    stage['locked_tabs'] = []
                    for step in range(2):
                        ink.run(['xdotool', 'key', '--clearmodifiers', 'shift+Tab'], env=p.env)
                        focus, _ = native_frame(p, name+'-locked-tab-'+str(step))
                        stage['locked_tabs'].append(focus)
                        assert not any('TextField' in s for s in focus['focused']), stage
                    fields.click(p, test)
            service.release.set()
            time.sleep(.5)
            done = screen(p, wid, name+'-done')
            stage['done_frame'] = review_frame(done)
            stage['done_focus'], done_tree = native_frame(p, name+'-done')
            assert ' focused' in stage['done_focus']['button'], stage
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
            if args.phase == 'after' and index in (2, 3):
                field, value = (('token', service.token+'-edited') if index == 2 else
                                ('url', f'http://127.0.0.1:{services[1].port}'))
                fields.click(p, (550, 439 if field == 'token' else 341))
                focused, _ = native_frame(p, name+'-edit-focus')
                assert any('TextField' in s for s in focused['focused']), focused
                ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
                ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', value], env=p.env)
                if field == 'token':
                    p.token = service.token = services[1].token = value
                edited, tree = native_frame(p, name+'-edited')
                stage['edited'] = edited
                assert 'answered ·' not in tree and 'roostd serve --agent hermes' not in tree, tree
                assert tree.count('Not tested yet.') == 2, tree
                assert edited['credential_matches'], edited
                if field == 'url':
                    assert edited['url'] == value, edited
                stage['edited_frame'] = str(screen(p, wid, name+'-edited'))
        requests = [r for source in services for r in source.requests]
        result['total_requests'] = sum(source.count() for source in services)
        endpoints = {r['endpoint'] for r in requests if r['explicit']}
        expected_endpoints = services if args.phase == 'after' else services[:1]
        assert endpoints == {f'127.0.0.1:{s.port}' for s in expected_endpoints}, endpoints
        result['endpoints'] = sorted(endpoints)
        result['expected_total_requests'] = 5 if args.phase == 'after' else 1
        assert result['total_requests'] == result['expected_total_requests'], result
        if args.phase == 'after':
            expected_paths = []
            for _, response, _ in rounds:
                expected_paths.append('/healthz')
                if failure_path != '/healthz' or response == '200':
                    expected_paths.append('/api/v1/sessions')
            paths = [r['path'] for r in requests if r['explicit']]
            assert paths == expected_paths, paths
            assert all(r['credential_matches'] for r in requests if r['path'] == '/api/v1/sessions'), requests
            result['request_paths'] = paths
        result['passed'] = True
        print(f"CASE={p.label} PASS rounds={len(rounds)} requests={result['total_requests']}", flush=True)
        return result
    finally:
        for source in services:
            source.release.set()
        p.stop()
        for source in services:
            source.stop()
        requests = [r for source in services for r in source.requests]
        (args.output/(p.label+'-requests.json')).write_text(json.dumps(requests, indent=2)+'\n')
        (args.output/(p.label+'-measure.json')).write_text(json.dumps(result, indent=2)+'\n')


def native_rect(p, tree, label):
    stack, occurrence = [], 0
    for line in tree.splitlines():
        match = re.match(r'( *)(\d+) \w+ \[(-?\d+),(-?\d+) (\d+)x(\d+)\]', line)
        if not match:
            continue
        indent, _, x, y, w, h = match.groups()
        while stack and stack[-1][0] >= len(indent):
            stack.pop()
        x, y = int(x)+sum(v[1] for v in stack), int(y)+sum(v[2] for v in stack)
        selected = line.endswith(json.dumps(label, ensure_ascii=False))
        if isinstance(label, tuple) and re.search(r"\d+ "+label[0]+r" ", line):
            selected = occurrence == label[1]
            occurrence += 1
        if selected:
            return (x+p.offset[0], y+p.offset[1], x+int(w)+p.offset[0], y+int(h)+p.offset[1])
        stack.append((len(indent), int(match[3]), int(match[4])))
    raise AssertionError(('native label missing', label))


def capture_hermes(args, theme, outcome):
    p = ink.Probe(args.output, f'{args.phase}-hermes-{theme}-{outcome}', args.binary)
    services = [Fixture(outcome, '/api/sessions'), Fixture('200', '/api/sessions')]
    service, hub = services[0], Fixture('200')
    lang = 'zh' if theme == 'white' and args.phase == 'after' else 'en'
    catalog = json.loads((Path(__file__).resolve().parents[2]/f'app/locales/{lang}.json').read_text())
    result = dict(phase=args.phase, theme=theme, language=lang, outcome=outcome, passed=False, rounds=[])
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'):
                p.env.pop(key)
        p.port, p.token = hub.port, hub.token
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc['hermes'] = dict(url=f'http://127.0.0.1:{service.port}', token=service.token, auth='token', username='draft-user', password='draft-password')
        p.expected_fields = [doc['hub']['url'], hub.token, doc['hermes']['url'], service.token]
        doc['ui']['language'] = lang
        cfg.write_text(json.dumps(doc))
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display())
        commands = args.output/(p.label+'-commands')
        commands.mkdir()
        p.env.update(ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        if args.target in ('terminal-read', 'queue'): p.env['LD_PRELOAD'] = str(args.output/'meter.so')
        if switching: p.env['HERDR_SOCKET_PATH'] = str(args.output/(p.label+'-herdr.sock'))
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x2100x24' if args.target in ('conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop') else '1400x1600x24', '-nolisten', 'tcp'], 'xvfb')
        time.sleep(1)
        p.start(['openbox'], 'openbox')
        time.sleep(.5)
        proc = p.start([str(args.binary)], 'window')
        wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'windowsize', wid, '1280', '1500'], env=p.env)
        time.sleep(.4)
        def shot(name):
            ink.run(['xdotool', 'mousemove', '1250', '1450'], env=p.env)
            time.sleep(.15)
            return p.shot(wid, name)
        p.test_label = '设置' if lang == 'zh' else 'Settings'
        _, tree = native_frame(p, 'boot')
        w, h = map(int, re.search(r'\[0,0 (\d+)x(\d+)\]', tree).groups())
        sw, sh = Image.open(shot('boot')).size
        p.offset = ((sw-w)//2, sh-h-(sw-w)//2)
        def click_label(text, current):
            x, y, r, b = native_rect(p, current, text)
            fields.click(p, ((x+r)//2, (y+b)//2))
        click_label(p.test_label, tree)
        p.test_label = catalog['testLabel']
        _, tree = native_frame(p, 'settings')
        click_label(p.test_label, tree)
        _, tree = native_frame(p, 'hub-done')
        hub_line = catalog['testOk'].replace('{count}', '7')
        assert hub_line in tree, hub_line
        hub_requests = len(hub.requests)
        p.test_label = catalog['hermesTestLabel']
        _, tree = native_frame(p, 'ready')
        label = native_rect(p, tree, p.test_label)
        ready = shot('ready')
        service.armed = True
        rounds = [outcome] if args.phase == 'before' else [outcome, '200', '403' if outcome == '401' else outcome, '200', '200']
        for index, response in enumerate(rounds):
            if index == 2:
                service = services[1]
                service.armed = True
            baseline = shot(f'{index}-baseline')
            label = native_rect(p, tree, p.test_label)
            stage = dict(response=int(response), activation='mouse' if index < 2 else 'space')
            result['rounds'].append(stage)
            service.outcome, service.session_count = response, (7, 11, 13, 17, 19)[index]
            service.release.clear()
            service.entered.clear()
            completed = service.count()
            if index < 2:
                click_label(p.test_label, tree)
            else:
                for step in range(8):
                    ink.run(['xdotool', 'key', '--clearmodifiers', 'Tab'], env=p.env)
                    stage['activation_focus'], tree = native_frame(p, f'{index}-focus-{step}')
                    if ' focused-visible' in stage['activation_focus']['button']:
                        break
                assert ' focused-visible' in stage['activation_focus']['button'], stage
                baseline = shot(f'{index}-focus')
                ink.run(['xdotool', 'key', '--clearmodifiers', 'space'], env=p.env)
            assert service.entered.wait(3), 'Hermes request missing'
            stage['pending_focus'], tree = native_frame(p, f'{index}-pending')
            stage['pending_frame'] = str(shot(f'{index}-pending'))
            stage['changed_pixels'] = changed(baseline, stage['pending_frame'], label)
            assert catalog['pending'] in tree
            for _ in range(3):
                click_label(p.test_label, tree)
            stage['after_mouse'] = service.count()-completed
            ink.run(['xdotool', 'key', '--clearmodifiers', 'space', 'Return', 'space'], env=p.env)
            time.sleep(.3)
            stage['after_keyboard'] = service.count()-completed
            if args.phase == 'after':
                assert stage['after_mouse'] == stage['after_keyboard'] == 1, stage
                assert stage['changed_pixels'] > 0 and ' focused' in stage['pending_focus']['button'], stage
            if index == 0:
                for field in (2, 3):
                    click_label(('TextField', field), tree)
                    ink.run(['xdotool', 'type', '--clearmodifiers', 'BLOCKED'], env=p.env)
                x, y, r, b = native_rect(p, tree, ('Segmented', 0))
                fields.click(p, (r-15, (y+b)//2))
                stage['locked_draft'], tree = native_frame(p, 'locked-draft')
                locked = all(stage['locked_draft']['draft_matches'])
                assert locked == (args.phase == 'after'), stage
                assert (catalog['hermesPasswordHelp'] not in tree) == (args.phase == 'after')
                stage['locked_frame'] = str(shot('locked-draft'))
                if args.phase == 'after':
                    click_label(p.test_label, tree)
                    ink.run(['xdotool', 'key', '--clearmodifiers', 'shift+Tab'], env=p.env)
                    stage['locked_tab'], tree = native_frame(p, 'locked-tab')
                    assert not any('TextField' in row or 'Segmented' in row for row in stage['locked_tab']['focused'])
                    click_label(p.test_label, tree)
            service.release.set()
            time.sleep(.5)
            stage['done_focus'], tree = native_frame(p, f'{index}-done')
            stage['done_frame'] = str(shot(f'{index}-done'))
            expected = catalog['testOk'].replace('{count}', str(service.session_count)) if response == '200' else catalog[
                'hermesTestRefused' if response in ('401', '403') else 'hermesTestUnavailable' if response == '503' else 'hermesTestHTTPFailed'].replace('{status}', response)
            assert expected in tree and hub_line in tree, expected
            stage['native_status'] = expected
            stage['restored_pixels'] = changed(baseline, stage['done_frame'], label)
            # Retain the pixel measurement for review. Exact equality also
            # measures GTK focus paint; recovery is the native focused target,
            # the new status above, and the next real request in the ledger.
            if args.phase == 'after':
                assert ' focused' in stage['done_focus']['button'], stage
            entries = [r for r in service.requests if r['explicit']][completed:]
            assert all(r.get('status') == int(response) and r['credential_matches'] for r in entries), entries
            assert len(hub.requests) == hub_requests, hub.requests
            if args.phase == 'after' and index in (0, 1, 2, 3):
                if index in (0, 3):
                    x, y, r, b = native_rect(p, tree, ('Segmented', 0))
                    fields.click(p, (r-15, (y+b)//2))
                    p.expected_fields[3:] = ['draft-user', 'draft-password'] if index == 0 else ['edited-user', 'edited-password']
                    account, tree = native_frame(p, f'{index}-account')
                    assert 'focusable' not in account['button'] and catalog['hermesTestAccount'] in tree
                    assert all(account['draft_matches']) and len(account['draft_matches']) == 5
                    if index == 0:
                        for field, value in ((3, 'edited-user'), (4, 'edited-password')):
                            click_label(('TextField', field), tree)
                            ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
                            ink.run(['xdotool', 'type', '--clearmodifiers', value], env=p.env)
                            p.expected_fields[field] = value
                        account, tree = native_frame(p, 'account-edited')
                        assert all(account['draft_matches'])
                    click_label(p.test_label, tree)
                    time.sleep(.2)
                    assert service.count() == completed+1
                    stage['account_frame'] = str(shot(f'{index}-account'))
                    fields.click(p, (x+15, (y+b)//2))
                    p.expected_fields[3:] = [service.token]
                    auto, tree = native_frame(p, f'{index}-auto')
                    assert catalog['hermesTokenHelpAuto'] in tree and all(auto['draft_matches'])
                    fields.click(p, (x+90, (y+b)//2))
                else:
                    field = 2 if index == 1 else 3
                    value = f'http://127.0.0.1:{services[1].port}' if field == 2 else service.token+'-edited'
                    click_label(('TextField', field), tree)
                    ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
                    ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', value], env=p.env)
                    p.expected_fields[field] = value
                    if field == 3:
                        for source in services:
                            source.token = value
                stage['edited'], tree = native_frame(p, f'{index}-edited')
                assert catalog['testIdle'] in tree and hub_line in tree
                assert tree.count(hub_line) == 1 and all(stage['edited']['draft_matches'])
                assert catalog['hermesTokenHelp'] in tree
                stage['edited_frame'] = str(shot(f'{index}-edited'))
        total = sum(source.count() for source in services)
        assert total == (5 if args.phase == 'after' else 1), total
        result.update(passed=True, hermes_requests=total, hub_requests_unchanged=True)
        print(f"CASE={p.label} PASS rounds={len(rounds)} requests={total}", flush=True)
        return result
    finally:
        for source in services:
            source.release.set()
        p.stop()
        for source, name in ((services[0], "hermes"), (services[1], "hermes-new"), (hub, "hub")):
            source.stop()
            (args.output/(p.label+'-'+name+'-requests.json')).write_text(json.dumps(source.requests, indent=2)+'\n')
        (args.output/(p.label+'-measure.json')).write_text(json.dumps(result, ensure_ascii=False, indent=2)+'\n')


class IndependentHerdr:
    def __init__(self, path):
        self.requests = []
        owner = self
        class Handler(socketserver.StreamRequestHandler):
            def handle(self):
                call = json.loads(self.rfile.readline())
                owner.requests.append(call['method'])
                result = dict(type='agent_list', agents=[dict(pane_id=getattr(owner, 'pane', 'w1:p1'), agent='pi', agent_status='working', terminal_title='Independent pane', cwd='/tmp')])
                if call['method'] == 'agent.read': result = dict(type='agent_read', read=dict(text='Independent pane transcript'))
                self.wfile.write((json.dumps(dict(jsonrpc='2.0', id=call['id'], result=result))+'\n').encode())
        self.server = socketserver.ThreadingUnixStreamServer(str(path), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True); self.thread.start()
    def stop(self):
        self.server.shutdown(); self.server.server_close(); self.thread.join(timeout=3)


class ReconnectFixture(local.Fixture):
    def __init__(self, title):
        self.title, self.token, self.requests, self.delayed = title, 'isolated-v34-token', [], False
        super().__init__('success')
    async def websocket(self, request):
        if not getattr(self, 'inline', False): return await super().websocket(request)
        matched = request.query.get('token') == self.token
        ws = local.web.WebSocketResponse(); await ws.prepare(request)
        await ws.send_json(dict(jsonrpc='2.0', method='gateway.ready'))
        async for message in ws:
            frame = json.loads(message.data); method = frame.get('method'); result = {}
            if method == 'session.active_list': result = dict(sessions=[dict(id=local.RUNTIME, session_key=local.STORED, status='waiting')])
            if method == 'session.events.since':
                result = dict(open_requests=[dict(id=r['request_id'], method=r['kind'], params=dict(command=r['prompt'], choices=r.get('choices', []), questions=[dict(qid=q['id'], question=q['question'], choices=q['choices']) for q in r.get('questions', [])])) for r in self.pending_rows])
            entry = dict(method=method, credential_matches=matched)
            if method == 'request.answer':
                entry.update(frame['params']); self.requests.append(entry)
                gate = getattr(self, 'write_gate', None)
                if gate: gate[0].set(); await local.asyncio.to_thread(gate[1].wait, 30)
                status = getattr(self, 'answer_status', 200); entry['status'] = status
                if status == 404: self.pending_rows = []
                result = dict(status='expired' if status == 404 else 'ok')
            reply = dict(jsonrpc='2.0', id=frame['id'], result=result)
            if not matched or (method == 'request.answer' and entry['status'] == 503):
                reply.pop('result'); reply['error'] = dict(code=-32000, message='Original refusal')
            try: await ws.send_json(reply)
            except (ConnectionResetError, RuntimeError): entry['disconnected'] = True
        return ws

    async def get(self, request):
        matched = request.headers.get('X-Hermes-Session-Token', '') == self.token
        entry = dict(path=request.path, credential_matches=matched, status=200 if matched else 401, started=time.monotonic())
        self.requests.append(entry)
        if self.delayed and request.path == '/api/sessions':
            self.entered.set()
            await local.asyncio.to_thread(self.release.wait, 20)
        entry['finished'] = time.monotonic()
        if not matched: return local.web.json_response({}, status=401)
        if request.path == '/api/sessions':
            return local.web.json_response(dict(sessions=[dict(id=local.STORED, title=self.title, message_count=2, is_active=True)], total=1))
        if request.path.endswith('/messages'):
            return local.web.json_response(dict(messages=[dict(id=1, role='user', content=self.title+' transcript')]))
        return local.web.json_response({}, status=404)


def reconnect(p, args, services, catalog, result, click, snap, edit, saved):
    old, new, hub, herdr = services
    def shot(name):
        snap(name)
        return Path(p.out/(p.label+'-'+name+'-native.png.txt')).read_text()
    def settings():
        click(catalog['settingsTitle']); p.test_label = catalog['saveLabel']; shot('settings')
    def done(name):
        click(catalog['done']); p.test_label = catalog['settingsTitle']; return shot(name)
    time.sleep(1); assert old.title in shot('old-list')
    assert 'Independent pane' in shot('herdr-list')
    click(old.title); tree = shot('old-chat'); assert old.title+' transcript' in tree
    field = tree.count('TextField ')-1
    click(('TextField', field)); ink.run(['xdotool', 'type', '--clearmodifiers', 'old-unsent-draft'], env=p.env)
    settings(); disk = saved('unchanged-save')
    edit(2, f'http://127.0.0.1:{new.port}'); shot('unsaved')
    tree = done('discarded'); assert old.title+' transcript' in tree and not new.requests
    old.delayed = True; assert old.entered.wait(8), 'old read never entered delay'
    settings(); edit(2, f'http://127.0.0.1:{new.port}'); saved('new-address')
    tree = done('switched')
    if args.phase == 'before':
        assert old.title+' transcript' in tree and not new.requests, 'parent no longer reproduces stale connection'
        result.update(passed=True, stale_connection=True)
        return result
    assert new.title in tree and old.title+' transcript' not in tree
    assert catalog['hermesConnectionChanged'] in tree
    assert not any(r['path'].endswith('/messages') for r in new.requests), 'old id read on new service'
    old.delayed = False; old.release.set(); time.sleep(.5)
    tree = shot('old-response-released'); assert old.title not in tree and new.title in tree
    click(new.title); tree = shot('new-chat'); assert new.title+' transcript' in tree
    assert all(r['credential_matches'] for r in new.requests)
    new.token = 'rotated-v38-token'; time.sleep(5.5); shot('token-expired')
    assert any(r['status'] == 401 for r in new.requests)
    settings(); edit(3, new.token); saved('new-token')
    boundary = len(new.requests); tree = done('token-recovered')
    assert catalog['hermesConnectionChanged'] in tree and new.title+' transcript' not in tree
    assert new.requests[boundary:] and all(r['credential_matches'] for r in new.requests[boundary:])
    assert not any(r['path'].endswith('/messages') for r in new.requests[boundary:])
    click(new.title); assert new.title+' transcript' in shot('token-reselected')
    settings(); edit(2, f'http://127.0.0.1:{old.port}')
    cfg = p.config/'roost/settings.json'; blocked = Path(str(cfg)+'.tmp'); blocked.mkdir(); (blocked/'occupied').touch()
    click(catalog['saveLabel']); shot('failed-save'); tree = done('failed-done')
    assert new.title+' transcript' in tree, 'failed Save changed selection'
    assert hub.requests and all(r['credential_matches'] for r in hub.requests if r['path'] == '/api/v1/sessions')
    assert catalog['sourceHerdr'] in tree and 'Independent pane' in tree
    assert len(herdr.requests) > 1 and set(herdr.requests) == {'agent.list'}
    assert all(f['method'] not in ('prompt.submit', 'session.create') for source in (old, new) for f in source.frames)
    result.update(passed=True, unsaved_preserved=True, failed_save_preserved=True, old_response_ignored=True,
                  same_id_isolated=True, token_recovered=True, hub_independent=True, herdr_visible=True, herdr_reads=len(herdr.requests), writes=0)
    return result


def reconnect_hub(p, args, services, catalog, result, click, snap, edit, saved):
    old, new, hermes, herdr = services
    def shot(name):
        snap(name); return Path(p.out/(p.label+'-'+name+'-native.png.txt')).read_text()
    def settings():
        click(catalog['settingsTitle']); p.test_label = catalog['saveLabel']; shot('settings')
    def done(name):
        click(catalog['done']); p.test_label = catalog['settingsTitle']; return shot(name)
    def reads(service): return [r for r in service.requests if r['path'].endswith('/transcript')]
    def send(marker):
        tree = shot(marker+'-ready'); click(('TextField', tree.count('TextField ')-1))
        ink.run(['xdotool', 'type', '--clearmodifiers', marker], env=p.env)
        shot(marker+'-draft'); click(catalog['sendLabel']); shot(marker+'-sent')
        writes = [r for r in new.requests if r.get('method') == 'POST']
        assert writes[-1]['text'] == marker and writes[-1]['credential_matches'], writes
    assert old.title in shot('old-list')
    click(old.title); assert old.title+' transcript' in shot('old-chat')
    settings(); saved('unchanged'); edit(0, f'http://127.0.0.1:{new.port}'); shot('unsaved')
    assert old.title+' transcript' in done('discarded') and not new.requests
    click(catalog['refreshTranscript']); assert old.title+' transcript' in shot('unchanged-refresh')
    old.armed = True; old.pending_prompt = 'Old approval'; old.failure_path = f'/api/v1/agents/fake/sessions/{local.STORED}/transcript'
    click(catalog['approvalRefresh']); shot('old-approval-pending')
    click(catalog['refreshTranscript']); assert old.entered.wait(3)
    settings(); edit(0, f'http://127.0.0.1:{new.port}'); saved('new-address'); new.armed = True
    tree = done('switch-pending')
    if args.phase == 'before':
        assert reads(new), 'parent did not reuse old session id on new hub'
        result.update(passed=True, cross_service_read=True); return result
    assert catalog['hubConnectionChanged'] in tree and old.title not in tree and not reads(new)
    new.release.set(); time.sleep(.4); assert new.title in shot('new-list')
    old.armed = False; old.release.set(); time.sleep(.4); old.pending_prompt = ''
    tree = shot('late-old-released'); assert old.title not in tree and 'Old approval' not in tree and new.title in tree and not reads(new)
    assert any(r.get('pending_count') == 1 and r.get('status') == 200 for r in old.requests)
    click(new.title); assert new.title+' transcript' in shot('new-chat'); send('selected-new-hub')
    new.token = 'rotated-v39-token'; click(catalog['refreshTranscript']); shot('token-expired')
    assert any(r.get('status') == 401 for r in new.requests)
    settings(); edit(1, new.token); saved('new-token'); boundary = len(new.requests); count = len(reads(new))
    tree = done('token-recovered'); assert catalog['hubConnectionChanged'] in tree and len(reads(new)) == count
    assert new.requests[boundary:] and all(r['credential_matches'] for r in new.requests[boundary:])
    click(new.title); assert new.title+' transcript' in shot('token-reselected'); send('selected-new-token')
    settings(); edit(0, f'http://127.0.0.1:{old.port}')
    cfg = p.config/'roost/settings.json'; blocked = Path(str(cfg)+'.tmp'); blocked.mkdir(); (blocked/'occupied').touch()
    click(catalog['saveLabel']); shot('save-failed'); assert new.title+' transcript' in done('failed-done')
    (blocked/'occupied').unlink(); blocked.rmdir()
    old.armed = True; old.failure_path = '/api/v1/sessions'; old.outcome = '503'; old.token = new.token
    settings(); edit(0, f'http://127.0.0.1:{old.port}'); saved('offline-address')
    tree = done('offline'); assert catalog['offline'] in tree and ' transcript' not in tree and catalog['hubConnectionChanged'] in tree
    old.outcome = '200'; click(catalog['connect']); tree = shot('recovered-list')
    assert old.title in tree and ' transcript' not in tree
    for title in (hermes.title, 'Independent pane'):
        click(title); assert title+' transcript' in shot('independent-chat')
        settings(); edit(0, f'http://127.0.0.1:{new.port if title == hermes.title else old.port}'); saved('independent-save')
        assert title+' transcript' in done('independent-kept')
    click(old.title); assert old.title+' transcript' in shot('before-unreachable')
    with socketserver.socket.socket() as unused:
        unused.bind(('127.0.0.1', 0)); port = unused.getsockname()[1]
    settings(); edit(0, f'http://127.0.0.1:{port}'); saved('unreachable-address')
    tree = done('unreachable'); assert catalog['network'] in tree and ' transcript' not in tree
    settings(); edit(0, f'http://127.0.0.1:{new.port}'); saved('reachable-address')
    tree = done('reachable'); assert new.title in tree and ' transcript' not in tree
    writes = [r for source in (old, new) for r in source.requests if r.get('method') == 'POST']
    assert len(writes) == 2 and all(r['path'].split('?')[0] == f'/api/v1/agents/fake/sessions/{local.STORED}/send' for r in writes)
    assert not any(r.get('method') == 'POST' for r in old.requests)
    result.update(passed=True, same_id_isolated=True, token_recovered=True, failed_save_preserved=True, unsaved_preserved=True,
                  old_response_ignored=True, offline_recovered=True, unreachable_recovered=True, late_approval_ignored=True, local_targets_preserved=True, explicit_sends=len(writes))
    return result


def conversation_switch(p, args, services, catalog, result, click, snap, edit, saved):
    hub, replacement, hermes, _ = services
    local_b = ReconnectFixture('Replacement Hermes'); services.append(local_b)
    def shot(name):
        p.expected_fields = []
        return Path(snap(name)['tree']).read_text()
    def settings():
        click(catalog['settingsTitle']); p.test_label = catalog['saveLabel']; shot('settings')
        doc = json.loads((p.config/'roost/settings.json').read_text())
        p.expected_fields = [doc['hub']['url'], doc['hub']['token'], doc['hermes']['url'], doc['hermes']['token']]
    def done(name):
        click(catalog['done']); p.test_label = catalog['settingsTitle']; return shot(name)
    def connect(service, kind, name):
        settings(); edit(0 if kind == 'hub' else 2, f'http://127.0.0.1:{service.port}')
        edit(1 if kind == 'hub' else 3, service.token); saved(name); return done(name+'-done')
    def request(prompt, kind='approval', qid='q1', label='STAGING', id='same-id'):
        r = dict(request_id=id, session_id=local.STORED, kind=kind, prompt=prompt, choices=['once', 'deny'])
        if kind == 'clarify': r.update(choices=[], questions=[dict(id=qid, question=prompt, choices=[label, 'OTHER'])])
        return r
    def wait_for(text, name):
        for i in range(12):
            tree = shot(name+str(i))
            if text in tree: return tree
            time.sleep(.4)
        raise AssertionError(('missing question', text))
    def writes(service): return [r for r in service.requests if r.get('method') in ('POST', 'request.answer')]
    def publish(service, rows):
        service.pending_rows = rows
        if isinstance(service, Fixture): service.feed.append(('result', local.STORED))
    checks = []
    for kind, old, new in [('hub', hub, replacement), ('local', hermes, local_b)]:
        old.inline = new.inline = True; publish(old, [request('ORIGINAL_'+kind)]); publish(new, [request('REPLACEMENT_'+kind)])
        old.answer_status = new.answer_status = 200; new.token += '-replacement'
        settings(); done(kind+'-loaded'); wait_for('ORIGINAL_'+kind, kind+'-ready')
        old.write_gate = (threading.Event(), threading.Event()); gate = old.write_gate
        click('once'); assert gate[0].wait(5), kind
        click('once'); assert len(writes(old)) == 1, 'duplicate row answer'
        if args.phase == 'before':
            settings(); old.answer_status = 503; gate[1].set(); time.sleep(.4); tree = done(kind+'-lost')
            assert 'Original refusal' not in tree
            checks.append(dict(source=kind, completion_lost=True, writes=len(writes(old))))
            publish(old, []); old.write_gate = None; settings(); done(kind+'-cleared'); continue
        if kind == 'hub':
            click(old.title); tree = shot('card-waiting')
            assert tree.count(catalog['approvalAnswering'].replace('{choice}', 'once')) == 2, 'row and card do not share pending'
            x, y, r, b = native_rect(p, tree, ('Segmented', 0)); fields.click(p, (r-15, (y+b)//2)); tree = shot('row-filtered'); assert tree.count(catalog['approvalAnswering'].replace('{choice}', 'once')) == 1
            fields.click(p, ((x+r)//2, (y+b)//2)); tree = shot('row-unfiltered'); assert tree.count(catalog['approvalAnswering'].replace('{choice}', 'once')) == 2
            assert len(writes(old)) == 1
        connect(new, kind, kind+'-switch'); wait_for('REPLACEMENT_'+kind, kind+'-replacement')
        old.answer_status = 503; gate[1].set(); time.sleep(.4); old.write_gate = None
        tree = shot(kind+'-late-error'); assert 'Original refusal' not in tree and len(writes(new)) == 0
        connect(old, kind, kind+'-return'); tree = wait_for('Original refusal', kind+'-failed')
        assert 'ORIGINAL_'+kind in tree and len(writes(old)) == 1
        if kind == 'local': assert catalog['sendFailed'].replace('{reason}', 'Original refusal') not in tree
        time.sleep(.4); assert len(writes(old)) == 1, 'automatic retry'
        old.answer_status = 200; old.write_gate = (threading.Event(), threading.Event()); gate = old.write_gate
        click('once'); assert gate[0].wait(5)
        # Searching hides the original row while its accepted answer continues.
        index = 3 if kind == 'hub' else 0
        x, y, r, b = native_rect(p, shot(kind+'-before-search'), ('TextField', index))
        fields.click(p, ((x+r)//2, (y+b)//2))
        ink.run(['xdotool', 'type', '--clearmodifiers', 'pending'], env=p.env)
        ink.run(['xdotool', 'key', 'Return'], env=p.env); tree = shot(kind+'-search-hidden')
        assert 'Clear search' in tree if result['language'] == 'en' else catalog['searchClear'] in tree
        gate[1].set(); time.sleep(.4); old.write_gate = None
        click(catalog['searchClear']); tree = shot(kind+'-search-restored')
        assert len(writes(old)) == 2
        assert catalog['approvalAnswered'].replace('{choice}', 'once') in tree
        publish(old, [request('CLARIFY_'+kind, 'clarify')]); settings(); done(kind+'-clarify'); wait_for('CLARIFY_'+kind, kind+'-clarify-ready')
        old.write_gate = (threading.Event(), threading.Event()); gate = old.write_gate; click('STAGING'); assert gate[0].wait(5)
        publish(old, [request('NEXT_'+kind, 'clarify', 'q2', 'NEXT')])
        settings(); done(kind+'-new-question'); wait_for('NEXT_'+kind, kind+'-next-ready')
        old.answer_status = 503; gate[1].set(); time.sleep(.4); old.write_gate = None
        tree = shot(kind+'-old-result'); assert 'Original refusal' not in tree
        old.answer_status = 200; click('NEXT'); wait_for(catalog['clarifyAnswered'], kind+'-next-done')
        publish(old, [request('EXPIRED_'+kind, id='expired-id')]); old.answer_status = 404
        settings(); done(kind+'-expired'); wait_for('EXPIRED_'+kind, kind+'-expired-ready'); click('once')
        time.sleep(.5); tree = shot(kind+'-expired-gone'); assert 'EXPIRED_'+kind not in tree
        sent = writes(old); assert len(sent) == 5 and all(r['credential_matches'] and not r.get('disconnected') for r in sent)
        if kind == 'hub': assert all(r['path'].endswith('/same-id') for r in sent[:4]) and sent[2]['answer_body'] == {'q1': 'STAGING'} and sent[3]['answer_body'] == {'q2': 'NEXT'}
        else: assert sent[2]['result'] == {'answers': {'q1': 'STAGING'}} and sent[3]['result'] == {'answers': {'q2': 'NEXT'}}
        checks.append(dict(source=kind, writes=sent, scope=True, search_hidden=True, next_question=True, explicit_retry=True, expired=True))
        settings(); done(kind+'-finished')
    result.update(passed=True, checks=checks); return result


def reply_switch(p, args, services, tr, result, click, snap, edit_settings, saved):
    hub, replacement, _, _ = services
    hub.reply_mode, hub.send_status, hub.busy = True, 503, False
    replacement.token = 'isolated-v55-b'
    after = args.phase == 'after'
    def shot(name, draft=None):
        p.composer_inputs = draft is not None; p.expected_fields = [] if draft is None else ['', draft]
        state = snap(name)
        if draft is not None: assert state['draft_matches'][-1:] == [True], state
        return Path(state['tree']).read_text()
    def enter(value):
        tree = shot('input'); click(('TextField', tree.count('TextField ')-1))
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
        ink.run(['xdotool', 'type', '--clearmodifiers', value], env=p.env); shot('edited', value)
    def writes(): return [r for r in hub.requests if r.get('method') == 'POST']
    def connect(service, name):
        click(tr['settingsTitle']); p.test_label = tr['saveLabel']; shot('settings')
        doc = json.loads((p.config/'roost/settings.json').read_text())
        p.expected_fields = [doc['hub']['url'], doc['hub']['token'], doc['hermes']['url'], doc['hermes']['token']]
        edit_settings(0, f'http://127.0.0.1:{service.port}'); edit_settings(1, service.token); saved(name)
        click(tr['done']); p.test_label = tr['settingsTitle']; shot(name+'-done'); click(service.title); shot(name+'-opened')
    if args.target == 'stop': return stop_turns(p, args, hub, replacement, tr, result, click, shot, enter, writes, connect)
    click(hub.title); shot('opened'); enter('REQUEST_A')
    hub.write_gate = (threading.Event(), threading.Event()); gate = hub.write_gate
    click(tr['sendLabel']); assert gate[0].wait(5); enter('DRAFT_B'); tree = shot('pending', 'DRAFT_B')
    assert (tr['replyRequestPending'] in tree and 'REQUEST_A' in tree) == after
    gate[1].set(); time.sleep(.4); hub.write_gate = None; tree = shot('failed')
    assert '503' in tree; enter('DRAFT_C'); tree = shot('edited-failure', 'DRAFT_C')
    assert ('503' in tree) == after
    if not after:
        result.update(passed=True, missing_snapshot=True, editing_erased_failure=True); return result
    assert 'REQUEST_A' in tree and 'REPLY_ORIGINAL_REFUSAL' in tree
    assert tr['sendFailed'].replace('{reason}', '503 · REPLY_ORIGINAL_REFUSAL') not in tree
    wid = ink.run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], env=p.env).stdout.split()[0]
    ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=p.env); tree = shot('laptop-failure', 'DRAFT_C')
    assert native_rect(p, tree, tr['replyDiscard'])[3] < 900
    ink.run(['xdotool', 'key', 'Return'], env=p.env); click(tr['sendLabel']); shot('blocked'); assert len(writes()) == 1
    click(tr['settingsTitle']); ink.run(['xdotool', 'windowsize', wid, '1280', '2000'], env=p.env)
    p.test_label = tr['saveLabel']; shot('close-body'); click(tr['done']); p.test_label = tr['settingsTitle']; tree = shot('reopened')
    assert 'REPLY_ORIGINAL_REFUSAL' in tree
    connect(replacement, 'source-b'); enter('SOURCE_B_DRAFT'); assert tr['replyRequestFailed'] not in shot('b-clean')
    connect(hub, 'source-a'); tree = shot('restored', 'DRAFT_C'); assert 'REQUEST_A' in tree and 'REPLY_ORIGINAL_REFUSAL' in tree
    hub.send_allowed = False; click(tr['replyRetry']); tree = shot('revoked', 'DRAFT_C')
    assert tr['sendUnsupported'] in tree and 'REQUEST_A' in tree and len(writes()) == 1
    hub.send_allowed, hub.send_status = True, 200
    hub.write_gate = (threading.Event(), threading.Event()); gate = hub.write_gate
    x,y,r,b = native_rect(p, tree, tr['replyRetry'])
    ink.run(['xdotool', 'mousemove', str((x+r)//2), str((y+b)//2), 'click', '--repeat', '3', '--delay', '70', '1'], env=p.env)
    assert gate[0].wait(5); tree = shot('retry-pending', 'DRAFT_C'); assert 'REQUEST_A' in tree and len(writes()) == 2
    gate[1].set(); time.sleep(.4); hub.write_gate = None; tree = shot('success', 'DRAFT_C')
    assert tr['replyRequestFailed'] not in tree and tr['replyRequestPending'] not in tree
    hub.send_status = 0; click(tr['sendLabel']); tree = shot('disconnect', 'DRAFT_C'); assert tr['replyRequestFailed'] in tree
    enter('KEEP_DRAFT'); click(tr['replyDiscard']); tree = shot('discarded', 'KEEP_DRAFT')
    assert tr['replyRequestFailed'] not in tree and len(writes()) == 3
    connect(replacement, 'b-preserved'); shot('b-preserved', 'SOURCE_B_DRAFT')
    assert not any(r.get('method') == 'POST' for r in replacement.requests)
    assert [r['text'] for r in writes()] == ['REQUEST_A', 'REQUEST_A', 'DRAFT_C']
    assert all(r['credential_matches'] and '/agents/fake/sessions/'+local.STORED+'/send' in r['path'] for r in writes())
    result.update(passed=True, writes=writes(), capability_refusal=True, draft_preserved=True, source_recovery=True)
    print('REPLY_'+result['theme']+'=PASS writes='+str(len(writes())), flush=True)
    return result


def stop_turns(p, args, hub, replacement, tr, result, click, shot, enter, writes, connect):
    def event(kind): hub.feed.append((kind, local.STORED)); time.sleep(.5)
    def start():
        hub.write_gate = (threading.Event(), threading.Event())
        click(tr['stopRetry'] if 'REPLY_ORIGINAL_REFUSAL' in shot('pre-stop') else tr['stopLabel'])
        assert hub.write_gate[0].wait(5)
    def finish(code):
        hub.send_status = code; hub.write_gate[1].set(); time.sleep(.5); hub.write_gate = None
        return shot('finished')
    click(hub.title); shot('opened'); event('status'); start()
    tree = shot('waiting'); click(tr['stopLabel'] if args.phase == 'after' else tr['stopConfirm'])
    if args.phase == 'after': assert 'fake / '+local.STORED in tree
    assert len(writes()) == 1
    event('result'); tree = shot('ended-pending')
    assert (tr['stopConfirm'] in tree) == (args.phase == 'after')
    tree = finish(200)
    if args.phase == 'before':
        assert tr['stopOk'] not in tree; event('status'); assert tr['stopOk'] in shot('stale-success')
        result.update(passed=True, lost_waiting=True, stale_success=True); return result
    assert tr['stopOk'] in tree
    event('status'); assert tr['stopOk'] not in shot('next-turn'); start()
    event('result'); event('status'); tree = finish(503)
    assert 'REPLY_ORIGINAL_REFUSAL' not in tree and tr['stopOk'] not in tree
    start(); tree = finish(503); assert '503' in tree and 'REPLY_ORIGINAL_REFUSAL' in tree
    hub.interrupt_allowed = False; click(tr['stopRetry']); tree = shot('revoked')
    assert tr['stopUnsupported'] in tree and 'REPLY_ORIGINAL_REFUSAL' in tree and len(writes()) == 3
    hub.interrupt_allowed = True; start(); tree = finish(0); assert 'REPLY_ORIGINAL_REFUSAL' in tree
    replacement.conversations = True; replacement.feed.append(('status', local.STORED))
    start(); connect(replacement, 'b-pending'); enter('SOURCE_B_QUEUE'); click(tr['sendLabel'])
    enter('SOURCE_B_DRAFT'); tree = finish(503)
    assert 'REPLY_ORIGINAL_REFUSAL' not in tree
    connect(hub, 'a-restored'); tree = shot('restored'); assert 'REPLY_ORIGINAL_REFUSAL' in tree
    start(); tree = finish(200); assert tr['stopOk'] in tree and len(writes()) == 6
    wid = ink.run(['xdotool','search','--onlyvisible','--name','^roost$'], env=p.env).stdout.split()[0]
    ink.run(['xdotool','windowsize',wid,'1280','900'], env=p.env); tree = shot('laptop-accepted')
    assert native_rect(p, tree, tr['stopOk'])[3] < 900
    ink.run(['xdotool','windowsize',wid,'1280','2000'], env=p.env)
    connect(replacement, 'b-preserved'); tree = shot('b-preserved', 'SOURCE_B_DRAFT')
    assert 'SOURCE_B_QUEUE' in tree
    assert not any(r.get('method') == 'POST' for r in replacement.requests)
    assert all(r['credential_matches'] and r['path'] == '/api/v1/sessions/'+local.STORED+'/interrupt' for r in writes())
    result.update(passed=True, writes=writes(), capability_refusal=True, late_turn_isolated=True, source_recovery=True)
    print('STOP_'+result['theme']+'=PASS writes='+str(len(writes())), flush=True)
    return result


def queue_switch(p, args, services, tr, result, click, snap, edit, saved):
    hub, replacement, _, _ = services
    p.queue_edit_label = tr['queuedEditSave']
    hub.queue_mode, hub.reply_mode, hub.send_status = True, True, 200
    def shot(name, draft=None, buffer=None):
        p.composer_inputs = draft is not None
        p.expected_fields = [] if draft is None else ['', draft]+([] if buffer is None else [buffer])
        state = snap(name)
        if draft is not None: assert state['draft_matches'][1:] == [True]*(len(p.expected_fields)-1), (name, state)
        return Path(state['tree']).read_text()
    def settled(name, expected, draft=None, present=True):
        for _ in range(30):
            tree = shot(name, draft)
            if (expected in tree) == present and tr['sendingLabel'] not in tree: return tree
            time.sleep(.1)
        raise AssertionError((name, expected, present))
    def writes(): return [r for r in hub.requests if r.get('method') == 'POST']
    def enter(value, field=None):
        tree = shot('input'); editing = tr['queuedEditSave'] in tree
        click(('TextField', tree.count('TextField ')-1-(1 if field is None and editing else 0)))
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
        paste = p.out/(p.label+'-paste.txt'); paste.write_text(value)
        p.start(['xclip', '-selection', 'clipboard', '-loops', '1', str(paste)], 'paste')
        time.sleep(.1); ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+v'], env=p.env)
        shot('draft')
    def queue_three(prefix):
        hub.feed.append(('status', local.STORED)); time.sleep(.6)
        for letter in 'ABC':
            enter(prefix+letter+'\n'+('message detail ' * 2)+'\nEND_'+letter)
            click(tr['sendLabel']); shot(prefix+letter+'-queued')
        hub.busy = False
    def measures():
        rows = re.findall(r'READING (\d+) (\d+) ([\d.]+) ([\d.]+) ([\d.]+)', (p.out/(p.label+'-window.log')).read_text())
        start = max((i for i,v in enumerate(rows) if v[0] == '0'), default=0)
        return [list(map(float,v)) for v in rows[start:] if int(v[1]) > 600]
    def label_at(label, index):
        tree = shot('locate')
        matches = [line for line in tree.splitlines() if line.endswith(json.dumps(label, ensure_ascii=False))]
        assert len(matches) > index, (label, matches)
        line = matches[index]
        headings = re.findall(r'Text .*?"(\d+) · ', tree[:tree.index(line)])
        target = int(headings[-1])
        position_pattern = re.escape(tr['queuedLocate']).replace(r'\{number\}', r'(\d+)').replace(r'\{count\}', r'(\d+)')
        count = int(re.search(position_pattern, tree)[2])
        for _ in range(count+1):
            current = re.search(position_pattern, tree)
            assert current, 'missing current queue position'
            at = int(current[1])
            if at == target: break
            click(tr['queuedNextItem'] if at < target else tr['queuedPrevious']); tree = shot('navigated')
        click(tr['queuedLocate'].replace('{number}', str(target)).replace('{count}', str(count)))
        tree = shot('located')
        matches = [line for line in tree.splitlines() if line.endswith(json.dumps(label, ensure_ascii=False))]
        line = matches[index]; altered = tree.replace(line, line[:line.rindex(' "')]+ ' "QUEUE_TARGET"', 1)
        x,y,r,b = native_rect(p, altered, 'QUEUE_TARGET'); _,qy,_,qb = native_rect(p, tree, ('Scroll', 2))
        offset = measures()[-1][2]; y -= offset; b -= offset
        assert qy <= y and b <= qb, ('queue action outside viewport', label, index, y, b, qy, qb)
        fields.click(p, ((x+r)//2,(y+b)//2))
    def connect(service, name):
        click(tr['settingsTitle']); p.test_label = tr['saveLabel']; shot('settings')
        doc = json.loads((p.config/'roost/settings.json').read_text())
        p.expected_fields = [doc['hub']['url'], doc['hub']['token'], doc['hermes']['url'], doc['hermes']['token']]
        edit(0, f'http://127.0.0.1:{service.port}'); edit(1, service.token); saved(name)
        click(tr['done']); p.test_label = tr['settingsTitle']; tree = shot(name+'-done')
        for attempt in range(12):
            x, y, r, b = native_rect(p, tree, service.title)
            sx, sy, sr, sb = native_rect(p, tree, ('Scroll', 0))
            offsets = re.findall(r'READING 0 \d+ ([\d.]+)', (p.out/(p.label+'-window.log')).read_text())
            offset = float(offsets[-1]); y -= offset; b -= offset
            if sy <= y and b <= sb:
                fields.click(p, ((x+r)//2, (y+b)//2)); break
            ink.run(['xdotool', 'mousemove', str((sx+sr)//2), str((sy+sb)//2), 'click', '--repeat', '4', '--delay', '40', '5' if b > sb else '4'], env=p.env)
            tree = shot(name+'-sidebar')
        tree = shot(name+'-chat')
        assert tr['sendLabel'] in tree, 'source selection did not open its composer'
    click(hub.title); shot('opened'); queue_three('ORDER_')
    wid = ink.run(['xdotool','search','--onlyvisible','--name','^roost$'],env=p.env).stdout.split()[0]
    ink.run(['xdotool','windowsize',wid,'1280','900'],env=p.env); tree = shot('laptop-queue')
    result['queue_viewport'] = measures()[0][4]
    if args.phase == 'before':
        hub.cap_status = 503; hub.feed.append(('result', local.STORED))
        settled('before-failed', 'CAPABILITY_ORIGINAL_REFUSAL'); click(tr['queuedNextItem'])
        tree = shot('before-failure-scrolled-away'); assert tr['queuedErrorDetails'] not in tree and not writes()
        result.update(passed=True, missing_failure_entry=True); return result
    assert result['queue_viewport'] >= 48, result
    original = {letter: 'ORDER_'+letter+'\n'+('message detail '*2)+'\nEND_'+letter for letter in 'ABC'}
    label_at(tr['queuedTakeBack'], 1); tree = shot('takeback-full', original['B'])
    assert 'ORDER_B' not in tree and 'ORDER_A' in tree and 'ORDER_C' in tree and not writes()
    revised = 'REVISED_B\nfull edited reply\nEND_B'
    enter(revised); click(tr['sendLabel']); tree = shot('requeued', '')
    assert tree.index('ORDER_C') < tree.index('REVISED_B') and not writes()
    enter('DRAFT\noriginal'); label_at(tr['queuedTakeBack'], 1); tree = shot('conflict', 'DRAFT\noriginal')
    assert all(0 < native_rect(p, tree, tr[k])[1] < native_rect(p, tree, tr[k])[3] < 900 for k in ('queuedTakeBackConfirm','queuedTakeBackCancel'))
    click(tr['queuedTakeBackCancel']); tree = shot('cancel-retained', 'DRAFT\noriginal'); assert 'ORDER_C' in tree and not writes()
    label_at(tr['queuedTakeBack'], 1); shot('confirm-ready'); click(tr['queuedTakeBackConfirm']); shot('confirmed', original['C'])
    restore = tr['queuedRestoreDraft'].replace('{count}', '1')
    click(restore); shot('draft-restored', 'DRAFT\noriginal'); click(restore); shot('draft-swapped', original['C'])
    label_at(tr['queuedTakeBack'], 0); hub.feed.append(('result', local.STORED)); tree = shot('confirm-pauses-head')
    assert not writes(); click(tr['queuedTakeBackCancel']); shot('cancel-paused-head')
    hub.cap_gate = (threading.Event(), threading.Event()); gate = hub.cap_gate
    hub.write_gate = (threading.Event(), threading.Event()); write_gate = hub.write_gate
    click(tr['queuedSendNow']); assert gate[0].wait(5)
    label_at(tr['queuedTakeBack'], 0); tree = shot('checking-head-locked'); assert tr['queuedTakeBackConfirm'] not in tree
    label_at(tr['queuedTakeBack'], 1); shot('checking-tail-conflict'); click(tr['queuedTakeBackConfirm'])
    tree = shot('checking-tail-taken', revised); assert 'REVISED_B' not in tree
    gate[1].set(); assert write_gate[0].wait(5)
    label_at(tr['queuedTakeBack'], 0); tree = shot('sending-head-locked', revised); assert tr['queuedTakeBackConfirm'] not in tree
    write_gate[1].set(); hub.write_gate = None
    settled('first-complete', 'ORDER_A', revised, present=False)
    assert [r['text'] for r in writes()] == [original['A']]
    queue_three('FAIL_'); hub.send_status = 503
    hub.reply_error = 'REPLY_ORIGINAL_REFUSAL\n' + 'server diagnostic ' * 40 + '\nERROR_END'
    hub.feed.append(('result', local.STORED)); settled('failed-original', 'REPLY_ORIGINAL_REFUSAL')
    def failure(name, expected):
        tree = settled(name, expected)
        toggle = tr['queuedErrorClose'] if tr['queuedErrorClose'] in tree else tr['queuedErrorDetails']
        assert 0 < native_rect(p, tree, toggle)[1] < native_rect(p, tree, toggle)[3] < 900
        assert measures()[0][4] >= 48, measures()
        if toggle == tr['queuedErrorDetails']: click(toggle)
        tree = shot(name+'-details'); assert expected in tree and tr['queuedRetryHint'] in tree
        click(tr['queuedErrorClose']); return shot(name+'-closed')
    failure('long-failure', 'ERROR_END'); label_at(tr['queuedExpand'], 1)
    tree = shot('failure-sticky-at-b'); assert tr['queuedErrorDetails'] in tree
    enter('FAIL_DRAFT'); label_at(tr['queuedTakeBack'], 1); shot('failure-conflict'); click(tr['queuedTakeBackConfirm'])
    failed_b = 'FAIL_B\n'+('message detail '*2)+'\nEND_B'
    tree = shot('failure-takeback', failed_b); assert 'REPLY_ORIGINAL_REFUSAL' in tree and 'FAIL_C' in tree
    label_at(tr['queuedEdit'], 1); enter('C_EDIT\nunsaved', field='editor'); tree = shot('edit-buffer', failed_b, 'C_EDIT\nunsaved')
    assert all(native_rect(p, tree, tr[k])[3] < 900 for k in ('queuedEditSave','queuedEditCancel'))
    click(tr['queuedErrorDetails']); shot('edit-failure-open')
    failed_writes = len(writes()); assert failed_writes == 2
    replacement.conversations = True; replacement.token = 'isolated-v67-b'; replacement.feed.append(('status', local.STORED))
    connect(replacement, 'source-b'); enter('SOURCE_B'); click(tr['sendLabel']); enter('B_DRAFT')
    connect(hub, 'source-a'); tree = shot('source-restored', failed_b, 'C_EDIT\nunsaved')
    assert tr['queuedErrorClose'] in tree and 'ERROR_END' in tree and len(writes()) == failed_writes
    click(tr['queuedErrorClose']); click(tr['queuedEditCancel']); tree = shot('cancel-restored-edit', failed_b)
    assert 'FAIL_C' in tree and tr['queuedLocate'].replace('{number}','2').replace('{count}','2') in tree
    click(tr['queuedRestoreDraft'].replace('{count}','3')); shot('saved-draft-restored', 'DRAFT\noriginal')
    click(tr['queuedRestoreDraft'].replace('{count}','3')); shot('saved-draft-next', original['C'])
    click(tr['queuedRestoreDraft'].replace('{count}','3')); shot('saved-failure-draft', 'FAIL_DRAFT')
    click(tr['queuedRestoreDraft'].replace('{count}','3')); shot('saved-takeback-draft', failed_b)
    for status in (503, 0, 'timeout'):
        hub.cap_status = 200 if status == 'timeout' else status
        gate = (threading.Event(), threading.Event()) if status == 'timeout' else None
        hub.cap_gate = gate; click(tr['queuedSendNow'])
        expected = 'CAPABILITY_ORIGINAL_REFUSAL' if status == 503 else tr['network']
        if gate: assert gate[0].wait(5); time.sleep(10.5); gate[1].set()
        failure('query-'+str(status), expected); assert len(writes()) == failed_writes
    hub.cap_status = 200; hub.send_allowed = False; click(tr['queuedSendNow'])
    failure('retry-revoked', tr['sendUnsupported']); assert len(writes()) == failed_writes
    hub.send_allowed, hub.send_status = True, 0; click(tr['queuedSendNow']); failure('send-disconnected', tr['network'])
    assert len(writes()) == failed_writes+1 and writes()[-1]['text'] == writes()[-2]['text']
    label_at(tr['queuedCancel'], 1); tree = shot('removed-c'); assert 'FAIL_C' not in tree
    hub.send_status = 200; hub.write_gate = (threading.Event(), threading.Event()); gate = hub.write_gate
    x,y,r,b = native_rect(p, tree, tr['queuedSendNow'])
    ink.run(['xdotool','mousemove',str((x+r)//2),str((y+b)//2),'click','--repeat','3','--delay','70','1'],env=p.env)
    assert gate[0].wait(5); shot('retry-once'); assert len(writes()) == failed_writes+2
    gate[1].set(); hub.write_gate = None; tree = settled('retry-recovered', 'FAIL_A', present=False)
    assert 'FAIL_C' not in tree and tr['queuedErrorDetails'] not in tree
    enter(failed_b); click(tr['sendLabel']); settled('returned-sent', tr['sentOk'].replace('{code}', '200'), '')
    assert [r['text'].split('\n')[0] for r in writes()] == ['ORDER_A','FAIL_A','FAIL_A','FAIL_A','FAIL_B']
    assert writes()[-1]['text'] == failed_b and all(r['credential_matches'] for r in hub.requests)
    queue_three('SWAP_'); hub.send_status = 503; hub.feed.append(('result', local.STORED)); failure('swap-failed', 'ERROR_END')
    label_at(tr['queuedMoveDown'], 0); tree = shot('swap-clears-error'); assert tr['queuedErrorDetails'] not in tree
    hub.send_status = 200; click(tr['queuedSendNow']); settled('swap-b-sent', 'SWAP_B', present=False)
    click(tr['queuedSendNow']); settled('swap-a-sent', 'SWAP_A', present=False)
    assert [r['text'].split('\n')[0] for r in writes()[-3:]] == ['SWAP_A','SWAP_B','SWAP_A']
    assert [r['status'] for r in writes()[-3:]] == [503,200,200]
    connect(replacement, 'b-restored'); tree = shot('b-independent', 'B_DRAFT')
    assert 'SOURCE_B' in tree and not any(r.get('method') == 'POST' for r in replacement.requests)
    result.update(passed=True, writes=writes(), takeback_full=True, failure_sticky=True, long_error=True, query_failures=True, retry_once=True, isolated_sources=True)

    return result


def terminal_switch(p, args, services, tr, result, click, snap, edit_settings, saved):
    hub, replacement, _, _ = services
    after = args.phase == 'after'
    def shot(name, draft=None):
        p.expected_fields = [] if draft is None else ['', '', '', draft]
        state = snap(name)
        if draft is not None: assert state['draft_matches'][-1:] == [True], (name, state)
        return Path(state['tree']).read_text()
    def opened(title, name):
        click(title); shot(name+'-chat'); click(tr['showTerminal']); return shot(name)
    def edit(value):
        tree = shot('input'); click(('TextField', tree.count('TextField ')-1))
        ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
        ink.run(['xdotool', 'type', '--clearmodifiers', value], env=p.env); shot('edited', value)
    def writes(): return [r for r in hub.requests if r.get('method') == 'POST']
    def connect(service, name):
        click(tr['settingsTitle']); p.test_label = tr['saveLabel']; shot('settings')
        doc = json.loads((p.config/'roost/settings.json').read_text())
        p.expected_fields = [doc['hub']['url'], doc['hub']['token'], doc['hermes']['url'], doc['hermes']['token']]
        edit_settings(0, f'http://127.0.0.1:{service.port}'); edit_settings(1, service.token); saved(name+'-saved')
        click(tr['done']); p.test_label = tr['settingsTitle']; shot(name+'-done'); opened(service.title, name)
    replacement.terminal, replacement.conversations, replacement.token = True, True, 'isolated-v53-b'
    opened(hub.title, 'a'); click(tr['pauseTerminal']); shot('paused'); edit('REQUEST_A')
    hub.key_status = 403; hub.write_gate = (threading.Event(), threading.Event()); gate = hub.write_gate
    click(tr['sendLabel']); assert gate[0].wait(5); edit('DRAFT_B'); tree = shot('pending', 'DRAFT_B')
    assert (tr['terminalRequestPending'] in tree and 'REQUEST_A' in tree) == after
    gate[1].set(); time.sleep(.3); hub.write_gate = None; tree = shot('failed')
    assert 'workspace mismatch' in tree; edit('DRAFT_C'); tree = shot('edited-failure', 'DRAFT_C')
    assert ('workspace mismatch' in tree) == after
    if not after:
        result.update(passed=True, missing_snapshot=True, editing_erased_failure=True, writes=writes()); return result
    assert 'REQUEST_A' in tree and tr['terminalRequestFailed'] in tree
    wid = ink.run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], env=p.env).stdout.split()[0]
    ink.run(['xdotool', 'windowsize', wid, '1280', '900'], env=p.env); tree = shot('laptop-failure', 'DRAFT_C')
    assert native_rect(p, tree, tr['terminalDiscard'])[3] < 900 and native_rect(p, tree, tr['terminalKeyCtrlC'])[3] < 900
    ink.run(['xdotool', 'windowsize', wid, '1280', '2000'], env=p.env); shot('restored-size')
    ink.run(['xdotool', 'key', 'Return'], env=p.env); shot('submit-blocked')
    click(tr['sendLabel']); shot('send-blocked'); assert len(writes()) == 1
    connect(replacement, 'source-b'); tree = shot('b-clean'); assert tr['terminalRequestFailed'] not in tree
    edit('SOURCE_B_DRAFT'); connect(hub, 'source-a'); tree = shot('a-restored', 'DRAFT_C')
    assert 'REQUEST_A' in tree and 'workspace mismatch' in tree
    hub.keys = False; click(tr['terminalRetry']); tree = shot('capability-revoked', 'DRAFT_C')
    assert tr['noKeys'] in tree and 'REQUEST_A' in tree and len(writes()) == 1
    hub.keys, hub.key_status = True, 200
    hub.write_gate = (threading.Event(), threading.Event()); gate = hub.write_gate
    x,y,r,b = native_rect(p, tree, tr['terminalRetry'])
    ink.run(['xdotool', 'mousemove', str((x+r)//2), str((y+b)//2), 'click', '--repeat', '3', '--delay', '70', '1'], env=p.env)
    assert gate[0].wait(5); tree = shot('retry-pending', 'DRAFT_C')
    assert tr['terminalRequestPending'] in tree and 'REQUEST_A' in tree and len(writes()) == 2
    gate[1].set(); time.sleep(.3); hub.write_gate = None; tree = shot('retry-success', 'DRAFT_C')
    assert tr['terminalRequestFailed'] not in tree and tr['terminalRequestPending'] not in tree
    for key, wire in [('terminalKeyEnter', 'enter'), ('terminalKeyCtrlC', 'ctrl+c')]:
        hub.key_status = 403; click(tr[key]); tree = shot(key+'-failed', 'DRAFT_C')
        assert 'workspace mismatch' in tree and tr['terminalRequestFailed'] in tree
        assert writes()[-1]['keys'] == [wire] and not writes()[-1]['text']
        click(tr['backToConversation']); shot(key+'-chat'); click(tr['showTerminal']); tree = shot(key+'-returned', 'DRAFT_C')
        assert tr['terminalRequestFailed'] in tree and 'workspace mismatch' in tree
        # Key text appears once in the failed snapshot, once in its action chip.
        assert tree.count(json.dumps(tr[key], ensure_ascii=False)) >= 2
        hub.key_status = 200; click(tr['terminalRetry']); tree = shot(key+'-retried', 'DRAFT_C')
        assert tr['terminalRequestFailed'] not in tree
    hub.key_status = 403; click(tr['sendLabel']); tree = shot('discard-failure', 'DRAFT_C')
    assert tr['terminalRequestFailed'] in tree; edit('KEEP_DRAFT'); count = len(writes())
    click(tr['terminalDiscard']); tree = shot('discarded', 'KEEP_DRAFT')
    assert tr['terminalRequestFailed'] not in tree and len(writes()) == count
    connect(replacement, 'b-preserved'); shot('b-preserved', 'SOURCE_B_DRAFT')
    assert not any(r.get('method') == 'POST' for r in replacement.requests)
    expected = [('REQUEST_A', ['enter'])]*2 + [('', [key]) for key in ('enter','enter','ctrl+c','ctrl+c')] + [('DRAFT_C', ['enter'])]
    assert [(r['text'], r['keys']) for r in writes()] == expected
    assert all(r['credential_matches'] and not r.get('disconnected') for r in writes())
    result.update(passed=True, writes=writes(), pending_snapshot=True, draft_preserved=True, capability_refusal=True, source_recovery=True, discard_zero_writes=True)
    return result


def terminal_read(p, args, services, tr, result, click, snap, edit, saved):
    hub, replacement, _, _ = services
    after = args.phase == 'after'
    result['samples'] = {}
    def shot(name): return Path(snap(name)['tree']).read_text()
    def sample(name, bottom=False):
        tree = shot(name)
        values = re.findall(r'READING (\d+) (\d+) ([\d.]+) ([\d.]+) ([\d.]+)', (args.output/(p.label+'-window.log')).read_text())
        values = [list(map(float,v)) for v in values if int(v[1]) > 600]
        assert values, 'no native terminal scroll measurement'
        y, upper, page = values[-1][2:]; result['samples'][name] = [y,upper,page]
        if bottom: assert abs(y+page-upper) < 3, (name,y,upper,page)
        return tree, y
    def history(name):
        tree = shot(name+'-start'); x,y,r,b = native_rect(p,tree,('Scroll',1))
        ink.run(['xdotool','mousemove',str((x+r)//2),str((y+b)//2),'click','--repeat','8','--delay','50','4'],env=p.env)
        time.sleep(.4); return sample(name)[1]
    def resize(height):
        ink.run(['xdotool','windowsize',wid,'1280',str(height)],env=p.env); time.sleep(.3)
    def open_chat(title):
        resize(2000); shot('list'); click(title); shot('chat'); resize(900); shot('chat-sized')
    def frame(tag): return '\n'.join(f'LINE {i:03d} stable output for reading' for i in range(199))+'\n$ '+tag
    def connect(service, name):
        click(tr['settingsTitle']); p.test_label = tr['saveLabel']; shot('settings'); resize(2000); shot('settings-size')
        doc = json.loads((p.config/'roost/settings.json').read_text())
        p.expected_fields = [doc['hub']['url'], doc['hub']['token'], doc['hermes']['url'], doc['hermes']['token']]
        edit(0,f'http://127.0.0.1:{service.port}'); edit(1,service.token); saved(name+'-saved')
        click(tr['done']); p.test_label = tr['settingsTitle']; shot(name+'-list')
        open_chat(service.title); click(tr['showTerminal']); time.sleep(.5)
    wid = ink.run(['xdotool','search','--onlyvisible','--name','^roost$'],env=p.env).stdout.split()[-1]
    ink.run(['xdotool','windowsize',wid,'1280','900'],env=p.env); time.sleep(.3)
    hub.screen_text = frame('PROMPT_A'); hub.screen_gate = (threading.Event(),threading.Event()); g = hub.screen_gate
    if after: hub.screen_status = 503
    open_chat(hub.title); click(tr['showTerminal']); shot('slow-loading'); assert g[0].wait(5)
    click(tr['pauseTerminal']); shot('paused'); hub.screen_gate = None; g[1].set(); time.sleep(.3)
    if after:
        # Pausing discards the automatic result. Explicit refresh exercises first failure and empty recovery.
        click(tr['refreshTerminal']); assert tr['terminalFailed'] in shot('first-failed')
        hub.screen_status = 200; hub.screen_text = ''; click(tr['refreshTerminal']); assert tr['terminalEmpty'] in shot('empty')
    hub.screen_text = frame('PROMPT_A'); hub.screen_gate = (threading.Event(),threading.Event()); g = hub.screen_gate
    click(tr['refreshTerminal']); shot('slow-recovery'); assert g[0].wait(5)
    hub.screen_gate = None; g[1].set(); time.sleep(.4)
    tree,y = sample('first-long', bottom=True)
    old = history('reading'); assert old > 0 and tr['terminalReturnToPrompt'] in shot('return-visible')
    resize(2000); tree,clamped = sample('tall-clamped')
    assert clamped < old-100 and tr['terminalReturnToPrompt'] in tree
    resize(900); tree,y = sample('size-restored')
    if not after:
        assert abs(y-clamped) < 3 and abs(y-old) > 100
        result.update(passed=True, reproduced_clamped_choice=True); return result
    assert abs(y-old) < 3 and tr['terminalReturnToPrompt'] in tree
    for name,text in [('short', '$ SHORT_SCREEN'), ('empty-reading', '')]:
        hub.screen_text = text; click(tr['refreshTerminal']); tree = shot(name)
        if text:
            assert tr['terminalReturnToPrompt'] in tree
            _,y = sample(name+'-clamped'); assert y == 0
        else: assert tr['terminalEmpty'] in tree
        hub.screen_text = frame('PROMPT_A'); click(tr['refreshTerminal'])
        tree,y = sample(name+'-restored'); assert abs(y-old) < 3 and tr['terminalReturnToPrompt'] in tree
    # Only an explicit return replaces the saved choice, even on a short screen.
    hub.screen_text = '$ SHORT_SCREEN'; click(tr['refreshTerminal']); shot('short-explicit-return')
    click(tr['terminalReturnToPrompt']); shot('short-following')
    hub.screen_text = frame('PROMPT_A'); click(tr['refreshTerminal']); sample('explicit-long-restored',bottom=True)
    old = history('reading-again')
    click(tr['settingsTitle']); p.test_label = tr['saveLabel']; shot('same-source-settings')
    click(tr['done']); p.test_label = tr['settingsTitle']; tree = shot('same-source-done')
    if tr['showTerminal'] in tree: click(tr['showTerminal'])
    tree,y = sample('same-source-restored'); assert abs(y-old) < 3 and tr['terminalReturnToPrompt'] in tree
    if tr['pauseTerminal'] in tree: click(tr['pauseTerminal']); shot('same-source-paused')
    hub.screen_text = frame('UPDATED_A'); click(tr['resumeTerminal']); time.sleep(2.3)
    tree,y = sample('poll-updated'); assert abs(y-old) < 3 and tr['terminalScreenUpdated'] in tree
    click(tr['pauseTerminal']); shot('frozen'); click(tr['backToConversation']); shot('conversation')
    click(tr['showTerminal']); time.sleep(.5); tree,y = sample('returned'); assert abs(y-old) < 3
    click(tr['pauseTerminal']); shot('paused-again')
    hub.screen_status = 503; click(tr['refreshTerminal']); tree,y = sample('failed-retained')
    assert abs(y-old) < 3 and 'unavailable' in tree
    hub.screen_status = 200; click(tr['refreshTerminal']); tree,y = sample('recovered'); assert abs(y-old) < 3
    click(tr['terminalReturnToPrompt']); tree,_ = sample('at-prompt',bottom=True)
    assert tr['terminalScreenUpdated'] not in tree and tr['terminalReturnToPrompt'] not in tree
    history('before-keys'); hub.key_screen = hub.screen_text
    click(tr['terminalKeyEnter']); time.sleep(.5); sample('keys-at-prompt',bottom=True)
    old = history('after-keys'); click(tr['backToConversation']); shot('chat-after-keys')
    click(tr['showTerminal']); time.sleep(.5); _,y = sample('return-after-keys'); assert abs(y-old) < 3
    replacement.terminal = True; replacement.token = 'isolated-v54-b'; replacement.screen_text = frame('PROMPT_B')
    connect(replacement,'source-b'); tree,_ = sample('source-b-bottom',bottom=True)
    assert 'PROMPT_B' in tree and 'UPDATED_A' not in tree and tr['terminalReturnToPrompt'] not in tree
    connect(hub,'source-a'); _,y = sample('source-a-restored'); assert abs(y-old) < 3
    reads = [r for source in (hub,replacement) for r in source.requests if r['path'].endswith('/screen')]
    writes = [r for source in (hub,replacement) for r in source.requests if r.get('method') == 'POST']
    assert all(r['credential_matches'] for r in reads+writes)
    assert len(writes) == 1 and writes[0]['keys'] == ['enter'] and writes[0]['text'] == ''
    assert not any(r.get('method') == 'POST' for r in replacement.requests)
    result.update(passed=True, read_count=len(reads), writes=writes, slow_bottom=True, update_retained=True,
                  explicit_return=True, source_restore=True, resize_restored=True, short_empty_restored=True, settings_restored=True)
    return result


def capture_save(args, theme):
    p = ink.Probe(args.output, f'{args.phase}-save-{theme}', args.binary)
    switching = args.target in ('reconnect', 'hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop')
    hub_switch = args.target in ('hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop')
    services = ([Fixture('200', title='Old hub chat'), Fixture('200', title='Replacement hub chat'), ReconnectFixture('Independent Hermes')] if hub_switch else
                [ReconnectFixture('Old conversation'), ReconnectFixture('Replacement session'), Fixture('200')] if switching else [Fixture('200') for _ in range(3)])
    if args.target in ('conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop'): services[0].conversations = True
    if args.target in ('terminal', 'terminal-read'): services[0].terminal = True
    lang = 'zh' if theme == 'white' else 'en'
    catalog = json.loads((Path(__file__).resolve().parents[2]/f'app/locales/{lang}.json').read_text())
    result = dict(phase=args.phase, theme=theme, language=lang, passed=False, edits=[])
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        hub = services[2] if switching and not hub_switch else services[0]
        p.port, p.token = hub.port, hub.token
        cfg = p.write_settings(theme)
        doc = json.loads(cfg.read_text())
        doc.update(hermes=dict(url=f'http://127.0.0.1:{services[2 if hub_switch else 0].port}', token=p.token, auth='auto'))
        doc['ui']['language'] = lang
        cfg.write_text(json.dumps(doc))
        p.expected_fields = [doc['hub']['url'], p.token, doc['hermes']['url'], p.token]
        commands = args.output/(p.label+'-commands'); commands.mkdir()
        if switching: services.append(IndependentHerdr(args.output/(p.label+'-herdr.sock')))
        if args.target == 'terminal': services[-1].pane = local.STORED
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display(),
                     ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1')
        if args.target in ('terminal-read', 'queue'): p.env['LD_PRELOAD'] = str(args.output/'meter.so')
        if switching: p.env['HERDR_SOCKET_PATH'] = str(args.output/(p.label+'-herdr.sock'))
        p.start(['Xvfb', p.env['DISPLAY'], '-screen', '0', '1400x2100x24' if args.target in ('conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop') else '1400x1600x24', '-nolisten', 'tcp'], 'xvfb')
        time.sleep(1); p.start(['openbox'], 'openbox'); time.sleep(.5)
        proc = p.start([str(args.binary)], 'window')
        wid = p.wait_window(proc, args.output/(p.label+'-window.log'))
        ink.run(['xdotool', 'windowsize', wid, '1280', '2000' if args.target in ('conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop') else '1500'], env=p.env); time.sleep(.4)
        p.test_label = catalog['settingsTitle']
        _, tree = native_frame(p, 'boot')
        w, h = map(int, re.search(r'\[0,0 (\d+)x(\d+)\]', tree).groups())
        sw, sh = Image.open(p.shot(wid, 'boot')).size
        p.offset = ((sw-w)//2, sh-h-(sw-w)//2)
        def click(label):
            x, y, r, b = native_rect(p, tree, label)
            fields.click(p, ((x+r)//2, (y+b)//2))
        def snap(name):
            nonlocal tree
            state, tree = native_frame(p, name)
            return state
        def edit(field, value):
            click(('TextField', field))
            ink.run(['xdotool', 'key', '--clearmodifiers', 'ctrl+a'], env=p.env)
            ink.run(['xdotool', 'type', '--clearmodifiers', '--delay', '1', value], env=p.env)
            p.expected_fields[field] = value
        def saved(name):
            click(catalog['saveLabel']); snap(name)
            assert catalog['savedText'].replace('{file}', str(cfg)) in tree, 'missing saved feedback'
            actual = json.loads(cfg.read_text())
            expected = p.expected_fields[:2]+[p.expected_fields[2]]+p.expected_fields[3:]
            keys = ['url', 'username', 'password'] if actual['hermes']['auth'] == 'password' else ['url', 'token']
            assert [actual['hub'].get(k, '') for k in ('url', 'token')]+[actual['hermes'].get(k, '') for k in keys] == expected, 'saved draft mismatch'
            assert cfg.stat().st_mode & 0o777 == 0o600
            return cfg.read_bytes()
        if args.target in ('reply', 'stop'):
            return reply_switch(p, args, services, catalog, result, click, snap, edit, saved)
        if args.target == 'queue':
            return queue_switch(p, args, services, catalog, result, click, snap, edit, saved)
        if args.target == 'terminal-read':
            result = terminal_read(p, args, services, catalog, result, click, snap, edit, saved)
            print(f'CASE={p.label} PASS terminal-read={result}', flush=True); return result
        if args.target == 'terminal':
            result = terminal_switch(p, args, services, catalog, result, click, snap, edit, saved)
            print(f'CASE={p.label} PASS terminal', flush=True); return result
        if args.target == 'conversation':
            result = conversation_switch(p, args, services, catalog, result, click, snap, edit, saved)
            print(f'CASE={p.label} PASS conversation={result}', flush=True); return result
        if switching:
            result = (reconnect_hub if hub_switch else reconnect)(p, args, services, catalog, result, click, snap, edit, saved)
            print(f'CASE={p.label} PASS reconnect={result}', flush=True)
            return result
        click(p.test_label); p.test_label = catalog['saveLabel']; snap('ready')
        disk = saved('initial-save')
        actions = [(0, f'http://127.0.0.1:{services[1].port}'), (1, p.token+'-new'),
                   (2, f'http://127.0.0.1:{services[2].port}'), (3, 'edited-token'),
                   ('mode', 'token'), ('mode', 'password'), (3, 'edited-user'), (4, 'edited-password'), ('mode', 'auto')]
        for index, (field, value) in enumerate(actions[:1] if args.phase == 'before' else actions):
            if field == 'mode':
                x, y, r, b = native_rect(p, tree, ('Segmented', 0))
                fields.click(p, (r-15 if value == 'password' else x+(90 if value == 'token' else 15), (y+b)//2))
                p.expected_fields[3:] = ['', ''] if value == 'password' else ['edited-token']
            else: edit(field, value)
            state = snap(f'{index}-edited')
            assert all(state['draft_matches']) and cfg.read_bytes() == disk, 'draft changed disk or lost input'
            stale = catalog['savedText'].replace('{file}', str(cfg)) in tree
            assert stale == (args.phase == 'before'), 'stale saved feedback'
            if args.phase == 'after': assert catalog['saveDraftText'] in tree
            result['edits'].append(dict(field=field, stale_saved=stale, file_unchanged=True, draft_matches=state['draft_matches']))
            disk = saved(f'{index}-saved')
            if args.phase == 'after': assert catalog['pickStaged'] not in tree
        blocked = Path(str(cfg)+'.tmp'); blocked.mkdir(); (blocked/'occupied').touch()
        edit(0, f'http://127.0.0.1:{services[2].port}')
        click(catalog['saveLabel']); snap('save-failed')
        error = catalog['saveFailed'].split('{reason}')[0]
        assert error in tree and cfg.read_bytes() == disk
        edit(1, 'unsaved-token'); snap('failed-edited')
        assert (error in tree) == (args.phase == 'before')
        if args.phase == 'after': assert catalog['saveDraftText'] in tree
        services[1].token = json.loads(disk)['hub']['token']
        click(catalog['done']); p.test_label = catalog['settingsTitle']; snap('done-saved-only')
        reads = [r for r in services[1].requests if r['path'] == '/api/v1/sessions']
        assert reads and all(r['credential_matches'] for r in reads), 'Done did not apply saved hub'
        assert not any(r['path'] == '/api/v1/sessions' for r in services[2].requests), 'unsaved hub used'
        if args.phase == 'after':
            click(p.test_label); p.test_label = catalog['saveLabel']; snap('reopened')
            stored = json.loads(disk); p.expected_fields[:2] = [stored['hub']['url'], stored['hub']['token']]
            edit(1, 'recovered-token'); click(catalog['saveLabel']); snap('retry-failed')
            assert error in tree
            edit(1, 'recovered-token-2'); snap('retry-edited')
            assert error not in tree and catalog['saveDraftText'] in tree
            (blocked/'occupied').unlink(); blocked.rmdir(); saved('recovered')
            services[1].token = 'recovered-token-2'; previous = len(services[1].requests)
            click(catalog['done']); p.test_label = catalog['settingsTitle']; snap('done-recovered')
            reads = [r for r in services[1].requests[previous:] if r['path'] == '/api/v1/sessions']
            assert reads and all(r['credential_matches'] for r in reads), 'recovered credential not applied'
        result.update(passed=True, failed_save_kept_file=True, done_saved_only=True, recovery=args.phase == 'after')
        print(f'CASE={p.label} PASS edits={len(result["edits"])} recovery={result["recovery"]}', flush=True)
        return result
    finally:
        for source in services:
            if hasattr(source, 'release'): source.release.set()
        p.stop()
        for index, source in enumerate(services):
            source.stop()
            (args.output/(p.label+f'-hub{index}-requests.json')).write_text(json.dumps(source.requests, indent=2)+'\n')
        (args.output/(p.label+'-measure.json')).write_text(json.dumps(result, ensure_ascii=False, indent=2)+'\n')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--phase', required=True, choices=['before', 'after', 'both'])
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--before', type=Path)
    parser.add_argument('--theme', choices=['black', 'white', 'gray'])
    parser.add_argument('--target', choices=['hub', 'hermes', 'save', 'reconnect', 'hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop'], default='hub')
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    if args.phase != 'both':
        assert args.binary.is_file(), args.binary
    else:
        assert args.before and args.before.is_file(), args.before
    args.output.mkdir(parents=True, exist_ok=False)
    if args.target in ('terminal-read', 'queue'):
        (args.output/'meter.c').write_text(import_module('desktop-find').METER)
        flags = subprocess.check_output(['pkg-config','--cflags','--libs','gtk4'],text=True).split()
        subprocess.run(['cc','-shared','-fPIC',str(args.output/'meter.c'),'-o',str(args.output/'meter.so'),'-ldl',*flags],check=True)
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
            for theme in ((args.theme,) if args.theme else ('black', 'white', 'gray') if args.target in ('queue', 'terminal-read', 'terminal', 'reply', 'stop') and phase == 'after' else ('black', 'white')):
                for outcome in (('200',) if phase == 'before' or args.target in ('save', 'reconnect', 'hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop') else ('200', '503')):
                    try:
                        rows.append(capture_save(args, theme) if args.target in ('save', 'reconnect', 'hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop') else capture_hermes(args, theme, outcome) if args.target == 'hermes' else capture(args, theme, outcome))
                    except Exception as error:
                        if args.target not in ('conversation', 'queue'): raise
                        import traceback
                        traceback.print_exc()
                        rows.append(dict(phase=phase, theme=theme, passed=False, error=str(error)))
            if phase == 'after' and args.target not in ('save', 'reconnect', 'hub-reconnect', 'conversation', 'terminal', 'terminal-read', 'queue', 'reply', 'stop'):
                if args.target == 'hermes':
                    rows.append(capture_hermes(args, 'black', '401'))
                    rows.append(capture_hermes(args, 'white', '502'))
                else:
                    rows.append(capture(args, 'black', '503', '/healthz'))
                    rows.append(capture(args, 'white', '502'))
            assert all(r['passed'] for r in rows), rows
            print(f'DESKTOP_SETTINGS_PROBE_{phase.upper()}_AUTOMATION=PASS', flush=True)
            print('VISUAL_REVIEW=REQUIRED (status/count/fix in *-hub.png)', flush=True)
    finally:
        (args.output/'summary.json').write_text(json.dumps(rows, indent=2)+'\n')


if __name__ == '__main__':
    main()
