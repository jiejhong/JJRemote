import {secureRequestID} from '../sdk/uuid';
import {useState,useEffect,useLayoutEffect,useRef} from 'react';
import {WorkbenchAPI,APIError} from '../sdk/api';
import type {HostInfo,EngineInfo,NativeEntry,NativeConnection,ExternalObserverConnection,Snapshot,NativeHistoryItem} from '../sdk/types';
import {acceptSnapshot,applyPage} from '../shell/reconcile.mjs';
type SavedHost={url:string;name:string;hostId?:string};
const engineNames:Record<string,string>={codex:'Codex',opencode:'OpenCode',claude:'Claude Code'};
const project=(cwd:string)=>cwd.split(/[\\/]/).filter(Boolean).pop()||'未记录项目';
const updated=(v:number)=>v>0&&v<1e12?v*1000:v;
const statusLabel=(s:string)=>({external_unknown:'外部 · 活跃状态未知',external_archived:'外部 · 已归档',idle:'空闲',running:'运行中',notLoaded:'未加载',unknown:'状态未知'}[s]||s);
function groupEntries(entries:NativeEntry[],filter:string){
 const result=new Map<string,NativeEntry[]>();
 const q=filter.trim().toLowerCase();
 for(const e of entries){if(q&&![e.title,e.nativeThreadId,project(e.cwd)].join(' ').toLowerCase().includes(q))continue;const group=result.get(e.cwd)||[];group.push(e);result.set(e.cwd,group)}
 return [...result].map(([cwd,rows])=>({cwd,rows:rows.sort((a,b)=>updated(b.updatedAt)-updated(a.updatedAt)||a.nativeThreadId.localeCompare(b.nativeThreadId))})).sort((a,b)=>updated(b.rows[0]?.updatedAt||0)-updated(a.rows[0]?.updatedAt||0)||a.cwd.localeCompare(b.cwd));
}
async function copyID(id:string){if(navigator.clipboard&&window.isSecureContext){await navigator.clipboard.writeText(id);return}const t=document.createElement('textarea');t.value=id;t.style.position='fixed';t.style.opacity='0';document.body.append(t);t.select();try{if(!document.execCommand('copy'))throw Error('copy')}finally{t.remove()}}
const live=new Set(['starting','running','interrupting','uncertain']);
function savedHosts():SavedHost[]{try{const v=JSON.parse(localStorage.getItem('jjremote.hosts')||'[]');return Array.isArray(v)?v.filter(x=>typeof x.url==='string'&&typeof x.name==='string').slice(0,20):[]}catch{return []}}
export function HostBrowser({api,info}:{api:WorkbenchAPI;info:HostInfo}){
 const [hosts,setHosts]=useState<SavedHost[]>(savedHosts);const [url,setURL]=useState('');const [pin,setPin]=useState('');const [engines,setEngines]=useState<EngineInfo[]>([]);
 const [engine,setEngine]=useState<EngineInfo|null>(null);const [entries,setEntries]=useState<NativeEntry[]>([]);const [cursor,setCursor]=useState('');const [filter,setFilter]=useState('');const [error,setError]=useState('');const [busy,setBusy]=useState(false);
 const [collapsed,setCollapsed]=useState<Set<string>>(new Set());const [total,setTotal]=useState<number|undefined>();
 const [connection,setConnection]=useState<NativeConnection|null>(null);const [snapshot,setSnapshot]=useState<Snapshot|null>(null);const snapRef=useRef<Snapshot|null>(null);
 const [text,setText]=useState('');const [history,setHistory]=useState<NativeHistoryItem[]>([]);const [historyCursor,setHistoryCursor]=useState('');const [pending,setPending]=useState('');const [retry,setRetry]=useState(false);
 const [external,setExternal]=useState<{entry:NativeEntry;connection:ExternalObserverConnection}|null>(null);const externalRef=useRef<ExternalObserverConnection|null>(null);
 const [transport,setTransport]=useState('');const connRef=useRef<NativeConnection|null>(null);
 const catalogScroll=useRef(0);const wasInSession=useRef(false);const viewHeading=useRef<HTMLHeadingElement|null>(null);
 const catalogFocus=useRef<{id:string;mode:'observer'|'debug'}|null>(null);const [opening,setOpening]=useState(false);const historyMarker=useRef<string|null>(null);
 const pendingKey=connection?'jjremote.native.pending.'+connection.hostId+'.'+connection.scope.engine+'.'+connection.scope.nativeSessionId:'';
 const clearPending=()=>{if(pendingKey)try{localStorage.removeItem(pendingKey)}catch{};setPending('');setRetry(false)};
 const show=(e:unknown)=>setError(e instanceof APIError?(e.code==='native_debug_lease'?'调试席已占用或租约过期':e.code==='native_permission_denied'?'无此会话权限':e.code==='native_thread_not_available'?'原生ID不可用或未授权':e.code):'主机连接异常');
 useEffect(()=>{
  void api.hostEngines().then(setEngines).catch(show);
  return()=>{const c=connRef.current;connRef.current=null;if(c)void api.releaseNative(c).catch(()=>{});const x=externalRef.current;externalRef.current=null;if(x)void api.releaseExternal(x).catch(()=>{})}
 },[api]);
 const addHost=()=>{try{const u=new URL(url);if(u.protocol!=='https:'||u.username||u.password||u.pathname!=='/'||u.search||u.hash)throw Error();const item={url:u.origin,name:u.hostname,hostId:pin.trim()||undefined};const next=[...hosts.filter(x=>x.url!==item.url),item].slice(-20);setHosts(next);localStorage.setItem('jjremote.hosts',JSON.stringify(next));setURL('');setPin('');setError('')}catch{setError('请输入明确的 HTTPS 主机地址及可选 Host ID（不带路径/凭据）')}};
 const openHost=(h:SavedHost)=>{try{const u=new URL(h.url);if(u.protocol!=='https:')throw Error();if(h.hostId)u.hash='hostId='+encodeURIComponent(h.hostId);window.open(u.href,'_blank','noopener,noreferrer')}catch{setError('主机地址无效')}};
 const list=async(e:EngineInfo,more=false)=>{setBusy(true);setError('');if(!more&&engine?.profileScopeId!==e.profileScopeId){setEntries([]);setCursor('');setTotal(undefined);setFilter('');setEngine(e)}try{const p=await api.nativeSessions(e.engine,e.profileScopeId,more?cursor:'');setEntries(old=>[...new Map((more?[...old,...p.sessions]:p.sessions).map(v=>[v.nativeThreadId,v])).values()]);setCursor(p.nextCursor||'');setTotal(p.total);setEngine(e);if(!more){setCollapsed(new Set());if(engine?.profileScopeId!==e.profileScopeId)setFilter('')}void api.hostEngines().then(setEngines).catch(()=>{})}catch(x){show(x)}finally{setBusy(false)}};
 const disconnect=async()=>{const c=connRef.current;if(c){connRef.current=null;try{await api.releaseNative(c)}catch{};setConnection(null);setSnapshot(null);snapRef.current=null;setHistory([]);setPending('');setRetry(false)}};
 const disconnectExternal=async()=>{const c=externalRef.current;externalRef.current=null;setExternal(null);if(c)await api.releaseExternal(c).catch(()=>{})};
 const openExternal=async(entry:NativeEntry)=>{if(busy||!entry.catalogOnly||!entry.observerAvailable)return;catalogScroll.current=window.scrollY;catalogFocus.current={id:entry.nativeThreadId,mode:'observer'};setOpening(true);setBusy(true);setError('');try{await disconnect();await disconnectExternal();const c=await api.connectExternal(entry);externalRef.current=c;setExternal({entry,connection:c})}catch(x){show(x)}finally{setBusy(false);setOpening(false)}};
 const connect=async(entry:NativeEntry,mode:'observer'|'debug')=>{catalogScroll.current=window.scrollY;catalogFocus.current={id:entry.nativeThreadId,mode};setOpening(true);setBusy(true);setError('');try{await disconnect();await disconnectExternal();const r=await api.connectNative(entry,mode);connRef.current=r.connection;setConnection(r.connection);snapRef.current=r.snapshot;setSnapshot(r.snapshot);setHistory([]);setHistoryCursor('');setText('');setPending('');setRetry(false)}catch(x){show(x)}finally{setBusy(false);setOpening(false)}};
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
 const inSession=Boolean(external||(connection&&binding));
 useLayoutEffect(()=>{if(inSession){wasInSession.current=true;window.scrollTo(0,0);viewHeading.current?.focus({preventScroll:true})}else if(wasInSession.current){wasInSession.current=false;window.scrollTo(0,catalogScroll.current);const prior=catalogFocus.current;if(prior){const row=[...document.querySelectorAll<HTMLElement>('[data-native-id]')].find(e=>e.dataset.nativeId===prior.id);const button=[...(row?.querySelectorAll('button')||[])].find(b=>b.textContent===(prior.mode==='debug'?'调试连接':'旁观连接'));button?.focus({preventScroll:true})}}},[inSession]);
 // Same-document history entry: browser Back closes the selected view, not the app.
 useEffect(()=>{if(!inSession)return;const marker=secureRequestID();const prior=window.history.state;try{window.history.pushState({...prior,jjremoteSessionView:marker},'');historyMarker.current=marker}catch{return}
 const onPop=()=>{if(window.history.state?.jjremoteSessionView!==marker){historyMarker.current=null;void (external?disconnectExternal():disconnect())}};
 window.addEventListener('popstate',onPop);return()=>{window.removeEventListener('popstate',onPop);if(window.history.state?.jjremoteSessionView===marker){try{window.history.replaceState(prior,'')}catch{}}if(historyMarker.current===marker)historyMarker.current=null};
 },[inSession]);
 const exitView=()=>{if(historyMarker.current&&window.history.state?.jjremoteSessionView===historyMarker.current){historyMarker.current=null;window.history.back()}else{void (external?disconnectExternal():disconnect())}};
 useEffect(()=>{if(pending&&binding?.requests.some(r=>r.id===pending))clearPending()},[pending,binding?.requests]);
 const command=async(action:()=>Promise<unknown>)=>{if(busy)return;setBusy(true);setError('');try{await action()}catch(x){show(x)}finally{setBusy(false)}};
 const send=()=>{if(connection?.mode!=='debug'||!text.trim()||current||pending&&!retry)return;const id=pending||secureRequestID();setPending(id);setRetry(false);try{localStorage.setItem(pendingKey,id)}catch{};void command(async()=>{await api.nativeSend(connection,id,text);clearPending();setText('')})};
 const read=()=>{if(connection)void command(async()=>{const p=await api.nativeHistory(connection,historyCursor);setHistory(old=>historyCursor?[...old,...p.items]:p.items);setHistoryCursor(p.nextCursor||'')})};
 return <main className={"host-browser "+(inSession?"host-session-view":"")} data-testid={inSession?"host-session-view":"host-catalog-view"}>
  {!inSession&&<>
  <section className="host-card"><h2>研发主机 / Host</h2><div className="host-identity"><strong>{info.name}</strong><code data-testid="host-id">{info.hostId}</code><span>{info.principal.id} · {info.principal.role}</span></div>
   <div className="host-list">{hosts.map(h=><button key={h.url} onClick={()=>openHost(h)}>{h.name} · {h.hostId?'已指定 Host ID':'首次认证待绑定'}</button>)}</div>
   <form onSubmit={e=>{e.preventDefault();addHost()}} className="add"><input aria-label="Host URL" value={url} onChange={e=>setURL(e.target.value)} placeholder="https://overlay-IP:port"/><input aria-label="Expected Host ID" value={pin} onChange={e=>setPin(e.target.value)} placeholder="预期 Host ID（可选）"/><button type="submit">添加主机</button></form>
   <p className="muted">不同主机独立登录，使用可信 TLS；不会传递凭据或扫描网络。</p>
  </section>
  <section className="host-card"><h2>Agent / 原生 Session</h2>
   <div className="native-actions">{engines.map(e=><button key={e.engine+':'+e.profileScopeId} className={engine?.profileScopeId===e.profileScopeId?'active-engine':''} data-testid="engine-scope" disabled={busy||e.status!=='configured'} onClick={()=>void list(e)}>{e.engine} · {engineNames[e.engine]||e.engine} · {e.catalogOnly?e.label||'已有会话':'纳管'} · {e.status==='configured'?(e.count===undefined?'已启用':e.count+' 个可见'):'未启用/不可用'}</button>)}</div>
   {engine&&<><div className="native-filter"><label>筛选名称、原生ID和项目<input value={filter} onChange={e=>setFilter(e.target.value)}/></label><button disabled={busy} onClick={()=>void list(engine)}>刷新</button></div>
   <p className="muted">{entries.length} 个已加载{total!==undefined?' / '+total+' 个可见':''}{cursor?' · 搜索当前已加载页，可继续加载':''} · 按项目和最近更新时间排序</p>
   {engine.catalogOnly&&<p className="muted">已有会话 · 原生只读旁观。仅在你选中的会话读取对话，定期刷新原生记录；外部 TUI 独占状态无法确认，未纳管会话不能调试。调试需要由 JJRemote 专用受控执行端纳管同一原生 ID。</p>}
   <div className="host-sessions">{groupEntries(entries,filter).map(g=><section className="native-project" key={g.cwd} data-testid="native-project-group"><button className="project-toggle" aria-expanded={!collapsed.has(g.cwd)} onClick={()=>setCollapsed(old=>{const next=new Set(old);if(next.has(g.cwd))next.delete(g.cwd);else next.add(g.cwd);return next})}>{collapsed.has(g.cwd)?'▸':'▾'} {project(g.cwd)} <small>{g.rows.length} 个</small></button>{!collapsed.has(g.cwd)&&g.rows.map(e=><article key={e.nativeThreadId} data-testid="native-entry" data-native-id={e.nativeThreadId}><strong>{e.title||e.nativeThreadId.slice(0,12)}</strong><small>{statusLabel(e.status)} · {e.handoffReady?'受控交接已登记':e.handoffRequired?'交接证明未就绪':e.catalogOnly?'外部会话 · 只读/未启用受控交接':e.managed?'已纳管':'原生历史/待接入'} · {e.updatedAt?new Date(updated(e.updatedAt)).toLocaleString():'更新时间未知'}</small><div><button disabled={busy||!e.debugAvailable} onClick={()=>void connect(e,'debug')}>调试连接</button><button disabled={busy||!e.observerAvailable} onClick={()=>void (e.catalogOnly?openExternal(e):connect(e,'observer'))}>旁观连接</button>{e.catalogOnly&&e.handoffReady&&e.handoffManagedScope&&<button onClick={()=>{const managed=engines.find(v=>v.engine===e.engine&&v.profileScopeId===e.handoffManagedScope);if(managed)void list(managed)}}>查看已交接的纳管会话</button>}</div><details><summary>详情</summary><small>原生ID</small><code>{e.nativeThreadId}</code><small>完整项目目录</small><code>{e.cwd||'未记录'}</code>{e.source&&<small>来源：{e.source}</small>}<button onClick={()=>void copyID(e.nativeThreadId).catch(()=>setError('复制失败，请手动选择原生ID'))}>复制原生ID</button></details></article>)}</section>)}</div>{!groupEntries(entries,filter).length&&<p className="muted">没有匹配的已加载会话。</p>}{cursor&&<button disabled={busy} onClick={()=>void list(engine,true)}>下一页</button>}</>}
  </section></>}
  {opening&&<div className="host-opening" role="status" aria-live="polite">正在连接会话…</div>}
  {error&&<div className="error host-visible-error" role="alert">{error}<button onClick={()=>setError('')} aria-label="关闭提示">×</button></div>}
  {inSession&&<header className="host-session-heading"><h2 ref={viewHeading} tabIndex={-1}>{external?.entry.title||"原生会话"}</h2><p className="muted">{external?engineNames[external.entry.engine]||external.entry.engine:connection?engineNames[connection.scope.engine]||connection.scope.engine:""} · {external?"旁观 · 只读":connection?.mode==="debug"?"调试连接":"旁观 · 只读"}</p></header>}
  {external&&<ExternalObserverPanel api={api} entry={external.entry} connection={external.connection} close={exitView}/> }
  {connection&&binding&&<section className="host-card"><div className="native-meta"><strong data-testid="host-session-mode">{connection.mode}</strong><code>{binding.nativeThreadId}</code><span>{transport}</span><button onClick={exitView}>退出连接</button></div>
   <div className="transcript">{binding.requests.map(r=><section className="native-turn" key={r.id} data-testid="host-native-turn"><div className="bubble user"><p>{r.input}</p></div><div className="bubble assistant"><small>{r.status} · {r.nativeTurnId}</small><p data-testid="host-native-output">{r.output}</p></div></section>)}</div>
   <button data-testid="host-read-history" disabled={busy} onClick={read}>读取原生历史</button>{history.map(i=><div key={i.id} className="history-item" data-testid="host-history"><small>{i.type} · {i.turnId}</small><p>{i.text}</p></div>)}
   {connection.mode==='debug'&&<><button disabled={busy||Boolean(current&&current.status!=='uncertain')} onClick={()=>void command(()=>api.nativeResume(connection))}>恢复原生线程</button><button disabled={busy||current?.status!=='running'||!current.nativeTurnId} onClick={()=>current&&void command(()=>api.nativeInterrupt(connection,current.id))}>中断本轮</button><form className="native-composer" onSubmit={e=>{e.preventDefault();send()}}><textarea aria-label="Host native input" value={text} maxLength={8192} onChange={e=>setText(e.target.value)}/><button disabled={busy||!!current||!text.trim()||Boolean(pending&&!retry)} type="submit">发送调试消息</button></form></>}
   {pending&&<div className="error">未确认请求 {pending}，不会自动重发。<button onClick={()=>void command(async()=>{try{await api.nativeReceipt(connection,pending);clearPending()}catch(e){if(e instanceof APIError&&e.status===404)setRetry(true);else throw e}})}>核对请求</button></div>}
  </section>}
 </main>
}

