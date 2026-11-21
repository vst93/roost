#!/usr/bin/env python3
"""R1 acceptance: existing hub only; dev + unpacked release + visible failures."""
import hashlib
import json
import os
from pathlib import Path
import select
import signal
import subprocess
import tarfile
import tempfile
import time
import urllib.request
from PIL import Image

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R1_OUTPUT', tempfile.mkdtemp(prefix='roost-r1-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
hub = os.environ['ROOST_HUB_URL']
token = os.environ['ROOST_HUB_TOKEN']
request = urllib.request.Request(hub + '/api/v1/sessions?limit=0', headers={'Authorization': 'Bearer ' + token})
with urllib.request.urlopen(request, timeout=15) as response:
    page = json.load(response)
assert page['count'] == len(page['sessions']) and page['count'] > 0
(out/'hub.json').write_text(json.dumps({'count': page['count'], 'ids_sha256': hashlib.sha256(json.dumps([s['id'] for s in page['sessions']]).encode()).hexdigest()}))
env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(out/'config'),
           XDG_DATA_HOME=str(out/'data'), XDG_CACHE_HOME=str(out/'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_'): env.pop(key)
procs = []
results = []
def start(args, name, **kwargs):
    with (out/(name+'.log')).open('w') as log:
        proc = subprocess.Popen(args, env=env, stdout=log, stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc
def stop(proc):
    try: os.killpg(proc.pid, signal.SIGTERM)
    except ProcessLookupError: pass
    try: proc.wait(timeout=4)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=4)
    try: os.killpg(proc.pid, signal.SIGKILL)
    except ProcessLookupError: pass
def shot(name):
    run(['import', '-window', 'root', str(out/(name+'.png'))], timeout=15)
    gray = Image.open(out/(name+'.png')).convert('L').point(lambda v: 255 if v > 185 else 0)
    gray.save(out/'ocr.png')
    words = run(['tesseract', str(out/'ocr.png'), 'stdout', '-l', 'eng', '--psm', '3'], timeout=15).stdout
    (out/(name+'.txt')).write_text(words)
    return words
def passed(name):
    results.append(name)
    print(name+'=PASS', flush=True)
    (out/'results.json').write_text(json.dumps(results, indent=2))
def wait_window(proc, name, expected):
    deadline = time.monotonic()+100
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out/(name+'.log')).read_text()[-2000:]
        if run(['xdotool','search','--name','^roost$'], check=False).returncode == 0:
            time.sleep(4)
            words = shot(name)
            assert expected in words.replace("·", "-"), words
            return
        time.sleep(.5)
    raise TimeoutError(name)
# Keep run() check explicit for the window polling helper.
def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=env, capture_output=True, text=True, **kwargs)
try:
    rd, wr = os.pipe()
    x = start(['Xvfb','-displayfd',str(wr),'-screen','0','1280x1000x24','-nolisten','tcp'], 'xvfb', pass_fds=(wr,))
    os.close(wr)
    assert select.select([rd], [], [], 10)[0]
    env['DISPLAY'] = ':'+os.read(rd, 32).decode().strip()
    os.close(rd)
    start(['openbox'], 'openbox')
    time.sleep(.5)
    dev = start(['dbus-run-session','--',cli,'dev','-p','linux',str(repo/'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {page['count']}")
    # A real native button press must complete a fresh successful load.
    run(['xdotool','search','--name','^roost$','windowactivate','--sync'])
    im = Image.open(out/'01-dev.png').convert('RGB')
    blue = [(x,y) for y in range(im.height) for x in range(im.width)
            if (lambda p: p[2]>170 and p[2]>p[0]*1.5 and p[1]>70)(im.getpixel((x,y)))]
    assert blue, 'native filled refresh button missing'
    x=(min(x for x,y in blue)+max(x for x,y in blue))//2
    y=(min(y for x,y in blue)+max(y for x,y in blue))//2
    run(['xdotool','mousemove',str(x),str(y),'click','1'])
    time.sleep(3)
    assert f"Connected - {page['count']}" in shot('02-dev-refreshed').replace('·', '-')
    passed('DEV_REAL_HUB')
    stop(dev)
    archive = repo/'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar: tar.extractall(out/'unpacked', filter='data')
    binary = out/'unpacked/roost/bin/roost'
    (out/'release.sha256').write_text(hashlib.sha256(archive.read_bytes()).hexdigest())
    assert binary.exists()
    release = start(['dbus-run-session','--',str(binary)], '03-release', cwd=out)
    wait_window(release, '03-release', f"Connected - {page['count']}")
    passed('UNPACKED_RELEASE_REAL_HUB')
    stop(release)
    env['ROOST_HUB_URL'] = 'http://127.0.0.1:1'
    offline = start(['dbus-run-session','--',str(binary)], '04-offline', cwd=out)
    wait_window(offline, '04-offline', 'Offline')
    assert 'unreachable' in (out/'04-offline.txt').read_text()
    passed('OFFLINE_VISIBLE')
    stop(offline)
    env['ROOST_HUB_URL'] = hub
    env['ROOST_HUB_TOKEN'] = 'invalid-r1-token'
    denied = start(['dbus-run-session','--',str(binary)], '05-unauthorized', cwd=out)
    wait_window(denied, '05-unauthorized', '401')
    passed('UNAUTHORIZED_VISIBLE')
    stop(denied)
finally:
    for proc in reversed(procs): stop(proc)
    remaining=[]
    for proc in procs:
        p=run(['pgrep','-g',str(proc.pid)],check=False)
        if p.returncode == 0: remaining.extend(p.stdout.splitlines())
    (out/'cleanup.json').write_text(json.dumps({'remaining_pids':remaining}))
    assert not remaining, remaining
    print('OUTPUT='+str(out), flush=True)
