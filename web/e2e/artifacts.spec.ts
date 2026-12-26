import {test,expect,devices} from '@playwright/test';
import {spawn,execFileSync,type ChildProcess} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,mkdir,writeFile,readFile,copyFile,rm,realpath,link,truncate} from 'node:fs/promises';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const webkitOnly=process.env.JJREMOTE_TEST_WEBKIT_ONLY==='1';
if(webkitOnly)test.use({browserName:'webkit',channel:undefined});
const alpha='10000000-0000-4000-8000-000000000101',beta='10000000-0000-4000-8000-000000000102';
const scope=(nativeSessionId:string)=>({engine:'codex',profileScopeId:'existing-codex',nativeSessionId});

test('actual scoped artifact browser, safe read-only preview and download',async({browser,page})=>{
 test.setTimeout(90000);
 // Windows runners may place os.tmpdir() under AppData, which is correctly
 // forbidden as an artifact export root. Keep the synthetic exports in an
 // isolated, git-ignored directory inside this test checkout instead.
 const fixtureParent=path.join(repo,'bin');await mkdir(fixtureParent,{recursive:true,mode:0o700});
 const root=await realpath(await mkdtemp(path.join(fixtureParent,'jjremote-artifacts-e2e-')));
 const data=path.join(root,'data'),profile=path.join(root,'codex'),a=path.join(root,'alpha-exports'),b=path.join(root,'beta-exports'),lab=path.join(root,'lab-exports');
 for(const dir of [data,profile,a,b,lab])await mkdir(dir,{mode:0o700});
 await mkdir(path.join(a,'pages'));await mkdir(path.join(a,'many'));
 await writeFile(path.join(a,'pages','report.md'),'# Synthetic report\nNo private material. <script>never executes</script>',{mode:0o600});
 await writeFile(path.join(a,'owner-token.txt'),'SYNTHETIC-SENSITIVE');await writeFile(path.join(a,'source.go'),'package synthetic');await writeFile(path.join(a,'active.svg'),'<svg onload="throw Error()"/>');
 await writeFile(path.join(b,'beta-only.txt'),'BETA SECRET SCOPE');
 await writeFile(path.join(lab,'lab-report.txt'),'LAB OWNED FILE');
 await link(path.join(b,'beta-only.txt'),path.join(a,'unsafe-link.txt'));
 for(let i=0;i<70;i++)await writeFile(path.join(a,'many','entry-'+String(i+1).padStart(3,'0')+'.txt'),'fixture');
 // Silent, generated color-bar fixtures; no downloaded media or user recordings.
 for(const ext of ['png','mp4','webm'])await copyFile(path.join(repo,'web','e2e','fixtures','artifact-test.'+ext),path.join(a,'sample.'+ext));
 const doc=Buffer.from('%PDF-1.4\n% fixture: safe attachment only\n%%EOF\n');await writeFile(path.join(a,'document.pdf'),doc);
 const big=Buffer.alloc(17*1024*1024,65);await writeFile(path.join(a,'large.txt'),big);
 await copyFile(path.join(a,'sample.mp4'),path.join(a,'oversize.mp4'));await truncate(path.join(a,'oversize.mp4'),65*1024*1024);
 execFileSync(process.platform==='win32'?'python':'python3',['-c',`import sqlite3,sys
db=sqlite3.connect(sys.argv[1]);db.execute("create table threads(id text,title text,cwd text,updated_at_ms integer,archived integer)")
for n,uid in enumerate(sys.argv[2:]):db.execute("insert into threads values(?,?,?,?,?)",(uid,"Fixture "+str(n+1),"/fixture/artifacts",1700000000000+n,0))
db.commit();db.close()`,path.join(profile,'state_5.sqlite'),alpha,beta]);
 const transcript=path.join(profile,'sessions');await mkdir(transcript);
 for(const id of [alpha,beta])await writeFile(path.join(transcript,'rollout-fixture-'+id+'.jsonl'),JSON.stringify({type:'session_meta',payload:{id}})+'\n'+JSON.stringify({type:'event_msg',payload:{type:'agent_message',message:'Synthetic conversation'}})+'\n');
 const cfg=path.join(root,'profiles.json'),users=path.join(root,'users.json'),allow=path.join(root,'artifacts.json');
 const observer='fixture-'+randomUUID()+randomUUID();
 await writeFile(cfg,JSON.stringify({profiles:[{id:'existing-codex',engine:'codex',label:'Existing Codex',path:profile}]}),{mode:0o600});
 await writeFile(users,JSON.stringify({users:[{id:'observer',token:observer,role:'observer',scopes:[scope(alpha)]}]}),{mode:0o600});
 let child:ChildProcess|undefined,base:string,owner:string;
 async function start(configured:boolean){
  child=spawn(process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote'),['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-existing-profile-config',cfg,'-host-users',users,...(configured?['-artifact-config',allow]:[])],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
  const proc=child;base=await new Promise<string>((resolve,reject)=>{let out='',err='';const stage=configured?'configured':'no-config';
   // Keep diagnostics bounded, and print only a known category (not local paths,
   // tokens or arbitrary process output) if startup fails.
   const category=()=>['artifact not authorized or unsafe path','invalid artifact request','artifact view unavailable'].find(x=>err.includes(x))||'unclassified startup error';
   const t=setTimeout(()=>reject(Error('gateway startup timeout ('+stage+'): '+category())),20000);
   proc.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(t);resolve(m[0])}});
   proc.stderr!.on('data',v=>{err=(err+String(v)).slice(-4096)});
   proc.once('close',c=>{clearTimeout(t);reject(Error('gateway exit '+c+' ('+stage+'): '+category()))});
   proc.once('error',()=>{clearTimeout(t);reject(Error('gateway launch failed ('+stage+')'))});
  });
  owner=(await readFile(path.join(data,'owner-token'),'utf8')).trim();
 }
 async function stop(){if(child&&child.exitCode===null&&child.signalCode===null){const done=once(child,'exit');child.kill('SIGTERM');await done}}
 try{
  await start(false);const headers=()=>({Authorization:'Bearer '+owner});const create=await page.request.post(base+'/api/v1/sessions',{headers:headers(),data:{title:'合成产物工作台'}});expect(create.status()).toBe(201);const labID=(await create.json()).id;
  const noRoots=await page.request.get(base+'/api/v1/sessions/'+labID+'/artifacts',{headers:headers()});expect((await noRoots.json()).items).toEqual([]);await stop();
  await writeFile(allow,JSON.stringify({roots:[{id:'a',label:'Alpha 导出目录',...scope(alpha),path:a},{id:'b',label:'Beta 导出目录',...scope(beta),path:b},{id:'lab',label:'研发台授权目录',sessionId:labID,path:lab}]}),{mode:0o600});await start(true);
  const get=(p:string,token=owner,extra:Record<string,string>={})=>page.request.get(base+'/api/v1'+p,{headers:{Authorization:'Bearer '+token,...extra}});
  const host=await (await get('/host')).json();
  const connect=async(id:string,token:string)=>page.request.post(base+'/api/v1/external-session-connections',{headers:{Authorization:'Bearer '+token},data:{hostId:host.hostId,...scope(id),mode:'observer',clientConnectionId:randomUUID()}});
  const r=await connect(alpha,observer);expect(r.status()).toBe(201);const cid=(await r.json()).connectionId;
  const uri='/external-session-connections/'+cid+'/artifacts';const rootPage=await (await get(uri,observer)).json();expect(rootPage.items.map((x:any)=>x.name)).toEqual(['Alpha 导出目录']);const aid=rootPage.items[0].id;
  const list=await (await get(uri+'?dir='+encodeURIComponent(aid),observer)).json();const names=list.items.map((x:any)=>x.name);expect(names).toContain('sample.png');for(const value of ['owner-token.txt','source.go','active.svg','unsafe-link.txt','beta-only.txt'])expect(names).not.toContain(value);
  const forbidden=await connect(beta,observer);expect(forbidden.status()).toBe(403);const bconn=await connect(beta,owner);const bid=(await bconn.json()).connectionId;expect((await get('/external-session-connections/'+bid+'/artifacts',observer)).status()).toBe(403);
  expect((await get(uri+'?dir='+encodeURIComponent('../..'),observer)).status()).toBe(404);
  expect((await get('/sessions/'+labID+'/artifacts',observer)).status()).toBe(401);
  expect((await page.request.get(base+'/api/v1'+uri)).status()).toBe(401);
  const docID=list.items.find((x:any)=>x.name==='document.pdf').id;const file=await get(uri+'/'+encodeURIComponent(docID)+'/content',observer);expect(file.status()).toBe(200);expect(file.headers()['content-type']).toBe('application/octet-stream');expect(file.headers()['content-disposition']).toContain('attachment');expect(file.headers()['cache-control']).toBe('no-store');expect(await file.body()).toEqual(doc);
  const largeID=list.items.find((x:any)=>x.name==='large.txt').id;expect((await get(uri+'/'+largeID+'/content',observer)).status()).toBe(416);expect((await get(uri+'/'+largeID+'/content',observer,{Range:'bytes=0-16777216'})).status()).toBe(416);const part=await get(uri+'/'+largeID+'/content',observer,{Range:'bytes=0-3'});expect(part.status()).toBe(206);expect((await part.body()).toString()).toBe('AAAA');
  for(const range of ['bytes=-1','bytes=999999999-','bytes=0-3,8-9','bytes=4-0'])expect((await get(uri+'/'+largeID+'/content',observer,{Range:range})).status()).toBe(416);
  const overID=list.items.find((x:any)=>x.name==='oversize.mp4').id;expect((await (await get(uri+'/'+overID+'/metadata',observer)).json()).preview).toBeUndefined();
  expect((await get('/external-session-connections/'+bid+'/artifacts/'+docID+'/content',owner)).status()).toBe(404);
  expect((await page.request.post(base+'/api/v1'+uri,{headers:{Authorization:'Bearer '+observer},data:{path:'outside'}})).status()).toBe(405);
  await page.request.post(base+'/api/v1/external-session-connections/'+cid+'/release',{headers:{Authorization:'Bearer '+observer},data:{}});expect((await get(uri,observer)).status()).toBe(403);
  // The real owner Workbench plugin persists as a normal panel.
  await page.goto(base);await page.getByLabel('Owner token').fill(owner);await page.getByRole('button',{name:'连接工作台'}).click();await page.getByRole('button',{name:'合成产物工作台'}).click();await page.getByLabel('选择插件').selectOption('artifact.browser');await page.getByRole('button',{name:'新增文件面板'}).click();const panel=page.getByTestId('artifact-browser');await expect(panel.getByText('研发台授权目录')).toBeVisible();await panel.getByText('研发台授权目录').click();await panel.getByText('lab-report.txt').click();await expect(panel.getByTestId('artifact-text')).toContainText('LAB OWNED FILE');
  const screenshotDir=process.env.JJREMOTE_UI_SCREENSHOT_DIR;if(screenshotDir){await mkdir(screenshotDir,{recursive:true});await page.screenshot({path:path.join(screenshotDir,(webkitOnly?'webkit':'chromium')+'-1440-workbench-artifacts.png'),animations:'disabled'})}
  // Separate real mobile session, using scoped observer credentials, no APi route mocks.
  const ctx=await browser.newContext({...devices['iPhone 13'],viewport:{width:390,height:844},screen:{width:390,height:844},deviceScaleFactor:1});const p=await ctx.newPage();try{
   await p.goto(base);await p.getByLabel('Owner token').fill(observer);await p.getByRole('button',{name:'连接工作台'}).click();await expect(p.getByTestId('native-entry')).toHaveCount(1);await p.getByRole('button',{name:'旁观连接'}).click();await expect(p.getByTestId('external-observer')).toContainText('Synthetic conversation');
   await p.getByRole('button',{name:'文件 / 产物'}).click();const browserView=p.getByTestId('artifact-browser');await expect(browserView).toBeVisible();await browserView.getByText('Alpha 导出目录').click();await expect(browserView.getByText('sample.png')).toBeVisible();
   expect(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBeTruthy();await browserView.getByRole('button',{name:/pages/}).click();await browserView.getByText('report.md').click();await expect(browserView.getByTestId('artifact-text')).toContainText('never executes');await expect(browserView.locator('script')).toHaveCount(0);
   await browserView.getByRole('button',{name:'授权根'}).click();await browserView.getByText('Alpha 导出目录').click();await browserView.getByRole('button',{name:/many/}).click();await expect(browserView.getByTestId('artifact-item')).toHaveCount(64);await browserView.getByRole('button',{name:'下一页文件'}).click();await expect(browserView.getByTestId('artifact-item')).toHaveCount(70);
   await browserView.getByRole('button',{name:'授权根'}).click();await browserView.getByText('Alpha 导出目录').click();await browserView.getByText('oversize.mp4').click();await expect(browserView.getByRole('button',{name:'预览媒体'})).toHaveCount(0);await expect(browserView.getByRole('button',{name:'下载分段 (最多 16 MiB)'})).toBeVisible();
   await expect(browserView.getByTestId('artifact-large-notice')).toContainText('不支持在线播放');
   const offset=browserView.getByLabel('Artifact offset'),segmentButton=browserView.getByRole('button',{name:'下载分段 (最多 16 MiB)'});
   for(const value of ['', '-1','68157440','1.5']){await offset.fill(value);await expect(segmentButton).toBeDisabled()}
   await offset.fill('0');await expect(browserView.getByTestId('artifact-range')).toContainText('0–16777215');
   // Hold only the synthetic request to exercise cancellation while in-flight.
   // Subsequent downloads go through the actual gateway, not a mocked response.
   let release!:()=>void,arrived!:()=>void;const gate=new Promise<void>(r=>release=r),seen=new Promise<void>(r=>arrived=r);
   // Observe only AbortSignal events, without retaining URL or headers.
   await p.evaluate(()=>{const original=window.fetch.bind(window);const state={aborted:0};(window as any).__artifactTest=state;window.fetch=(input,init)=>{if(typeof input==='string'&&input.endsWith('/content')&&init?.signal)init.signal.addEventListener('abort',()=>state.aborted++,{once:true});return original(input,init)}});
   const pattern='**/artifacts/*/content';let downloads=0;const countDownload=()=>{downloads++};p.on('download',countDownload);
   await p.route(pattern,async route=>{arrived();await gate;await route.abort().catch(()=>{})});
   await segmentButton.click();await seen;
   await expect(browserView.getByRole('progressbar',{name:'文件读取进度'})).toHaveAttribute('max','16777216');
   await browserView.getByRole('button',{name:'取消读取'}).click();await expect(browserView.getByRole('status')).toContainText('已取消');
   await expect.poll(()=>p.evaluate(()=>(window as any).__artifactTest.aborted)).toBeGreaterThanOrEqual(1);release();await p.unroute(pattern);expect(downloads).toBe(0);await expect(segmentButton).toBeEnabled();
   const firstPart=p.waitForEvent('download');await segmentButton.click();const first=await firstPart;
   expect(first.suggestedFilename()).toBe('oversize.mp4.part-0-16777215');expect((await readFile(await first.path())).length).toBe(16*1024*1024);
   await expect(browserView.getByText('本段已交给浏览器下载')).toBeVisible();
   await browserView.getByRole('button',{name:'选择下一段'}).click();await expect(offset).toHaveValue('16777216');
   await offset.fill('68157436');const tailPart=p.waitForEvent('download');await segmentButton.click();const tail=await tailPart;
   expect(tail.suggestedFilename()).toBe('oversize.mp4.part-68157436-68157439');expect(await readFile(await tail.path())).toEqual(Buffer.alloc(4));await expect(browserView.getByRole('button',{name:'选择下一段'})).toHaveCount(0);
   let leaveRelease!:()=>void,leaveArrived!:()=>void;const leaveGate=new Promise<void>(r=>leaveRelease=r),leaveSeen=new Promise<void>(r=>leaveArrived=r);
   await p.route(pattern,async route=>{leaveArrived();await leaveGate;await route.abort().catch(()=>{})});
   const priorAborts=await p.evaluate(()=>(window as any).__artifactTest.aborted);await segmentButton.click();await leaveSeen;await p.getByRole('button',{name:'对话',exact:true}).click();await expect(browserView).toHaveCount(0);await expect.poll(()=>p.evaluate(()=>(window as any).__artifactTest.aborted)).toBeGreaterThan(priorAborts);leaveRelease();await p.unroute(pattern);
   expect(downloads).toBe(2);p.off('download',countDownload);
   await p.getByRole('button',{name:'文件 / 产物'}).click();await browserView.getByText('Alpha 导出目录').click();
   await browserView.getByText('document.pdf').click();await expect(browserView.getByRole('button',{name:'预览媒体'})).toHaveCount(0);const downloaded=p.waitForEvent('download');await browserView.getByRole('button',{name:'下载文件'}).click();const download=await downloaded;expect(download.suggestedFilename()).toBe('document.pdf');expect(await readFile(await download.path())).toEqual(doc);
   await browserView.getByText('sample.png').click();await browserView.getByRole('button',{name:'预览媒体'}).click();const image=browserView.getByTestId('artifact-image');await expect(image).toBeVisible();await expect.poll(()=>image.evaluate((el:HTMLImageElement)=>el.naturalWidth)).toBe(240);
   const out=process.env.JJREMOTE_UI_SCREENSHOT_DIR;if(out){await mkdir(out,{recursive:true});await p.screenshot({path:path.join(out,(webkitOnly?'webkit':'chromium')+'-390-artifact-image.png'),animations:'disabled'})}
   const ext=await p.evaluate(()=>document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E"')?'mp4':'webm');
   let played=false;
   for(const current of [ext,ext==='mp4'?'webm':'mp4']){
    await browserView.getByText('sample.'+current).click();await browserView.getByRole('button',{name:'预览媒体'}).click();
    const video=browserView.getByTestId('artifact-video'),failure=browserView.getByTestId('artifact-media-error');
    await expect.poll(()=>p.evaluate(()=>document.querySelector('[data-testid=artifact-media-error]')?'unsupported':(document.querySelector('[data-testid=artifact-video]') as HTMLVideoElement|null)?.videoWidth===240?'decoded':'pending'),{timeout:10000}).toMatch(/^(unsupported|decoded)$/);
    if(await failure.isVisible()){await expect(failure).toContainText('可下载后查看');await expect(browserView.getByRole('button',{name:'下载文件'})).toBeVisible();continue}
    await video.evaluate(async(el:HTMLVideoElement)=>{el.muted=true;await el.play()});await expect.poll(()=>video.evaluate((el:HTMLVideoElement)=>el.currentTime)).toBeGreaterThan(0.1);played=true;break;
   }
   // Windows WebKit may not ship an OS decoder. Its actual fallback must be
   // verified, rather than silently claiming a blank/unsupported video played.
   if(!webkitOnly)expect(played).toBeTruthy();
   console.log(played?'Actual video decoding and playback passed':'Browser codec unavailable; verified explicit download fallback');
   if(out)await p.screenshot({path:path.join(out,(webkitOnly?'webkit':'chromium')+'-390-artifact-'+(played?'video':'video-fallback')+'.png'),animations:'disabled'});
   await p.getByRole('button',{name:'对话',exact:true}).click();await expect(p.getByTestId('external-observer')).toBeVisible();await expect(p.getByRole('textbox',{name:'Host native input'})).toHaveCount(0);await p.goBack();await expect(p.getByTestId('host-catalog-view')).toBeVisible();
  }finally{await ctx.close()}
 }finally{await stop();await rm(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
});
