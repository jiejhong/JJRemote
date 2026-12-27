import {test,expect} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath,appendFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const id=(n:number)=>'00000000-0000-0000-0000-'+String(n).padStart(12,'0');
test('existing native catalogs: real index IDs, project groups, pagination, scope and no writer',async({page,browser})=>{
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-discovery-e2e-')));
 const c=path.join(root,'codex'),oc=path.join(root,'opencode'),cl=path.join(root,'claude'),data=path.join(root,'data');
 await mkdir(c);await mkdir(oc);await mkdir(cl);await mkdir(data,{mode:0o700});
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`
import sqlite3,sys
db=sqlite3.connect(sys.argv[1]); db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer,first_user_message text)")
for i in range(1,116):db.execute("insert into threads values(?,?,?,?,?,?)",("00000000-0000-0000-0000-%012d"%i,"Fixture %d"%i,"/private/project-%d"%(i%3),1700000000000+i,0,"BODY_SENTINEL"))
db.commit(); db.close()
db=sqlite3.connect(sys.argv[2]);db.execute("create table session_v2(id text,title text,directory text,version text,time_updated integer,time_archived integer)")
db.execute("insert into session_v2 values('ses_fixture_oc','OpenCode Fixture','/private/project-oc','2.0.29',1700000000000,0)")
db.execute("create table session_message(id text,session_id text,type text,seq int,time_created int,time_updated int,data text)")
import json
db.execute("insert into session_message values(?,?,?,?,?,?,?)",('msg_fixture_user','ses_fixture_oc','user',1,1,1,json.dumps({'text':'OpenCode user'})))
db.execute("insert into session_message values(?,?,?,?,?,?,?)",('msg_fixture_assistant','ses_fixture_oc','assistant',2,2,2,json.dumps({'content':[{'type':'text','text':'OpenCode answer'},{'type':'reasoning','text':'PRIVATE_OC_SENTINEL'}]})))
db.commit();db.close()
`,path.join(c,'state_5.sqlite'),path.join(oc,'opencode.db')]);
 const sessionRoot=path.join(c,'sessions');await mkdir(sessionRoot);
 const transcript=(n:number)=>path.join(sessionRoot,'rollout-fixture-'+id(n)+'.jsonl');
 const frame=(type:string,payload:object)=>JSON.stringify({type,payload})+'\n';
 for(const n of [115,3])await writeFile(transcript(n),frame('session_meta',{id:id(n),cwd:'/private/project-'+n%3})+frame('event_msg',{type:'user_message',message:'User '+n})+frame('response_item',{type:'message',role:'developer',content:[{text:'PRIVATE_INTERNAL_SENTINEL'}]})+frame('event_msg',{type:'agent_message',message:'Answer '+n}),{mode:0o600});
 const claudeID='10000000-0000-4000-8000-000000000001',cwd=path.join(root,'claude-workspace');await mkdir(cwd);
 const projectName=cwd.replace(/[^A-Za-z0-9_-]/g,'-');
 const projectDir=path.join(cl,'projects',projectName);await mkdir(projectDir,{recursive:true});
 const clrow=(role:string,uuid:string,content:unknown)=>JSON.stringify({type:role,uuid,sessionId:claudeID,cwd,message:{role,content}})+'\n';
 await writeFile(path.join(projectDir,claudeID+'.jsonl'),clrow('user',id(1),'Claude user')+clrow('assistant',id(2),[{type:'text',text:'Claude answer'},{type:'thinking',thinking:'PRIVATE_CL_SENTINEL'}]),{mode:0o600});
 const cfg=path.join(root,'profiles.json'),users=path.join(root,'users.json');
 const obs='observer-'+randomUUID()+randomUUID();
 await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'Existing Codex',path:c},{id:'existing-oc',engine:'opencode',label:'Existing OpenCode',path:oc},{id:'existing-claude',engine:'claude',label:'Existing Claude',path:cl}]}),{mode:0o600});
 await writeFile(users,JSON.stringify({users:[{id:'observer',token:obs,role:'observer',scopes:[{engine:'codex',profileScopeId:'existing-codex',nativeSessionId:id(3)}]}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',cfg,'-host-users',users],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try {
 const base=await new Promise<string>((resolve,reject)=>{const timer=setTimeout(()=>reject(Error('startup timeout')),20000);let out='';child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(timer);resolve(m[0])}});child.once('error',e=>{clearTimeout(timer);reject(e)});child.once('exit',n=>{clearTimeout(timer);reject(Error('early exit '+n))});child.stderr!.on('data',v=>process.stderr.write(v))});
 const token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();
 async function login(p:typeof page,key:string){await p.goto(base);await p.getByLabel('Owner token').fill(key);await p.locator('.login form button').click()}
 await login(page,token);await page.locator('.topright button').first().click();
 const tab=page.getByTestId('engine-scope').filter({hasText:'Existing Codex'});await expect(tab).toContainText('115 个可见');await tab.click();
 await expect(page.getByTestId('native-entry')).toHaveCount(100);
 await expect(page.getByTestId('native-project-group')).toHaveCount(3);
 await expect(page.getByTestId('native-entry').first()).toContainText('Fixture 115');
 await page.setViewportSize({width:390,height:844});
 const row=page.locator('[data-native-id="'+id(115)+'"]');
 await expect(row.getByTestId('native-debug-readiness')).toHaveText('需要本机交接');await expect(row.locator('button.unavailable-action')).toBeDisabled();await expect(row.locator('button.unavailable-action')).toBeHidden();
 await expect(row.getByRole('button',{name:'旁观连接'})).toBeEnabled();
 await expect(row.getByText(id(115),{exact:true})).toBeHidden();
 await row.getByText('详情',{exact:true}).click();await expect(row.getByText(id(115),{exact:true})).toBeVisible();
 await row.getByRole('button',{name:'旁观连接'}).click();
 const external=page.getByTestId('external-observer');await expect(external).toBeVisible();await expect(page.getByTestId('host-catalog-view')).toHaveCount(0);await expect(page.getByTestId('host-session-view')).toBeVisible();await expect(external).toBeInViewport({ratio:0.1});expect(await page.evaluate(()=>window.scrollY)).toBeLessThan(100);await expect(external.getByTestId('external-history-item')).toHaveCount(2);
 await expect(external).toContainText('Answer 115');await expect(external).not.toContainText('PRIVATE_INTERNAL_SENTINEL');
 await appendFile(transcript(115),frame('event_msg',{type:'agent_message',message:'New 115'}).trimEnd());
 await page.waitForTimeout(1500);await expect(external.getByText('New 115',{exact:true})).toHaveCount(0);
 await appendFile(transcript(115),'\n');
 await expect(external.getByText('New 115',{exact:true})).toBeVisible();await expect(external.getByTestId('external-history-item')).toHaveCount(3);
 await external.getByRole('button',{name:'退出旁观'}).click();await expect(external).toHaveCount(0);await expect(page.getByTestId('host-catalog-view')).toBeVisible();await expect(page.getByTestId('native-entry')).toHaveCount(100);

 await page.getByRole('button',{name:'下一页'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(115);
 await page.locator('.native-filter input').fill('Fixture 3');await expect(page.locator('[data-native-id="'+id(3)+'"]')).toBeVisible();
 await page.locator('.native-filter input').fill('');await page.getByTestId('native-project-group').first().getByRole('button').first().click();await expect(row).toBeHidden();
 await page.getByTestId('engine-scope').filter({hasText:'Existing OpenCode'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(1);
 await page.getByTestId('native-entry').getByRole('button',{name:'旁观连接'}).click();await expect(page.getByTestId('external-observer')).toContainText('OpenCode answer');await expect(page.getByTestId('external-observer')).not.toContainText('PRIVATE_OC_SENTINEL');await page.goBack();await expect(page.getByTestId('external-observer')).toHaveCount(0);await expect(page.getByTestId('host-catalog-view')).toBeVisible();
 await page.getByTestId('engine-scope').filter({hasText:'Existing Claude'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(1);await page.getByTestId('native-entry').getByRole('button',{name:'旁观连接'}).click();await expect(page.getByTestId('external-observer')).toContainText('Claude answer');await expect(page.getByTestId('external-observer')).not.toContainText('PRIVATE_CL_SENTINEL');await page.getByTestId('external-observer').getByRole('button',{name:'退出旁观'}).click();

 const ctx=await browser.newContext({viewport:{width:390,height:844}});try{const p=await ctx.newPage();await login(p,obs);const only=p.getByTestId('engine-scope');await expect(only).toHaveCount(1);await expect(only).toContainText('1 个可见');await only.click();await expect(p.getByTestId('native-entry')).toHaveCount(1);await expect(p.getByTestId('native-entry')).toContainText('Fixture 3');await expect(p.getByTestId('native-debug-readiness')).toHaveText('仅旁观权限');await p.getByTestId('native-entry').getByRole('button',{name:'旁观连接'}).click();const x=p.getByTestId('external-observer');await expect(x).toBeInViewport({ratio:0.1});await expect(p.getByTestId('host-catalog-view')).toHaveCount(0);await expect(x).toContainText('Answer 3');await expect(x).not.toContainText('Answer 115');const h=await p.request.get(base+'/api/v1/host',{headers:{Authorization:'Bearer '+obs}});const hostId=(await h.json()).hostId;const forbidden=await p.request.post(base+'/api/v1/external-session-connections',{headers:{Authorization:'Bearer '+obs},data:{hostId,engine:'codex',profileScopeId:'existing-codex',nativeSessionId:id(115),mode:'observer',clientConnectionId:randomUUID()}});expect(forbidden.status()).toBe(403);await expect(p.getByText('Fixture 115',{exact:true})).toHaveCount(0);const r=await p.request.get(base+'/api/v1/agents/opencode/sessions?scope=existing-oc',{headers:{Authorization:'Bearer '+obs}});expect(r.status()).toBe(403)}finally{await ctx.close()}
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:100})}
});
