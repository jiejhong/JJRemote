import {test,expect,devices,type Browser} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,appendFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const webkitOnly=process.env.JJREMOTE_TEST_WEBKIT_ONLY==='1';
if(webkitOnly)test.use({browserName:'webkit',channel:undefined});
const a='10000000-0000-4000-8000-000000000101',b='10000000-0000-4000-8000-000000000102';
const line=(type:string,payload:object)=>JSON.stringify({type,payload})+'\n';
const msg=(value:string)=>line('event_msg',{type:'agent_message',message:value+'：这是用于屏幕滚动和换行检查的合成消息。每条包含足够内容，模拟连续多轮的原生会话。\n'+('设备测试记录 · '.repeat(8))+'该消息不包含真实用户资料。'});

test('mobile login initial fit, native latest history and scroll anchoring',async({browser})=>{
 test.setTimeout(90000);
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-mobile-fit-')));
 const profile=path.join(root,'codex'),data=path.join(root,'data');await mkdir(profile);await mkdir(data,{mode:0o700});
 const sessions=path.join(profile,'sessions');await mkdir(sessions);
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`import sqlite3,sys
db=sqlite3.connect(sys.argv[1]); db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)")
for i,uid in enumerate(sys.argv[2:]): db.execute("insert into threads values(?,?,?,?,?)",(uid,'合成会话 '+str(i+1),'/fixture/testing',1700000000000+i*1000,0))
db.commit();db.close()`,path.join(profile,'state_5.sqlite'),a,b]);
 const logA=path.join(sessions,'rollout-fixture-'+a+'.jsonl'),logB=path.join(sessions,'rollout-fixture-'+b+'.jsonl');
 for(const [id,file] of [[a,logA],[b,logB]])await writeFile(file,line('session_meta',{id})+Array.from({length:60},(_,n)=>msg((id===a?'ALPHA':'BETA')+'-'+String(n+1).padStart(3,'0'))).join(''),{mode:0o600});
 const config=path.join(root,'profiles.json');await writeFile(config,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'已有会话',path:profile}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',config,'-host-name','研发测试主机'],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try{
  const base=await new Promise<string>((resolve,reject)=>{let out='';const t=setTimeout(()=>reject(Error('startup')),20000);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});child.once('exit',c=>{clearTimeout(t);reject(Error('gateway exit '+c))});child.stderr!.resume()});
  const token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();const out=process.env.JJREMOTE_UI_SCREENSHOT_DIR;if(out)await mkdir(out,{recursive:true});
  const run=async(browser:Browser,width:number,height:number,initialCount:number)=>{
   const context=await browser.newContext({...devices['iPhone 13'],viewport:{width,height},screen:{width,height},deviceScaleFactor:1,reducedMotion:'reduce'});const page=await context.newPage();
   const fit=async()=>{const m=await page.evaluate(()=>({inner:innerWidth,scroll:document.documentElement.scrollWidth,scale:visualViewport?.scale??1,visual:visualViewport?.width??innerWidth}));expect(m.inner).toBe(width);expect(m.scroll).toBeLessThanOrEqual(width);expect(m.scale).toBeCloseTo(1,2);expect(m.visual).toBeCloseTo(width,0)};
   const fieldSize=async(el:ReturnType<typeof page.getByLabel>)=>{expect(await el.evaluate(node=>parseFloat(getComputedStyle(node).fontSize))).toBeGreaterThanOrEqual(16)};
   const screenshot=async(name:string)=>{if(out)await page.screenshot({path:path.join(out,(webkitOnly?'webkit':'chromium')+'-'+width+'-'+name+'.png'),animations:'disabled'})};
   try{
    await page.goto(base);const viewport=await page.locator('meta[name=viewport]').getAttribute('content');expect(viewport).toContain('width=device-width');expect(viewport).not.toMatch(/user-scalable\s*=\s*no|maximum-scale\s*=/i);
    await fit();const password=page.getByLabel('Owner token');await fieldSize(password);await password.focus();await fit();await password.fill(token);await page.getByRole('button',{name:'连接工作台'}).click();
    await expect(page.getByRole('heading',{name:'研发会话'})).toBeVisible();await fit();await fieldSize(page.getByLabel('新 Session 名称'));await screenshot('first-after-login');
    await page.getByRole('button',{name:'会话目录'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(2);await fit();await fieldSize(page.locator('.native-filter input'));
    const open=async(id:string)=>{await page.locator('[data-native-id="'+id+'"]').getByRole('button',{name:'旁观连接'}).click();await expect(page.getByTestId('external-observer')).toBeVisible();await fit();await expect(page.getByRole('textbox',{name:'Host native input'})).toHaveCount(0)};
    await open(a);
    const rows=page.getByTestId('external-history-item'),transcript=page.locator('.conversation-transcript');
    const bottom=()=>transcript.evaluate(el=>el.scrollHeight-el.clientHeight-el.scrollTop);
    const setScroll=async(n:number)=>{await transcript.evaluate((el,v)=>{el.scrollTop=v;el.dispatchEvent(new Event('scroll'))},n)};
    await expect(rows).toHaveCount(initialCount);await expect.poll(bottom).toBeLessThan(4);await expect(rows.last()).toBeInViewport({ratio:.5});await screenshot('latest-default');
    await appendFile(logA,msg('FOLLOW-'+width));await expect(rows).toHaveCount(initialCount+1);await expect.poll(bottom).toBeLessThan(4);
    await setScroll(120);const prior=await transcript.evaluate(el=>el.scrollTop);await appendFile(logA,msg('DO-NOT-STEAL-'+width));await expect(rows).toHaveCount(initialCount+2);await expect.poll(()=>transcript.evaluate(el=>el.scrollTop)).toBeCloseTo(prior,0);expect(await bottom()).toBeGreaterThan(56);await screenshot('reading-older');
    await setScroll(await transcript.evaluate(el=>el.scrollHeight-el.clientHeight-20));await appendFile(logA,msg('FOLLOW-AGAIN-'+width));await expect(rows).toHaveCount(initialCount+3);await expect.poll(bottom).toBeLessThan(4);
    await page.goBack();await expect(page.getByTestId('host-catalog-view')).toBeVisible();await open(b);await expect(rows).toHaveCount(60);await expect(rows.last()).toContainText('BETA-060');await expect.poll(bottom).toBeLessThan(4);await expect(rows.last()).toBeInViewport({ratio:.5});
   }finally{await context.close()}
  };
  for(const [i,[w,h]] of [[320,720],[390,844],[414,896]].entries())await run(browser,w,h,60+3*i);
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
});

