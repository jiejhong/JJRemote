import {test,expect} from '@playwright/test';
import {spawn,type ChildProcess} from 'node:child_process';
import {once} from 'node:events';
import {createServer,type Server,type Socket} from 'node:net';
import {mkdtemp,writeFile,readFile,rm,realpath} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {randomUUID} from 'node:crypto';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const repo=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
test('actual browser device panels, lease, audit, Telnet/ADB/terminal and expiry',async({page})=>{
 test.setTimeout(120000);
 const data=await realpath(await mkdtemp(path.join(tmpdir(),'jjremote-device-')));
 const sockets=new Set<Socket>();let telnetConnections=0;const adbCommands:string[]=[];const telnetWrites:string[]=[];
 const telnet=createServer(s=>{sockets.add(s);telnetConnections++;s.on('close',()=>sockets.delete(s));s.write(Buffer.from([255,251,1,...Buffer.from('TELNET-READY')]));let negotiation=true,buf=Buffer.alloc(0);s.on('data',b=>{buf=Buffer.concat([buf,b]);if(negotiation){if(buf.length<3)return;expect([...buf.subarray(0,3)]).toEqual([255,254,1]);buf=buf.subarray(3);negotiation=false}if(buf.length){telnetWrites.push(buf.toString());s.write(Buffer.concat([Buffer.from('TELNET:'),buf]));buf=Buffer.alloc(0)}})});
 const adb=createServer(s=>{sockets.add(s);s.on('close',()=>sockets.delete(s));let buf=Buffer.alloc(0);s.on('data',b=>{buf=Buffer.concat([buf,b]);while(buf.length>=4){const n=parseInt(buf.subarray(0,4).toString(),16);if(buf.length<n+4)return;const cmd=buf.subarray(4,n+4).toString();buf=buf.subarray(n+4);adbCommands.push(cmd);const payload=(p:string)=>s.end('OKAY'+p.length.toString(16).padStart(4,'0')+p);
 if(cmd==='host:devices-l'){payload('SERIAL-A device usb:1-1\nOTHER device usb:2-1\n');return}
 if(cmd==='host-serial:SERIAL-A:get-state'){payload('device');return}
 if(cmd==='host:transport:SERIAL-A'){s.write('OKAY');continue}
 if(cmd==='shell:getprop ro.product.model'){s.end('OKAYFIXTURE MODEL\n');return}
 s.end('FAIL0000');return
 }})});
 const listen=async(s:Server)=>{s.listen(0,'127.0.0.1');await once(s,'listening');return (s.address() as {port:number}).port};
 let proc:ChildProcess|undefined;
 try{
  const telPort=await listen(telnet),adbPort=await listen(adb);
  const config=path.join(data,'devices.json');
  await writeFile(config,JSON.stringify({targets:[
   {id:'uart-a',kind:'uart',label:'UART Mock A',fixture:true},
   {id:'telnet-a',kind:'telnet',label:'Telnet fixture',endpoint:'127.0.0.1:'+telPort},
   {id:'adb-a',kind:'adb',label:'ADB protocol fixture',endpoint:'127.0.0.1:'+adbPort,serial:'SERIAL-A'},
   {id:'term-a',kind:'terminal',label:'Controlled echo process',executable:process.execPath,args:['-e','process.stdin.on("data",b=>process.stdout.write("TERM:"+b))']}
  ]}),{mode:0o600});
  const bin=process.env.JJREMOTE_BIN||path.join(repo,'bin',process.platform==='win32'?'jjremote.exe':'jjremote');
  proc=spawn(bin,['-addr','127.0.0.1:0','-data',data,'-web',path.join(repo,'web','dist'),'-device-config',config],{cwd:repo,stdio:['ignore','pipe','pipe'],windowsHide:true});
  const child=proc;const base=await new Promise<string>((resolve,reject)=>{let out='';const timer=setTimeout(()=>reject(new Error('Gateway timeout')),15000);child.once('exit',code=>{clearTimeout(timer);reject(new Error('Gateway exited '+code))});child.once('error',reject);child.stdout!.on('data',v=>{out+=v;const m=out.match(/http:\/\/127\.0\.0\.1:\d+/);if(m){clearTimeout(timer);resolve(m[0])}});child.stderr!.resume()});
  const token=(await readFile(path.join(data,'owner-token'),'utf8')).trim(),headers={Authorization:'Bearer '+token};
  const req=async(method:string,p:string,body?:unknown,status=200)=>{const response=await page.request.fetch(base+'/api/v1'+p,{method,headers,data:body});expect(response.status()).toBe(status);return status===204?null:await response.json()};
  expect((await page.request.get(base+'/api/v1/device-targets')).status()).toBe(401);
  let frames=0;page.on('websocket',ws=>ws.on('framereceived',f=>{if(typeof f.payload==='string'&&f.payload.includes('device.log'))frames++}));
  await page.goto(base);await page.getByLabel('Owner token').fill(token);await page.locator('.login button[type=submit]').click();
  await page.locator('.create input').fill('Device A');await page.locator('.create button').click();await expect(page.getByRole('heading',{name:'Device A'})).toBeVisible();
  const sid=(await req('GET','/sessions')).find((s:any)=>s.title==='Device A').id;
  const add=async(kind:string,target:string,label:string)=>{await page.locator('.add select').first().selectOption('device.'+kind);await page.getByLabel('Device target').selectOption(target);await page.locator('.add input').first().fill(label);await page.locator('.add button[type=submit]').click();return page.getByTestId('panel').filter({has:page.getByText(label,{exact:true})})};
  const writer=await add('uart','uart-a','Writer');const observer=await add('uart','uart-a','Observer');
  const tel=await add('telnet','telnet-a','Telnet');const ad=await add('adb','adb-a','ADB');const term=await add('terminal','term-a','Terminal');
  expect(telnetConnections).toBe(0);expect(adbCommands).toEqual([]);
  await req('POST','/sessions/'+sid+'/panels',{pluginId:'device.uart',config:{targetId:'unauthorized'}},404);
  let leaseResponse=page.waitForResponse(r=>r.url().endsWith('/device/connect')&&r.status()===201);
  await writer.getByRole('button',{name:'连接并取得写租约'}).click();const wl=await(await leaseResponse).json();
  await expect(writer.getByTestId('device-status')).toHaveText('connected / writer');
  await observer.getByRole('button',{name:'只读观察'}).click();await expect(observer.getByTestId('device-status')).toHaveText('connected / observer');
  await expect(observer.getByRole('button',{name:'发送设备输入'})).toBeDisabled();
  const aSnap=await req('GET','/sessions/'+sid+'/snapshot');const wid=aSnap.panels.find((p:any)=>p.config.label==='Writer').id,oid=aSnap.panels.find((p:any)=>p.config.label==='Observer').id;
  const other=await req('POST','/sessions',{title:'Device B'},201);const foreign=await req('POST','/sessions/'+other.id+'/panels',{pluginId:'device.uart',config:{targetId:'uart-a'}},201);
  await req('POST','/sessions/'+other.id+'/panels/'+foreign.id+'/device/connect',{mode:'writer'},409);
  await req('GET','/sessions/'+other.id+'/panels/'+wid+'/device/logs',undefined,404);
  await req('POST','/sessions/'+sid+'/panels/'+oid+'/device/write',{leaseToken:wl.leaseToken,requestId:randomUUID(),data:Buffer.from('BAD').toString('base64')},409);
  const input=page.waitForRequest(r=>r.url().endsWith('/device/write')&&r.method()==='POST');
  await writer.getByLabel('Device input').fill('PING');await writer.getByRole('button',{name:'发送设备输入'}).click();const reqBody=(await input).postDataJSON();
  await expect(observer.getByTestId('device-console')).toContainText('FIXTURE:PING');await expect(writer.getByTestId('device-console')).toContainText('FIXTURE:PING');
  await req('POST','/sessions/'+sid+'/panels/'+wid+'/device/write',reqBody);
  await req('POST','/sessions/'+sid+'/panels/'+wid+'/device/write',{...reqBody,data:Buffer.from('DIFF').toString('base64')},409);
  await expect(observer.getByTestId('device-log').filter({hasText:'FIXTURE:PING'})).toHaveCount(1);
  await writer.locator('.panel-header button').last().click();await expect(writer).toHaveCount(0);await expect(observer.getByTestId('device-status')).toHaveText('connected / observer');
  await tel.getByRole('button',{name:'连接并取得写租约'}).click();await expect(tel.getByTestId('device-console')).toContainText('TELNET-READY');
  await tel.getByLabel('Device input').fill('HELLO');await tel.getByRole('button',{name:'发送设备输入'}).click();await expect(tel.getByTestId('device-console')).toContainText('TELNET:HELLO');expect(telnetWrites).toEqual(['HELLO']);
  leaseResponse=page.waitForResponse(r=>r.url().endsWith('/device/connect')&&r.status()===201);
  await ad.getByRole('button',{name:'连接并取得写租约'}).click();const al=await(await leaseResponse).json();await expect(ad.getByTestId('device-status')).toHaveText('connected / writer');
  await ad.getByLabel('ADB action').selectOption('model');await ad.getByRole('button',{name:'发送设备输入'}).click();await expect(ad.getByTestId('device-console')).toContainText('FIXTURE MODEL');
  const aid=(await req('GET','/sessions/'+sid+'/snapshot')).panels.find((p:any)=>p.config.label==='ADB').id;
  await req('POST','/sessions/'+sid+'/panels/'+aid+'/device/write',{leaseToken:al.leaseToken,requestId:randomUUID(),data:Buffer.from('shell reboot').toString('base64')},400);
  expect(adbCommands).toContain('host:transport:SERIAL-A');expect(adbCommands).toContain('shell:getprop ro.product.model');expect(adbCommands.some(x=>x.includes('OTHER')||x.includes('reboot'))).toBeFalsy();
  await term.getByRole('button',{name:'连接并取得写租约'}).click();await expect(term.getByTestId('device-status')).toHaveText('connected / writer');
  await term.getByLabel('Device input').fill('PING');await term.getByLabel('Line ending').selectOption('lf');await term.getByRole('button',{name:'发送设备输入'}).click();await expect(term.getByTestId('device-console')).toContainText('TERM:PING',{timeout:15000});
  // Unrelated close leaves other active resources intact.
  await tel.locator('.panel-header button').last().click();await expect(observer.getByTestId('device-status')).toHaveText('connected / observer');await expect(term.getByTestId('device-status')).toHaveText('connected / writer');
  await observer.getByRole('button',{name:'断开并释放'}).click();
  await expect.poll(async()=>{const res=await page.request.post(base+'/api/v1/sessions/'+other.id+'/panels/'+foreign.id+'/device/connect',{headers,data:{mode:'writer'}});if(res.status()===201){const l=await res.json();(globalThis as any).__testLease=l.leaseToken;return 201}return res.status()}).toBe(201);
  const foreignToken=(globalThis as any).__testLease;delete (globalThis as any).__testLease;
  await expect.poll(async()=>{const s=await req('GET','/sessions/'+other.id+'/snapshot');return s.devices[0].status},{timeout:25000,intervals:[1000]}).toBe('disconnected');
  await req('POST','/sessions/'+other.id+'/panels/'+foreign.id+'/device/write',{leaseToken:foreignToken,requestId:randomUUID(),data:Buffer.from('NO').toString('base64')},409);
  expect(frames).toBeGreaterThan(0);
  console.log('PASS actual browser, UART marked mock; Telnet IAC, ADB selected smart socket fixture, controlled terminal, duplicate/lease/cross-session audit and 20s expiry');
 }finally{
  if(proc&&proc.exitCode===null&&proc.signalCode===null){const done=once(proc,'exit');proc.kill('SIGTERM');await done}
  for(const s of sockets)s.destroy();await Promise.all([telnet,adb].map(s=>new Promise<void>(r=>s.close(()=>r()))));await rm(data,{recursive:true,force:true,maxRetries:8,retryDelay:200});
 }
});
