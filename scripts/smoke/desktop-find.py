#!/usr/bin/env python3
"""M320: native find navigation retains message identity and reading context.

Isolated HTTP/SSE fixture; GTK adjustment values and screenshots, no OCR.
The preload only observes this test process's GTK widgets; no product hooks.
"""
import argparse
from importlib import import_module
import json
from pathlib import Path
import re
import subprocess
import time
from PIL import Image

local = import_module('desktop-local-newchat-pending')
fields, ink, column = local.fields, local.ink, local.column
native = import_module('desktop-settings-probe')
METER = r'''
#include <gtk/gtk.h>
#include <dlfcn.h>
#include <stdio.h>
static void visit(GtkWidget *w, int *index) {
  if (!gtk_widget_get_mapped(w)) return;
  if (GTK_IS_SCROLLED_WINDOW(w)) {
    GtkAdjustment *a=gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(w));
    fprintf(stderr,"READING %d %d %.2f %.2f %.2f\n",(*index)++,gtk_widget_get_width(w),gtk_adjustment_get_value(a),gtk_adjustment_get_upper(a),gtk_adjustment_get_page_size(a));
  }
  for(GtkWidget *c=gtk_widget_get_first_child(w);c;c=gtk_widget_get_next_sibling(c)) visit(c,index);
}
static gboolean sample(gpointer unused) {
  GListModel *windows=gtk_window_get_toplevels(); int index=0;
  for(unsigned i=0;i<g_list_model_get_n_items(windows);i++) {
    GtkWidget *w=g_list_model_get_item(windows,i); visit(w,&index); g_object_unref(w);
  }
  return G_SOURCE_CONTINUE;
}
__attribute__((constructor)) static void start(void) { g_timeout_add(100,sample,NULL); }
'''

class Service(local.Fixture):
    def __init__(self):
        self.events = [dict(id=i, role='assistant', type='assistant_text', text=f'Anchor {i:02d}. History paragraph for careful reading.\n\nA second line keeps each message easy to distinguish.') for i in range(1, 41)]
        self.frames_out, self.requests, self.pending = [], [], ''
        self.transcript_status = 200
        self.token = 'reading-fixture-token'
        super().__init__('success')

    def serve(self):
        local.asyncio.set_event_loop(self.loop)
        app = local.web.Application(); app.router.add_route('*', '/{path:.*}', self.get)
        self.runner = local.web.AppRunner(app)
        async def start():
            await self.runner.setup()
            site = local.web.TCPSite(self.runner, '127.0.0.1', 0); await site.start()
            self.port = site._server.sockets[0].getsockname()[1]; self.ready.set()
        self.loop.run_until_complete(start()); self.loop.run_forever(); self.loop.close()

    def emit(self, kind, text=''):
        self.frames_out.append(dict(type=kind, text=text, session_id='a'))

    def add(self):
        self.events.append(dict(id=len(self.events)+1, role='assistant', type='assistant_text', text=f'New message {len(self.events)-39}'))
        self.emit('result')

    async def get(self, request):
        path = request.path
        self.requests.append(dict(path=path, method=request.method, credential_matches=request.headers.get('Authorization') == 'Bearer '+self.token))
        if request.method != 'GET': return local.web.json_response({}, status=405)
        if path.endswith('/events'):
            await local.asyncio.sleep(.2)
            since = int(request.headers.get('Last-Event-ID', '0'))
            body = ''.join(f'id: {i+1}\nevent: {f["type"]}\ndata: {json.dumps(f)}\n\n' for i, f in enumerate(self.frames_out) if i >= since)
            return local.web.Response(text=body or ': ping\n\n', content_type='text/event-stream')
        if path.endswith('/agents'): body = dict(agents=[dict(name='fake', primary=True, send=True, terminal=True)])
        elif path.endswith('/sessions'): body = dict(sessions=[dict(id=x, agent='fake', title='Reading '+x.upper(), status='idle', message_count=40) for x in ('a','b')], count=2)
        elif path.endswith('/transcript'):
            if self.transcript_status != 200: return local.web.json_response(dict(error='reading unavailable'),status=self.transcript_status)
            body = dict(events=self.events if '/a/' in path else getattr(self, 'other_events', self.events[:40]))
        elif path.endswith('/screen'): body = dict(text='Fixture terminal screen', lines=1, complete=True)
        elif path.endswith('/approvals'): body = dict(approvals=[])
        else: return local.web.json_response({}, status=404)
        return local.web.json_response(body)


