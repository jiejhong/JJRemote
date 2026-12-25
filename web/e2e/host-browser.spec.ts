import {test,expect} from '@playwright/test';
import {spawn,execFileSync,type ChildProcess} from 'node:child_process';
import {once} from 'node:events';
import {createServer,type Server} from 'node:http';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const codexBin=process.env.JJREMOTE_CODEX_BIN;
test.describe('actual WSS host session browser',()=>{
 test.use({ignoreHTTPSErrors:true});
 test.skip(!codexBin,'provide absolute pinned native Codex CLI binary');
 let proc:ChildProcess|undefined, provider:Server, data:string, base:string, token:string;
 const calls:string[]=[];
 async function start(port=0,extra:string[]=[]){
  const bin=process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
  proc=spawn(bin,['-addr','127.0.0.1:'+port,'-data',data,'-web',path.join(repo,'web','dist'),'-codex-bin',codexBin!,'-tls-cert',path.join(data,'cert.pem'),'-tls-key',path.join(data,'key.pem'),...extra],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
  const child=proc;
  base=await new Promise<string>((resolve,reject)=>{
   let out='';const timer=setTimeout(()=>reject(new Error('native Gateway startup timeout')),20000);
   child.once('error',e=>{clearTimeout(timer);reject(e)});
   child.once('exit',code=>{clearTimeout(timer);reject(new Error('native Gateway exited '+code))});
   child.stdout!.on('data',v=>{out+=v;const match=out.match(/https:\/\/127\.0\.0\.1:\d+/);if(match){clearTimeout(timer);resolve(match[0])}});
   child.stderr!.resume();
  });
  token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();
 }
 async function stop(){
  if(!proc)return;const child=proc;proc=undefined;
  if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}
 }
 test.beforeAll(async()=>{
  data=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-host-browser-')));
  const openssl=process.platform==='win32'?'C:\\Program Files\\Git\\usr\\bin\\openssl.exe':'openssl';
  execFileSync(openssl,['req','-x509','-nodes','-newkey','rsa:2048','-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1','-keyout',path.join(data,'key.pem'),'-out',path.join(data,'cert.pem')],{stdio:'ignore'});
  provider=createServer(async(req,res)=>{
   if(req.method!=='POST'||req.url!=='/v1/responses'){res.writeHead(404).end();return}
   try{
    let raw='';for await(const chunk of req){raw+=chunk;if(raw.length>1e6){res.writeHead(413).end();return}}
    const b=JSON.parse(raw);
    const us=b.input.filter((i:any)=>i.type==='message'&&i.role==='user');
    const last=us.at(-1)?.content;
    const text=typeof last==='string'?last:last?.map((i:any)=>i.text||'').join('');
    if(b.model!=='fixture-reply'||!b.stream||!/^JJ-BROWSER-[A-Z0-9-]+$/.test(text)){res.writeHead(400).end();return}
    calls.push(text);
    const id='resp_'+randomUUID().replaceAll('-',''),item='msg_'+id;
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    const frame=(kind:string,fields:Record<string,unknown>)=>{if(!res.destroyed)res.write('event: '+kind+'\ndata: '+JSON.stringify({type:kind,...fields})+'\n\n')};
    frame('response.created',{response:{id}});
    frame('response.output_item.added',{output_index:0,item:{type:'message',role:'assistant',id:item,content:[]}});
    frame('response.output_text.delta',{item_id:item,output_index:0,content_index:0,delta:text});
    const timer=setTimeout(()=>{
     if(res.destroyed)return;
     frame('response.output_text.delta',{item_id:item,output_index:0,content_index:0,delta:'-PONG'});
     frame('response.output_item.done',{output_index:0,item:{type:'message',role:'assistant',id:item,content:[{type:'output_text',text:text+'-PONG'}]}});
     frame('response.completed',{response:{id,usage:{input_tokens:1,output_tokens:1,total_tokens:2}}});res.end();
    },text.endsWith('OFFLINE')?10000:3000);
    res.once('close',()=>clearTimeout(timer));
   }catch{if(!res.headersSent)res.writeHead(400);res.end()}
  });
  await new Promise<void>(resolve=>provider.listen(0,'127.0.0.1',resolve));
  const port=(provider.address() as {port:number}).port;
  const profile=path.join(data,'codex-profile');await mkdir(profile,{mode:0o700});
  await writeFile(path.join(profile,'config.toml'),`model = "fixture-reply"
model_provider = "jjremote_fixture"
approval_policy = "never"
sandbox_mode = "read-only"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
web_search = "disabled"
[analytics]
enabled = false
[model_providers.jjremote_fixture]
name = "JJRemote isolated browser fixture"
base_url = "http://127.0.0.1:${port}/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
`,{mode:0o600});
  await start();
 });
 test.afterAll(async()=>{
  await stop();
  if(provider){provider.closeAllConnections();await new Promise<void>(resolve=>provider.close(()=>resolve()))}
  if(data&&path.basename(data).startsWith('jjremote-host-browser-'))await rm(data,{recursive:true,force:true,maxRetries:5,retryDelay:200});
 });

 test('one native debugger and two read-only viewers of the same exact thread',async({browser,page})=>{
  test.setTimeout(120000);
  const login=async(p:typeof page,credential:string,hash='')=>{await p.goto(base+hash);await p.getByLabel('Owner token').fill(credential);await p.locator('.login form button').click()};
  const req=async(method:string,resource:string,body?:unknown,credential=token)=>{
   const r=await page.request.fetch(base+'/api/v1'+resource,{method,headers:{Authorization:'Bearer '+credential},data:body});
   expect(r.ok()).toBeTruthy();return r.status()===204?null:r.json();
  };
  const host=(await req('GET','/host')).hostId;
  const labA=await req('POST','/sessions',{title:'Host Browser A'});
  const labB=await req('POST','/sessions',{title:'Host Browser B'});
  const create=async(lab:any,label:string)=>req('POST','/sessions/'+lab.id+'/agents',{mode:'create',engine:'codex',nativeThreadId:'',label});
  const a=await create(labA,'Host A'), b=await create(labB,'Host B');
  const scope=(n:any)=>({engine:n.engine,profileScopeId:n.profileRef,nativeSessionId:n.nativeThreadId});
  for(const [n,mark] of [[a,'A'],[b,'B']] ){
   const c=(await req('POST','/session-connections',{hostId:host,...scope(n),labSessionId:n.sessionId,mode:'debug',clientConnectionId:randomUUID()})).connection;
   const rid=randomUUID(), text='JJ-BROWSER-SEED-'+mark;
   await req('POST','/session-connections/'+c.connectionId+'/messages',{leaseId:c.leaseId,fence:c.fence,requestId:rid,text});
   await expect.poll(async()=>{const s=await req('GET','/session-connections/'+c.connectionId+'/snapshot');return s.agents[0].requests.find((r:any)=>r.id===rid)?.output},{timeout:25000}).toBe(text+'-PONG');
   await req('POST','/session-connections/'+c.connectionId+'/release',{});
  }
  const obs1='observer1-'+randomUUID()+randomUUID(),obs2='observer2-'+randomUUID()+randomUUID();
  const users=path.join(data,'host-users.json');
  await stop();
  const gatewayBin=process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
  const source=spawn(gatewayBin,['-data',data,'-codex-bin',codexBin!,'-handoff-source-engine','codex','-handoff-source-native-id',a.nativeThreadId,'-handoff-source-lab-session',labA.id,'-handoff-confirm-controlled-store'],{cwd:repo,stdio:['pipe','pipe','pipe'],windowsHide:true});
  const receipt=await new Promise<string>((resolve,reject)=>{let out='',err='';const timer=setTimeout(()=>{source.kill('SIGTERM');reject(Error('controlled source timed out'))},60000);source.stdout!.on('data',v=>out+=v);source.stderr!.on('data',v=>err+=v);source.once('error',e=>{clearTimeout(timer);reject(e)});source.once('exit',code=>{clearTimeout(timer);if(code===0)resolve(out);else reject(Error('controlled source failed '+code+' '+err.slice(0,300)))});source.stdin!.end('JJ-BROWSER-HANDOFF\n')});
  expect(receipt).toContain('verified release recorded');
  await writeFile(users,JSON.stringify({users:[{id:'observer1',token:obs1,role:'observer',scopes:[scope(a)]},{id:'observer2',token:obs2,role:'observer',scopes:[scope(a)]}]}),{mode:0o600});
  await start(Number(new URL(base).port),['-host-users',users]);
  const c1=await browser.newContext({ignoreHTTPSErrors:true}),c2=await browser.newContext({ignoreHTTPSErrors:true});
  try{
   const o1=await c1.newPage(),o2=await c2.newPage();let streamed=0;
   for(const p of [o1,o2])p.on('websocket',ws=>ws.on('framereceived',f=>{if(typeof f.payload==='string'&&f.payload.includes('agent.message.delta'))streamed++}));
   await login(page,token);await page.locator('.topright button').first().click();
   await login(o1,obs1);await login(o2,obs2);
   for(const p of [page,o1,o2]){
    await expect(p.getByTestId('host-id')).toHaveText(host);
    await p.locator('.host-card .native-actions button').filter({hasText:/codex/i}).click();
    await expect(p.locator('[data-testid="native-entry"][data-native-id="'+a.nativeThreadId+'"]')).toBeVisible();
    await expect(p.locator('[data-testid="native-entry"][data-native-id="'+a.nativeThreadId+'"]')).toContainText('受控交接已登记');
   }
   await expect(page.locator('[data-testid="native-entry"][data-native-id="'+b.nativeThreadId+'"]')).toBeVisible();
   for(const p of [o1,o2]){
    await expect(p.locator('[data-testid="native-entry"][data-native-id="'+b.nativeThreadId+'"]')).toHaveCount(0);
    const row=p.locator('[data-testid="native-entry"][data-native-id="'+a.nativeThreadId+'"]');
    await expect(row.getByRole('button').first()).toBeDisabled();
    await row.getByRole('button',{name:'旁观连接'}).click();
    await expect(p.getByTestId('host-session-mode')).toHaveText('observer');
    await expect(p.getByLabel('Host native input')).toHaveCount(0);
   }
   await page.locator('[data-testid="native-entry"][data-native-id="'+a.nativeThreadId+'"]').getByRole('button').first().click();
   await expect(page.getByTestId('host-session-mode')).toHaveText('debug');
   await page.getByLabel('Host native input').fill('JJ-BROWSER-HOST-ROUND');
   await page.locator('.native-composer button[type=submit]').click();
   for(const p of [page,o1,o2])await expect(p.getByTestId('host-native-output').last()).toHaveText('JJ-BROWSER-HOST-ROUND-PONG',{timeout:25000});
   await expect.poll(()=>streamed).toBeGreaterThan(1);
   await o1.getByTestId('host-read-history').click();
   await expect(o1.getByTestId('host-history').filter({hasText:'JJ-BROWSER-HOST-ROUND-PONG'})).toBeVisible();
   const wrong=await c2.newPage();
   await login(wrong,obs2,'#hostId=wrong-host-id');
   await expect(wrong.locator('.login')).toBeVisible();
   await expect(wrong.getByTestId('host-id')).toHaveCount(0);
   expect(calls).toEqual(['JJ-BROWSER-SEED-A','JJ-BROWSER-SEED-B','JJ-BROWSER-HANDOFF','JJ-BROWSER-HOST-ROUND']);
  }finally{await c1.close();await c2.close()}
 });
});
