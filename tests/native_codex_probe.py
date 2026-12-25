#!/usr/bin/env python3
"""Actual native Codex and compiled Gateway acceptance using loopback fixture only."""
from handoff_fixture import controlled_source,verify_controlled_handoff,MARKER
import argparse, json, pathlib, tempfile, subprocess, threading, time, re, uuid, os
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
import urllib.request, urllib.error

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
        external_config=data/"existing-fixture.json"
        external_config.write_text(json.dumps({"profiles":[{"id":"existing-fixture","engine":"codex","label":"Existing fixture","path":str(profile)}]}),encoding="utf8")
        external_config.chmod(0o600)
        leases={};bindings={}
        def start(port=0):
            nonlocal p
            leases.clear()
            p=subprocess.Popen([args.gateway,'-addr','127.0.0.1:'+str(port),'-data',str(data),'-web',args.web,'-codex-bin',args.codex,'-existing-profile-config',str(external_config)],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,encoding='utf8',errors='replace')
            line=p.stdout.readline();m=re.search(r'http://127\.0\.0\.1:(\d+)',line)
            if not m:
                code=p.poll()
                raise RuntimeError(f'Gateway startup failed {code}: '+p.stderr.read()[:300])
            return int(m.group(1))
        def stop():
            nonlocal p
            if p and p.poll() is None:
                p.terminate();p.wait(timeout=15)
                if os.name=="nt":time.sleep(1.5)
            p=None
        port=start();token=(data/'owner-token').read_text().strip()
        def call(method,path,body=None,code=200,auth=True):
            h={'Authorization':'Bearer '+token} if auth else {}
            m=re.fullmatch(r'/sessions/([^/]+)/agents/([^/]+)/(messages|resume|interrupt)',path)
            if m and method=='POST' and auth and m.group(2) in bindings and bindings[m.group(2)]['sessionId']==m.group(1):
                b=bindings[m.group(2)];cid=b['id']
                if cid not in leases:
                    host=call('GET','/host')
                    c=call('POST','/session-connections',{'hostId':host['hostId'],'engine':b['engine'],'profileScopeId':b['profileRef'],'nativeSessionId':b['nativeThreadId'],'labSessionId':b['sessionId'],'mode':'debug','clientConnectionId':str(uuid.uuid4())},201)['connection']
                    leases[cid]=c
                c=leases[cid]
                call('POST','/session-connections/'+c['connectionId']+'/heartbeat',{'leaseId':c['leaseId'],'fence':c['fence']},204)
                h.update({'X-JJRemote-Connection':c['connectionId'],'X-JJRemote-Lease':c['leaseId'],'X-JJRemote-Fence':str(c['fence'])})

            data=json.dumps(body).encode() if body is not None else None
            if data is not None:h['Content-Type']='application/json'
            request=urllib.request.Request(f'http://127.0.0.1:{port}/api/v1'+path,data=data,headers=h,method=method)
            try:
                with urllib.request.urlopen(request,timeout=25) as response:
                    actual=response.status;result=json.loads(response.read()) if actual!=204 else None
            except urllib.error.HTTPError as e:
                actual=e.code;result=json.loads(e.read())
            assert actual==code,(method,path,actual,result,code)
            return result
        def binding(sid,mode='create',nid=''):
            b=call('POST',f'/sessions/{sid}/agents',{'mode':mode,'nativeThreadId':nid,'label':'Codex native fixture'},201)
            bindings[b['id']]=b;return b
        def status(sid,bid,rid):
            snap=call('GET',f'/sessions/{sid}/snapshot')
            return next((r for a in snap['agents'] if a['id']==bid for r in a['requests'] if r['id']==rid),None)
        def send(sid,bid,text):
            rid=str(uuid.uuid4())
            p=f'/sessions/{sid}/agents/{bid}/messages'
            call('POST',p,{'requestId':rid,'text':text},202)
            call('POST',p,{'requestId':rid,'text':text},200)
            call('POST',p,{'requestId':rid,'text':text+'X'},409)
            call('POST',p,{'requestId':str(uuid.uuid4()),'text':'JJ-NATIVE-MUST-NOT-SEND'},409)
            return rid
        def wait(sid,bid,rid,text):
            end=time.time()+30
            while time.time()<end:
                r=status(sid,bid,rid)
                if r and r['status'] in ('completed','failed','interrupted','uncertain'):
                    assert r['status']=='completed' and r['output']==text+'-PONG',r
                    assert r['nativeTurnId']
                    return r
                time.sleep(.15)
            raise RuntimeError('native turn timeout')
        try:
            call('GET','/sessions',code=401,auth=False)
            sa=call('POST','/sessions',{'title':'Native A'},201)['id']
            sb=call('POST','/sessions',{'title':'Native B'},201)['id']
            a=binding(sa);b=binding(sb)
            assert a['nativeThreadId']!=b['nativeThreadId']
            print('native bindings',a['nativeThreadId'],b['nativeThreadId'],flush=True)
            call('GET',f'/sessions/{sb}/agents/{a["id"]}/history',code=404)
            call('POST',f'/sessions/{sb}/agents',{'mode':'attach','nativeThreadId':a['nativeThreadId'],'label':'bad'},409)
            call('POST',f'/sessions/{sa}/agents',{'mode':'attach','nativeThreadId':'00000000-0000-4000-8000-000000000001','label':'unknown'},404)
            ra=send(sa,a['id'],'JJ-NATIVE-ALPHA1');rb=send(sb,b['id'],'JJ-NATIVE-BETA1')
            x=wait(sa,a['id'],ra,'JJ-NATIVE-ALPHA1');y=wait(sb,b['id'],rb,'JJ-NATIVE-BETA1')
            assert x['nativeTurnId']!=y['nativeTurnId']
            cat=call('GET','/agents/'+a['engine']+'/sessions?scope='+a['profileRef'])
            ids={n['nativeThreadId'] for n in cat['sessions']}
            assert {a['nativeThreadId'],b['nativeThreadId']} <= ids,cat
            hist=call('GET',f'/sessions/{sa}/agents/{a["id"]}/history')['items']
            assert any(i.get('clientId')==ra and i.get('text')=='JJ-NATIVE-ALPHA1' for i in hist)
            assert not any('BETA1' in i.get('text','') for i in hist)
            # Existing-native observer on exact same real transcript, no profile clone.
            host=call('GET','/host')
            def external(n,mode='observer',code=201):
                return call('POST','/external-session-connections',{'hostId':host['hostId'],'engine':'codex','profileScopeId':'existing-fixture','nativeSessionId':n['nativeThreadId'],'mode':mode,'clientConnectionId':str(uuid.uuid4())},code)
            def extread(c,cursor=''):
                from urllib.parse import quote
                return call('GET','/external-session-connections/'+c['connectionId']+'/history?cursor='+quote(cursor))
            extA=external(a);extB=external(b);extA2=external(a)
            external(a,'debug',403)
            pA=extread(extA);pB=extread(extB);pA2=extread(extA2)
            assert any(i.get('text')=='JJ-NATIVE-ALPHA1-PONG' for i in pA['items']),pA
            assert any(i.get('text')=='JJ-NATIVE-BETA1-PONG' for i in pB['items']),pB
            assert not any('BETA1' in i.get('text','') for i in pA['items'])
            assert pA['items']==pA2['items']
            cursorA,cursorB=pA['nextCursor'],pB['nextCursor']
            assert cursorA and cursorB
            time.sleep(.25)
            assert extread(extA,cursorA)['items']==[]
            snap=call('GET',f'/sessions/{sa}/snapshot')
            events=call('GET',f'/sessions/{sa}/events?after_seq=0')['events']
            assert any(e['type']=='agent.message.delta' for e in events),events
            stop();port=start(port)
            call('GET','/external-session-connections/'+extA['connectionId']+'/history',code=403)
            extA=external(a);extB=external(b)
            call('POST',f'/sessions/{sa}/agents/{a["id"]}/resume',{},204)
            ra2=send(sa,a['id'],'JJ-NATIVE-ALPHA2');z=wait(sa,a['id'],ra2,'JJ-NATIVE-ALPHA2')
            newA=extread(extA,cursorA);newB=extread(extB,cursorB)
            assert any(i.get('text')=='JJ-NATIVE-ALPHA2-PONG' for i in newA['items']),newA
            assert not any('ALPHA1' in i.get('text','') or 'BETA1' in i.get('text','') for i in newA['items'])
            assert newB['items']==[]
            call('POST','/external-session-connections/'+extA['connectionId']+'/release',{},204)
            call('GET','/external-session-connections/'+extA['connectionId']+'/history',code=403)
            print('PASS: exact external observers, native history and append cursor, 2 IDs isolated, same-ID two observers, debug denied, restart cursor and no replay',flush=True)
            snap=call('GET',f'/sessions/{sa}/snapshot')
            assert snap['agents'][0]['nativeThreadId']==a['nativeThreadId']
            hist=call('GET',f'/sessions/{sa}/agents/{a["id"]}/history')['items']
            assert any(i.get('clientId')==ra and i.get('text')=='JJ-NATIVE-ALPHA1' for i in hist)
            assert any(i.get('clientId')==ra2 and i.get('text')=='JJ-NATIVE-ALPHA2' for i in hist)
            # Seed a genuinely existing native thread in the same dedicated
            # profile using a separate native App Server, not the Gateway.
            sc=call('POST','/sessions',{'title':'Attach existing'},201)['id']
            workspace=data/'agent-workspaces'/sc;workspace.mkdir(mode=0o700)
            stop()
            isolated={k:os.environ[k] for k in ('PATH','SystemRoot','WINDIR','SystemDrive','COMSPEC','PATHEXT','LANG','LC_ALL') if k in os.environ}
            home=profile/'home';temp=profile/'tmp'
            isolated.update({'HOME':str(home),'USERPROFILE':str(home),'CODEX_HOME':str(profile),'APPDATA':str(home/'config'),'LOCALAPPDATA':str(home/'data'),'XDG_CONFIG_HOME':str(home/'config'),'XDG_DATA_HOME':str(home/'data'),'XDG_CACHE_HOME':str(home/'cache'),'TMPDIR':str(temp),'TEMP':str(temp),'TMP':str(temp),'NO_PROXY':'127.0.0.1,localhost'})
            cli=subprocess.Popen([args.codex,'app-server','--stdio','-c','approval_policy="never"','-c','sandbox_mode="read-only"'],cwd=workspace,env=isolated,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True,encoding='utf8')
            try:
                seq=0
                def rpc(method,params):
                    nonlocal seq
                    seq+=1;cli.stdin.write(json.dumps({'id':seq,'method':method,'params':params})+'\n');cli.stdin.flush()
                    while True:
                        line=cli.stdout.readline()
                        assert line,'native CLI closed'
                        frame=json.loads(line)
                        if frame.get('id')==seq:
                            assert 'error' not in frame,frame.get('error')
                            return frame['result']
                rpc('initialize',{'clientInfo':{'name':'jjremote_attach_fixture','version':'1'},'capabilities':{'experimentalApi':True}})
                cli.stdin.write('{"method":"initialized"}\n');cli.stdin.flush()
                created=rpc('thread/start',{'cwd':str(workspace),'approvalPolicy':'never','sandbox':'read-only','historyMode':'paginated','ephemeral':False,'environments':[]})
                existing=created['thread']['id']
                turn=rpc('turn/start',{'threadId':existing,'clientUserMessageId':str(uuid.uuid4()),'input':[{'type':'text','text':'JJ-NATIVE-ATTACH-SEED'}]})['turn']['id']
                while True:
                    line=cli.stdout.readline();assert line,'native seed CLI closed'
                    frame=json.loads(line)
                    if frame.get('method')=='turn/completed' and frame['params']['turn']['id']==turn:
                        assert frame['params']['turn']['status']=='completed';break
            finally:
                cli.stdin.close()
                try:cli.wait(timeout=8)
                except subprocess.TimeoutExpired:cli.terminate();cli.wait(timeout=10)
            port=start(port)
            call('POST',f'/sessions/{sb}/agents',{'mode':'attach','nativeThreadId':existing,'label':'foreign workspace'},404)
            native_args=['-codex-bin',args.codex]
            controlled_source(args.gateway,data,'codex',sc,existing,native_args,locked=True)
            stop()
            controlled_source(args.gateway,data,'codex',sc,existing,native_args)
            port=start(port)
            attached=verify_controlled_handoff(call,'codex',sc,existing,data)
            bindings[attached['id']]=attached
            external_catalog=call('GET','/agents/codex/sessions?scope=existing-fixture')
            external_row=next(x for x in external_catalog['sessions'] if x['nativeThreadId']==existing)
            assert external_row.get('handoffReady') and external_row.get('handoffManagedScope')=='jjremote-codex' and not external_row.get('debugAvailable')
            assert attached['nativeThreadId']==existing
            hist=call('GET',f'/sessions/{sc}/agents/{attached["id"]}/history')['items']
            assert any(i.get('text')=='JJ-NATIVE-ATTACH-SEED-PONG' for i in hist)
            rid=send(sc,attached['id'],'JJ-NATIVE-ATTACH-WAKE');wait(sc,attached['id'],rid,'JJ-NATIVE-ATTACH-WAKE')
            stop();port=start(port)
            resumed=verify_controlled_handoff(call,'codex',sc,existing,data)
            assert resumed['id']==attached['id'] and resumed['nativeThreadId']==existing
            retained=call('GET',f'/sessions/{sc}/agents/{attached["id"]}/history')['items']
            assert any(i.get('text')=='JJ-NATIVE-ATTACH-WAKE-PONG' for i in retained)
            assert sorted(calls)==sorted(['JJ-NATIVE-ALPHA1','JJ-NATIVE-BETA1','JJ-NATIVE-ALPHA2','JJ-NATIVE-ATTACH-SEED','JJ-NATIVE-ATTACH-WAKE',MARKER]),calls
            print('PASS: actual native threads, exact request/turn history, streaming deltas, cross-session rejection, busy/duplicate denial, same UUID restart, explicit existing-thread attach with wrong workspace denial; 6 fixture calls, no hosted model',flush=True)
        finally:
            stop();provider.shutdown()
if __name__=='__main__':main()