def row_scenario(p, service, phase, tr, snap, click, edit, result):
    def has(text):
        tree = (p.out/(p.label+'-'+last[0]+'-native.png.txt')).read_text()
        return any(text in json.loads(line[line.index(' \"')+1:]) for line in tree.splitlines() if ' Text ' in line and ' \"' in line)
    last = ['']
    def shot(name): last[0] = name; snap(name)
    click('Reading A'); time.sleep(.8); shot('rows-open')
    click('toolA'); shot('expanded-a'); assert has('BODY_A')
    edit('toolB'); shot('filtered-b')
    if phase == 'before':
        assert has('BODY_B'); result.update(passed=True, reproduced_row_state_transfer=True); return
    assert not has('BODY_B')
    click(tr['findClear']); shot('clear-name'); assert has('BODY_A') and not has('BODY_B')
    edit('body_b'); shot('body-match'); assert has('BODY_B')
    click('toolB'); shot('fold-search'); assert not has('BODY_B')
    click(tr['findClear']); shot('clear-body'); assert has('BODY_A') and not has('BODY_B')
    edit('PROSE_A'); shot('prose-a'); click(tr['raw']); shot('raw-a'); assert has('## PROSE_A')
    click(tr['findClear']); edit('PROSE_B'); shot('prose-b'); assert not has('## PROSE_B')
    click(tr['findClear']); shot('raw-restored'); assert has('## PROSE_A')
    edit('CopyBody'); shot('copy-row')
    click(tr['copy']); shot('copied-a'); assert has(tr['copied'])
    def clipboard(): return ink.run(['xclip','-selection','clipboard','-o'], env=p.env).stdout
    assert clipboard() == service.events[-1]['text']
    service.events[-1]['text'] = 'CopyBody updated\n' + '完整新内容 0123456789\n'*24 + 'COPY_END'
    click(tr['refreshTranscript']); time.sleep(.6); shot('copy-update'); assert not has(tr['copied'])
    click(tr['copy']); shot('copied-b'); assert has(tr['copied']) and clipboard() == service.events[-1]['text']
    click(tr['copied']); assert clipboard() == service.events[-1]['text']
    result['clipboard_bytes'] = len(clipboard().encode())
    click(tr['findClear']); shot('restored-before-switch')
    click('Reading B'); time.sleep(.6); shot('session-b')
    assert not has('BODY_A') and not has('BODY_B') and not has('## PROSE_A') and not has(tr['copied'])
    edit('CopyBody'); shot('session-b-copy'); click(tr['copy']); assert clipboard() == service.other_events[-1]['text']
    replacement = Service(); replacement.events = [dict(row) for row in service.events]; replacement.events[-1]['text'] = 'CopyBody from replacement hub\nSOURCE_C_END'
    try:
        click(tr['settingsTitle']); p.test_label = tr['done']; shot('source-settings')
        for index,value in [(0,f'http://127.0.0.1:{replacement.port}'),(1,replacement.token)]:
            click(('TextField',index)); ink.run(['xdotool','key','--clearmodifiers','ctrl+a'],env=p.env)
            ink.run(['xdotool','type','--clearmodifiers',value],env=p.env); shot('source-edit-'+str(index))
        click(tr['saveLabel']); shot('source-saved'); click(tr['done']); p.test_label = tr['settingsTitle']; shot('source-applied')
        click('Reading B'); time.sleep(.5); shot('source-b')
        assert not has('BODY_A') and not has('## PROSE_A') and not has(tr['copied'])
        edit('CopyBody'); shot('source-copy'); click(tr['copy']); assert clipboard() == replacement.events[-1]['text']
        assert all(r['credential_matches'] for r in replacement.requests)
        result['source_reset'] = True
    finally:
        replacement.stop(); (p.out/(p.label+'-replacement-requests.json')).write_text(json.dumps(replacement.requests,indent=2))
    assert all(r['credential_matches'] for r in service.requests)
    result.update(passed=True, row_selection=True, body_reveal=True, copy_update=True, session_reset=True)


