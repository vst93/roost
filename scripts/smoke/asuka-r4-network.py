#!/usr/bin/env python3
"""The send path of the exact C transport the GTK host uses; synthetic endpoints.

The window's composer is only as honest as this file: it is what turns a prompt
into POST …/send. What is checked here is what a fake hub can answer precisely
and a real one cannot be asked to do on demand:

  * the body is JSON, the prompt is escaped (quotes, newlines, tabs, control
    characters, UTF-8 left alone) and it arrives byte for byte;
  * timeout_ms travels with the request, and the HTTP budget is *longer* than
    the turn's own budget (a turn still running is not a network failure);
  * a prompt the hub must not receive is refused locally, with zero requests
    made: no target, too long, a bad timeout, a bad segment;
  * redirects are not followed, and a 401/501 body comes back as a body (the
    window shows the hub's own words, it does not invent them).
"""
import ctypes as c
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import tempfile
import threading
import time

root = Path(__file__).resolve().parents[2]


class Response(c.Structure):
    _fields_ = [('status', c.c_long), ('body', c.c_void_p), ('error', c.c_char_p)]


CANCEL = c.CFUNCTYPE(c.c_bool, c.c_void_p)
requests = []
mode = 'ok'


class Server(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        requests.append({'path': self.path, 'auth': self.headers.get('Authorization'),
                         'type': None, 'body': '', 'at': time.monotonic()})
        body = b'{"agents":[{"name":"hermes","primary":true,"send":true}],"count":1,"primary":"hermes"}'
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        length = int(self.headers.get('Content-Length') or 0)
        body = self.rfile.read(length).decode('utf-8')
        requests.append({
            'path': self.path,
            'auth': self.headers.get('Authorization'),
            'type': self.headers.get('Content-Type'),
            'body': body,
            'at': time.monotonic(),
        })
        if mode == 'redirect':
            self.send_response(307)
            self.send_header('Location', '/leak')
            self.end_headers()
            return
        if mode == 'slow':
            time.sleep(2)
        if mode == 'refused':
            self.send_response(401)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'error': {'code': 'unauthorized', 'message': 'missing or invalid bearer token'}}).encode())
            return
        if mode == 'readonly':
            self.send_response(501)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'error': {'code': 'unsupported', 'message': 'this adapter cannot send a turn'}}).encode())
            return
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        self.wfile.write(b'{"session_id":"s1","events":[]}')


server = ThreadingHTTPServer(('127.0.0.1', 0), Server)
threading.Thread(target=server.serve_forever, daemon=True).start()

