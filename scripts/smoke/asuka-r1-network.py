#!/usr/bin/env python3
"""Exercise the exact C transport used by the GTK host; synthetic endpoints only."""
import ctypes as c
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
    def log_message(self, *_): pass
    def do_GET(self):
        requests.append((self.path, self.headers.get('Authorization')))
        if mode == 'redirect' and self.path.startswith('/api/'):
            self.send_response(302)
            self.send_header('Location', '/leak')
            self.end_headers()
            return
        if mode == 'slow': time.sleep(2)
        self.send_response(401 if mode == '401' else 200)
        self.end_headers()
        try: self.wfile.write(b'x'*(4*1024*1024+1) if mode == 'large' else b'{"sessions":[],"count":0}')
        except (BrokenPipeError, ConnectionResetError): pass
server = ThreadingHTTPServer(('127.0.0.1',0),Server)
threading.Thread(target=server.serve_forever,daemon=True).start()
try:
    with tempfile.TemporaryDirectory(prefix='roost-r1-net-',dir='/tmp') as tmp:
        libpath = Path(tmp)/'request.so'
        subprocess.run(['clang','-shared','-fPIC','-Wall','-Wextra','-Werror','-o',str(libpath),str(root/'app/net/desktop/request_linux.c'),'-lcurl','-lpthread'],check=True)
        lib=c.CDLL(str(libpath)); lib.roost_sessions.restype=Response
        lib.roost_sessions.argtypes=[c.c_char_p,c.c_char_p,CANCEL,c.c_void_p]
        lib.roost_transcript.restype=Response
        lib.roost_transcript.argtypes=[c.c_char_p,c.c_char_p,c.c_char_p,c.c_char_p,CANCEL,c.c_void_p]
        lib.roost_health.restype=Response
        lib.roost_health.argtypes=[c.c_char_p,CANCEL,c.c_void_p]
        libc=c.CDLL(None); libc.free.argtypes=[c.c_void_p]
        base=f'http://127.0.0.1:{server.server_port}'
        def call(url=base,token='synthetic-secret',cancel=lambda _:False):
            r=lib.roost_sessions(url.encode(),token.encode(),CANCEL(cancel),None)
            body=c.string_at(r.body).decode() if r.body else ''
            if r.body: libc.free(r.body)
            return r.status,body,r.error.decode() if r.error else None
        assert call() == (200,'{"sessions":[],"count":0}',None)
        assert requests == [('/api/v1/sessions?limit=0','Bearer synthetic-secret')]
        print('REAL_C_GET=PASS')
        mode='redirect'; requests.clear()
        assert call()[0] == 302 and len(requests)==1
        print('REDIRECT_NOT_FOLLOWED=PASS')
        mode='401'; assert call()[0] == 401
        mode='large'; assert call()[2] == 'too_large'
        print('STATUS_AND_BODY_LIMIT=PASS')
        requests.clear()
        for url in ['http://example.com','file:///etc/passwd',base+'?token=x',base+'#x',base.replace('http://','http://u:p@')]:
            assert call(url)[2]=='invalid_url'
        for token in ['', 'secret\r\nX-Leak: y','secret key']:
            assert call(token=token)[2]=='invalid_token'
        assert not requests
        print('INVALID_INPUT_SENT_NOTHING=PASS')
        # /healthz is the one request with no credential at all (R3): the hub
        # answers it before it knows who is asking, and it is what tells
        # "nothing listening" apart from "the token was refused".
        def health(url=base):
            r=lib.roost_health(url.encode(),CANCEL(lambda _:False),None)
            if r.body: libc.free(r.body)
            return r.status,r.error.decode() if r.error else None
        mode='ok'; requests.clear()
        assert health() == (200,None)
        assert requests == [('/healthz',None)], requests
        for url in ['http://example.com','file:///etc/passwd',base+'?token=x']:
            assert health(url)[1]=='invalid_url'
        assert len(requests)==1
        print('HEALTH_HAS_NO_CREDENTIAL_AND_IS_LOOPBACK_OR_HTTPS=PASS')
        def transcript(agent='herdr-core',session='session ?#%中',url=base,cancel=lambda _:False):
            r=lib.roost_transcript(url.encode(),b'synthetic-secret',agent.encode(),session.encode(),CANCEL(cancel),None)
            if r.body: libc.free(r.body)
            return r.status,r.error.decode() if r.error else None
        mode='ok'; requests.clear()
        assert transcript(url=base+'/roost/') == (200,None)
        assert requests == [('/roost/api/v1/agents/herdr-core/sessions/session%20%3F%23%25%E4%B8%AD/transcript?limit=0&expand=1','Bearer synthetic-secret')]
        requests.clear()
        for bad in ['', '.', '..', '../elsewhere', 'a/b', 'a\\b', 'a\n']:
            assert transcript(session=bad)[1] == 'invalid_target'
            assert transcript(agent=bad)[1] == 'invalid_target'
        assert not requests
        mode='redirect'
        assert transcript()[0] == 302 and len(requests)==1
        mode='401'; assert transcript()[0] == 401
        mode='large'; assert transcript()[1] == 'too_large'
        print('TRANSCRIPT_TARGET_ENCODING_AND_BOUNDARIES=PASS')
        mode='slow'
        start=time.monotonic()
        assert call(cancel=lambda _:time.monotonic()-start>.15)[2]=='cancelled'
        assert time.monotonic()-start<2
        start=time.monotonic()
        assert transcript(cancel=lambda _:time.monotonic()-start>.15)[1]=='cancelled'
        assert time.monotonic()-start<2
        print('READ_CANCELLATION=PASS')
finally:
    server.shutdown(); server.server_close()
