import {test,expect,type Browser} from '@playwright/test';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const id=(n:number)=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0');
const themeNames=['paper','graphite','rose'] as const;
const webkitOnly=process.env.JJREMOTE_TEST_WEBKIT_ONLY==='1';
if(webkitOnly)test.use({browserName:'webkit',channel:undefined});
test('three themes: real mobile and desktop selected-session geometry',async({browser})=>{
 test.setTimeout(90000);
 const root=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-ui-candidate-')));
 const profile=path.join(root,'codex'),data=path.join(root,'data');await mkdir(profile);await mkdir(data,{mode:0o700});
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`
import sqlite3,sys
db=sqlite3.connect(sys.argv[1]); db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)")
titles=["OTA 版本核对","摄像头帧率分析","设备日志整理","串口联调计划","回归测试整理","文件检查报告"]
for i,title in enumerate(titles,1):db.execute("insert into threads values(?,?,?,?,?)",("10000000-0000-4000-8000-%012d"%i,title,"/fixture/"+(["recording-device","recording-device","device-tools","device-tools","validation","validation"][i-1]),1700000000000+1000*i,0))
db.commit();db.close()
`,path.join(profile,'state_5.sqlite')]);
 const sessions=path.join(profile,'sessions');await mkdir(sessions);
 const frame=(type:string,payload:object)=>JSON.stringify({type,payload})+'\n';
 await writeFile(path.join(sessions,'rollout-fixture-'+id(6)+'.jsonl'),frame('session_meta',{id:id(6)})+frame('event_msg',{type:'user_message',message:'请检查今天的合成测试日志，整理需要复核的几项。'})+frame('event_msg',{type:'agent_message',message:'我已完成第一轮检查。\n\n1. 测试日志时间戳连续。\n2. 两个异常样本还需要原始设备记录验证。\n3. 当前尚未完成实际硬件验收。'})+frame('event_msg',{type:'user_message',message:'先给出本次回归计划。'})+frame('event_msg',{type:'agent_message',message:'建议按同一版本、同一环境完成两组对照。保留原始日志，分别确认样本一致性与输出结果。'}),{mode:0o600});
 const config=path.join(root,'profiles.json');await writeFile(config,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'已有会话',path:profile}]}),{mode:0o600});
 const child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',config,'-host-name','研发测试主机'],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 try{
  const base=await new Promise<string>((resolve,reject)=>{let out='';const t=setTimeout(()=>reject(Error('startup')),20000);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});child.once('exit',c=>{clearTimeout(t);reject(Error('gateway exit '+c))});child.stderr!.resume()});
  const token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();const out=process.env.JJREMOTE_UI_SCREENSHOT_DIR;if(out)await mkdir(out,{recursive:true});
  const run=async(b:Browser,kind:string,width:number,height:number,shots:boolean)=>{
   const context=await b.newContext({viewport:{width,height},deviceScaleFactor:1});const p=await context.newPage();
   try{
    await p.goto(base);await p.getByLabel('Owner token').fill(token);await p.getByRole('button',{name:'连接工作台'}).click();await p.getByRole('button',{name:'会话目录'}).click();
    await expect(p.getByTestId('native-entry')).toHaveCount(6);const row=p.locator('[data-native-id="'+id(6)+'"]');
    for(const theme of themeNames){
     await p.getByLabel('主题').selectOption(theme);await expect(p.locator('html')).toHaveAttribute('data-theme',theme);
     expect(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBeTruthy();
     if(width<=390){await expect(p.getByTestId('native-entry').first()).toBeInViewport({ratio:.8});const count=await p.getByTestId('native-entry').evaluateAll(rows=>rows.filter(el=>{const r=el.getBoundingClientRect();return r.top>=0&&r.bottom<=innerHeight}).length);expect(count).toBeGreaterThanOrEqual(width===390?2:1)};
     if(out&&shots)await p.screenshot({path:path.join(out,kind+'-'+width+'-'+theme+'-list.png'),fullPage:true,animations:'disabled'});
     await row.getByRole('button',{name:'旁观连接'}).click();const view=p.getByTestId('host-session-view');await expect(view).toBeVisible();
     await expect(p.getByTestId('external-history-item')).toHaveCount(4);
     await expect(p.getByTestId('host-catalog-view')).toHaveCount(0);
     expect(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBeTruthy();
     const dims=await p.locator('.conversation-transcript').evaluate(el=>({height:el.getBoundingClientRect().height,scroll:el.scrollHeight,visible:el.clientWidth}));
     expect(dims.height).toBeGreaterThan(height*.35);
     if(width>=1440){await expect(p.locator('.session-side')).toBeVisible();await expect(p.locator('.session-context')).toBeVisible();expect(dims.visible).toBeGreaterThan(480)}
     else{await expect(p.locator('.session-side')).toBeHidden();await expect(p.locator('.session-context')).toBeHidden()}
     await expect(p.getByRole('textbox',{name:'Host native input'})).toHaveCount(0);
     if(out&&shots)await p.screenshot({path:path.join(out,kind+'-'+width+'-'+theme+'-session.png'),animations:'disabled'});
     await p.goBack();await expect(p.getByTestId('host-catalog-view')).toBeVisible();await expect(row).toBeVisible();
    }
    await p.reload();await expect(p.locator('html')).toHaveAttribute('data-theme','rose');await expect(p.getByLabel('Owner token')).toBeVisible();
   }finally{await context.close()}
  };
  if(webkitOnly){await run(browser,'webkit',390,844,false);await run(browser,'webkit',320,720,false)}else{
  await run(browser,'chromium',1440,900,true);await run(browser,'chromium',390,844,true);await run(browser,'chromium',320,720,false);
  }
 }finally{if(child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
});