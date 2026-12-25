import {test,expect} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const id=(n:number)=>'00000000-0000-0000-0000-'+String(n).padStart(12,'0');
test('existing native catalogs: real index IDs, project groups, pagination, scope and no writer',async({page,browser})=>{
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-discovery-e2e-')));
 const c=path.join(root,'codex'),oc=path.join(root,'opencode'),data=path.join(root,'data');
 await mkdir(c);await mkdir(oc);await mkdir(data,{mode:0o700});
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`
import sqlite3,sys
db=sqlite3.connect(sys.argv[1]); db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer,first_user_message text)")
for i in range(1,116):db.execute("insert into threads values(?,?,?,?,?,?)",("00000000-0000-0000-0000-%012d"%i,"Fixture %d"%i,"/private/project-%d"%(i%3),1700000000000+i,0,"BODY_SENTINEL"))
db.commit(); db.close()
db=sqlite3.connect(sys.argv[2]);db.execute("create table session(id text,title text,directory text,version text,time_updated integer,time_archived integer)")
db.execute("insert into session values('ses_fixture_oc','OpenCode Fixture','/private/project-oc','2.0.29',1700000000000,0)")
db.commit();db.close()
`,path.join(c,'state_5.sqlite'),path.join(oc,'opencode.db')]);
 const cfg=path.join(root,'profiles.json'),users=path.join(root,'users.json');
 const obs='observer-'+randomUUID()+randomUUID();
 await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'Existing Codex',path:c},{id:'existing-oc',engine:'opencode',label:'Existing OpenCode',path:oc}]}),{mode:0o600});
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
 const row=page.locator('[data-native-id="'+id(115)+'"]');
 await expect(row.getByRole('button',{name:'调试连接'})).toBeDisabled();
 await expect(row.getByRole('button',{name:'旁观连接'})).toBeDisabled();
 await expect(row.getByText(id(115),{exact:true})).toBeHidden();
 await row.getByText('详情',{exact:true}).click();await expect(row.getByText(id(115),{exact:true})).toBeVisible();
 await page.getByRole('button',{name:'下一页'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(115);
 await page.locator('.native-filter input').fill('Fixture 3');await expect(page.locator('[data-native-id="'+id(3)+'"]')).toBeVisible();
 await page.locator('.native-filter input').fill('');await page.getByTestId('native-project-group').first().getByRole('button').first().click();await expect(row).toBeHidden();
 await page.getByTestId('engine-scope').filter({hasText:'Existing OpenCode'}).click();await expect(page.getByTestId('native-entry')).toHaveCount(1);
 const ctx=await browser.newContext({viewport:{width:390,height:844}});try{const p=await ctx.newPage();await login(p,obs);const only=p.getByTestId('engine-scope');await expect(only).toHaveCount(1);await expect(only).toContainText('1 个可见');await only.click();await expect(p.getByTestId('native-entry')).toHaveCount(1);await expect(p.getByTestId('native-entry')).toContainText('Fixture 3');await expect(p.getByText('Fixture 115',{exact:true})).toHaveCount(0);const r=await p.request.get(base+'/api/v1/agents/opencode/sessions?scope=existing-oc',{headers:{Authorization:'Bearer '+obs}});expect(r.status()).toBe(403)}finally{await ctx.close()}
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:100})}
});
