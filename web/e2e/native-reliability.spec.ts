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
test.describe('actual WSS native reliability',()=>{
 test.use({ignoreHTTPSErrors:true});
 test.skip(!codexBin,'provide absolute pinned native Codex CLI binary');
 let proc:ChildProcess|undefined, provider:Server, data:string, base:string, token:string;
 const calls:string[]=[];
 async function start(port=0){
  const bin=process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
  proc=spawn(bin,['-addr','127.0.0.1:'+port,'-data',data,'-web',path.join(repo,'web','dist'),'-codex-bin',codexBin!,'-tls-cert',path.join(data,'cert.pem'),'-tls-key',path.join(data,'key.pem')],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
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
  data=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-native-browser-')));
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
  if(data&&path.basename(data).startsWith('jjremote-native-browser-'))await rm(data,{recursive:true,force:true,maxRetries:5,retryDelay:200});
 });
 test('WSS replay, stale snapshot, duplicate delta, 30s offline and five minute closed browser',async({page,context})=>{
  test.setTimeout(440000);
  let wsFrames=0;let socketURLs:string[]=[];
  page.on('websocket',ws=>{socketURLs.push(ws.url());ws.on('framereceived',f=>{if(typeof f.payload==='string'&&f.payload.includes('agent.message.delta'))wsFrames++})});
  // Inject a duplicate delivered frame into the app, without replacing real WSS.
  await page.addInitScript(()=>{
   const Base=window.WebSocket;
   window.WebSocket=class extends Base {
    constructor(url:string|URL,protocols?:string|string[]){super(url,protocols);this.addEventListener('message',e=>{
     if(!e.isTrusted||typeof e.data!=='string'||!e.data.includes('agent.message.delta'))return;
     queueMicrotask(()=>this.dispatchEvent(new MessageEvent('message',{data:e.data})));
    })}
   };
  });
  const login=async(p:typeof page)=>{await p.goto(base);await p.getByLabel('Owner token').fill(token);await p.getByRole('button',{name:'连接工作台'}).click()};
  await login(page);
  const create=async(title:string)=>{
   await page.locator('.create input').fill(title);await page.locator('.create button').click();
   await expect(page.getByRole('heading',{name:title})).toBeVisible();await page.locator('.add select').first().selectOption('agent.chat');await page.locator('.add button[type=submit]').click();
   await page.getByTestId('native-technical').locator('summary').click();
   await expect(page.getByTestId('native-thread')).toBeVisible({timeout:20000});return (await page.getByTestId('native-thread').textContent())!;
  };
  const first=await create('Reliability A');
  const headers={Authorization:'Bearer '+token};
  let sessions=await (await page.request.get(base+'/api/v1/sessions',{headers})).json();const sid=sessions.find((s:any)=>s.title==='Reliability A').id;
  const endpoint=base+'/api/v1/sessions/'+sid+'/snapshot';
  const old=await (await page.request.get(endpoint,{headers})).json();
  await expect.poll(()=>socketURLs.some(u=>u===base.replace('https:','wss:')+'/api/v1/sessions/'+sid+'/stream')).toBeTruthy();
  let release!:()=>void;const held=new Promise<void>(r=>release=r);let captured=false;
  await page.route('**/snapshot',async route=>{if(!captured&&route.request().url()===endpoint){captured=true;await held;await route.fulfill({status:200,contentType:'application/json',body:JSON.stringify(old)})}else await route.continue()});
  const send=async(p:typeof page,text:string)=>{if(await p.getByTestId("native-mode").textContent()!=="debug"){await p.getByRole("button",{name:"申请调试"}).click();await expect(p.getByTestId("native-mode")).toHaveText("debug")}await p.getByLabel('原生输入').fill(text);await p.getByRole('button',{name:'发送原生消息'}).click()};
  await send(page,'JJ-BROWSER-STALE');
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-STALE-PONG',{timeout:25000});
  await expect.poll(()=>captured).toBeTruthy();release();
  await expect(page.getByTestId('native-turn')).toHaveCount(1);
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-STALE-PONG');
  await page.unroute('**/snapshot');await expect.poll(()=>wsFrames).toBeGreaterThan(0);
  // Simulate lost POST response after real server accepted. The state/replay must reconcile
  // the optimistic bubble without a second model call.
  let lost=false;await page.route('**/messages',async route=>{if(!lost&&route.request().method()==='POST'){lost=true;await route.fetch();await route.abort()}else await route.continue()});
  await send(page,'JJ-BROWSER-LOST');
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-LOST-PONG',{timeout:25000});
  await expect(page.getByTestId('pending-turn')).toHaveCount(0);await page.unroute('**/messages');
  await send(page,'JJ-BROWSER-OFFLINE');
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-OFFLINE',{timeout:20000});
  await context.setOffline(true);await new Promise(r=>setTimeout(r,30000));await context.setOffline(false);
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-OFFLINE-PONG',{timeout:25000});
  await expect(page.getByTestId('native-mode')).toHaveText('未连接',{timeout:10000});
  // Close video/browser UI, not Gateway or Agent. Keep five real minutes.
  await send(page,'JJ-BROWSER-CLOSE-OFFLINE');
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-CLOSE-OFFLINE',{timeout:20000});
  const closeAt=Date.now();await page.close();await new Promise(r=>setTimeout(r,300000));
  const next=await context.newPage();await login(next);
  await expect(next.getByTestId('native-thread')).toHaveText(first,{timeout:20000});
  await expect(next.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-CLOSE-OFFLINE-PONG',{timeout:25000});
  expect(Date.now()-closeAt).toBeGreaterThanOrEqual(300000);
  expect(calls).toEqual(['JJ-BROWSER-STALE','JJ-BROWSER-LOST','JJ-BROWSER-OFFLINE','JJ-BROWSER-CLOSE-OFFLINE']);
  expect(socketURLs.every(u=>!u.includes('?')&&!u.includes(token))).toBeTruthy();
  console.log('PASS real WSS, duplicate delivery, stale snapshot, lost POST, 30s offline + 300s closed page; exactly four model calls');
 });
 test('malformed WSS gap falls back to REST without cross-session or duplicate request',async({page})=>{
  test.setTimeout(80000);let attempts=0,rest=0;
  page.on('websocket',()=>attempts++);page.on('request',r=>{if(r.url().includes('/events?after_seq='))rest++});
  await page.addInitScript(()=>{
   const Base=window.WebSocket;let injected=false;
   window.WebSocket=class extends Base{
    constructor(url:string|URL,protocols?:string|string[]){super(url,protocols);this.addEventListener('message',e=>{
     if(injected||!e.isTrusted||typeof e.data!=='string'||!e.data.includes('agent.message.delta'))return;
     injected=true;const frame=JSON.parse(e.data);frame.page.afterSeq+=100;
     queueMicrotask(()=>this.dispatchEvent(new MessageEvent('message',{data:JSON.stringify(frame)})));
    })}
   };
  });
  await page.goto(base);await page.getByLabel('Owner token').fill(token);await page.getByRole('button',{name:'连接工作台'}).click();
  await page.locator('.create input').fill('Reliability B');await page.locator('.create button').click();
  await expect(page.getByRole('heading',{name:'Reliability B'})).toBeVisible();
  // Force the native binding projection to render while its real debug lease
  // response is held. The panel must observe the later SDK connection publish.
  let releaseConnect!:()=>void;const heldConnect=new Promise<void>(r=>releaseConnect=r);let intercepted=false;
  await page.route('**/session-connections',async route=>{
   if(!intercepted&&route.request().method()==='POST'){intercepted=true;const response=await route.fetch();await heldConnect;await route.fulfill({response})}
   else await route.continue()
  });
  try{
   await page.locator('.add select').first().selectOption('agent.chat');await page.locator('.add button[type=submit]').click();
   await page.getByTestId('native-technical').locator('summary').click();
   await expect(page.getByTestId('native-thread')).toBeVisible({timeout:20000});
   await expect.poll(()=>intercepted).toBeTruthy();
   await expect(page.getByTestId('native-mode')).not.toHaveText('debug');
  }finally{releaseConnect()}
  await expect(page.getByTestId('native-mode')).toHaveText('debug',{timeout:20000});
  await page.unroute('**/session-connections');
  await page.getByLabel('原生输入').fill('JJ-BROWSER-GAP');await page.getByRole('button',{name:'发送原生消息'}).click();
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-GAP-PONG',{timeout:25000});
  await expect(page.getByTestId('native-turn')).toHaveCount(1);await expect.poll(()=>rest).toBeGreaterThan(0);await expect.poll(()=>attempts).toBeGreaterThanOrEqual(2);
  expect(calls.filter(x=>x==='JJ-BROWSER-GAP')).toEqual(['JJ-BROWSER-GAP']);
  await page.getByRole('button',{name:/Reliability A/}).click();await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-CLOSE-OFFLINE-PONG');
  await expect(page.getByTestId('native-turn').filter({hasText:'JJ-BROWSER-GAP'})).toHaveCount(0);
 });
});
