import {test,expect} from '@playwright/test';
import {spawn,type ChildProcess} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,readFile,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
let proc:ChildProcess|undefined, data:string, base:string, token:string;
async function start(port=0){
 const binary=process.env.JJREMOTE_BIN ?? path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
 proc=spawn(binary,['-addr','127.0.0.1:'+port,'-data',data,'-web',path.join(repo,'web','dist')],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
 const child=proc;
 base=await new Promise<string>((resolve,reject)=>{
  let out='';let timer=setTimeout(()=>reject(new Error('Gateway startup timeout')),15000);
  child.once('error',e=>{clearTimeout(timer);reject(e)});
  child.once('exit',code=>{clearTimeout(timer);reject(new Error('Gateway exited: '+code))});
  child.stdout!.on('data',v=>{out+=v;const match=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(match){clearTimeout(timer);resolve(match[0])}});
  // stderr intentionally not logged (test doesn't expose authentication data).
  child.stderr!.resume();
 });
 token=(await readFile(path.join(data,'owner-token'),'utf8')).trim();
}
async function stop(){
 if(!proc)return;const child=proc;proc=undefined;
 if(child.exitCode===null&&child.signalCode===null){const exited=once(child,'exit');child.kill('SIGTERM');await exited}
}
test.beforeAll(async()=>{data=await mkdtemp(path.join(tmpdir(),'jjremote-e2e-'));await start()});
test.afterAll(async()=>{await stop();if(data&&path.basename(data).startsWith('jjremote-e2e-'))await rm(data,{recursive:true,force:true})});

test('actual browser: auth, multi-instance drag, close/reopen, reconnect and restart restore',async({page,request})=>{
 expect((await request.get(base+'/api/v1/sessions')).status()).toBe(401);
 await page.goto(base);
 const login=async()=>{await page.getByLabel('Owner token').fill(token);await page.getByRole('button',{name:'连接工作台'}).click()};
 await login();
 await page.getByLabel('新 Session 名称').fill('甲研发 Session');
 await page.locator('.create button').click();
 await expect(page.getByRole('heading',{name:'甲研发 Session'})).toBeVisible();
 const add=async(label:string)=>{await page.getByLabel('模拟面板名称').fill(label);await page.getByRole('button',{name:'新增模拟面板'}).click();await expect(page.getByTestId('panel').filter({hasText:label})).toBeVisible()};
 await add('模拟A');await add('模拟B');
 let panels=page.getByTestId('panel');
 await expect(panels).toHaveCount(2);
 await expect(panels.nth(0)).toContainText('模拟A');
 await panels.nth(0).getByLabel('拖动排序').dragTo(panels.nth(1));
 await expect(panels.nth(0)).toContainText('模拟B');
 await panels.nth(1).getByLabel('测试内容').fill('E2E 真实浏览器回显');
 await panels.nth(1).getByRole('button',{name:'回显',exact:true}).click();
 await expect(panels.nth(1).getByRole('status').or(panels.nth(1).locator('output'))).toContainText('模拟回显：E2E 真实浏览器回显');
 await page.getByRole('button',{name:'单列',exact:true}).click();
 await expect(page.getByTestId('panel-grid')).toHaveClass(/cols-1/);
 await panels.nth(0).getByRole('button',{name:'关闭面板'}).click();
 await expect(panels).toHaveCount(1);
 await page.getByRole('button',{name:'重开 模拟B'}).click();
 await expect(panels).toHaveCount(2);
 await expect(panels.nth(0)).toContainText('模拟A');
 await expect(panels.nth(1)).toContainText('模拟B');
 const port=Number(new URL(base).port);
 await stop();
 await expect(page.getByText('重连中',{exact:true})).toBeVisible({timeout:10000});
 await start(port);
 await expect(page.getByText('已同步',{exact:true})).toBeVisible({timeout:10000});
 await page.reload();await login();
 await expect(page.getByRole('heading',{name:'甲研发 Session'})).toBeVisible();
 await expect(panels).toHaveCount(2);
 await expect(panels.nth(0)).toContainText('模拟回显：E2E 真实浏览器回显');
 await expect(page.getByTestId('panel-grid')).toHaveClass(/cols-1/);
 await page.getByLabel('新 Session 名称').fill('乙独立 Session');await page.locator('.create button').click();
 await expect(page.getByRole('heading',{name:'乙独立 Session'})).toBeVisible();
 await expect(panels).toHaveCount(0);
 await page.getByRole('button',{name:/甲研发 Session/}).click();await expect(panels).toHaveCount(2);
 await page.getByRole('button',{name:'分屏',exact:true}).click();
 await expect(page.getByTestId('panel-grid')).toHaveClass(/cols-2/);
 if(process.env.JJREMOTE_SCREENSHOT)await page.screenshot({path:process.env.JJREMOTE_SCREENSHOT,fullPage:true});
 await page.setViewportSize({width:400,height:800});
 await expect(page.getByTestId('panel-grid')).toBeVisible();
 const widths=await panels.evaluateAll(ps=>ps.map(p=>Math.round(p.getBoundingClientRect().width)));
 expect(widths[0]).toBeGreaterThan(300);expect(widths[0]).toBe(widths[1]);
});