def capture(args, binary, phase, theme):
    service = Service()
    if args.rows:
        service.events = [dict(id=i,role='tool' if kind=='tool_result' else 'assistant',type=kind,text=text,tool_name=name) for i,kind,text,name in [
            (0,'tool_result','BODY_A','toolA'),(0,'tool_result','Output line\n'*18+'BODY_B','toolB'),
            (7,'assistant_text','## PROSE_A',''),(7,'assistant_text','## PROSE_B',''),(9,'future_event','CopyBody original\nComplete original','')]]
    if args.rows:
        service.other_events = [dict(row) for row in service.events]; service.other_events[-1]['text'] = 'CopyBody from session B\nSESSION_B_END'
    p = ink.Probe(args.output, phase+'-'+theme, binary)
    result = dict(phase=phase, theme=theme, passed=False, samples={})
    try:
        for key in list(p.env):
            if key.startswith('ROOST_'): p.env.pop(key)
        p.port, p.token = service.port, service.token
        cfg = p.write_settings(theme); doc = json.loads(cfg.read_text()); doc['hermes'] = dict(url='', token='')
        lang = 'zh' if theme == 'white' and phase == 'after' else 'en'
        doc['ui']['language'] = lang; cfg.write_text(json.dumps(doc))
        tr = json.loads((Path(__file__).resolve().parents[2]/f'app/locales/{lang}.json').read_text())
        commands = args.output/(p.label+'-commands'); commands.mkdir()
        p.env.update(HERDR_SOCKET_PATH=str(args.output/'absent.sock'), DISPLAY=column.free_display(), ASUKA_COMMANDS=str(commands.resolve()), ASUKA_DUMP='1', LD_PRELOAD=str(args.output/'meter.so'))
        p.start(['Xvfb', p.env['DISPLAY'], '-screen','0','1400x2200x24','-nolisten','tcp'], 'xvfb'); time.sleep(.5)
        p.start(['openbox'], 'openbox'); time.sleep(.3)
        proc = p.start([str(binary)], 'window'); log = args.output/(p.label+'-window.log'); wid = p.wait_window(proc,log)
        ink.run(['xdotool','windowsize',wid,'1280', '1600' if args.rows else '900'],env=p.env); time.sleep(.5)
        p.test_label, p.expected_fields, tree = tr['settingsTitle'], [], ''
        def snap(name):
            nonlocal tree
            _, tree = native.native_frame(p,name)
            values = re.findall(r'READING (\d+) (\d+) ([\d.]+) ([\d.]+) ([\d.]+)', log.read_text())
            # Inspect only the newest sample, including short/empty documents.
            start = max((i for i,v in enumerate(values) if v[0] == '0'), default=0)
            values = [list(map(float,v)) for v in values[start:] if int(v[1]) > 600]
            value = values[0] if values else [0]*5
            result['samples'][name] = value
            (p.out/(p.label+'-partial.json')).write_text(json.dumps(result,indent=2))
            (p.out/(p.label+'-requests.json')).write_text(json.dumps(service.requests,indent=2))
            return value[2:]
        snap('boot'); w,h = map(int,re.search(r'\[0,0 (\d+)x(\d+)\]',tree).groups())
        sw,sh = Image.open(p.shot(wid,'boot')).size; p.offset=((sw-w)//2,sh-h-(sw-w)//2)
        def click(label):
            x,y,r,b = native.native_rect(p,tree,label); fields.click(p,((x+r)//2,(y+b)//2)); time.sleep(.2)
        def top(direction='4'):
            x,y,r,b = native.native_rect(p,tree,('Scroll',1))
            ink.run(['xdotool','mousemove',str((x+r)//2),str((y+b)//2),'click','--repeat','8','--delay','50',direction],env=p.env); time.sleep(.5)
            return snap('history')
        def latest():
            pattern = re.escape(tr['newMessages']).replace(re.escape('{count}'),r'\d+')
            label = next((json.loads(line[line.index(' \"')+1:]) for line in tree.splitlines() if ' Text ' in line and re.search(pattern,line)),tr['returnToLatest'])
            click(label); snap('latest')
        def edit(value, index=0):
            click(('TextField',index)); ink.run(['xdotool','key','--clearmodifiers','ctrl+a'],env=p.env)
            ink.run(['xdotool','type','--clearmodifiers',value],env=p.env); time.sleep(.2); snap('query-'+value)
        if args.rows:
            row_scenario(p,service,phase,tr,snap,click,edit,result); return result
        def at_latest(name):
            y,upper,page=snap(name); assert abs(y+page-upper)<3,(name,y,upper,page)
        def held(expected,name):
            y,_,_=snap(name); assert abs(y-expected)<3,(name,expected,y)
            assert tr['returnToLatest'] in tree or tr['newMessages'].split('{count}')[0] in tree
        def refresh(name):
            click(tr['refreshTranscript']); time.sleep(.7); return snap(name)
        def choose(label, name):
            click(label); time.sleep(.7); return snap(name)
        click('Reading A'); time.sleep(.8); at_latest('opened')
        old,_,_=top(); assert old>100
        edit('anchor'); snap('first-hit')
        if phase == 'before':
            assert tr['findNext'] not in tree and tr['findPrevious'] not in tree
            result.update(passed=True,reproduced_missing_navigation=True); return result
        def position(n,count=40):
            assert tr['findPosition'].replace('{current}',str(n)).replace('{count}',str(count)) in tree
        def navigate(label,n,count=40):
            reads=sum(r['path'].endswith('/transcript') for r in service.requests)
            click(tr[label]); snap('hit-'+str(n)); position(n,count)
            assert sum(r['path'].endswith('/transcript') for r in service.requests)==reads
        def selected_visible(number):
            y,upper,page=snap('visible-'+str(number)); assert page>=48,(y,upper,page)
            label=f'Anchor {number:02d}. History paragraph for careful reading.'
            _,top_row,_,bottom_row=native.native_rect(p,tree,label)
            _,top_scroll,_,bottom_scroll=native.native_rect(p,tree,('Scroll',1))
            # Tree layout coordinates are content-relative; GTK supplies the offset.
            assert top_scroll<=top_row-y<bottom_row-y<=bottom_scroll,(number,top_row,y,top_scroll,bottom_scroll)
        position(1); selected_visible(1)
        navigate('findPrevious',1); navigate('findNext',2); selected_visible(2)
        navigate('findNext',3); selected_visible(3)
        # Tab from the search field through Clear and Previous onto Next.
        click(('TextField',0)); ink.run(['xdotool','key','Tab','Tab','Tab','Return'],env=p.env)
        snap('keyboard-next'); position(4); selected_visible(4)
        top('5'); navigate('findNext',5); selected_visible(5)
        service.events.insert(0,dict(id=99,role='assistant',type='assistant_text',text='Anchor inserted'))
        refresh('inserted'); position(6,41); selected_visible(5)
        service.events=[e for e in service.events if e['id']!=5]
        refresh('removed'); position(6); selected_visible(6)
        edit('Draft A',1); choose('Reading B','find-b'); edit('absent'); edit('Draft B',1)
        choose('Reading A','find-a-restored'); position(6); selected_visible(6)
        p.expected_fields=['anchor','Draft A']; facts,_=native.native_frame(p,'a-inputs'); assert all(facts['draft_matches'])
        click(tr['settingsTitle']); p.test_label=tr['done']; snap('settings')
        click(tr['done']); p.test_label=tr['settingsTitle']; snap('settings-done')
        choose('Reading A','settings-reopened'); position(6); selected_visible(6)
        service.transcript_status=503; refresh('failure'); assert tr['failedTranscript'] in tree and 'Anchor 01' not in tree
        service.transcript_status=200; refresh('failure-recovered'); position(6); selected_visible(6)
        edit('Anchor 40'); position(1,1); selected_visible(40)
        navigate('findNext',1,1); navigate('findPrevious',1,1)
        edit('unmatched query ' * 12); position(0,0); assert tr['findNothing'] in tree
        navigate('findNext',0,0); navigate('findPrevious',0,0)
        for label in [('TextField',0),('TextField',1),tr['findPrevious'],tr['findNext'],tr['findClear']]:
            x,y,r,b=native.native_rect(p,tree,label); assert 0<=x<r<=1280 and p.offset[1]<=y<b<=900+p.offset[1],(label,x,y,r,b)
        click(tr['findClear']); held(old,'clear-body-choice')
        choose('Reading B','b-restored'); assert tr['findNothing'] in tree
        p.expected_fields=['absent','Draft B']; facts,_=native.native_frame(p,'b-inputs'); assert all(facts['draft_matches'])
        choose('Reading A','a-final'); edit('anchor'); latest()
        choose('Reading B','follow-away'); service.add(); choose('Reading A','follow-reopened'); at_latest('follow-restored')
        assert tr['returnToLatest'] not in tree
        match_y=result['samples']['visible-6'][2]
        result.update(reading_choice=old,find_choice=match_y,settings=True,short_reopen=True,failure_recovery=True,drafts=True,explicit_latest=True)
        service.emit('status','turn started'); time.sleep(.7); snap('queue-running')
        edit('Queued A',1); click(tr['sendLabel']); snap('queue-added'); assert 'Queued A' in tree
        edit('Draft A',1); choose('Reading B','queue-away'); assert 'Queued A' not in tree
        choose('Reading A','queue-restored'); assert 'Queued A' in tree
        p.expected_fields=['','Draft A']; facts,_=native.native_frame(p,'queue-draft'); assert all(facts['draft_matches'])
        result['queue_preserved']=True
        # Every visible control remains within the 900px window.
        snap('controls-900')
        for label in [('TextField',0),('TextField',1),tr['showTerminal']]:
            x,y,r,b=native.native_rect(p,tree,label); assert p.offset[1]<=y<b<=900+p.offset[1],(label,y,b)
        top(); edit('anchor')
        replacement=Service(); replacement.token='replacement-reading-fixture-token'
        replacement.events=[dict(e,text=e['text'].replace('Anchor','Replacement')) for e in replacement.events]
        try:
            click(tr['settingsTitle']); p.test_label=tr['done']; snap('replacement-settings')
            for index,value in [(0,f'http://127.0.0.1:{replacement.port}'),(1,replacement.token)]:
                click(('TextField',index)); ink.run(['xdotool','key','--clearmodifiers','ctrl+a'],env=p.env)
                ink.run(['xdotool','type','--clearmodifiers',value],env=p.env); snap('replacement-field-'+str(index))
            click(tr['saveLabel']); snap('replacement-saved'); click(tr['done']); p.test_label=tr['settingsTitle']; snap('replacement-applied')
            click('Reading A'); time.sleep(.6); y,upper,page=snap('replacement-opened')
            assert abs(y+page-upper)<3 and 'Replacement 40' in tree and 'Anchor 01' not in tree,(y,upper,page)
            assert tr['returnToLatest'] not in tree and tr['findNothing'] not in tree
            edit('replacement'); position(1); assert snap('replacement-first')[0]<3
            assert all(r['credential_matches'] for r in replacement.requests)
            result['replacement_transcripts']=sum(r['path'].endswith('/transcript') for r in replacement.requests)
            (p.out/(p.label+'-replacement-requests.json')).write_text(json.dumps(replacement.requests,indent=2))
        finally: replacement.stop()
        assert all(r['credential_matches'] and r['method']=='GET' for r in service.requests+replacement.requests)
        result['posts']=0
        result['passed']=True
    except Exception as error:
        result['error']=repr(error)
    finally:
        p.stop(); service.stop()
        (args.output/(p.label+'-requests.json')).write_text(json.dumps(service.requests,indent=2))
        (args.output/(p.label+'-result.json')).write_text(json.dumps(result,indent=2))
        print(json.dumps(result),flush=True)
    return result


def main():
    parser=argparse.ArgumentParser(description=__doc__); parser.add_argument('--before',type=Path); parser.add_argument('--after',type=Path,required=True); parser.add_argument('--output',type=Path,required=True)
    parser.add_argument('--rows',action='store_true',help='message identity, find and clipboard scenario')
    parser.add_argument('--theme',choices=['black','white','gray'],help='resume a single theme without rerunning completed cases')
    args=parser.parse_args(); args.output.mkdir(parents=True,exist_ok=True)
    (args.output/'meter.c').write_text(METER)
    flags=subprocess.check_output(['pkg-config','--cflags','--libs','gtk4'],text=True).split()
    subprocess.run(['cc','-shared','-fPIC',str(args.output/'meter.c'),'-o',str(args.output/'meter.so'),'-ldl',*flags],check=True)
    results=[]
    for phase,binary,themes in [('before',args.before,['black','white']),('after',args.after,['black','white','gray'])]:
        if binary and (not args.theme or args.theme in themes):
            for theme in themes:
                if args.theme and theme != args.theme: continue
                results.append(capture(args,binary.resolve(),phase,theme))
                if not results[-1]['passed']: break
            if not results[-1]['passed']: break
    (args.output/'summary.json').write_text(json.dumps(results,indent=2))
    raise SystemExit(0 if all(r['passed'] for r in results) else 1)

if __name__=='__main__': main()
