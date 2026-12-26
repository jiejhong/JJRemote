import {ArtifactBrowser} from './ArtifactPanel';
import {useTranscriptFollow} from '../shell/useTranscriptFollow';
import {secureRequestID} from '../sdk/uuid';
import {useState,useEffect,useLayoutEffect,useRef} from 'react';
import {WorkbenchAPI,APIError} from '../sdk/api';
import type {HostInfo,EngineInfo,NativeEntry,NativePage,NativeConnection,ExternalObserverConnection,Snapshot,NativeHistoryItem} from '../sdk/types';
import {acceptSnapshot,applyPage} from '../shell/reconcile.mjs';
type SavedHost={url:string;name:string;hostId?:string};
const engineNames:Record<string,string>={codex:'Codex',opencode:'OpenCode',claude:'Claude Code'};
const project=(cwd:string)=>cwd.split(/[\\/]/).filter(Boolean).pop()||'未记录项目';
const updated=(v:number)=>v>0&&v<1e12?v*1000:v;
const statusLabel=(s:string)=>({external_unknown:'状态未知',external_archived:'已归档',idle:'空闲',running:'运行中',notLoaded:'未加载',unknown:'状态未知'}[s]||s);
const debugReadinessLabel=(e:NativeEntry)=>({observer_only:'仅旁观权限',local_handoff_required:'需要本机交接',handoff_registered:'已登记交接（请查看已纳管会话）',debug_seat_busy:'调试席占用',ready:'可申请调试',native_unavailable:'原生调试暂不可用'}[e.debugReadiness||'']||(!e.debugAvailable?'调试暂不可用':'可申请调试'));
function groupEntries(entries:NativeEntry[],filter:string){
 const result=new Map<string,NativeEntry[]>();
 const q=filter.trim().toLowerCase();
 for(const e of entries){if(q&&![e.title,e.nativeThreadId,project(e.cwd)].join(' ').toLowerCase().includes(q))continue;const group=result.get(e.cwd)||[];group.push(e);result.set(e.cwd,group)}
 return [...result].map(([cwd,rows])=>({cwd,rows:rows.sort((a,b)=>updated(b.updatedAt)-updated(a.updatedAt)||a.nativeThreadId.localeCompare(b.nativeThreadId))})).sort((a,b)=>updated(b.rows[0]?.updatedAt||0)-updated(a.rows[0]?.updatedAt||0)||a.cwd.localeCompare(b.cwd));
}
async function copyID(id:string){if(navigator.clipboard&&window.isSecureContext){await navigator.clipboard.writeText(id);return}const t=document.createElement('textarea');t.value=id;t.style.position='fixed';t.style.opacity='0';document.body.append(t);t.select();try{if(!document.execCommand('copy'))throw Error('copy')}finally{t.remove()}}
const live=new Set(['starting','running','interrupting','uncertain']);
const catalogInterval=15000,catalogRetryMax=60000;
const catalogKey=(e:EngineInfo)=>e.engine+':'+e.profileScopeId;
function savedHosts():SavedHost[]{try{const v=JSON.parse(localStorage.getItem('jjremote.hosts')||'[]');return Array.isArray(v)?v.filter(x=>typeof x.url==='string'&&typeof x.name==='string').slice(0,20):[]}catch{return []}}
export function HostBrowser({api,info}:{api:WorkbenchAPI;info:HostInfo}){
 const [hosts,setHosts]=useState<SavedHost[]>(savedHosts);const [url,setURL]=useState('');const [pin,setPin]=useState('');const [engines,setEngines]=useState<EngineInfo[]>([]);
 const [engine,setEngine]=useState<EngineInfo|null>(null);const [entries,setEntries]=useState<NativeEntry[]>([]);const [cursor,setCursor]=useState('');const [filter,setFilter]=useState('');const [error,setError]=useState('');const [busy,setBusy]=useState(false);
 const [collapsed,setCollapsed]=useState<Set<string>>(new Set());const [total,setTotal]=useState<number|undefined>();
 const [autoRefresh,setAutoRefresh]=useState(true);const [paged,setPaged]=useState(false);
 const [catalogRefreshing,setCatalogRefreshing]=useState(false);const [catalogError,setCatalogError]=useState('');const [catalogDenied,setCatalogDenied]=useState(false);const [lastCatalogUpdate,setLastCatalogUpdate]=useState<number>();
 const [pageVisible,setPageVisible]=useState(()=>document.visibilityState==='visible');
 const catalogScope=useRef(''),catalogRequest=useRef<AbortController|null>(null),catalogAttempt=useRef(0),catalogDelay=useRef(catalogInterval);
 const entriesRef=useRef<NativeEntry[]>([]),refreshAnchor=useRef<{id:string;top:number;scroll:number}|null>(null);
 const [connection,setConnection]=useState<NativeConnection|null>(null);const [snapshot,setSnapshot]=useState<Snapshot|null>(null);const snapRef=useRef<Snapshot|null>(null);
 const [text,setText]=useState('');const [history,setHistory]=useState<NativeHistoryItem[]>([]);const [historyCursor,setHistoryCursor]=useState('');const [pending,setPending]=useState('');const [retry,setRetry]=useState(false);
 const [external,setExternal]=useState<{entry:NativeEntry;connection:ExternalObserverConnection}|null>(null);const externalRef=useRef<ExternalObserverConnection|null>(null);
 const [transport,setTransport]=useState('');const connRef=useRef<NativeConnection|null>(null);
 const selectedEntry=useRef<NativeEntry|null>(null);
 const catalogScroll=useRef(0);const wasInSession=useRef(false);const viewHeading=useRef<HTMLHeadingElement|null>(null);
 const catalogFocus=useRef<{id:string;mode:'observer'|'debug'}|null>(null);const [opening,setOpening]=useState(false);const historyMarker=useRef<string|null>(null);
 const pendingKey=connection?'jjremote.native.pending.'+connection.hostId+'.'+connection.scope.engine+'.'+connection.scope.nativeSessionId:'';
 const clearPending=()=>{if(pendingKey)try{localStorage.removeItem(pendingKey)}catch{};setPending('');setRetry(false)};
 const show=(e:unknown)=>setError(e instanceof APIError?(e.code==='native_debug_lease'?'调试席已占用或租约过期':e.code==='native_permission_denied'?'无此会话权限':e.code==='native_thread_not_available'?'原生ID不可用或未授权':e.code):'主机连接异常');
 useEffect(()=>{
  void api.hostEngines().then(setEngines).catch(show);
  return()=>{const c=connRef.current;connRef.current=null;if(c)void api.releaseNative(c).catch(()=>{});const x=externalRef.current;externalRef.current=null;if(x)void api.releaseExternal(x).catch(()=>{})}
 },[api]);
 useEffect(()=>{const visibility=()=>setPageVisible(document.visibilityState==='visible');document.addEventListener('visibilitychange',visibility);return()=>{document.removeEventListener('visibilitychange',visibility);catalogRequest.current?.abort();catalogRequest.current=null}},[api]);
 useLayoutEffect(()=>{const prior=refreshAnchor.current;refreshAnchor.current=null;if(!prior)return;const row=[...document.querySelectorAll<HTMLElement>('[data-native-id]')].find(e=>e.dataset.nativeId===prior.id);if(row)window.scrollBy(0,row.getBoundingClientRect().top-prior.top);else window.scrollTo(0,prior.scroll)},[entries]);
 const addHost=()=>{try{const u=new URL(url);if(u.protocol!=='https:'||u.username||u.password||u.pathname!=='/'||u.search||u.hash)throw Error();const item={url:u.origin,name:u.hostname,hostId:pin.trim()||undefined};const next=[...hosts.filter(x=>x.url!==item.url),item].slice(-20);setHosts(next);localStorage.setItem('jjremote.hosts',JSON.stringify(next));setURL('');setPin('');setError('')}catch{setError('请输入明确的 HTTPS 主机地址及可选 Host ID（不带路径/凭据）')}};
 const openHost=(h:SavedHost)=>{try{const u=new URL(h.url);if(u.protocol!=='https:')throw Error();if(h.hostId)u.hash='hostId='+encodeURIComponent(h.hostId);window.open(u.href,'_blank','noopener,noreferrer')}catch{setError('主机地址无效')}};
 const replaceEntries=(next:NativeEntry[],preservePosition=false)=>{
  if(JSON.stringify(entriesRef.current)===JSON.stringify(next))return;
  refreshAnchor.current=null;
  if(preservePosition&&window.scrollY>8){const row=[...document.querySelectorAll<HTMLElement>('[data-native-id]')].find(el=>{const r=el.getBoundingClientRect();return r.bottom>64&&r.top<innerHeight});refreshAnchor.current={id:row?.dataset.nativeId||'',top:row?.getBoundingClientRect().top||0,scroll:window.scrollY}}
  entriesRef.current=next;setEntries(next);
 };
 const beginCatalog=()=>{catalogRequest.current?.abort();const c=new AbortController();catalogRequest.current=c;catalogAttempt.current=Date.now();setCatalogRefreshing(true);return c};
 const isCurrentCatalog=(c:AbortController,key:string)=>!c.signal.aborted&&catalogRequest.current===c&&catalogScope.current===key;
 const finishCatalog=(c:AbortController)=>{if(catalogRequest.current===c){catalogRequest.current=null;setCatalogRefreshing(false)}};
 const stopCatalogRead=()=>{const c=catalogRequest.current;if(c){c.abort();finishCatalog(c)}};
 const applyCatalog=(e:EngineInfo,p:NativePage,more:boolean,background:boolean)=>{
  // Old, late, or mismatched-scope replies must never populate the selected list.
  if(p.sessions.some(v=>v.engine!==e.engine||v.profileRef!==e.profileScopeId))throw new APIError(403,'native_permission_denied');
  const next=[...new Map((more?[...entriesRef.current,...p.sessions]:p.sessions).map(v=>[v.nativeThreadId,v])).values()];
  replaceEntries(next,background);setCursor(p.nextCursor||'');setTotal(p.total);setPaged(more);setCatalogDenied(false);setCatalogError('');setLastCatalogUpdate(Date.now());catalogDelay.current=catalogInterval;
  if(p.total!==undefined)setEngines(old=>old.map(v=>catalogKey(v)===catalogKey(e)?{...v,count:p.total}:v));
 };
 const catalogFailure=(x:unknown,background:boolean)=>{
  if(x instanceof APIError&&(x.status===401||x.status===403)){
   replaceEntries([]);setCursor('');setTotal(undefined);setPaged(false);setLastCatalogUpdate(undefined);setCatalogDenied(true);setAutoRefresh(false);setCatalogError('目录授权失效，已清空缓存；请重新登录或手动刷新。');setEngines(old=>old.map(v=>catalogKey(v)===catalogScope.current?{...v,count:undefined}:v));
  }else{setCatalogError(entriesRef.current.length?'目录更新失败，保留上次成功结果。':'目录更新失败，暂时无法读取结果。');catalogDelay.current=Math.min(catalogRetryMax,catalogDelay.current*2);if(!background)show(x)}
 };
 const list=async(e:EngineInfo,more=false)=>{
  const key=catalogKey(e),switching=catalogScope.current!==key;catalogScope.current=key;const c=beginCatalog();setBusy(true);setError('');setCatalogError('');
  if(switching){replaceEntries([]);setCursor('');setTotal(undefined);setFilter('');setCollapsed(new Set());setPaged(false);setLastCatalogUpdate(undefined);setCatalogDenied(false);catalogDelay.current=catalogInterval;setEngine(e)}
  try{const p=await api.nativeSessions(e.engine,e.profileScopeId,more?cursor:'',c.signal);if(!isCurrentCatalog(c,key))return;applyCatalog(e,p,more,false);if(!more){try{const current=await api.hostEngines(c.signal);if(isCurrentCatalog(c,key))setEngines(current)}catch(x){if(isCurrentCatalog(c,key)&&x instanceof APIError&&(x.status===401||x.status===403))catalogFailure(x,false)}}}catch(x){if(isCurrentCatalog(c,key))catalogFailure(x,false)}finally{if(isCurrentCatalog(c,key)){finishCatalog(c);setBusy(false)}}
 };
 useEffect(()=>{if(!engine&&!busy){const first=engines.find(e=>e.catalogOnly&&e.status==='configured');if(first)void list(first)}},[engines,engine,busy]);
 const disconnect=async()=>{const c=connRef.current;if(c){connRef.current=null;try{await api.releaseNative(c)}catch{};setConnection(null);setSnapshot(null);snapRef.current=null;setHistory([]);setPending('');setRetry(false)}};
 const disconnectExternal=async()=>{const c=externalRef.current;externalRef.current=null;setExternal(null);if(c)await api.releaseExternal(c).catch(()=>{})};
 const openExternal=async(entry:NativeEntry)=>{if(busy||!entry.catalogOnly||!entry.observerAvailable)return;stopCatalogRead();selectedEntry.current=entry;catalogScroll.current=window.scrollY;catalogFocus.current={id:entry.nativeThreadId,mode:'observer'};setOpening(true);setBusy(true);setError('');try{await disconnect();await disconnectExternal();const c=await api.connectExternal(entry);externalRef.current=c;setExternal({entry,connection:c})}catch(x){show(x)}finally{setBusy(false);setOpening(false)}};
 const connect=async(entry:NativeEntry,mode:'observer'|'debug')=>{if(busy)return;stopCatalogRead();selectedEntry.current=entry;catalogScroll.current=window.scrollY;catalogFocus.current={id:entry.nativeThreadId,mode};setOpening(true);setBusy(true);setError('');try{await disconnect();await disconnectExternal();const r=await api.connectNative(entry,mode);connRef.current=r.connection;setConnection(r.connection);snapRef.current=r.snapshot;setSnapshot(r.snapshot);setHistory([]);setHistoryCursor('');setText('');setPending('');setRetry(false)}catch(x){show(x)}finally{setBusy(false);setOpening(false)}};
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
 const chosenKey=engine?catalogKey(engine):'';
 const refreshStatus=catalogDenied?catalogError:catalogError?catalogError+(autoRefresh&&engine?.catalogOnly&&!paged?' 将稍后自动重试。':engine?.catalogOnly&&!autoRefresh?' 自动更新已暂停。':''):!engine?.catalogOnly?'执行端目录仅手动刷新':!autoRefresh?'自动更新已暂停':paged?'已加载更多页，自动更新暂停；刷新首页后恢复':!pageVisible?'页面隐藏时暂停':catalogRefreshing?'正在更新目录…':'自动更新 · 约15秒';
 const toggleAutoRefresh=()=>{if(autoRefresh)stopCatalogRead();setAutoRefresh(!autoRefresh)};
 // Auto refresh only the currently selected existing-session metadata scope.
 // Managed execution catalogs may invoke a runtime and remain manual-only.
 // Offset-based pagination is not a snapshot; pause on explicitly loaded pages
 // rather than merge a fresh first page with stale older pages.
 useEffect(()=>{
  if(!engine?.catalogOnly||!autoRefresh||!pageVisible||inSession||opening||busy||paged)return;
  const chosen=engine,key=chosenKey;let timer:number|undefined,active:AbortController|undefined,stopped=false;
  const alive=()=>!stopped&&catalogScope.current===key;
  const schedule=()=>{if(alive())timer=window.setTimeout(()=>void tick(),Math.max(250,catalogDelay.current-(Date.now()-catalogAttempt.current)))};
  async function tick(){
   if(!alive()||document.visibilityState!=='visible')return;if(catalogRequest.current){schedule();return}
   const c=beginCatalog();active=c;
   try{const p=await api.nativeSessions(chosen.engine,chosen.profileScopeId,'',c.signal);if(alive()&&document.visibilityState==='visible'&&isCurrentCatalog(c,key))applyCatalog(chosen,p,false,true)}catch(x){if(alive()&&document.visibilityState==='visible'&&isCurrentCatalog(c,key))catalogFailure(x,true)}finally{if(alive()&&isCurrentCatalog(c,key)){finishCatalog(c);schedule()}}
  }
  schedule();return()=>{stopped=true;if(timer!==undefined)clearTimeout(timer);if(active&&catalogRequest.current===active){active.abort();finishCatalog(active)}};
 },[api,chosenKey,engine?.catalogOnly,autoRefresh,pageVisible,inSession,opening,busy,paged]);
 const [artifactOpen,setArtifactOpen]=useState(false);const activeConnection=external?.connection.connectionId||connection?.connectionId||'';useEffect(()=>setArtifactOpen(false),[activeConnection]);
 const followManaged=useTranscriptFollow(connection?.connectionId||'',Boolean(history.length||binding?.requests.length));
 useLayoutEffect(()=>{if(inSession){wasInSession.current=true;window.scrollTo(0,0);viewHeading.current?.focus({preventScroll:true})}else if(wasInSession.current){wasInSession.current=false;window.scrollTo(0,catalogScroll.current);const prior=catalogFocus.current;if(prior){const row=[...document.querySelectorAll<HTMLElement>('[data-native-id]')].find(e=>e.dataset.nativeId===prior.id);const button=[...(row?.querySelectorAll('button')||[])].find(b=>(b.getAttribute('aria-label')||b.textContent)===(prior.mode==='debug'?'调试连接':'旁观连接'));button?.focus({preventScroll:true})}}},[inSession]);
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
  <aside className="host-card host-navigation"><div className="host-identity"><span className="host-glyph" aria-hidden="true">▣</span><div><strong>{info.name}</strong><span className="muted">当前已认证主机</span></div></div>
   <details className="host-settings"><summary>主机详情 / 切换 / 添加</summary><details className="technical-details"><summary>主机身份</summary><code data-testid="host-id">{info.hostId}</code><small>{info.principal.id} · {info.principal.role}</small></details>
   <h3>其他主机</h3><div className="host-list">{hosts.map(h=><button key={h.url} onClick={()=>openHost(h)}><strong>{h.name}</strong><small>{h.hostId?'已指定 Host ID':'首次登录待绑定'}</small></button>)}</div>
   {!hosts.length&&<p className="muted">还未添加其他主机。</p>}
   <details className="host-add"><summary>添加主机</summary><form onSubmit={e=>{e.preventDefault();addHost()}} className="add"><input aria-label="Host URL" value={url} onChange={e=>setURL(e.target.value)} placeholder="https://主机地址:端口"/><input aria-label="Expected Host ID" value={pin} onChange={e=>setPin(e.target.value)} placeholder="预期 Host ID（可选）"/><button type="submit">添加主机</button></form></details>
   <p className="muted">每台主机独立登录，不传递凭据。</p>
  </details></aside>
  <section className="host-card catalog-sessions"><h2>会话目录</h2><p className="catalog-subtitle muted">按 Agent 与项目浏览获授权的原生会话。</p>
   <div className="native-actions">{[...engines].sort((a,b)=>Number(b.status==='configured')-Number(a.status==='configured')).map(e=><button key={e.engine+':'+e.profileScopeId} className={(engine&&catalogKey(engine)===catalogKey(e)?'active-engine ':'')+(e.status==='configured'?'available-engine':'unavailable-engine')} aria-pressed={!!engine&&catalogKey(engine)===catalogKey(e)} data-testid="engine-scope" disabled={busy||e.status!=='configured'} onClick={()=>void list(e)}><strong>{engineNames[e.engine]||e.engine}{!e.catalogOnly?' · 执行端':''}</strong><small>{e.status==='configured'?(e.catalogOnly?(e.label||'已有会话')+' · ':'')+(e.count===undefined?'已启用':e.count+' 个可见'):'未启用'}</small></button>)}</div>
   {engine&&<><div className="native-filter"><label>筛选名称、原生ID和项目<input value={filter} onChange={e=>setFilter(e.target.value)}/></label><button disabled={busy} onClick={()=>void list(engine)}>{paged?'刷新首页':'刷新'}</button></div>
   <div className="catalog-refresh-bar"><div><span data-testid="catalog-refresh-state" role="status">{refreshStatus}</span>{lastCatalogUpdate!==undefined&&<small>上次成功：{new Date(lastCatalogUpdate).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false})}</small>}</div>{engine.catalogOnly&&<button type="button" disabled={busy} aria-pressed={autoRefresh} onClick={toggleAutoRefresh}>{autoRefresh?'暂停自动更新':'恢复自动更新'}</button>}</div>
   <p className="catalog-count muted">{entries.length} 个已加载{total!==undefined?' / '+total+' 个可见':''}{cursor?' · 搜索当前已加载页，可继续加载':''} · 按项目和最近更新时间排序</p>
   {engine.catalogOnly&&<p className="catalog-explainer muted">外部已有会话默认只读。只有原生 ID 已完成受控交接，才可在纳管视图调试。</p>}
   <div className="host-sessions">{groupEntries(entries,filter).map(g=><section className="native-project" key={g.cwd} data-testid="native-project-group"><button className="project-toggle" aria-expanded={!collapsed.has(g.cwd)} onClick={()=>setCollapsed(old=>{const next=new Set(old);if(next.has(g.cwd))next.delete(g.cwd);else next.add(g.cwd);return next})}>{collapsed.has(g.cwd)?'▸':'▾'} {project(g.cwd)} <small>{g.rows.length} 个</small></button>{!collapsed.has(g.cwd)&&g.rows.map(e=><article key={e.nativeThreadId} data-testid="native-entry" data-native-id={e.nativeThreadId}><small className="entry-meta">{e.catalogOnly&&e.engine==='codex'&&!e.observerAvailable?'本机历史暂不可用 · ':e.catalogOnly?'只读 · ':''}{statusLabel(e.status)}{e.handoffReady?' · 受控交接已登记':e.managed?' · 已纳管':''} · <span data-testid="native-debug-readiness">{debugReadinessLabel(e)}</span> · {e.updatedAt?new Date(updated(e.updatedAt)).toLocaleString('zh-CN',{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit',hour12:false}):'更新时间未知'}</small><div className="entry-actions"><button className={"secondary-action"+(!e.debugAvailable?" unavailable-action":"")} disabled={busy||!e.debugAvailable} onClick={()=>void connect(e,'debug')}>调试连接</button><button className="observer-primary" disabled={busy||!e.observerAvailable} onClick={()=>void (e.catalogOnly?openExternal(e):connect(e,'observer'))} aria-label="旁观连接">{e.catalogOnly&&e.engine==='codex'&&!e.observerAvailable?'历史不可用':'旁观'}</button>{e.catalogOnly&&e.handoffReady&&e.handoffManagedScope&&<button onClick={()=>{const managed=engines.find(v=>v.engine===e.engine&&v.profileScopeId===e.handoffManagedScope);if(managed)void list(managed)}}>查看已交接的纳管会话</button>}</div><button className="entry-title" disabled={busy||!e.observerAvailable} onClick={()=>void(e.catalogOnly?openExternal(e):connect(e,'observer'))}>{e.title||e.nativeThreadId.slice(0,8)}</button><details className="technical-details"><summary>详情</summary>{e.catalogOnly&&e.engine==='codex'&&!e.observerAvailable&&<p>目录仍存在，但本机缺少可验证的历史记录。不会显示为正常空会话。</p>}{e.catalogOnly&&<p>{e.handoffReady?"已登记受控交接":"仅只读；尚未启用可验证的受控交接。"}</p>}<small>原生ID</small><code>{e.nativeThreadId}</code><small>完整项目目录</small><code>{e.cwd||'未记录'}</code>{e.source&&<small>来源：{e.source}</small>}<button onClick={()=>void copyID(e.nativeThreadId).catch(()=>setError('复制失败，请手动选择原生ID'))}>复制原生ID</button></details></article>)}</section>)}</div>{!groupEntries(entries,filter).length&&<p className="muted">没有匹配的已加载会话。</p>}{cursor&&<button disabled={busy} onClick={()=>void list(engine,true)}>下一页</button>}</>}
  </section></>}
  {opening&&<div className="host-opening" role="status" aria-live="polite">正在连接会话…</div>}
  {error&&<div className="error host-visible-error" role="alert">{error}<button onClick={()=>setError('')} aria-label="关闭提示">×</button></div>}
  {inSession&&<aside className="session-side"><div className="section-kicker">主机 / 会话</div><div className="session-host-name"><span className="host-glyph" aria-hidden="true">▣</span><strong>{info.name}</strong></div><button className="back-to-catalog" onClick={exitView}>‹ 返回会话列表</button><div className="active-session-nav"><small>当前会话</small><strong>{external?.entry.title||selectedEntry.current?.title||"原生会话"}</strong><span>{external?engineNames[external.entry.engine]:connection?engineNames[connection.scope.engine]:""}</span></div><div className="host-list">{hosts.map(h=><button key={h.url} onClick={()=>openHost(h)}>{h.name} ↗</button>)}</div></aside>}
  {inSession&&<div className="session-center" data-session-tab={artifactOpen?"artifacts":"conversation"}><header className="host-session-heading"><div><button className="mobile-session-back" onClick={exitView}>‹ 会话列表</button><h2 ref={viewHeading} tabIndex={-1}>{external?.entry.title||selectedEntry.current?.title||"原生会话"}</h2><p className="muted">{external?engineNames[external.entry.engine]||external.entry.engine:connection?engineNames[connection.scope.engine]||connection.scope.engine:""} · {external?"旁观 · 只读":connection?.mode==="debug"?"调试 · 单写":"旁观 · 只读"}</p></div><div className="session-tabs" role="group" aria-label="会话视图"><button aria-pressed={!artifactOpen} onClick={()=>setArtifactOpen(false)}>对话</button><button aria-pressed={artifactOpen} onClick={()=>setArtifactOpen(true)}>文件 / 产物</button></div></header>
  {external&&<ExternalObserverPanel key={external.connection.connectionId} api={api} entry={external.entry} connection={external.connection} close={exitView}/> }
  {connection&&binding&&<section className="host-card selected-conversation"><div className="conversation-toolbar"><span className="mode-label">{connection.mode==='debug'?'调试 · 单写':'旁观 · 只读'}</span><strong className="sr-only" data-testid="host-session-mode">{connection.mode}</strong><span className="connection-status">{transport||'正在同步'}</span><button onClick={exitView}>退出连接</button></div>
   <div className="conversation-subtoolbar"><button data-testid="host-read-history" disabled={busy} onClick={read}>读取原生历史</button>{connection.mode==='debug'&&<><button disabled={busy||Boolean(current&&current.status!=='uncertain')} onClick={()=>void command(()=>api.nativeResume(connection))}>恢复原生线程</button><button disabled={busy||current?.status!=='running'||!current.nativeTurnId} onClick={()=>current&&void command(()=>api.nativeInterrupt(connection,current.id))}>中断本轮</button></>}</div>
   <div className="transcript conversation-transcript" aria-live="polite" ref={followManaged.ref} onScroll={followManaged.onScroll}>{history.length>0&&<section className="conversation-history"><h3>原生历史</h3>{history.map(i=><div key={i.id} className="history-item" data-testid="host-history"><small>{i.type==='userMessage'||i.type==='user'?'你':i.type==='agentMessage'||i.type==='assistant'?'助手':'原生记录'}</small><p>{i.text}</p></div>)}</section>}{binding.requests.map(r=><section className="native-turn" key={r.id} data-testid="host-native-turn"><div className="bubble user"><small>你</small><p>{r.input}</p></div><div className="bubble assistant"><small>{engineNames[connection.scope.engine]||"助手"} · {({starting:'启动中',running:'执行中',interrupting:'中断中',completed:'完成',failed:'失败',interrupted:'已中断',uncertain:'结果待确认'}[r.status]||r.status)}</small><p data-testid="host-native-output">{r.output}</p></div></section>)}{!history.length&&!binding.requests.length&&<p className="conversation-empty muted">尚未显示对话。可读取原生历史。</p>}</div>
   {pending&&<div className="error">未确认请求，不会自动重发。<button onClick={()=>void command(async()=>{try{await api.nativeReceipt(connection,pending);clearPending()}catch(e){if(e instanceof APIError&&e.status===404)setRetry(true);else throw e}})}>核对请求</button></div>}
   {connection.mode==='debug'?<form className="native-composer" onSubmit={e=>{e.preventDefault();send()}}><label>调试消息<textarea aria-label="Host native input" value={text} maxLength={8192} onChange={e=>setText(e.target.value)} placeholder="向当前原生会话发送消息"/></label><button className="primary" disabled={busy||!!current||!text.trim()||Boolean(pending&&!retry)} type="submit">发送调试消息</button></form>:<div className="read-only-footer">旁观连接 · 不允许发送消息</div>}
  </section>}
  {artifactOpen&&activeConnection&&<section className="host-card session-artifacts"><ArtifactBrowser key={activeConnection} api={api} scope={external?{externalConnectionId:activeConnection}:{connectionId:activeConnection}}/></section>}
  </div>}
  {inSession&&<aside className="session-context"><h3>会话信息</h3><div className="context-field"><span>权限</span><strong>{external?"旁观 · 只读":connection?.mode==="debug"?"调试 · 单写":"旁观 · 只读"}</strong></div><div className="context-field"><span>主机</span><strong>{info.name}</strong></div><div className="context-field"><span>项目</span><strong>{project(external?.entry.cwd||selectedEntry.current?.cwd||binding?.cwd||"")}</strong></div><details className="technical-details"><summary>技术详情</summary><small>原生会话 ID</small><code>{external?.entry.nativeThreadId||binding?.nativeThreadId}</code>{binding&&<><small>运行版本</small><code>{binding.cliVersion}</code></>}</details><div className="context-note"><h4>插件</h4><p className="muted">仅可浏览本机显式授权的该原生会话文件目录。设备等其他插件未关联。</p></div></aside>}
 </main>
}

function ExternalObserverPanel({api,entry,connection,close}:{api:WorkbenchAPI;entry:NativeEntry;connection:ExternalObserverConnection;close:()=>void}){
 const [items,setItems]=useState<NativeHistoryItem[]>([]);const [state,setState]=useState('正在读取所选原生会话');const [trimmed,setTrimmed]=useState(false);
 const [older,setOlder]=useState('');const [loadingOlder,setLoadingOlder]=useState(false);const [olderError,setOlderError]=useState('');const pressOlder=useRef<()=>void>(()=>{});
 const follow=useTranscriptFollow(connection.connectionId,items.length>0);
 useEffect(()=>{
  const ctrl=new AbortController();let timer:number|undefined,cursor='recent',olderCursor='',inFlight=false,pendingOlder=false;let all=new Map<string,NativeHistoryItem>();
  const schedule=(f:()=>void,delay:number)=>{if(timer!==undefined)clearTimeout(timer);if(!ctrl.signal.aborted)timer=window.setTimeout(f,delay)};
  const update=()=>setItems([...all.values()]);
  const after=(delay:number)=>{if(ctrl.signal.aborted)return;inFlight=false;if(pendingOlder){schedule(()=>void loadOlder(),280)}else schedule(()=>void poll(),delay)};
  async function poll(){if(inFlight||ctrl.signal.aborted)return;inFlight=true;let delay=1200;try{
   const first=cursor==='recent';const p=await api.externalHistory(connection,cursor,ctrl.signal);if(ctrl.signal.aborted)return;
   for(const item of p.items)all.set(item.id,item);if(first){olderCursor=p.olderCursor||'';setOlder(olderCursor)}
   if(all.size>1000){for(const key of [...all.keys()].slice(0,all.size-1000))all.delete(key);setTrimmed(true);olderCursor='';setOlder('')}
   update();const next=p.nextCursor||cursor;setState(next!==cursor?'自动更新':'等待新记录');cursor=next;
  }catch(e){if(ctrl.signal.aborted)return;const ended=e instanceof APIError&&(e.status===401||e.status===403);setState(ended?'连接已失效，请重新选择旁观':'读取暂不可用，请稍后或重新连接');if(ended){inFlight=false;pendingOlder=false;setLoadingOlder(false);return}delay=2000}finally{if(!ctrl.signal.aborted&&inFlight)after(delay)}}
  async function loadOlder(){if(inFlight||!olderCursor||ctrl.signal.aborted){pendingOlder=false;setLoadingOlder(false);return}pendingOlder=false;inFlight=true;try{
   const p=await api.externalHistory(connection,olderCursor,ctrl.signal);if(ctrl.signal.aborted)return;
   const preceding=p.items.filter(i=>!all.has(i.id));if(all.size+preceding.length>1000){setTrimmed(true);olderCursor='';setOlder('');return}
   if(preceding.length){follow.preserveBeforePrepend();all=new Map([...preceding.map(i=>[i.id,i] as const),...all.entries()]);update()}
   olderCursor=p.olderCursor||'';setOlder(olderCursor);setOlderError('');
  }catch(e){if(!ctrl.signal.aborted)setOlderError('暂时无法读取更早记录，请重试。')}finally{if(!ctrl.signal.aborted){setLoadingOlder(false);after(1200)}}}
  pressOlder.current=()=>{if(!olderCursor||pendingOlder||ctrl.signal.aborted)return;pendingOlder=true;setLoadingOlder(true);setOlderError('');if(!inFlight)schedule(()=>void loadOlder(),280)};
  void poll();return()=>{ctrl.abort();pressOlder.current=()=>{};if(timer!==undefined)clearTimeout(timer)}
 },[api,connection.connectionId]);
 return <section className="host-card external-observer selected-conversation" data-testid="external-observer"><div className="conversation-toolbar"><strong className="mode-label">旁观 · 只读</strong><button onClick={close}>退出旁观</button></div><div className="muted observation-status" data-testid="external-observer-state">{state} · {entry.engine==='opencode'?'SQLite 检查点可能滞后':entry.engine==='codex'?'原生历史记录刷新，分页检查点可能滞后':'记录追加时刷新'}</div>
 {trimmed&&<p className="muted">当前最多显示 1000 条记录。</p>}
 <div className="transcript conversation-transcript" aria-live="polite" ref={follow.ref} onScroll={follow.onScroll}>{older&&<div className="history-earlier"><button type="button" disabled={loadingOlder} onClick={()=>pressOlder.current()}>{loadingOlder?'正在加载…':'加载更早消息'}</button>{olderError&&<span role="status">{olderError}</span>}</div>}{!items.length&&<p className="conversation-empty muted">{older?"当前历史窗口暂无可显示的对话，可加载更早消息。":"正在读取原生记录，或该会话暂无可见历史。"}</p>}{items.map(i=><div key={i.id} className={'bubble '+((i.type==='user'||i.type==='userMessage')?'user':'assistant')} data-testid="external-history-item"><small>{(i.type==='user'||i.type==='userMessage')?'你':'助手'}</small><p>{i.text}</p></div>)}</div><div className="read-only-footer"><span>旁观连接 · 不发送消息、不接管进程</span>{!follow.atLatest&&<button className="jump-latest" onClick={follow.jumpToLatest}>回到最新</button>}</div></section>
}
