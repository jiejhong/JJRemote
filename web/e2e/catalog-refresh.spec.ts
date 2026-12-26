import {test,expect,devices} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const webkitOnly=process.env.JJREMOTE_TEST_WEBKIT_ONLY==='1';
if(webkitOnly)test.use({browserName:'webkit',channel:undefined});
const id=(n:number)=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0');
const python=process.platform==='win32'?'python':'python3';
const frame=(type:string,payload:object)=>JSON.stringify({type,payload})+'\n';

test('catalog auto update is scoped, visible-only, pauseable and preserves browsing state',async({browser})=>{
 test.setTimeout(90000);
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-catalog-refresh-')));
 const data=path.join(root,'data'),a=path.join(root,'catalog-a'),b=path.join(root,'catalog-b');for(const dir of [data,a,b])await mkdir(dir,{mode:0o700});
 const dbA=path.join(a,'state_5.sqlite'),dbB=path.join(b,'state_5.sqlite');
 execFileSync(python,['-c',`import sqlite3,sys
for dbpath,start,end in [(sys.argv[1],1,116),(sys.argv[2],201,202)]:
 db=sqlite3.connect(dbpath); db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)")
 for i in range(start,end):db.execute("insert into threads values(?,?,?,?,?)",("10000000-0000-4000-8000-%012d"%i,"Fixture %d"%i,"/fixture/group-"+("alpha" if i%2 else "beta"),1700000000000+i,0))
 db.commit();db.close()`,dbA,dbB]);
 const sessions=path.join(a,'sessions');await mkdir(sessions);await writeFile(path.join(sessions,'rollout-fixture-'+id(115)+'.jsonl'),frame('session_meta',{id:id(115)})+frame('event_msg',{type:'agent_message',message:'Synthetic selected conversation'}));
 const mutate=(n:number,title:string)=>execFileSync(python,['-c',`import sqlite3,sys
db=sqlite3.connect(sys.argv[1]); uid=sys.argv[2]; title=sys.argv[3]; updated=int(sys.argv[4]); changed=db.execute("update threads set title=?,updated_at_ms=? where id=?",(title,updated,uid)).rowcount
if not changed:db.execute("insert into threads values(?,?,?,?,0)",(uid,title,"/fixture/group-alpha",updated))
db.commit();db.close()`,dbA,id(n),title,String(1800000000000+n)]);
 const cfg=path.join(root,'profiles.json'),users=path.join(root,'users.json'),observer='observer-'+randomUUID()+randomUUID();
 await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-a',engine:'codex',label:'Catalog Alpha',path:a},{id:'existing-b',engine:'codex',label:'Catalog Beta',path:b}]}),{mode:0o600});
 await writeFile(users,JSON.stringify({users:[{id:'observer',token:observer,role:'observer',scopes:[{engine:'codex',profileScopeId:'existing-a',nativeSessionId:id(115)}]}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',cfg,'-host-users',users,'-host-name','研发测试主机'],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try{
  const base=await new Promise<string>((resolve,reject)=>{let out='';const t=setTimeout(()=>reject(Error('startup')),20000);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});child.once('exit',c=>{clearTimeout(t);reject(Error('gateway exit '+c))});child.stderr!.resume()});
  const owner=(await readFile(path.join(data,'owner-token'),'utf8')).trim();
  const ownerContext=await browser.newContext({...devices['iPhone 13'],viewport:{width:390,height:844},screen:{width:390,height:844},deviceScaleFactor:1,reducedMotion:'reduce'});
  try{
   const p=await ownerContext.newPage();await p.clock.install();await p.addInitScript(()=>{Object.defineProperty(document,'visibilityState',{configurable:true,get:()=>(globalThis as any).__fixtureHidden?'hidden':'visible'})});
   const requests:string[]=[];let engineRequests=0;p.on('request',r=>{const u=new URL(r.url());if(u.pathname==='/api/v1/agents/codex/sessions')requests.push(u.searchParams.get('scope')+':'+(u.searchParams.get('cursor')||''));if(u.pathname==='/api/v1/agents')engineRequests++});
   let failNext=false,hold=false,held=false,release:()=>void=()=>{};let gate=Promise.resolve();
   await p.route('**/api/v1/agents/codex/sessions?**',async route=>{const u=new URL(route.request().url());if(u.searchParams.get('scope')==='existing-a'&&u.searchParams.get('cursor')===''){if(failNext){failNext=false;await route.fulfill({status:503,contentType:'application/json',body:'{"error":"native_agent_unavailable"}'});return}if(hold){held=true;await gate;await route.continue().catch(()=>{});return}}await route.continue()});
   await p.goto(base);await p.getByLabel('Owner token').fill(owner);await p.getByRole('button',{name:'连接工作台'}).click();await p.getByRole('button',{name:'会话目录'}).click();
   const state=p.getByTestId('catalog-refresh-state'),rows=p.getByTestId('native-entry'),alpha=p.getByTestId('engine-scope').filter({hasText:'Catalog Alpha'}),beta=p.getByTestId('engine-scope').filter({hasText:'Catalog Beta'});
   await alpha.click();await expect(rows).toHaveCount(100);await expect(state).toHaveText('自动更新 · 约15秒');await expect(alpha).toHaveAttribute('aria-pressed','true');
   // A manual scope switch has finished; not every focus or time tick is a request.
   const filter=p.locator('.native-filter input');await filter.fill('Fixture');const group=p.getByRole('button',{name:/group-beta/});await group.click();await expect(group).toHaveAttribute('aria-expanded','false');
   await rows.nth(8).scrollIntoViewIfNeeded();const anchor=await rows.nth(8).getAttribute('data-native-id');const anchorRow=p.locator('[data-native-id="'+anchor+'"]');const y=()=>anchorRow.evaluate(el=>el.getBoundingClientRect().top);const beforeY=await y();
   let baseline=requests.length;const engineBaseline=engineRequests;mutate(116,'Fixture 116 added');await p.clock.fastForward(14000);expect(requests.length).toBe(baseline);await p.clock.fastForward(2000);await expect(p.getByText('Fixture 116 added',{exact:true})).toBeVisible();expect(requests.length).toBe(baseline+1);expect(engineRequests).toBe(engineBaseline);await expect(filter).toHaveValue('Fixture');await expect(group).toHaveAttribute('aria-expanded','false');await expect(alpha).toHaveAttribute('aria-pressed','true');await expect.poll(async()=>Math.abs((await y())-beforeY)).toBeLessThan(30);
   expect(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBeTruthy();
   const out=process.env.JJREMOTE_UI_SCREENSHOT_DIR;if(out){await mkdir(out,{recursive:true});await p.evaluate(()=>window.scrollTo(0,0));await p.screenshot({path:path.join(out,(webkitOnly?'webkit':'chromium')+'-390-catalog-auto-refresh.png'),animations:'disabled'})}
   // Transient errors retain last good rows, and back off before retry.
   failNext=true;baseline=requests.length;await p.clock.fastForward(16000);await expect(state).toContainText('目录更新失败');await expect(p.getByText('Fixture 116 added',{exact:true})).toBeVisible();expect(requests.length).toBe(baseline+1);baseline=requests.length;mutate(117,'Fixture 117 recovered');await p.clock.fastForward(15000);expect(requests.length).toBe(baseline);await p.clock.fastForward(16000);await expect(p.getByText('Fixture 117 recovered',{exact:true})).toBeVisible();await expect(state).not.toContainText('失败');
   // Explicit pause/resume; hidden document does not poll until visible again.
   await p.getByRole('button',{name:'暂停自动更新'}).click();await expect(state).toContainText('已暂停');baseline=requests.length;mutate(118,'Fixture 118 paused');await p.clock.fastForward(60000);expect(requests.length).toBe(baseline);await expect(p.getByText('Fixture 118 paused',{exact:true})).toHaveCount(0);await p.getByRole('button',{name:'恢复自动更新'}).click();await p.clock.fastForward(1000);await expect(p.getByText('Fixture 118 paused',{exact:true})).toBeVisible();
   await p.evaluate(()=>{(globalThis as any).__fixtureHidden=true;document.dispatchEvent(new Event('visibilitychange'))});await expect(state).toContainText('页面隐藏');baseline=requests.length;mutate(119,'Fixture 119 visible');await p.clock.fastForward(60000);expect(requests.length).toBe(baseline);await p.evaluate(()=>{(globalThis as any).__fixtureHidden=false;document.dispatchEvent(new Event('visibilitychange'))});await p.clock.fastForward(1000);await expect(p.getByText('Fixture 119 visible',{exact:true})).toBeVisible();
   // Older offset pages remain exactly as the reader loaded them; refresh homepage deliberately resumes auto.
   await p.getByRole('button',{name:'下一页'}).click();await expect(state).toContainText('已加载更多页');baseline=requests.length;await p.clock.fastForward(60000);expect(requests.length).toBe(baseline);await expect(filter).toHaveValue('Fixture');await expect(group).toHaveAttribute('aria-expanded','false');await p.getByRole('button',{name:'刷新首页'}).click();await expect(state).toHaveText('自动更新 · 约15秒');await expect(group).toHaveAttribute('aria-expanded','false');
   // Enter a real synthetic observer session: catalog requests cease while conversation is open.
   await p.locator('[data-native-id="'+id(115)+'"]').getByRole('button',{name:'旁观连接'}).click();await expect(p.getByTestId('external-observer')).toContainText('Synthetic selected conversation');baseline=requests.length;await p.clock.fastForward(60000);expect(requests.length).toBe(baseline);await p.goBack();await expect(p.getByTestId('host-catalog-view')).toBeVisible();await p.clock.fastForward(1000);await expect.poll(()=>requests.length).toBeGreaterThan(baseline);
   // A slow auto response from the old scope cannot overwrite the new selection.
   hold=true;gate=new Promise<void>(r=>release=r);await p.clock.fastForward(16000);await expect.poll(()=>held).toBeTruthy();await beta.click();await expect(p.getByText('Fixture 201',{exact:true})).toBeVisible();await expect(beta).toHaveAttribute('aria-pressed','true');hold=false;release();await expect(rows).toHaveCount(1);await expect(p.getByText('Fixture 119 visible',{exact:true})).toHaveCount(0);
   await expect(state).toHaveText('自动更新 · 约15秒');await p.getByRole('button',{name:'退出',exact:true}).click();await expect(p.getByLabel('Owner token')).toBeVisible();baseline=requests.length;await p.clock.fastForward(60000);expect(requests.length).toBe(baseline);
  }finally{await ownerContext.close()}
  // A real non-owner sees and refreshes only its granted native ID; denied scope never appears.
  const observerContext=await browser.newContext({viewport:{width:390,height:844}});try{
   const p=await observerContext.newPage();await p.clock.install();let requests=0,denyNext=false;
   p.on('request',r=>{if(new URL(r.url()).pathname==='/api/v1/agents/codex/sessions')requests++});
   await p.route('**/api/v1/agents/codex/sessions?**',async route=>{if(denyNext){denyNext=false;await route.fulfill({status:403,contentType:'application/json',body:'{"error":"native_permission_denied"}'})}else await route.continue()});
   await p.goto(base);await p.getByLabel('Owner token').fill(observer);await p.getByRole('button',{name:'连接工作台'}).click();await expect(p.getByTestId('engine-scope')).toHaveCount(1);await expect(p.getByTestId('native-entry')).toHaveCount(1);await expect(p.getByTestId('native-entry')).toHaveAttribute('data-native-id',id(115));await expect(p.getByTestId('catalog-refresh-state')).toHaveText('自动更新 · 约15秒');
   const forbidden=await p.request.get(base+'/api/v1/agents/codex/sessions?scope=existing-b',{headers:{Authorization:'Bearer '+observer}});expect(forbidden.status()).toBe(403);
   mutate(115,'Fixture 115 updated scoped');mutate(120,'Fixture 120 not granted');await p.clock.fastForward(16000);await expect(p.getByText('Fixture 115 updated scoped',{exact:true})).toBeVisible();await expect(p.getByText('Fixture 120 not granted',{exact:true})).toHaveCount(0);await expect(p.getByTestId('native-entry')).toHaveCount(1);
   // Simulated revocation response, on the real already scoped catalog path:
   // clear cached rows and stop polling rather than show a stale permitted result.
   denyNext=true;await p.clock.fastForward(16000);await expect(p.getByTestId('catalog-refresh-state')).toContainText('目录授权失效');await expect(p.getByTestId('native-entry')).toHaveCount(0);await expect(p.getByTestId('engine-scope')).not.toContainText('1 个可见');const baseline=requests;await p.clock.fastForward(60000);expect(requests).toBe(baseline);
  }finally{await observerContext.close()}
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
});
