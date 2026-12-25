#!/usr/bin/env python3
"""Actual native Codex and compiled Gateway acceptance using loopback fixture only."""
import argparse, json, pathlib, tempfile, subprocess, threading, time, re, uuid, os
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
import urllib.request, urllib.error
from concurrent.futures import ThreadPoolExecutor

class RetryDirectory(tempfile.TemporaryDirectory):
    # Windows terminates a Job Object asynchronously; retry only the
    # fixture's own temporary tree until handles are released.
    def cleanup(self):
        for attempt in range(60):
            try: return super().cleanup()
            except PermissionError:
                if attempt==59: raise
                time.sleep(.25)

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--codex',required=True)
    parser.add_argument('--gateway',required=True)
    parser.add_argument('--web',required=True)
    args=parser.parse_args()
    calls=[]
    class Fixture(BaseHTTPRequestHandler):
        def log_message(self,*a): pass
        def do_POST(self):
            if self.path!='/v1/responses':
                self.send_error(404);return
            try:
                b=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
                assert b['model']=='fixture-reply' and b['stream']
                us=[i['content'] for i in b['input'] if i.get('type')=='message' and i.get('role')=='user']
                text=us[-1] if isinstance(us[-1],str) else ''.join(p.get('text','') for p in us[-1])
                assert re.fullmatch(r'JJ-NATIVE-[A-Z0-9-]+',text),repr(text)
            except Exception:
                self.send_error(400);return
            calls.append(text)
            ident='resp_'+uuid.uuid4().hex;item='msg_'+ident
            reply=text+'-PONG'
            self.send_response(200);self.send_header('Content-Type','text/event-stream');self.end_headers()
            def event(kind,d):
                d['type']=kind
                self.wfile.write(('event: '+kind+'\ndata: '+json.dumps(d)+'\n\n').encode())
                self.wfile.flush()
            try:
                event('response.created',{'response':{'id':ident}})
                event('response.output_item.added',{'output_index':0,'item':{'type':'message','role':'assistant','id':item,'content':[]}})
                event('response.output_text.delta',{'item_id':item,'output_index':0,'content_index':0,'delta':text})
                time.sleep(1.3)
                event('response.output_text.delta',{'item_id':item,'output_index':0,'content_index':0,'delta':'-PONG'})
                event('response.output_item.done',{'output_index':0,'item':{'type':'message','role':'assistant','id':item,'content':[{'type':'output_text','text':reply}]}})
                event('response.completed',{'response':{'id':ident,'usage':{'input_tokens':1,'output_tokens':1,'total_tokens':2}}})
            except (BrokenPipeError,ConnectionResetError): pass
    provider=ThreadingHTTPServer(('127.0.0.1',0),Fixture)
    threading.Thread(target=provider.serve_forever,daemon=True).start()
    p=None
    with RetryDirectory(prefix='jjremote-native-') as tmp:
        data=pathlib.Path(tmp).resolve();profile=data/'codex-profile';profile.mkdir(mode=0o700)
        config=profile/'config.toml'
        config.write_text(f'''model = "fixture-reply"
model_provider = "jjremote_fixture"
approval_policy = "never"
sandbox_mode = "read-only"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
web_search = "disabled"
[analytics]
enabled = false
[model_providers.jjremote_fixture]
name = "JJRemote isolated fixture"
base_url = "http://127.0.0.1:{provider.server_port}/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
''',encoding='utf8')

        users=data/'host-users.json'
        def start(port=0):
            nonlocal p
            extra=['-host-users',str(users)] if users.exists() else []
            p=subprocess.Popen([args.gateway,'-addr','127.0.0.1:'+str(port),'-data',str(data),'-web',args.web,'-codex-bin',args.codex]+extra,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,encoding='utf8',errors='replace')
            line=p.stdout.readline();m=re.search(r'http://127\.0\.0\.1:(\d+)',line)
            if not m:raise RuntimeError('Gateway startup: '+p.stderr.read()[:300])
            return int(m.group(1))
        def stop():
            nonlocal p
            if p and p.poll() is None:
                p.terminate();p.wait(timeout=15)
                if os.name=='nt':time.sleep(1.5)
            p=None
        port=start();owner=(data/'owner-token').read_text().strip()
        def req(token,method,path,body=None,expected=None):
            h={'Authorization':'Bearer '+token}
            payload=json.dumps(body).encode() if body is not None else None
            if payload is not None:h['Content-Type']='application/json'
            r=urllib.request.Request(f'http://127.0.0.1:{port}/api/v1'+path,data=payload,headers=h,method=method)
            try:
                with urllib.request.urlopen(r,timeout=30) as response:
                    status=response.status;v=json.loads(response.read()) if status!=204 else None
            except urllib.error.HTTPError as e:status=e.code;v=json.loads(e.read())
            if expected is not None:assert status==expected,(path,status,expected,v)
            return status,v
        def call(token,method,path,body=None,expected=200):return req(token,method,path,body,expected)[1]
        def connect(token,b,mode,expected=201,lab=None):
            return call(token,'POST','/session-connections',{'hostId':hid,'engine':b['engine'],'profileScopeId':b['profileRef'],'nativeSessionId':b['nativeThreadId'],'labSessionId':lab or b['sessionId'],'mode':mode,'clientConnectionId':str(uuid.uuid4())},expected)
        def cp(c,path):return '/session-connections/'+c['connectionId']+path
        def beat(token,c):call(token,'POST',cp(c,'/heartbeat'),{'leaseId':c.get('leaseId',''),'fence':c['fence']},204)
        def send(token,c,rid,text,expected=202):return call(token,'POST',cp(c,'/messages'),{'leaseId':c.get('leaseId',''),'fence':c['fence'],'requestId':rid,'text':text},expected)
        def release(token,c):call(token,'POST',cp(c,'/release'),{},204)
        def wait(token,c,rid,text):
            deadline=time.monotonic()+25
            while time.monotonic()<deadline:
                snap=call(token,'GET',cp(c,'/snapshot'));r=next((r for r in snap['agents'][0]['requests'] if r['id']==rid),None)
                if r and r['status'] in ('completed','failed','uncertain','interrupted'):
                    assert r['status']=='completed' and r['output']==text+'-PONG',r;return r
                time.sleep(.1)
            raise AssertionError('native completion not seen')
        try:
            hid=call(owner,'GET','/host')['hostId']
            sa=call(owner,'POST','/sessions',{'title':'Host Alpha'},201)['id'];sb=call(owner,'POST','/sessions',{'title':'Host Beta'},201)['id']
            a=call(owner,'POST',f'/sessions/{sa}/agents',{'mode':'create','engine':'codex','nativeThreadId':'','label':'Alpha'},201)
            b=call(owner,'POST',f'/sessions/{sb}/agents',{'mode':'create','engine':'codex','nativeThreadId':'','label':'Beta'},201)
            # Materialize exact pre-existing native threads via native fixture then restart.
            for item,mark in [(a,'A'),(b,'B')]:
                c=connect(owner,item,'debug')['connection'];rid=str(uuid.uuid4());msg='JJ-NATIVE-SEED-'+mark
                send(owner,c,rid,msg);wait(owner,c,rid,msg);release(owner,c)
            stop()
            scope=lambda b:{'engine':b['engine'],'profileScopeId':b['profileRef'],'nativeSessionId':b['nativeThreadId']}
            operator='operator-'+uuid.uuid4().hex+uuid.uuid4().hex
            obs1='observer1-'+uuid.uuid4().hex+uuid.uuid4().hex;obs2='observer2-'+uuid.uuid4().hex+uuid.uuid4().hex
            foreign='foreign-'+uuid.uuid4().hex+uuid.uuid4().hex
            users.write_text(json.dumps({'users':[{'id':'operator','token':operator,'role':'debug','scopes':[scope(a)]},{'id':'obs1','token':obs1,'role':'observer','scopes':[scope(a)]},{'id':'obs2','token':obs2,'role':'observer','scopes':[scope(a)]},{'id':'foreign','token':foreign,'role':'observer','scopes':[scope(b)]}]}))
            users.chmod(0o600);port=start(port)
            assert call(owner,'GET','/host')['hostId']==hid
            assert {n['nativeThreadId'] for n in call(owner,'GET','/agents/codex/sessions?scope=jjremote-codex')['sessions']} >= {a['nativeThreadId'],b['nativeThreadId']}
            assert {n['nativeThreadId'] for n in call(obs1,'GET','/agents/codex/sessions?scope=jjremote-codex')['sessions']}=={a['nativeThreadId']}
            assert not call(obs1,'GET','/agents/codex/sessions?scope=jjremote-codex').get('nextCursor')
            call(obs1,'GET','/agents/codex/sessions?scope=jjremote-codex&cursor=unknown',expected=400)
            connect(obs1,a,'debug',403);connect(foreign,a,'observer',403)
            call(obs1,'GET','/sessions',expected=401)
            # Two independent authenticated clients race for the same canonical native identity.
            def contend(tok):
                try:return tok,connect(tok,a,'debug')['connection']
                except AssertionError as e:
                    assert '409' in str(e),str(e);return tok,None
            with ThreadPoolExecutor(2) as pool:races=list(pool.map(contend,[owner,operator]))
            won=[x for x in races if x[1]];assert len(won)==1,races;winner,c=won[0]
            loser=operator if winner==owner else owner
            oa=connect(obs1,a,'observer');ob=connect(obs2,a,'observer');o1=oa['connection'];o2=ob['connection'];assert oa['snapshot']['watermark']==oa['watermark']
            assert len(oa['snapshot']['panels'])==1 and len(oa['snapshot']['agents'])==1 and oa['snapshot']['devices']==[]
            # Owner's legacy path cannot sidestep lease; observer cannot send/interrupt/resume.
            rid=str(uuid.uuid4());msg='JJ-NATIVE-HOST-ALPHA'
            call(owner,'POST',f'/sessions/{sa}/agents/{a["id"]}/messages',{'requestId':rid,'text':msg},409)
            send(obs1,o1,rid,msg,403);call(obs2,'POST',cp(o2,'/interrupt'),{'leaseId':'','fence':0,'requestId':rid},403)
            call(obs2,'POST',cp(o2,'/resume'),{'leaseId':'','fence':0},403)
            # Unrelated panel event redacted from observers while preserving sequence.
            call(owner,'POST',f'/sessions/{sa}/panels',{'pluginId':'demo.echo','config':{'label':'PRIVATE OTHER PANEL'}},201)
            send(winner,c,rid,msg)
            r=wait(obs1,o1,rid,msg);assert wait(obs2,o2,rid,msg)['nativeTurnId']==r['nativeTurnId']
            for tok,obv,snap in [(obs1,o1,oa),(obs2,o2,ob)]:
                ev=call(tok,'GET',cp(obv,'/events?after_seq='+str(snap['watermark'])))
                assert any(x['type']=='session.redacted' for x in ev['events']) and any(x['type']=='agent.message.delta' for x in ev['events'])
                assert 'PRIVATE OTHER PANEL' not in json.dumps(ev)
            # A separate native B has its own concurrent writer.
            cb=connect(owner,b,'debug')['connection'];release(owner,cb)
            old_fence=c['fence'];start_at=time.monotonic()
            # No heartbeat for the previous debugger: real lease expiry.
            while time.monotonic()-start_at<21:
                time.sleep(4)
                beat(obs1,o1);beat(obs2,o2)
            c2=connect(loser,a,'debug')['connection'];assert c2['fence']>old_fence
            send(winner,c,str(uuid.uuid4()),'JJ-NATIVE-REJECT',409)
            send(loser,c2,rid,msg,200);send(loser,c2,rid,msg+'X',409)
            release(loser,c2);connect(owner,a,'debug',404,lab=sb)
            assert calls==['JJ-NATIVE-SEED-A','JJ-NATIVE-SEED-B',msg],calls
            print('PASS actual native catalog, 3 independent identities, one debug race winner, two observers, scope redaction, real expiry/fence and exact idempotency; 3 fixture calls',flush=True)
        finally:
            stop();provider.shutdown()
if __name__=='__main__':main()