function ExternalObserverPanel({api,entry,connection,close}:{api:WorkbenchAPI;entry:NativeEntry;connection:ExternalObserverConnection;close:()=>void}){
 const [items,setItems]=useState<NativeHistoryItem[]>([]);const [state,setState]=useState('正在读取所选原生会话');const [trimmed,setTrimmed]=useState(false);
 useEffect(()=>{const ctrl=new AbortController();let timer:number|undefined,cursor='';const all=new Map<string,NativeHistoryItem>();
 async function poll(){try{const p=await api.externalHistory(connection,cursor,ctrl.signal);if(ctrl.signal.aborted)return;for(const item of p.items)all.set(item.id,item);if(all.size>1000){for(const key of [...all.keys()].slice(0,all.size-1000))all.delete(key);setTrimmed(true)}setItems([...all.values()]);const next=p.nextCursor||cursor;setState(next!==cursor?'原生记录更新':'等待新的原生记录');cursor=next;timer=window.setTimeout(poll,1200)}catch(e){if(ctrl.signal.aborted)return;setState(e instanceof APIError&&(e.status===401||e.status===403)?'连接已失效，请重新选择旁观':'读取暂不可用，请稍后或重新连接');if(!(e instanceof APIError&&(e.status===401||e.status===403)))timer=window.setTimeout(poll,2000)}}
 void poll();return()=>{ctrl.abort();if(timer!==undefined)clearTimeout(timer)}
 },[api,connection.connectionId]);
 return <section className="host-card external-observer" data-testid="external-observer"><div className="native-meta"><strong>原生旁观 · 只读</strong><span>{entry.title}</span><button onClick={close}>退出旁观</button></div><div className="muted" data-testid="external-observer-state">{state} · {entry.engine==='opencode'?'SQLite 检查点刷新，可能滞后':'原生记录追加刷新'}。不发送消息、不接管进程。</div>
 {trimmed&&<p className="muted">保留最近 1000 条显示记录。</p>}
 <div className="transcript" aria-live="polite">{items.map(i=><div key={i.id} className={'bubble '+((i.type==='user'||i.type==='userMessage')?'user':'assistant')} data-testid="external-history-item"><small>{(i.type==='user'||i.type==='userMessage')?'用户':'助手'}</small><p>{i.text}</p></div>)}</div></section>
}
