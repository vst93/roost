import json,socket,threading,time,sys,pathlib
root=pathlib.Path(sys.argv[1]); path=str(root/'fixture.sock')
loglock=threading.Lock()
def log(r):
 with loglock:
  with open(root/'window-rpc.jsonl','a') as f:f.write(json.dumps({'at':time.time(),**r})+'\n')
def handle(c):
 with c:
  for line in c.makefile('rb'):
   r=json.loads(line);log(r);m=r['method'];p=r.get('params',{})
   state=json.loads((root/'fixture-state.json').read_text()) if (root/'fixture-state.json').exists() else {}
   if state.get('delay',{}).get(m):time.sleep(state['delay'][m])
   if m in state.get('errors',{}):
    c.sendall((json.dumps({'id':r['id'],'error':{'code':'fixture_rejected','message':state['errors'][m]}})+'\n').encode());continue
   if m=='agent.list':
    result={'agents':[{'pane_id':'p-one','workspace_id':'w-isolated','terminal_title':'Local Search Alpha','agent_status':'idle','cwd':str(root),'agent':'claude','agent_session':{'kind':'path','value':str(root/'history.jsonl'),'source':'claude'}},{'pane_id':'p-two','workspace_id':'w-isolated','terminal_title':'Other Conversation','agent_status':'idle','cwd':str(root),'agent':'claude'}]}
    if 'agents' in state:result={'agents':state['agents']}
   elif m=='agent.read':result={'read':{'pane_id':p['target'],'text':'ISOLATED ORIGINAL SCREEN\nworkspace=w-isolated\nThis is NOT conversation history.','truncated':False}}
   elif m in ('agent.prompt','pane.send_input'):
    c.sendall((json.dumps({'id':r['id'],'error':{'code':'fixture_rejected','message':'ISOLATED simulated send failure'}})+'\n').encode());continue
   else:result={}
   if m=='agent.read' and 'screen' in state:result={'read':{'pane_id':p['target'],**state['screen']}}
   c.sendall((json.dumps({'id':r['id'],'result':result})+'\n').encode())
s=socket.socket(socket.AF_UNIX);s.bind(path);s.listen()
while True:
 c,_=s.accept();threading.Thread(target=handle,args=(c,),daemon=True).start()
