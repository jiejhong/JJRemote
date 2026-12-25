#!/usr/bin/env python3
"""Actual native OpenCode and compiled Gateway acceptance using loopback fixture only."""
from handoff_fixture import controlled_source,verify_controlled_handoff,MARKER
import argparse, json, pathlib, tempfile, subprocess, threading, time, re, uuid, os, socket, base64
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

def seed(binary,profile,workspace,provider_port,marker="JJ-NATIVE-ATTACH-SEED"):
    isolated={k:os.environ[k] for k in ('PATH','SystemRoot','WINDIR','SystemDrive','COMSPEC','PATHEXT','LANG','LC_ALL') if k in os.environ}
    home=profile/'home';tmp=profile/'tmp';password=uuid.uuid4().hex+uuid.uuid4().hex
    deny={'action':'*','resource':'*','effect':'deny'}
    model={'providerID':'jjremote-local','id':'fixture-reply','variant':'default'}
    cfg={'model':'jjremote-local/fixture-reply','default_agent':'jjremote-chat','snapshots':False,
         'policies':[{'action':'provider.use','resource':'*','effect':'deny'},{'action':'provider.use','resource':'jjremote-local','effect':'allow'}],
         'agents':{'jjremote-chat':{'mode':'primary','system':'Reply in plain text only. Do not use tools.','permissions':[deny]}},
         'providers':{'jjremote-local':{'name':'JJRemote explicit local provider','package':'@opencode/ai/providers/openai-compatible','settings':{'baseURL':f'http://127.0.0.1:{provider_port}/v1'},'models':{'fixture-reply':{'name':'fixture-reply','capabilities':{'tools':True,'input':['text'],'output':['text']},'limit':{'context':32768,'output':1024}}}}}}
    isolated.update({'HOME':str(home),'USERPROFILE':str(home),'XDG_CONFIG_HOME':str(home/'config'),'XDG_DATA_HOME':str(home/'data'),'XDG_STATE_HOME':str(home/'state'),'XDG_CACHE_HOME':str(home/'cache'),'APPDATA':str(home/'config'),'LOCALAPPDATA':str(home/'data'),'TEMP':str(tmp),'TMP':str(tmp),'TMPDIR':str(tmp),'NO_PROXY':'127.0.0.1,localhost','OPENCODE_PASSWORD':password,'OPENCODE_CONFIG_CONTENT':json.dumps(cfg),'OPENCODE_DISABLE_MODELS_FETCH':'1','OPENCODE_CONFIG_PROJECT_DISABLE':'1','OPENCODE_DISABLE_FFF':'1','OPENCODE_FILEWATCHER_DISABLE':'1'})
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    proc=subprocess.Popen([binary,'serve','--hostname','127.0.0.1','--port',str(port)],cwd=profile,env=isolated,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    def req(method,path,body=None):
        headers={'Authorization':'Basic '+base64.b64encode(('opencode:'+password).encode()).decode()}
        if body is not None:headers['Content-Type']='application/json'
        r=urllib.request.Request(f'http://127.0.0.1:{port}'+path,headers=headers,data=json.dumps(body).encode() if body is not None else None,method=method)
        with urllib.request.urlopen(r,timeout=8) as result:return json.loads(result.read())
    try:
        deadline=time.monotonic()+35
        while time.monotonic()<deadline:
            try:
                assert req('GET','/api/info')['version']=='2.0.29'
                import urllib.parse as parse
                query='?'+parse.urlencode({'location[directory]':str(workspace)})
                if req('GET','/api/agent/jjremote-chat'+query)['data']['id']=='jjremote-chat':break
            except (OSError,KeyError,AssertionError):pass
            time.sleep(.15)
        else:raise AssertionError('isolated seed server not ready')
        n=req('POST','/api/session',{'title':'Native seed fixture','location':{'directory':str(workspace)},'agent':'jjremote-chat','model':model,'permissions':[deny]})['data']['id']
        mid='msg_seed_'+uuid.uuid4().hex
        req('POST',f'/api/session/{n}/prompt',{'id':mid,'text':marker,'delivery':'queue','resume':True})
        deadline=time.monotonic()+20
        while time.monotonic()<deadline:
            h=req('GET',f'/api/session/{n}/message?order=asc&limit=24')['data']
            if len(h)==3 and h[-1].get('outcome')=='succeeded':
                assert h[0]['id']==mid and h[1]['content'][0]['text']==marker+'-PONG',h
                return n
            time.sleep(.15)
        raise AssertionError('native seed generation not completed')
    finally:
        proc.terminate();proc.wait(timeout=10)
        if os.name=='nt':time.sleep(1.5)

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--opencode',required=True)
    parser.add_argument('--gateway',required=True)
    parser.add_argument('--web',required=True)
    args=parser.parse_args()
    calls=[]
    class Fixture(BaseHTTPRequestHandler):
        def log_message(self,*a): pass
        def do_POST(self):
            if self.path!='/v1/chat/completions':
                self.send_error(404);return
            try:
                b=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
                assert b['model']=='fixture-reply' and b['stream'] and not b.get('tools') and not self.headers.get('Authorization')
                us=[i['content'] for i in b['messages'] if i.get('role')=='user']
                text=us[-1] if isinstance(us[-1],str) else ''.join(p.get('text','') for p in us[-1])
                assert re.fullmatch(r'JJ-NATIVE-[A-Z0-9-]+',text),repr(text)
            except Exception as e:
                print('fixture rejection',type(e).__name__,flush=True);self.send_error(400);return
            calls.append(text)
            ident='chatcmpl_'+uuid.uuid4().hex
            self.send_response(200);self.send_header('Content-Type','text/event-stream');self.end_headers()
            def event(choices,usage=None):
                d={'id':ident,'object':'chat.completion.chunk','created':1,'model':'fixture-reply','choices':choices}
                if usage:d['usage']=usage
                self.wfile.write(('data: '+json.dumps(d)+'\n\n').encode());self.wfile.flush()
            try:
                event([{'index':0,'delta':{'role':'assistant','content':text},'finish_reason':None}])
                time.sleep(12 if text.endswith("INTERRUPT") else 3)
                event([{'index':0,'delta':{'content':'-PONG'},'finish_reason':None}])
                event([{'index':0,'delta':{},'finish_reason':'stop'}])
                event([],{'prompt_tokens':1,'completion_tokens':1,'total_tokens':2})
                self.wfile.write(b'data: [DONE]\n\n');self.wfile.flush()
            except (BrokenPipeError,ConnectionResetError): pass
    provider=ThreadingHTTPServer(('127.0.0.1',0),Fixture)
    threading.Thread(target=provider.serve_forever,daemon=True).start()
    p=None
    with RetryDirectory(prefix='jjremote-native-') as tmp:
        data=pathlib.Path(tmp).resolve();profile=data/'opencode-profile'
        leases={};bindings={}
        def start(port=0):
            nonlocal p
            leases.clear()
            p=subprocess.Popen([args.gateway,'-addr','127.0.0.1:'+str(port),'-data',str(data),'-web',args.web,'-opencode-bin',args.opencode,'-opencode-provider',f'http://127.0.0.1:{provider.server_port}/v1','-opencode-model','fixture-reply'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,encoding='utf8',errors='replace')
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
                with urllib.request.urlopen(request,timeout=60) as response:
                    actual=response.status;result=json.loads(response.read()) if actual!=204 else None
            except urllib.error.HTTPError as e:
                actual=e.code;result=json.loads(e.read())
            assert actual==code,(method,path,actual,result,code)
            return result
        def binding(sid,mode='create',nid=''):
            b=call('POST',f'/sessions/{sid}/agents',{'engine':'opencode','mode':mode,'nativeThreadId':nid,'label':'OpenCode native fixture'},201)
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
            end=time.time()+60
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
            call('POST',f'/sessions/{sb}/agents',{'engine':'opencode','mode':'attach','nativeThreadId':a['nativeThreadId'],'label':'bad'},409)
            call('POST',f'/sessions/{sa}/agents',{'engine':'opencode','mode':'attach','nativeThreadId':'00000000-0000-4000-8000-000000000001','label':'unknown'},404)
            ra=send(sa,a['id'],'JJ-NATIVE-ALPHA1');rb=send(sb,b['id'],'JJ-NATIVE-BETA1')
            x=wait(sa,a['id'],ra,'JJ-NATIVE-ALPHA1');y=wait(sb,b['id'],rb,'JJ-NATIVE-BETA1')
            assert x['nativeTurnId']!=y['nativeTurnId']
            cat=call('GET','/agents/'+a['engine']+'/sessions?scope='+a['profileRef'])
            ids={n['nativeThreadId'] for n in cat['sessions']}
            assert {a['nativeThreadId'],b['nativeThreadId']} <= ids,cat
            hist=call('GET',f'/sessions/{sa}/agents/{a["id"]}/history')['items']
            assert any(i.get('clientId')==ra and i.get('text')=='JJ-NATIVE-ALPHA1' for i in hist)
            assert not any('BETA1' in i.get('text','') for i in hist)
            snap=call('GET',f'/sessions/{sa}/snapshot')
            events=call('GET',f'/sessions/{sa}/events?after_seq=0')['events']
            assert any(e['type']=='agent.message.delta' for e in events),events
            stop();port=start(port)
            call('POST',f'/sessions/{sa}/agents/{a["id"]}/resume',{},204)
            ra2=send(sa,a['id'],'JJ-NATIVE-ALPHA2');z=wait(sa,a['id'],ra2,'JJ-NATIVE-ALPHA2')
            snap=call('GET',f'/sessions/{sa}/snapshot')
            assert snap['agents'][0]['nativeThreadId']==a['nativeThreadId']
            hist=call('GET',f'/sessions/{sa}/agents/{a["id"]}/history')['items']
            assert any(i.get('clientId')==ra and i.get('text')=='JJ-NATIVE-ALPHA1' for i in hist)
            assert any(i.get('clientId')==ra2 and i.get('text')=='JJ-NATIVE-ALPHA2' for i in hist)
            sc=call('POST','/sessions',{'title':'Attach existing'},201)['id']
            workspace=data/'agent-workspaces'/sc;workspace.mkdir(mode=0o700)
            # Actually seed a native conversation in another dedicated server
            # under the SAME private profile, without registering in JJRemote.
            stop()
            existing=seed(args.opencode,profile,workspace,provider.server_port)
            port=start(port)
            call('POST',f'/sessions/{sb}/agents',{'engine':'opencode','mode':'attach','nativeThreadId':existing,'label':'foreign workspace'},404)
            native_args=['-opencode-bin',args.opencode,'-opencode-provider',f'http://127.0.0.1:{provider.server_port}/v1','-opencode-model','fixture-reply']
            controlled_source(args.gateway,data,'opencode',sc,existing,native_args,locked=True)
            stop()
            controlled_source(args.gateway,data,'opencode',sc,existing,native_args)
            port=start(port)
            attached=verify_controlled_handoff(call,'opencode',sc,existing,data)
            bindings[attached['id']]=attached
            assert attached['nativeThreadId']==existing
            hist=call('GET',f'/sessions/{sc}/agents/{attached["id"]}/history')['items']
            assert any(i.get('text')=='JJ-NATIVE-ATTACH-SEED-PONG' for i in hist),hist
            r=send(sc,attached['id'],'JJ-NATIVE-ATTACH-WAKE');wait(sc,attached['id'],r,'JJ-NATIVE-ATTACH-WAKE')
            stop();port=start(port)
            resumed=verify_controlled_handoff(call,'opencode',sc,existing,data)
            assert resumed['id']==attached['id'] and resumed['nativeThreadId']==existing
            retained=call('GET',f'/sessions/{sc}/agents/{attached["id"]}/history')['items']
            assert any(i.get('text')=='JJ-NATIVE-ATTACH-WAKE-PONG' for i in retained)
            ri=send(sa,a['id'],'JJ-NATIVE-INTERRUPT');deadline=time.monotonic()+20
            while time.monotonic()<deadline:
                r=status(sa,a['id'],ri)
                if r['status']=='running' and r['output']=='JJ-NATIVE-INTERRUPT':break
                time.sleep(.15)
            else:raise AssertionError('no partial native delta seen before interrupt')
            call('POST',f'/sessions/{sa}/agents/{a["id"]}/interrupt',{'requestId':ri},204)
            # Idempotent repeated interrupt, including a completed interrupt.
            call('POST',f'/sessions/{sa}/agents/{a["id"]}/interrupt',{'requestId':ri},204)
            deadline=time.monotonic()+12
            while time.monotonic()<deadline:
                r=status(sa,a['id'],ri)
                if r['status'] in ('interrupted','uncertain','failed','completed'):break
                time.sleep(.15)
            assert r['status']=='interrupted',r
            assert sorted(calls)==sorted(['JJ-NATIVE-ALPHA1','JJ-NATIVE-BETA1','JJ-NATIVE-ALPHA2','JJ-NATIVE-ATTACH-SEED','JJ-NATIVE-ATTACH-WAKE','JJ-NATIVE-INTERRUPT',MARKER]),calls
            print('PASS actual OpenCode native threads same ID restart, existing native attach, streaming, interrupt, history and isolation; 7 fixture calls',flush=True)
        finally:
            stop();provider.shutdown()
if __name__=='__main__':main()
