import {ArtifactBrowser} from './ArtifactPanel';
import {secureRequestID} from '../sdk/uuid';
import {useState,useEffect,useRef} from 'react';
import {WorkbenchAPI,APIError} from '../sdk/api';
import type {HostInfo,EngineInfo,NativeEntry,NativeConnection,Snapshot,NativeHistoryItem} from '../sdk/types';
import {acceptSnapshot,applyPage} from '../shell/reconcile.mjs';
type SavedHost={url:string;name:string;hostId?:string};
const live=new Set(['starting','running','interrupting','uncertain']);
function savedHosts():SavedHost[]{try{const v=JSON.parse(localStorage.getItem('jjremote.hosts')||'[]');return Array.isArray(v)?v.filter(x=>typeof x.url==='string'&&typeof x.name==='string').slice(0,20):[]}catch{return []}}
export function HostBrowser({api,info}:{api:WorkbenchAPI;info:HostInfo}){
 const [hosts,setHosts]=useState<SavedHost[]>(savedHosts);const [url,setURL]=useState('');const [pin,setPin]=useState('');const [engines,setEngines]=useState<EngineInfo[]>([]);
 const [engine,setEngine]=useState<EngineInfo|null>(null);const [entries,setEntries]=useState<NativeEntry[]>([]);const [cursor,setCursor]=useState('');const [filter,setFilter]=useState('');const [error,setError]=useState('');const [busy,setBusy]=useState(false);
 const [connection,setConnection]=useState<NativeConnection|null>(null);const [snapshot,setSnapshot]=useState<Snapshot|null>(null);const snapRef=useRef<Snapshot|null>(null);
 const [text,setText]=useState('');const [history,setHistory]=useState<NativeHistoryItem[]>([]);const [historyCursor,setHistoryCursor]=useState('');const [pending,setPending]=useState('');const [retry,setRetry]=useState(false);
 const [transport,setTransport]=useState('');const connRef=useRef<NativeConnection|null>(null);
 const pendingKey=connection?'jjremote.native.pending.'+connection.hostId+'.'+connection.scope.engine+'.'+connection.scope.nativeSessionId:'';
 const clearPending=()=>{if(pendingKey)try{localStorage.removeItem(pendingKey)}catch{};setPending('');setRetry(false)};
 const show=(e:unknown)=>setError(e instanceof APIError?(e.code==='native_debug_lease'?'调试席已占用或租约过期':e.code==='native_permission_denied'?'无此会话权限':e.code==='native_thread_not_available'?'原生ID不可用或未授权':e.code):'主机连接异常');
 useEffect(()=>{
  void api.hostEngines().then(setEngines).catch(show);
  return()=>{const c=connRef.current;connRef.current=null;if(c)void api.releaseNative(c).catch(()=>{})}
 },[api]);
 const addHost=()=>{try{const u=new URL(url);if(u.protocol!=='https:'||u.username||u.password||u.pathname!=='/'||u.search||u.hash)throw Error();const item={url:u.origin,name:u.hostname,hostId:pin.trim()||undefined};const next=[...hosts.filter(x=>x.url!==item.url),item].slice(-20);setHosts(next);localStorage.setItem('jjremote.hosts',JSON.stringify(next));setURL('');setPin('');setError('')}catch{setError('请输入明确的 HTTPS 主机地址及可选 Host ID（不带路径/凭据）')}};
 const openHost=(h:SavedHost)=>{try{const u=new URL(h.url);if(u.protocol!=='https:')throw Error();if(h.hostId)u.hash='hostId='+encodeURIComponent(h.hostId);window.open(u.href,'_blank','noopener,noreferrer')}catch{setError('主机地址无效')}};
 const list=async(e:EngineInfo,more=false)=>{setBusy(true);setError('');try{const p=await api.nativeSessions(e.engine,e.profileScopeId,more?cursor:'');setEntries(old=>more?[...old,...p.sessions]:p.sessions);setCursor(p.nextCursor||'');setEngine(e)}catch(x){show(x)}finally{setBusy(false)}};
 const disconnect=async()=>{const c=connRef.current;if(c){connRef.current=null;try{await api.releaseNative(c)}catch{};setConnection(null);setSnapshot(null);snapRef.current=null;setHistory([]);setPending('');setRetry(false)}};
 const connect=async(entry:NativeEntry,mode:'observer'|'debug')=>{setBusy(true);setError('');try{await disconnect();const r=await api.connectNative(entry,mode);connRef.current=r.connection;setConnection(r.connection);snapRef.current=r.snapshot;setSnapshot(r.snapshot);setHistory([]);setHistoryCursor('');setText('');setPending('');setRetry(false)}catch(x){show(x)}finally{setBusy(false)}};
 useEffect(()=>{
  if(!connection)return;const c=connection,ctrl=new AbortController();let ws:WebSocket|undefined,timer:number|undefined,ready=false,connecting=false,retryAt=0,lastFrame=0;
  const alive=()=>!ctrl.signal.aborted&&connRef.current?.connectionId===c.connectionId;
  const apply=(v:Snapshot)=>{if(!alive())return;const next=acceptSnapshot(snapRef.current,v,c.binding.sessionId);if(next){snapRef.current=next;setSnapshot(next)}};
  const page=(v:import('../sdk/types').EventPage)=>{if(!alive())return false;const next=applyPage(snapRef.current,v,c.binding.sessionId);if(!next)return false;snapRef.current=next;setSnapshot(next);return true};
  const close=()=>{ready=false;const old=ws;ws=undefined;old?.close();retryAt=Date.now()+1500;setTransport('REST 重连')};
  const expired=()=>{if(alive()){connRef.current=null;setConnection(null);setTransport('租约已过期');setError('连接已中断，请重新选择模式；不会自动重发')}};
  const heartbeat=window.setInterval(()=>{if(alive())void api.heartbeatNative(c).catch(expired)},5000);
  let prior='';try{prior=localStorage.getItem('jjremote.native.pending.'+c.hostId+'.'+c.scope.engine+'.'+c.scope.nativeSessionId)||''}catch{};if(prior){setPending(prior);void api.nativeReceipt(c,prior).then(()=>{if(alive()){try{localStorage.removeItem('jjremote.native.pending.'+c.hostId+'.'+c.scope.engine+'.'+c.scope.nativeSessionId)}catch{};setPending('')}}).catch(e=>{if(alive()&&e instanceof APIError&&e.status===404)setRetry(true)})}
  const connectStream=async()=>{if(connecting||ws||!alive()||!snapRef.current||Date.now()<retryAt)return;connecting=true;try{
   const cursor=snapRef.current.watermark;const socket=await api.nativeStream(c,cursor,ctrl.signal);if(!alive()){socket.close();return};ws=socket;const timeout=window.setTimeout(()=>{if(ws===socket&&!ready)close()},5000);
   socket.onmessage=e=>{if(!alive()||ws!==socket)return;lastFrame=Date.now();try{const frame=JSON.parse(e.data);if(frame.type==='ready'&&frame.sessionId===c.binding.sessionId&&frame.schemaVersion===1&&frame.afterSeq===cursor){ready=true;setTransport('实时旁观 / WSS');clearTimeout(timeout);return}if(frame.type==='heartbeat'&&ready&&frame.sessionId===c.binding.sessionId)return;if(frame.type!=='events'||!ready||!page(frame.page))close()}catch{close()}};
   socket.onclose=()=>{clearTimeout(timeout);if(ws===socket)close()};socket.onerror=()=>{if(ws===socket)close()};
  }catch(e){if(alive()){if(e instanceof APIError&&(e.status===403||e.status===409))expired();else close()}}finally{connecting=false}};
  const poll=async()=>{if(!alive())return;try{if(ready&&Date.now()-lastFrame>35000)close();if(!ready&&snapRef.current){const p=await api.nativeEvents(c,snapRef.current.watermark,ctrl.signal);if(!page(p))apply(await api.nativeSnapshot(c,ctrl.signal))}void connectStream()}catch(e){if(alive()&&e instanceof APIError&&(e.status===403||e.status===409))expired();else if(alive())close()};if(alive())timer=window.setTimeout(poll,900)};
  void poll();return()=>{ctrl.abort();clearInterval(heartbeat);if(timer!==undefined)clearTimeout(timer);ws?.close()}
 },[connection?.connectionId,api]);
 const binding=snapshot?.agents[0];const current=binding?.requests.find(r=>live.has(r.status));
 useEffect(()=>{if(pending&&binding?.requests.some(r=>r.id===pending))clearPending()},[pending,binding?.requests]);
 const command=async(action:()=>Promise<unknown>)=>{if(busy)return;setBusy(true);setError('');try{await action()}catch(x){show(x)}finally{setBusy(false)}};
 const send=()=>{if(connection?.mode!=='debug'||!text.trim()||current||pending&&!retry)return;const id=pending||secureRequestID();setPending(id);setRetry(false);try{localStorage.setItem(pendingKey,id)}catch{};void command(async()=>{await api.nativeSend(connection,id,text);clearPending();setText('')})};
 const read=()=>{if(connection)void command(async()=>{const p=await api.nativeHistory(connection,historyCursor);setHistory(old=>historyCursor?[...old,...p.items]:p.items);setHistoryCursor(p.nextCursor||'')})};
 return <main className="host-browser">
  <section className="host-card"><h2>研发主机 / Host</h2><div className="host-identity"><strong>{info.name}</strong><code data-testid="host-id">{info.hostId}</code><span>{info.principal.id} · {info.principal.role}</span></div>
   <div className="host-list">{hosts.map(h=><button key={h.url} onClick={()=>openHost(h)}>{h.name} · {h.hostId?'已指定 Host ID':'首次认证待绑定'}</button>)}</div>
   <form onSubmit={e=>{e.preventDefault();addHost()}} className="add"><input aria-label="Host URL" value={url} onChange={e=>setURL(e.target.value)} placeholder="https://overlay-IP:port"/><input aria-label="Expected Host ID" value={pin} onChange={e=>setPin(e.target.value)} placeholder="预期 Host ID（可选）"/><button type="submit">添加主机</button></form>
   <p className="muted">不同主机独立登录，使用可信 TLS；不会传递凭据或扫描网络。</p>
  </section>
  <section className="host-card"><h2>Agent / 原生 Session</h2><div className="native-actions">{engines.map(e=><button key={e.engine} disabled={busy||e.status!=='configured'} onClick={()=>void list(e)}>{e.engine} · {e.version||e.status}</button>)}</div>
   {engine&&<><label>筛选名称、原生ID和工作目录<input value={filter} onChange={e=>setFilter(e.target.value)}/></label><button disabled={busy} onClick={()=>void list(engine)}>刷新</button>
   <div className="host-sessions">{entries.filter(e=>[e.title,e.nativeThreadId,e.cwd].join(' ').toLowerCase().includes(filter.toLowerCase())).map(e=><article key={e.nativeThreadId} data-testid="native-entry"><strong>{e.title||e.nativeThreadId}</strong><code>{e.nativeThreadId}</code><small>{e.status} · {e.managed?'已纳管':'原生历史/待接入'} · {e.cwd}</small><div><button disabled={busy||!e.debugAvailable} onClick={()=>void connect(e,'debug')}>调试连接</button><button disabled={busy||!e.observerAvailable} onClick={()=>void connect(e,'observer')}>旁观连接</button></div></article>)}</div>{cursor&&<button disabled={busy} onClick={()=>void list(engine,true)}>下一页</button>}</>}
  </section>
  {error&&<div className="error" role="alert">{error}</div>}
  {connection&&binding&&<section className="host-card"><div className="native-meta"><strong data-testid="host-session-mode">{connection.mode}</strong><code>{binding.nativeThreadId}</code><span>{transport}</span><button onClick={()=>void disconnect()}>退出连接</button></div>
   <div className="transcript">{binding.requests.map(r=><section className="native-turn" key={r.id} data-testid="host-native-turn"><div className="bubble user"><p>{r.input}</p></div><div className="bubble assistant"><small>{r.status} · {r.nativeTurnId}</small><p data-testid="host-native-output">{r.output}</p></div></section>)}</div>
   <button data-testid="host-read-history" disabled={busy} onClick={read}>读取原生历史</button>{history.map(i=><div key={i.id} className="history-item" data-testid="host-history"><small>{i.type} · {i.turnId}</small><p>{i.text}</p></div>)}
   {connection.mode==='debug'&&<><button disabled={busy||Boolean(current&&current.status!=='uncertain')} onClick={()=>void command(()=>api.nativeResume(connection))}>恢复原生线程</button><button disabled={busy||current?.status!=='running'||!current.nativeTurnId} onClick={()=>current&&void command(()=>api.nativeInterrupt(connection,current.id))}>中断本轮</button><form className="native-composer" onSubmit={e=>{e.preventDefault();send()}}><textarea aria-label="Host native input" value={text} maxLength={8192} onChange={e=>setText(e.target.value)}/><button disabled={busy||!!current||!text.trim()||Boolean(pending&&!retry)} type="submit">发送调试消息</button></form></>}
   {pending&&<div className="error">未确认请求 {pending}，不会自动重发。<button onClick={()=>void command(async()=>{try{await api.nativeReceipt(connection,pending);clearPending()}catch(e){if(e instanceof APIError&&e.status===404)setRetry(true);else throw e}})}>核对请求</button></div>}
   <ArtifactBrowser key={connection.connectionId} api={api} scope={{connectionId:connection.connectionId}}/>
  </section>}
 </main>
}