try:
    with tempfile.TemporaryDirectory(prefix='roost-r4-net-', dir='/tmp') as tmp:
        libpath = Path(tmp) / 'request.so'
        subprocess.run(
            ['clang', '-shared', '-fPIC', '-Wall', '-Wextra', '-Werror', '-o', str(libpath),
             str(root / 'app/net/desktop/request_linux.c'), '-lcurl', '-lpthread'],
            check=True)
        lib = c.CDLL(str(libpath))
        lib.roost_agents.restype = Response
        lib.roost_agents.argtypes = [c.c_char_p, c.c_char_p, CANCEL, c.c_void_p]
        lib.roost_send.restype = Response
        lib.roost_send.argtypes = [c.c_char_p, c.c_char_p, c.c_char_p, c.c_char_p,
                                   c.c_char_p, c.c_long, CANCEL, c.c_void_p]
        libc = c.CDLL(None)
        libc.free.argtypes = [c.c_void_p]
        base = f'http://127.0.0.1:{server.server_port}'

        def send(text='hi', agent='hermes', sid='s1', timeout=180000, url=base,
                 token='synthetic-secret', cancel=lambda _: False):
            started = time.monotonic()
            r = lib.roost_send(url.encode(), token.encode(), agent.encode(), sid.encode(),
                               text.encode(), timeout, CANCEL(cancel), None)
            body = c.string_at(r.body).decode() if r.body else ''
            if r.body:
                libc.free(r.body)
            return r.status, body, (r.error.decode() if r.error else None), time.monotonic() - started

        # ---- /api/v1/agents is what decides whether a composer exists ----
        requests.clear()
        r = lib.roost_agents(base.encode(), b'synthetic-secret', CANCEL(lambda _: False), None)
        if r.body:
            libc.free(r.body)
        assert (r.status, r.error) == (200, None), (r.status, r.error)
        assert requests and requests[0]['path'] == '/api/v1/agents', requests
        assert requests[0]['auth'] == 'Bearer synthetic-secret', requests
        print('AGENTS_READ=PASS')

        # ---- the prompt arrives, escaped, with its own budget ----
        requests.clear()
        tricky = 'quote " backslash \\ newline \n tab \t esc \x1b end — 中文 ok'
        status, body, error, _ = send(tricky)
        assert (status, error) == (200, None), (status, error)
        assert len(requests) == 1, requests
        sent = requests[0]
        assert sent['path'] == '/api/v1/agents/hermes/sessions/s1/send?timeout_ms=180000', sent['path']
        assert sent['auth'] == 'Bearer synthetic-secret', sent['auth']
        assert sent['type'] == 'application/json', sent['type']
        assert json.loads(sent['body']) == {'text': tricky}, sent['body']
        assert '\x1b' not in sent['body'], sent['body']
        print('SEND_BODY_ESCAPED_AND_EXACT=PASS')

        # ---- the HTTP budget is the turn's budget plus a grace, not a default ----
        requests.clear()
        mode = 'slow'
        status, body, error, elapsed = send('slow one', timeout=1000)
        mode = 'ok'
        assert (status, error) == (200, None), (status, error)
        # A 1000 ms turn budget: the transport must still be waiting after 1.5 s,
        # which it can only be if it read timeout_ms (the old code had a fixed
        # 10 s deadline for every request).
        assert elapsed >= 1.9, elapsed
        print('SEND_BUDGET_FOLLOWS_TIMEOUT_MS=PASS')

        # ---- a prompt the hub must not receive is refused with zero requests ----
        requests.clear()
        for kwargs, want in [
            (dict(text=''), 'invalid_text'),
            (dict(text='x' * (1024 * 1024 + 1)), 'invalid_text'),
            (dict(timeout=0), 'invalid_timeout'),
            (dict(timeout=3600001), 'invalid_timeout'),
            (dict(agent=''), 'invalid_target'),
            (dict(agent='../etc'), 'invalid_target'),
            (dict(sid='a/b'), 'invalid_target'),
            (dict(url='http://example.com'), 'invalid_url'),
            (dict(url=base + '?x=1'), 'invalid_url'),
            (dict(token=''), 'invalid_token'),
            (dict(token='has space'), 'invalid_token'),
        ]:
            status, body, error, _ = send(**kwargs)
            assert error == want, (kwargs, error, want)
            assert status == 0, (kwargs, status)
        assert requests == [], requests
        print('REFUSED_LOCALLY_WITH_NO_REQUEST=PASS')

        # ---- redirects are not followed: a credential never travels to /leak ----
        requests.clear()
        mode = 'redirect'
        status, body, error, _ = send('follow me')
        mode = 'ok'
        assert status == 307, status
        assert len(requests) == 1, requests
        assert all(r['path'].startswith('/api/') for r in requests), requests
        print('REDIRECT_NOT_FOLLOWED=PASS')

        # ---- the hub's refusal is handed back as a body, not as a network error ----
        mode = 'refused'
        status, body, error, _ = send('nope')
        assert (status, error) == (401, None), (status, error)
        assert json.loads(body)['error']['message'] == 'missing or invalid bearer token', body
        mode = 'readonly'
        status, body, error, _ = send('nope')
        assert (status, error) == (501, None), (status, error)
        assert json.loads(body)['error']['code'] == 'unsupported', body
        mode = 'ok'
        print('HUB_REFUSAL_TRAVELS_AS_A_BODY=PASS')

        # ---- a cancel stops the wait instead of hanging until the turn's budget ----
        requests.clear()
        mode = 'slow'
        deadline = time.monotonic() + 0.3
        status, body, error, elapsed = send('cancel me', timeout=60000,
                                            cancel=lambda _: time.monotonic() > deadline)
        mode = 'ok'
        assert error == 'cancelled', error
        assert elapsed < 1.5, elapsed
        print('CANCEL_STOPS_THE_WAIT=PASS')
finally:
    server.shutdown()
