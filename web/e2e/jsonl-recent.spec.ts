import {test,expect,devices} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,appendFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const webkitOnly=process.env.JJREMOTE_TEST_WEBKIT_ONLY==='1';
if(webkitOnly)test.use({browserName:'webkit',channel:undefined});
const id=(n:number)=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0');
const uuid=(n:number)=>'20000000-0000-4000-8000-'+String(n).padStart(12,'0');
const marker=(n:number)=>'PAGE-'+String(n).padStart(3,'0');
const msg=(n:number)=>marker(n)+' 合成会话滚动检查 · synthetic conversation fixture '.repeat(6);
const frame=(type:string,payload:object)=>JSON.stringify({type,payload})+'\n';

test('Codex and Claude JSONL: latest of three pages, preserve prepend anchor and follow new records',async({browser})=>{
 test.setTimeout(90000);
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-jsonl-recent-')));
 const codex=path.join(root,'codex'),claude=path.join(root,'claude'),data=path.join(root,'data'),cwd=path.join(root,'workspace');
 for(const dir of [codex,claude,data,cwd])await mkdir(dir,{mode:0o700});
 const codexSessions=path.join(codex,'sessions'),claudeProject=path.join(claude,'projects',cwd.replace(/[^A-Za-z0-9_-]/g,'-'));await mkdir(codexSessions);await mkdir(claudeProject,{recursive:true});
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`import sqlite3,sys
db=sqlite3.connect(sys.argv[1]);db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)");db.execute("insert into threads values(?,?,?,?,?)",(sys.argv[2],"Synthetic Codex JSONL","/fixture",1700000000000,0));db.commit();db.close()`,path.join(codex,'state_5.sqlite'),id(1)]);
 const codexFile=path.join(codexSessions,'rollout-fixture-'+id(1)+'.jsonl'),claudeFile=path.join(claudeProject,id(2)+'.jsonl');
 const codexLine=(n:number)=>frame('event_msg',{type:'item_completed',thread_id:id(1),turn_id:'turn-fixture',item:{type:'AgentMessage',id:'item-'+n,content:[{type:'text',text:msg(n)}]}});
 const claudeLine=(n:number)=>{const role=n%20===1?'user':'assistant';return JSON.stringify({type:role,uuid:uuid(n),sessionId:id(2),cwd,message:{role,content:msg(n)}})+'\n'};
 await writeFile(codexFile,frame('session_meta',{id:id(1)})+Array.from({length:250},(_,i)=>codexLine(i+1)).join(''),{mode:0o600});
 await writeFile(claudeFile,Array.from({length:250},(_,i)=>claudeLine(i+1)).join(''),{mode:0o600});
 const cfg=path.join(root,'profiles.json'),users=path.join(root,'users.json'),token='observer-'+randomUUID()+randomUUID();
 await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'Codex JSONL fixture',path:codex},{id:'existing-claude',engine:'claude',label:'Claude JSONL fixture',path:claude}]}),{mode:0o600});
 await writeFile(users,JSON.stringify({users:[{id:'observer',token,role:'observer',scopes:[{engine:'codex',profileScopeId:'existing-codex',nativeSessionId:id(1)},{engine:'claude',profileScopeId:'existing-claude',nativeSessionId:id(2)}]}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',cfg,'-host-users',users],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try{
  const base=await new Promise<string>((resolve,reject)=>{let out='';const t=setTimeout(()=>reject(Error('startup')),20000);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});child.once('exit',c=>{clearTimeout(t);reject(Error('gateway exit '+c))});child.stderr!.resume()});
  const context=await browser.newContext({...devices['iPhone 13'],viewport:{width:390,height:844},screen:{width:390,height:844},deviceScaleFactor:1,reducedMotion:'reduce'});
  try{
   const p=await context.newPage();await p.goto(base);await p.getByLabel('Owner token').fill(token);await p.getByRole('button',{name:'连接工作台'}).click();
   for(const [engine,nativeId,file,line] of [['Codex',id(1),codexFile,codexLine],['Claude',id(2),claudeFile,claudeLine]] as const){
    await p.getByTestId('engine-scope').filter({hasText:engine+' JSONL fixture'}).click();await expect(p.getByTestId('native-entry')).toHaveCount(1);
    await p.locator('[data-native-id="'+nativeId+'"]').getByRole('button',{name:'旁观连接'}).click();
    await expect(p.getByTestId('external-observer')).toBeVisible();await expect(p.getByRole('textbox',{name:'Host native input'})).toHaveCount(0);
    const rows=p.getByTestId('external-history-item'),transcript=p.locator('.conversation-transcript');
    const bottom=()=>transcript.evaluate(el=>el.scrollHeight-el.clientHeight-el.scrollTop);
    const top=()=>transcript.evaluate(el=>el.scrollTop);
    const scrollTo=async(n:number)=>transcript.evaluate((el,v)=>{el.scrollTop=v;el.dispatchEvent(new Event('scroll'))},n);
    await expect(rows).toHaveCount(100);await expect(rows.first()).toContainText(marker(151));await expect(rows.last()).toContainText(marker(250));await expect.poll(bottom).toBeLessThan(4);await expect(rows.last()).toBeInViewport({ratio:.5});
    await appendFile(file,line(251).trimEnd());await p.waitForTimeout(1500);await expect(rows).toHaveCount(100);await appendFile(file,'\n');await expect(rows).toHaveCount(101);await expect(rows.last()).toContainText(marker(251));await expect.poll(bottom).toBeLessThan(4);
    const prepend=async(anchor:number,count:number,first:number)=>{await scrollTo(0);const old=rows.filter({hasText:marker(anchor)});const y=()=>old.evaluate(el=>el.getBoundingClientRect().top);const before=await y();await p.getByRole('button',{name:'加载更早消息'}).click();await expect(rows).toHaveCount(count);await expect(rows.first()).toContainText(marker(first));await expect(rows.last()).toContainText(marker(251));await expect.poll(async()=>Math.abs((await y())-before)).toBeLessThan(20)};
    await prepend(151,201,51);await prepend(51,251,1);await expect(p.getByRole('button',{name:'加载更早消息'})).toHaveCount(0);
    await scrollTo(120);const prior=await top();await appendFile(file,line(252));await expect(rows).toHaveCount(252);await expect(rows.last()).toContainText(marker(252));await expect.poll(top).toBeCloseTo(prior,0);expect(await bottom()).toBeGreaterThan(56);
    await p.getByRole('button',{name:'回到最新'}).click();await expect.poll(bottom).toBeLessThan(4);await expect(rows.last()).toBeInViewport({ratio:.5});
    await appendFile(file,line(253));await expect(rows).toHaveCount(253);await expect(rows.last()).toContainText(marker(253));await expect.poll(bottom).toBeLessThan(4);
    expect(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBeTruthy();
    await p.goBack();await expect(p.getByTestId('host-catalog-view')).toBeVisible();
   }
  }finally{await context.close()}
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
});
