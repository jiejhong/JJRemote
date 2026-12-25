import {secureRequestID} from '../sdk/uuid';
import {useEffect,useRef,useState} from 'react';
import type {PanelProps} from './registry';
import type {DeviceLease,DeviceLog} from '../sdk/types';
import {APIError} from '../sdk/api';

function decode(log:DeviceLog){
 if(log.direction!=='rx'&&log.direction!=='tx')return log.data;
 try{return new TextDecoder().decode(Uint8Array.from(atob(log.data),x=>x.charCodeAt(0))).replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/g,x=>'<'+x.charCodeAt(0).toString(16).padStart(2,'0')+'>')}catch{return '(binary data unavailable)'}
}
function encode(bytes:Uint8Array){return btoa(String.fromCharCode(...bytes))}
export function DevicePanel({panel,deviceState,deviceApi,busy,onInvoke}:PanelProps){
 const [lease,setLease]=useState<DeviceLease|null>(null);const leaseRef=useRef<DeviceLease|null>(null);
 const [text,setText]=useState('');const [hex,setHex]=useState(false);const [ending,setEnding]=useState('none');
 const [action,setAction]=useState('get-state');const [notice,setNotice]=useState('');
 const [history,setHistory]=useState<DeviceLog[]>([]);const [cursor,setCursor]=useState<number|null>(null);
 const [pending,setPending]=useState('');const [canRetry,setCanRetry]=useState(false);
 const sid=panel.sessionId,pid=panel.id;const key='jjremote.device.pending.'+sid+'.'+pid;
 const clear=()=>{setPending('');setCanRetry(false);try{localStorage.removeItem(key)}catch{}};
 const lose=()=>{leaseRef.current=null;setLease(null)};
 useEffect(()=>{
  if(!deviceApi)return;let old='';try{old=localStorage.getItem(key)||''}catch{}
  if(old){setPending(old);void deviceApi.deviceReceipt(sid,pid,old).then(r=>{setNotice('上次请求 '+r.status+'，不会重新发送');if(r.status!=='dispatching')clear()}).catch(e=>{if(e instanceof APIError&&e.status===404)setCanRetry(true)})}
  const timer=window.setInterval(()=>{const l=leaseRef.current;if(l)void deviceApi.deviceHeartbeat(sid,pid,l.leaseToken).catch(()=>{lose();setNotice('租约已失效，手动连接后再操作；不会自动重发')})},5000);
  return()=>{clearInterval(timer);const l=leaseRef.current;leaseRef.current=null;if(l)void deviceApi.deviceDisconnect(sid,pid,l.leaseToken).catch(()=>{})};
 },[key,deviceApi]);
 useEffect(()=>{if(deviceState&&deviceState.status!=='connected'&&leaseRef.current){lose()}},[deviceState?.status]);
 if(!deviceApi||!deviceState)return <div className="preview-box">设备面板暂不可用；检查本地授权配置。</div>;
 const d=deviceState;
 const connect=(mode:'writer'|'observer')=>void onInvoke(async()=>{const l=await deviceApi.deviceConnect(sid,pid,mode);leaseRef.current=l;setLease(l);setNotice('')});
 const disconnect=()=>void onInvoke(async()=>{const l=leaseRef.current;if(l)await deviceApi.deviceDisconnect(sid,pid,l.leaseToken);lose()});
 const check=()=>void onInvoke(async()=>{if(!pending)return;try{const r=await deviceApi.deviceReceipt(sid,pid,pending);setNotice('上次请求 '+r.status+'，不会重发');if(r.status!=='dispatching')clear()}catch(e){if(e instanceof APIError&&e.status===404){setCanRetry(true);setNotice('服务端暂无此请求；确认后可用同一 ID 手动重试原文')}else throw e}});
 const write=()=>{const l=leaseRef.current;if(!l||l.mode!=='writer'||busy||(pending&&!canRetry))return;
  let bytes:Uint8Array;
  if(d.kind==='adb')bytes=new TextEncoder().encode(action);
  else if(hex){const s=text.replace(/\s+/g,'');if(!s||s.length%2||!/^[0-9a-f]+$/i.test(s)){setNotice('请输入完整十六进制字节');return};bytes=Uint8Array.from(s.match(/../g)!,x=>parseInt(x,16))}
  else bytes=new TextEncoder().encode(text+(ending==='lf'?'\n':ending==='crlf'?'\r\n':ending==='cr'?'\r':''));
  if(!bytes.length||bytes.length>1024){setNotice('每次输入限制 1–1024 字节');return}
  const id=pending||secureRequestID();setPending(id);setCanRetry(false);try{localStorage.setItem(key,id)}catch{}
  void onInvoke(async()=>{const r=await deviceApi.deviceWrite(sid,pid,l.leaseToken,id,encode(bytes));setNotice(r.status==='sent'?'已发送（不代表设备执行成功）':'结果 '+r.status+'；不自动重发');clear();setText('')});
 };
 const load=()=>void onInvoke(async()=>{const p=await deviceApi.deviceLogs(sid,pid,cursor??0);setHistory(old=>cursor===null?p.logs:[...old,...p.logs]);setCursor(p.logs.at(-1)?.seq??p.latestSeq);if(p.earliestSeq>1&&cursor===null)setNotice('历史有保留上限，最早可读序号 '+p.earliestSeq)});
 const logs=Array.from(new Map([...history,...d.logs].map(v=>[v.seq,v])).values()).sort((a,b)=>a.seq-b.seq);
 return <div className="device-panel">
  <div className="native-meta"><span className="native-pill">{d.kind.toUpperCase()}</span><code>{d.targetId}</code><span data-testid="device-status">{d.status}{d.mode?' / '+d.mode:''}</span></div>
  {d.kind==="uart"&&<p className="muted">实机串口打开/关闭可能改变 DTR/RTS 电平；仅连接已确认的测试设备。断开后需明确重新选择。</p>}
 <div className="native-actions">
   <button disabled={busy||!!lease} onClick={()=>connect('writer')}>连接并取得写租约</button>
   <button disabled={busy||!!lease} onClick={()=>connect('observer')}>只读观察</button>
   <button disabled={busy||!lease} onClick={disconnect}>断开并释放</button>
   <button disabled={busy} onClick={load}>读取更多审计日志</button>
  </div>
  {d.detail&&<p className="muted">{d.detail}</p>}
  <div className="device-console" data-testid="device-console">
   {!logs.length&&<p className="muted">暂无数据。设备连接仅由显式操作建立。</p>}
   {logs.map(log=><div className={'device-line '+log.direction} key={log.seq} data-testid="device-log"><small>#{log.seq} · {log.utc} · +{Math.round(log.monoNs/1e6)}ms · {log.direction} · {log.runId.slice(0,8)}{log.requestId?' · '+log.requestId.slice(0,8):''}</small><pre>{decode(log)}</pre></div>)}
  </div>
  {notice&&<div className="muted" role="status">{notice}</div>}
  {pending&&<div className="error">未确认请求 {pending}<button disabled={busy} onClick={check}>核对发送凭据</button></div>}
  <form className="native-composer" onSubmit={e=>{e.preventDefault();write()}}>
   {d.kind==='adb'?<label>ADB 只读动作<select aria-label="ADB action" value={action} onChange={e=>setAction(e.target.value)}><option value="get-state">get-state</option><option value="model">设备型号</option><option value="android-version">Android 版本</option><option value="uptime">uptime</option></select></label>:<>
    <label>设备输入<textarea aria-label="Device input" value={text} onChange={e=>setText(e.target.value)} maxLength={3072} rows={3}/></label>
    <label><input type="checkbox" checked={hex} onChange={e=>setHex(e.target.checked)}/> 十六进制字节</label>
    {!hex&&<label>行尾<select aria-label="Line ending" value={ending} onChange={e=>setEnding(e.target.value)}><option value="none">无</option><option value="lf">LF</option><option value="cr">CR</option><option value="crlf">CRLF</option></select></label>}
   </>}
   <button className="primary" type="submit" disabled={busy||lease?.mode!=='writer'||d.status!=='connected'||Boolean(pending&&!canRetry)}>{pending?'重试同一请求':'发送设备输入'}</button>
  </form>
  <p className="muted">单写租约 20 秒，后台心跳；断线释放。不自动重连或重发。输入与输出保留审计记录，请勿输入密码。</p>
 </div>
}
