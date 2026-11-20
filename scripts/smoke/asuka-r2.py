#!/usr/bin/env python3
"""R2 acceptance against an existing hub: native clicks, source parity and release."""
import csv
import io
import re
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
import urllib.parse
from PIL import Image

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R2_OUTPUT', tempfile.mkdtemp(prefix='roost-r2-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
hub = os.environ['ROOST_HUB_URL']
token = os.environ['ROOST_HUB_TOKEN']
request = urllib.request.Request(hub + '/api/v1/sessions?limit=0', headers={'Authorization': 'Bearer ' + token})
with urllib.request.urlopen(request, timeout=15) as response:
    page = json.load(response)
assert page['count'] == len(page['sessions']) and page['count'] > 0
(out/'hub.json').write_text(json.dumps({'count': page['count'], 'ids_sha256': hashlib.sha256(json.dumps([s['id'] for s in page['sessions']]).encode()).hexdigest()}))
env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(out/'config'),
           XDG_DATA_HOME=str(out/'data'), XDG_CACHE_HOME=os.environ.get('ROOST_R2_CACHE',str(out/'cache')))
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
def words():
    run(['import','-window','root',str(out/'locate.png')])
    im=Image.open(out/'locate.png').convert('L')
    im.resize((im.width*2,im.height*2)).point(lambda v:255 if v>205 else 0).save(out/'locate-ocr.png')
    data = run(['tesseract',str(out/'locate-ocr.png'),'stdout','-l','eng','--psm','11','tsv']).stdout
    return [r for r in csv.DictReader(io.StringIO(data), delimiter='\t') if r['text'].strip()]
def click(word, index=0, dy=0):
    found=[r for r in words() if word.lower() in r['text'].lower()]
    assert len(found)>index, (word,[r['text'] for r in words()])
    r=found[index]
    run(['xdotool','mousemove',str((int(r['left'])+int(r['width'])//2)//2),str((int(r['top'])+int(r['height'])//2)//2+dy),'click','1'])
    time.sleep(.7)
def size(width=1100,height=940):
    ids=run(['xdotool','search','--onlyvisible','--name','^roost$']).stdout.split()
    wid=max(ids,key=lambda w:int(re.search(r'WIDTH=(\d+)',run(['xdotool','getwindowgeometry','--shell',w]).stdout)[1]))
    run(['xdotool','windowsize',wid,str(width),str(height),'windowmove',wid,'60','20','windowactivate','--sync',wid])
    time.sleep(.7)
def get_transcript(session):
    agent=urllib.parse.quote(session['agent'],safe='')
    sid=urllib.parse.quote(session['id'],safe='')
    req=urllib.request.Request(hub+f'/api/v1/agents/{agent}/sessions/{sid}/transcript?limit=0&expand=1',headers={'Authorization':'Bearer '+token})
    with urllib.request.urlopen(req,timeout=15) as response: return json.load(response)['events']
def copy_compare(expected,name):
    click('Copy')
    copied=run(['xclip','-selection','clipboard','-o'],timeout=10).stdout
    assert copied==expected, (name,len(copied),len(expected))
    (out/(name+'.json')).write_text(json.dumps({'utf8_bytes':len(copied.encode()),'sha256':hashlib.sha256(copied.encode()).hexdigest()}))
def scroll(ticks):
    run(['xdotool','mousemove','900','830','click','--repeat',str(ticks),'--delay','70','5'])
    time.sleep(.3)
try:
    rd, wr = os.pipe()
    start(['Xvfb','-displayfd',str(wr),'-screen','0','1280x1000x24','-nolisten','tcp'], 'xvfb', pass_fds=(wr,))
    os.close(wr)
    assert select.select([rd], [], [], 10)[0]
    env['DISPLAY'] = ':'+os.read(rd,32).decode().strip()
    os.close(rd)
    (out/'display').write_text(env['DISPLAY'])
    start(['openbox'], 'openbox')
    time.sleep(.5)
    dev = start(['dbus-run-session','--',cli,'dev','-p','linux',str(repo/'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {page['count']}")
    size()
    click('messages',dy=-36)
    events=get_transcript(page['sessions'][0])
    assert f"{len(events)} events" in shot('02-transcript')
    click('source')
    copy_compare(events[0]['text'],'source-parity')
    click('Markdown')
    tool=next(e for e in events if e['type']=='tool_result')
    click(tool['tool_name'],index=1)
    copy_compare(tool['text'],'tool-parity')
    shot('03-tool-expanded')
    passed('DEV_TRANSCRIPT_AND_EXACT_COPY')
    click(tool['tool_name'],index=1)
    click('Back')
    # Find the existing real-model Markdown conversation by scrolling the real list.
    md=next(s for s in page['sessions'] if s['title']=='Render Markdown formatting test')
    for _ in range(100):
        if any('Markdown' in r['text'] for r in words()): break
        scroll(3)
    else: raise AssertionError('Markdown session not found in real list')
    click('Markdown')
    md_events=get_transcript(md)
    assert f"{len(md_events)} events" in shot('04-markdown')
    # The assistant response is below the user's long Markdown request.
    scroll(6)
    shot('05-markdown-bottom')
    size(440,940)
    shot('06-narrow')
    passed('REAL_MARKDOWN_AND_NARROW_WINDOW')
    stop(dev)
    archive=repo/'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar: tar.extractall(out/'unpacked',filter='data')
    binary=out/'unpacked/roost/bin/roost'
    (out/'release.sha256').write_text(hashlib.sha256(archive.read_bytes()).hexdigest())
    release=start(['dbus-run-session','--',str(binary)],'07-release',cwd=out)
    wait_window(release,'07-release',f"Connected - {page['count']}")
    size()
    click('messages',dy=-36)
    # The session this opens is live (the hub's first row is usually a turn still
    # running), so its event count can grow between the dev window and this one:
    # measured 126 → 127 within one run. The count is re-read here and either
    # value is accepted — a probe that pins a moving number fails on a healthy
    # hub, which is the opposite of what it is for.
    now = len(get_transcript(page['sessions'][0]))
    words = shot('08-release-transcript')
    assert any(f"{n} events" in words for n in {len(events), now}), (len(events), now, words)
    passed('UNPACKED_RELEASE_TRANSCRIPT')
    stop(release)
    env['ROOST_HUB_URL']='http://127.0.0.1:1'
    offline=start(['dbus-run-session','--',str(binary)],'09-offline',cwd=out)
    wait_window(offline,'09-offline','Offline')
    passed('OFFLINE_VISIBLE')
    stop(offline)
finally:
    for proc in reversed(procs): stop(proc)
    remaining=[]
    for proc in procs:
        p=run(['pgrep','-g',str(proc.pid)],check=False)
        if p.returncode == 0: remaining.extend(p.stdout.splitlines())
    (out/'cleanup.json').write_text(json.dumps({'remaining_pids':remaining}))
    assert not remaining, remaining
    print('OUTPUT='+str(out), flush=True)
