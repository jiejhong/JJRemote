import {test,expect} from '@playwright/test';
import {spawn,type ChildProcess} from 'node:child_process';
import {once} from 'node:events';
import {createServer,type Server} from 'node:http';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const ocBin=process.env.JJREMOTE_CLAUDE_BIN;
test.describe('actual native Claude Code browser',()=>{
 test.skip(!ocBin,'provide absolute pinned native Claude Code CLI binary');
 let proc:ChildProcess|undefined, provider:Server, data:string, base:string, token:string;
 const calls:string[]=[];
 async function start(port=0){
  const bin=process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
  proc=spawn(bin,['-addr','127.0.0.1:'+port,'-data',data,'-web',path.join(repo,'web','dist'),'-claude-bin',ocBin!,'-claude-provider','http://127.0.0.1:'+(provider.address() as {port:number}).port+'','-claude-model','claude-sonnet-4-6',...(process.env.JJREMOTE_CODEX_BIN?['-codex-bin',process.env.JJREMOTE_CODEX_BIN]:[])],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
  const child=proc;
  base=await new Promise<string>((resolve,reject)=>{
   let out='';const timer=setTimeout(()=>reject(new Error('native Gateway startup timeout')),20000);
   child.once('error',e=>{clearTimeout(timer);reject(e)});
   child.once('exit',code=>{clearTimeout(timer);reject(new Error('native Gateway exited '+code))});
   child.stdout!.on('data',v=>{out+=v;const match=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(match){clearTimeout(timer);resolve(match[0])}});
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
  provider=createServer(async(req,res)=>{
   if(req.method!=='POST'||!req.url?.startsWith('/v1/messages')){res.writeHead(404).end();return}
   try{
    let raw='';for await(const chunk of req){raw+=chunk;if(raw.length>1e6){res.writeHead(413).end();return}}
    const b=JSON.parse(raw);
    const us=b.messages.filter((i:any)=>i.role==='user');
    const last=us.at(-1)?.content;
    const text=typeof last==='string'?last:last?.at(-1)?.text;
    if(b.model!=='claude-sonnet-4-6'||!b.stream||b.tools?.length||!/^JJ-BROWSER-[A-Z0-9-]+$/.test(text)){res.writeHead(400).end();return}
    calls.push(text);
    const id='msg_'+randomUUID().replaceAll('-','');
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    const frame=(type:string,payload:Record<string,unknown>)=>{if(!res.destroyed)res.write('event: '+type+'\ndata: '+JSON.stringify({type,...payload})+'\n\n')};
    frame('message_start',{message:{id,type:'message',role:'assistant',model:b.model,content:[],stop_reason:null,stop_sequence:null,usage:{input_tokens:10,output_tokens:1}}});
    frame('content_block_start',{index:0,content_block:{type:'text',text:''}});
    frame('content_block_delta',{index:0,delta:{type:'text_delta',text}});
    const timer=setTimeout(()=>{
     if(res.destroyed)return;
     frame('content_block_delta',{index:0,delta:{type:'text_delta',text:'-PONG'}});
     frame('content_block_stop',{index:0});frame('message_delta',{delta:{stop_reason:'end_turn',stop_sequence:null},usage:{output_tokens:10}});frame('message_stop',{});res.end();
    },text.endsWith('INTERRUPT')?12000:3000);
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
 test('two native threads, exact history, streamed UI, same-ID restart and interrupt',async({page})=>{
  test.setTimeout(160000);
  await page.goto(base);await page.getByLabel('Owner token').fill(token);await page.getByRole('button',{name:'连接工作台'}).click();
  const create=async(title:string)=>{
   await page.getByLabel('新 Session 名称').fill(title);await page.locator('.create button').click();
   await expect(page.getByRole('heading',{name:title})).toBeVisible();
   await page.getByLabel('选择插件').selectOption('agent.chat');await page.getByLabel('Engine').selectOption('claude');
   await page.getByRole('button',{name:'绑定 Claude Code 原生面板'}).click();
   await page.getByTestId('native-technical').locator('summary').click();
   await expect(page.getByTestId('native-thread')).toBeVisible({timeout:40000});
   return (await page.getByTestId('native-thread').textContent())!;
  };
  const ensureDebug=async()=>{if(await page.getByTestId("native-mode").textContent()!=="debug"){await page.getByRole("button",{name:"申请调试"}).click();await expect(page.getByTestId("native-mode")).toHaveText("debug")}};
  const send=async(text:string,partial=false)=>{await ensureDebug();
   await page.getByLabel('原生输入').fill(text);
   await page.getByRole('button',{name:'发送原生消息'}).click();
   if(partial)await expect(page.getByTestId('native-output').last()).toHaveText(text,{timeout:15000});
   await expect(page.getByTestId('native-output').last()).toHaveText(text+'-PONG',{timeout:25000});
   await expect(page.getByTestId('native-status').last()).toHaveText('完成',{timeout:10000});
  };
  if(process.env.JJREMOTE_CODEX_BIN){
   await page.locator('.create input').fill('Mixed dispatch test');await page.locator('.create button').click();
   await page.locator('.add select').first().selectOption('agent.chat');
   await expect(page.getByLabel('Engine').locator('option')).toHaveCount(2);
   await page.getByLabel('Engine').selectOption('codex');
   await page.locator('.add button[type=submit]').click();
   await expect(page.getByTestId('native-thread')).toHaveText(/^[0-9a-f-]{36}$/,{timeout:30000});
  }
  const a=await create('Claude Code A');
  expect(a).toMatch(/^[0-9a-f-]{36}$/);
  await send('JJ-BROWSER-ALPHA1',true);
  await page.getByRole('button',{name:'读取原生历史'}).click();
  await expect(page.getByTestId('history-item').filter({hasText:'JJ-BROWSER-ALPHA1-PONG'})).toBeVisible();
  const b=await create('Claude Code B');expect(a).not.toBe(b);
  await send('JJ-BROWSER-BETA1');
  await page.getByRole('button',{name:'读取原生历史'}).click();
  await expect(page.getByTestId('history-item').filter({hasText:'JJ-BROWSER-BETA1-PONG'})).toBeVisible();
  await expect(page.getByTestId('history-item').filter({hasText:'ALPHA1'})).toHaveCount(0);
  const port=Number(new URL(base).port);
  await stop();
  await expect(page.getByText('重连中',{exact:true})).toBeVisible({timeout:10000});
  await start(port);
  await expect(page.getByText('已同步',{exact:true})).toBeVisible({timeout:10000});
  await page.getByRole('button',{name:/Claude Code A/}).click();
  await expect(page.getByTestId('native-thread')).toHaveText(a);await ensureDebug();
  await page.getByRole('button',{name:'恢复原线程'}).click();
  await send('JJ-BROWSER-ALPHA2');
  await page.getByRole('button',{name:'读取原生历史'}).click();
  await expect(page.getByTestId('history-item').filter({hasText:'JJ-BROWSER-ALPHA1-PONG'})).toBeVisible();
  await expect(page.getByTestId('history-item').filter({hasText:'JJ-BROWSER-ALPHA2-PONG'})).toBeVisible();
  expect(calls.sort()).toEqual(['JJ-BROWSER-ALPHA1','JJ-BROWSER-ALPHA2','JJ-BROWSER-BETA1'].sort());
  if(process.env.JJREMOTE_CLAUDE_SCREENSHOT)await page.screenshot({path:process.env.JJREMOTE_CLAUDE_SCREENSHOT,fullPage:true});
  await page.getByLabel('原生输入').fill('JJ-BROWSER-INTERRUPT');await page.getByRole('button',{name:'发送原生消息'}).click();
  await expect(page.getByTestId('native-output').last()).toHaveText('JJ-BROWSER-INTERRUPT',{timeout:15000});
  await page.getByRole('button',{name:'中断本轮'}).click();
  await expect(page.getByTestId('native-status').last()).toHaveText(/^(已中断|结果待确认)$/,{timeout:15000});
  expect(calls.filter(x=>x==='JJ-BROWSER-INTERRUPT')).toHaveLength(1);
 });
});