test('native paginated recent window and load earlier preserve mobile position',async({browser})=>{
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-paged-recent-')));const profile=path.join(root,'codex'),data=path.join(root,'data');await mkdir(profile);await mkdir(data,{mode:0o700});
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`import sqlite3,sys,json
state=sqlite3.connect(sys.argv[1]);state.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)");state.execute("insert into threads values(?,?,?,?,?)",(sys.argv[3],'Paged synthetic','/fixture',1700000000000,0));state.commit();state.close()
h=sqlite3.connect(sys.argv[2]);h.execute("create table thread_items(thread_id text,turn_id text,item_id text,rollout_ordinal integer,updated_at_ordinal integer,item_type text,item_json text)")
for i in range(1,151):
 item='item-'+str(i); h.execute("insert into thread_items values(?,?,?,?,?,?,?)",(sys.argv[3],'turn',item,i,i,'agentMessage',json.dumps({'type':'agentMessage','id':item,'text':'PAGE-%03d '%i+'synthetic conversation fixture '*9})))
h.commit();h.close()`,path.join(profile,'state_5.sqlite'),path.join(profile,'thread_history_1.sqlite'),a]);
 const cfg=path.join(root,'profiles.json');await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'已有会话',path:profile}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',cfg],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try{
  const base=await new Promise<string>((resolve,reject)=>{let out='';const t=setTimeout(()=>reject(Error('startup')),20000);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});child.once('error',e=>{clearTimeout(t);reject(e)});child.stderr!.resume()});
  const token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();const context=await browser.newContext({...devices['iPhone 13'],viewport:{width:390,height:844},deviceScaleFactor:1,reducedMotion:'reduce'});try{
   const p=await context.newPage();await p.goto(base);await p.getByLabel('Owner token').fill(token);await p.getByRole('button',{name:'连接工作台'}).click();await p.getByRole('button',{name:'会话目录'}).click();await p.getByTestId('native-entry').getByRole('button',{name:'旁观连接'}).click();const rows=p.getByTestId('external-history-item'),transcript=p.locator('.conversation-transcript');
   await expect(rows).toHaveCount(100);await expect(rows.first()).toContainText('PAGE-051');await expect(rows.last()).toContainText('PAGE-150');const bottom=()=>transcript.evaluate(el=>el.scrollHeight-el.clientHeight-el.scrollTop);await expect.poll(bottom).toBeLessThan(4);
   await transcript.evaluate(el=>{el.scrollTop=0;el.dispatchEvent(new Event('scroll'))});const first=p.getByTestId('external-history-item').filter({hasText:'PAGE-051'});const y=async()=>first.evaluate(el=>el.getBoundingClientRect().top);const before=await y();await p.getByRole('button',{name:'加载更早消息'}).click();await expect(rows).toHaveCount(150);await expect(rows.first()).toContainText('PAGE-001');await expect(rows.last()).toContainText('PAGE-150');await expect.poll(async()=>Math.abs((await y())-before)).toBeLessThan(20);await p.getByRole('button',{name:'回到最新'}).click();await expect.poll(bottom).toBeLessThan(4);await expect(rows.last()).toBeInViewport({ratio:.5});
  }finally{await context.close()}
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:100})}
});
