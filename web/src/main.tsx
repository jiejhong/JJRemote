import {useCallback,useEffect,useRef,useState} from 'react';
import {createRoot} from 'react-dom/client';
import {APIError,WorkbenchAPI} from './sdk/api';
import type {LabSession,Manifest,PanelInstance,Snapshot,DeviceTarget,HostInfo} from './sdk/types';
import {registration} from './plugins/registry';
import {HostBrowser} from './plugins/HostBrowser';
import {ThemeSwitch} from './shell/ThemeSwitch';
import {movePanel} from './shell/layout.mjs';
import {acceptSnapshot,applyPage} from './shell/reconcile.mjs';
import './styles.css';

const labelError=(e:unknown)=>e instanceof APIError
  ? ({unauthorized:'令牌无效，请重新登录。',invalid_input:'输入无效。',state_conflict:'状态已变化，已尝试刷新，请重试。',unsupported:'当前插件不支持此操作。',not_found:'会话或面板不存在。',native_thread_busy:'原生线程忙，请等待。',native_thread_not_available:'原生线程不存在、身份或工作区不匹配。',native_outcome_uncertain:'原生结果未确认；请恢复原线程，不要重复发送。',host_identity_changed:'主机身份与已绑定 Host ID 不一致，拒绝连接。',native_debug_lease:'原生调试席已占用或租约过期，请重新申请。',native_agent_unavailable:'专用 Agent runtime 不可用。',native_protocol_unsupported:'当前 Agent 版本未验证。'}[e.code]??'请求失败（'+e.status+'）')
  : '连接失败，确认本地 Gateway 正在运行。';

function App(){
  const [api,setAPI]=useState<WorkbenchAPI|null>(null);
  const [token,setToken]=useState('');
 const [hostInfo,setHostInfo]=useState<HostInfo|null>(null);const [hostView,setHostView]=useState(false);
  const [sessions,setSessions]=useState<LabSession[]>([]);
  const [plugins,setPlugins]=useState<Manifest[]>([]);
  const [selected,setSelected]=useState('');
  const [mobileRoute,setMobileRoute]=useState<'list'|'workspace'>('list');
  const [panelTab,setPanelTab]=useState<'chat'|'plugins'>('chat');
  const [snap,setSnap]=useState<Snapshot|null>(null);
  const snapRef=useRef<Snapshot|null>(null);
  const selectedRef=useRef('');
 const cacheRef=useRef(new Map<string,Snapshot>());
  const [newTitle,setNewTitle]=useState('');
  const [pluginID,setPluginID]=useState('');
  const [engines,setEngines]=useState<string[]>([]);
 const [deviceTargets,setDeviceTargets]=useState<DeviceTarget[]>([]);
  const [engine,setEngine]=useState('codex');
  const [nativeMode,setNativeMode]=useState<'create'|'attach'>('create');
  const [nativeID,setNativeID]=useState('');
  const [panelConfig,setPanelConfig]=useState<Record<string,string>>({});
  const [busy,setBusy]=useState(false);
  const busyRef=useRef(false);
  const [error,setError]=useState('');
  const [status,setStatus]=useState('等待登录');
  const [drag,setDrag]=useState('');
  const dragRef=useRef('');
  const apply=useCallback((id:string,value:Snapshot)=>{
    if(selectedRef.current!==id||value.session.id!==id)return;
    const next=acceptSnapshot(snapRef.current,value,id);if(next===snapRef.current||!next)return;
    snapRef.current=next;cacheRef.current.set(id,next);if(cacheRef.current.size>16){const oldest=cacheRef.current.keys().next().value;if(oldest&&oldest!==id)cacheRef.current.delete(oldest)};setSnap(next);
  },[]);
  const select=(id:string,open=true)=>{
    if(open)setMobileRoute('workspace');setPanelTab('chat');
    selectedRef.current=id;setSelected(id);snapRef.current=cacheRef.current.get(id)||null;setSnap(snapRef.current);
    if(id)try{localStorage.setItem('jjremote.selected',id)}catch{/* no storage */}
  };
  const disconnected=useCallback(()=>{
    selectedRef.current='';cacheRef.current.clear();snapRef.current=null;setSnap(null);setSelected('');
    setAPI(null);setHostInfo(null);setHostView(false);setMobileRoute('list');setSessions([]);setPlugins([]);setEngines([]);setDeviceTargets([]);setToken('');setStatus('等待登录');
  },[]);
  async function login(e:React.FormEvent){
    e.preventDefault();if(busyRef.current||!token.trim())return;
    busyRef.current=true;setBusy(true);setError('');
    const client=new WorkbenchAPI(token.trim());
    try{
      const host=await client.hostInfo();const pin=new URLSearchParams(location.hash.slice(1)).get("hostId");if(pin&&pin!==host.hostId)throw new APIError(409,"host_identity_changed");setHostInfo(host);
 if(host.principal.role!=="owner"){setAPI(client);setToken("");setHostView(true);setStatus("已连接");return}
 const [list,manifest,availableEngines,targets]=await Promise.all([client.sessions(),client.plugins(),client.engines(),client.deviceTargets()]);setDeviceTargets(targets);setEngines(availableEngines);setEngine(availableEngines[0]||"codex");
      setSessions(list);setPlugins(manifest);setPluginID(manifest.find(m=>registration(m))?.id??'');setPanelConfig({});setAPI(client);setToken('');setStatus('已连接');
      let previous='';try{previous=localStorage.getItem('jjremote.selected')||''}catch{/* no storage */}
      select(list.some(x=>x.id===previous)?previous:list[0]?.id??'',false);
    }catch(e){setError(labelError(e))}finally{busyRef.current=false;setBusy(false)}
  }
  useEffect(()=>{
    if(!api||!selected||hostView)return;
    const id=selected,ctrl=new AbortController();let timer:number|undefined,socket:WebSocket|undefined,connecting=false,ready=false,retryAt=0,delay=1000,lastMessage=0;
    const live=()=>!ctrl.signal.aborted&&selectedRef.current===id;
    const replace=async()=>{const fresh=await api.snapshot(id,ctrl.signal);if(live())apply(id,fresh)};
    const page=(value:import('./sdk/types').EventPage)=>{if(!live())return false;const next=applyPage(snapRef.current,value,id);if(!next)return false;if(next!==snapRef.current){snapRef.current=next;cacheRef.current.set(id,next);setSnap(next)}return true};
    const fail=()=>{ready=false;socket?.close();socket=undefined;retryAt=Date.now()+delay;delay=Math.min(15000,delay*2)};
    const connect=async()=>{
      if(!live()||connecting||socket||!snapRef.current||Date.now()<retryAt)return;
      connecting=true;
      try{
        const cursor=snapRef.current.watermark;const ws=await api.stream(id,cursor,ctrl.signal);
        if(!live()){ws.close();return}socket=ws;
        const timeout=window.setTimeout(()=>{if(socket===ws&&!ready){fail()}},5000);
        ws.onmessage=ev=>{
          if(!live()||socket!==ws)return;
          try{const frame=JSON.parse(ev.data);lastMessage=Date.now();
 if(frame.type==="heartbeat"&&ready&&frame.sessionId===id)return;
            if(frame.type==='ready'&&frame.sessionId===id&&frame.schemaVersion===1&&frame.afterSeq===cursor){ready=true;clearTimeout(timeout);delay=1000;setStatus('已同步');return}
            if(!ready||frame.type!=='events'||!page(frame.page)){fail();return}
            setStatus('已同步')
          }catch{fail()}
        };
        ws.onerror=()=>{clearTimeout(timeout);if(socket===ws)fail()};
        ws.onclose=()=>{clearTimeout(timeout);if(socket===ws)fail()};
      }catch(e){if(live()){if(e instanceof APIError&&e.status===401){setError(labelError(e));disconnected()}else fail()}}
      finally{connecting=false}
    };
    const poll=async()=>{
      try{
        if(!live())return;
        if(ready&&Date.now()-lastMessage>35000)fail();
        if(!snapRef.current){await replace()}
        else if(!ready){const p=await api.events(id,snapRef.current.watermark,ctrl.signal);if(!page(p))await replace()}
        if(live()){setStatus('已同步');void connect()}
      }catch(e){
        if(!live())return;
        if(e instanceof APIError&&e.status===401){setError(labelError(e));disconnected();return}
        if(e instanceof APIError&&e.status===409){try{await replace();setStatus('已同步')}catch{setStatus('重连中')}}
        else{setStatus('重连中');fail()}
      }
      if(live())timer=window.setTimeout(poll,900);
    };
    const offline=()=>{if(live()){fail();setStatus("重连中")}};window.addEventListener("offline",offline);
 void poll();return()=>{ctrl.abort();socket?.close();window.removeEventListener("offline",offline);if(timer!==undefined)clearTimeout(timer)};
  },[api,selected,apply,disconnected,hostView]);
  const mutate=async(action:()=>Promise<unknown>,id=selectedRef.current)=>{
    if(!api||!id||busyRef.current)return;
    busyRef.current=true;setBusy(true);setError('');
    try{await action();apply(id,await api.snapshot(id));setStatus('已同步')}
    catch(e){
      setError(labelError(e));
      if(e instanceof APIError&&e.status===401){disconnected()}
      else if(e instanceof APIError&&e.status===409)try{apply(id,await api.snapshot(id))}catch{/* re-poll */}
    }finally{busyRef.current=false;setBusy(false)}
  };
  async function createSession(e:React.FormEvent){
    e.preventDefault();if(!api||!newTitle.trim()||busyRef.current)return;
    busyRef.current=true;setBusy(true);setError('');
    try{const item=await api.create(newTitle);setSessions(old=>[...old,item]);setNewTitle('');select(item.id)}
    catch(e){setError(labelError(e))}finally{busyRef.current=false;setBusy(false)}
  }
  const active=(snap?.panels??[]).filter(p=>!p.closed);
  const closed=(snap?.panels??[]).filter(p=>p.closed);
  const chats=active.filter(p=>p.pluginId==='agent.chat');
  const tools=active.filter(p=>p.pluginId!=='agent.chat');
  const available=plugins.filter(m=>registration(m));
  const selectedPlugin=available.find(m=>m.id===pluginID);
  const selectedRegistration=registration(selectedPlugin);
  const saveLayout=(ids:string[],columns:1|2)=>{
    const current=snapRef.current;if(!api||!current)return;
    return mutate(()=>api.layout(current.session.id,current.session.seq,columns,ids),current.session.id);
  };
  function move(from:string,to:string){
    const current=snapRef.current;if(!current||from===to)return;
    void saveLayout(movePanel(current.panels.filter(p=>!p.closed).map(p=>p.id),from,to),current.session.columns)
  }
  function renderPanel(panel:PanelInstance,index:number){
    const manifest=plugins.find(m=>m.id===panel.pluginId&&m.version===panel.pluginVersion);
    const Component=registration(manifest)?.component;
    const nativeBinding=snap?.agents?.find(a=>a.panelId===panel.id);const deviceState=snap?.devices?.find(d=>d.panelId===panel.id);
    return <article className={'panel '+(drag===panel.id?'dragging':'')} data-testid="panel" key={panel.id}
      onDragOver={e=>{if(dragRef.current)e.preventDefault()}} onDrop={e=>{e.preventDefault();const from=dragRef.current;dragRef.current='';setDrag('');if(from)move(from,panel.id)}}>
      <header className="panel-header">
        <span className="drag-handle" draggable={!busy} title="拖动排序" aria-label="拖动排序" onDragStart={e=>{dragRef.current=panel.id;setDrag(panel.id);e.dataTransfer.setData('text/plain',panel.id);e.dataTransfer.effectAllowed='move'}} onDragEnd={()=>{dragRef.current='';setDrag('')}}>⠿</span>
        <div className="panel-title"><strong>{panel.config.label||manifest?.title||panel.pluginId}</strong></div>
        <span className={(manifest?.simulated!==false&&!nativeBinding)||deviceTargets.some(t=>t.id===deviceState?.targetId&&t.fixture)?"mock-pill":"native-pill"}>{(manifest?.simulated!==false&&!nativeBinding)||deviceTargets.some(t=>t.id===deviceState?.targetId&&t.fixture)?"模拟":registration(manifest)?.artifact?"只读":"原生"}</span>
        <button className="icon" aria-label="向前移动" title="向前移动" disabled={busy||index===0} onClick={()=>{const prev=active[index-1];if(prev)move(panel.id,prev.id)}}>←</button>
        <button className="icon" aria-label="向后移动" title="向后移动" disabled={busy||index===active.length-1} onClick={()=>{const next=active[index+1];if(next)move(panel.id,next.id)}}>→</button>
        <button className="icon" aria-label="关闭面板" title="关闭面板" disabled={busy} onClick={()=>void mutate(()=>api!.closed(panel.sessionId,panel.id,true))}>×</button>
      </header>
      {manifest&&Component
        ? <Component panel={panel} binding={nativeBinding} agentApi={api!} deviceApi={api!} artifactApi={api!} deviceState={deviceState} sdk={api!.panel({sessionId:panel.sessionId,instanceId:panel.id,permissions:manifest.capabilities})} busy={busy} onInvoke={mutate}/>
        : <div className="preview-box">此插件版本暂不支持，未启动 Provider。</div>}
    </article>
  }
  return <div className="app">
    {location.protocol==="http:"&&!["localhost","127.0.0.1","[::1]"].includes(location.hostname)&&<p data-testid="dev-http-warning" role="note" className="error">仅 Tailscale 调试 HTTP：浏览器未启用 TLS，不用于生产或非受信设备。</p>}
    <header className="topbar">
      <div className="brand"><span className="brandmark" aria-hidden="true">JJ</span><div><h1>JJRemote</h1><p>研发工作台</p></div></div>
      <div className="topright"><span className={'connection '+(!api||hostView?'neutral':status==='重连中'?'offline':'')}><i/>{api&&hostView?"主机已认证":status}</span>{api&&hostInfo?.principal.role==="owner"&&<button onClick={()=>setHostView(v=>!v)}>{hostView?"研发工作台":"会话目录"}</button>}{api&&<button className="quiet-button" onClick={disconnected}>退出</button>}<ThemeSwitch/></div>
    </header>
    {!api?<main className="login"><section className="login-card">
      <div className="eyebrow">JJREMOTE · 本地主机</div><h2>进入研发工作台</h2><p>使用本地 Gateway 创建的 owner-token 登录。应用默认监听 loopback。仅启用的本地插件及专用原生 Agent 可用。</p>
      <form onSubmit={login}><label>Owner token<input type="password" autoComplete="off" value={token} onChange={e=>setToken(e.target.value)} required placeholder="粘贴本机令牌"/></label><button className="primary" disabled={busy||!token.trim()} type="submit">连接工作台</button></form>
      {error&&<div role="alert" className="error">{error}</div>}
      <small>令牌仅保留在当前页面内存中，刷新后需要再次登录。</small>
    </section></main>:hostView&&hostInfo?<HostBrowser api={api!} info={hostInfo}/>:<div className="body" data-mobile-route={mobileRoute}>
      <aside className="sidebar">
        <div className="sidebar-host"><span className="host-glyph" aria-hidden="true">▣</span><div><small>当前主机</small><strong>{hostInfo?.name||"本地主机"}</strong></div></div><h2>研发会话</h2><form onSubmit={createSession} className="create"><input aria-label="新 Session 名称" placeholder="新 Session 名称" maxLength={120} value={newTitle} onChange={e=>setNewTitle(e.target.value)}/><button className="primary" type="submit" disabled={busy||!newTitle.trim()}>＋</button></form>
        <nav aria-label="Session 列表">{sessions.map(s=><button className={'session-link '+(selected===s.id?'selected':'')} key={s.id} disabled={busy} onClick={()=>select(s.id)}><span className="session-dot"/><span>{s.title}</span></button>)}</nav>
        {!sessions.length&&<p className="muted">创建第一个研发 Session。</p>}
        <div className="rail-bottom"><details><summary>已注册插件（{plugins.length}）</summary>{plugins.map(p=><div className="plugin-entry" key={p.id}><span>{p.title}</span><small>{p.id} · v{p.version}</small><span className={p.simulated?"mock-pill":"native-pill"}>{p.simulated?"模拟":registration(p)?.artifact?"只读":"原生"}</span></div>)}</details><p>不同主机独立授权。未配置的 Agent 和设备不会被模拟为已连接。</p></div>
      </aside>
      <main className="workbench">
        <button className="mobile-back" onClick={()=>setMobileRoute('list')}>‹ 返回会话列表</button>
        {error&&<div className="error" role="alert">{error}<button onClick={()=>setError('')} aria-label="清除错误">×</button></div>}
        {snap?<><section className="work-head"><div><div className="eyebrow">SESSION / {snap.session.id.slice(0,8)}</div><h2>{snap.session.title}</h2><p>{active.length} 个打开面板 · 事件序号 <span data-testid="event-seq">{snap.session.seq}</span></p></div>
          <div className="toolbar"><button className={snap.session.columns===1?'selected':''} disabled={busy} onClick={()=>void saveLayout(active.map(p=>p.id),1)}>单列</button><button className={snap.session.columns===2?'selected':''} disabled={busy} onClick={()=>void saveLayout(active.map(p=>p.id),2)}>分屏</button></div></section>
          <form className="add" onSubmit={e=>{e.preventDefault();if(!selectedPlugin||!selectedRegistration)return;void mutate(async()=>{const config=Object.fromEntries(selectedRegistration.fields.flatMap(f=>panelConfig[f.key]?.trim()?[[f.key,panelConfig[f.key]!.trim()]]:[]));if(selectedRegistration.native){await api.bindAgent(snap.session.id,nativeMode,nativeMode==='attach'?nativeID.trim():'',String(config.label||''),engine);setNativeID('')}else await api.addPanel(snap.session.id,selectedPlugin.id,selectedRegistration.device?{...config,targetId:panelConfig.targetId}:config);setPanelConfig({})})}}>
            {available.length>1&&<select aria-label="选择插件" value={pluginID} disabled={busy} onChange={e=>{setPluginID(e.target.value);setPanelConfig({});setNativeMode("create");setNativeID("")}}>{available.map(m=><option key={m.id} value={m.id}>{m.title}</option>)}</select>}
            {selectedRegistration?.fields.map(f=><input key={f.key} aria-label={f.label} maxLength={f.maxLength} value={panelConfig[f.key]||''} onChange={e=>setPanelConfig(old=>({...old,[f.key]:e.target.value}))} placeholder={f.placeholder}/>)}
            {selectedRegistration?.device&&<select aria-label="Device target" value={panelConfig.targetId||""} onChange={e=>setPanelConfig(old=>({...old,targetId:e.target.value}))}><option value="">选择本机授权目标</option>{deviceTargets.filter(t=>"device."+t.kind===selectedPlugin?.id).map(t=><option key={t.id} value={t.id}>{t.label} · {t.fixture?"模拟":t.transport}{t.identity?" · "+t.identity:""}</option>)}</select>}
 {selectedRegistration?.native&&<>{engines.length>0&&<select aria-label="Engine" value={engine} onChange={e=>{setEngine(e.target.value);setNativeID("")}}>{engines.map(x=><option key={x} value={x}>{x==="codex"?"Codex":x==="claude"?"Claude Code":"OpenCode"}</option>)}</select>}<select aria-label="原生绑定方式" value={nativeMode} onChange={e=>setNativeMode(e.target.value==="attach"?"attach":"create")}><option value="create">创建新原生线程</option><option value="attach">绑定已有专用线程</option></select>{nativeMode==="attach"&&<input aria-label="原生线程 ID" placeholder="精确 native ID" value={nativeID} onChange={e=>setNativeID(e.target.value)}/>}</>}
            <button className="primary" type="submit" disabled={busy||!selectedPlugin||(selectedRegistration?.device&&!panelConfig.targetId)||(selectedRegistration?.native&&nativeMode==="attach"&&!nativeID.trim())}>{selectedRegistration?.native?"＋ 绑定 "+(engine==="codex"?"Codex":engine==="claude"?"Claude Code":"OpenCode")+" 原生面板":selectedRegistration?.device?"新增设备面板":selectedRegistration?.artifact?"＋ 新增文件面板":"＋ 新增模拟面板"}</button>
          </form>
          {active.length?<><div className="workspace-tabs" role="group" aria-label="工作区视图">{chats.length>0&&<button aria-pressed={panelTab==='chat'} onClick={()=>setPanelTab('chat')}>对话 <small>{chats.length}</small></button>}<button aria-pressed={panelTab==='plugins'||!chats.length} onClick={()=>setPanelTab('plugins')}>插件 <small>{tools.length}</small></button></div><div className={'grid cols-'+snap.session.columns+(chats.length?' split-workspace':'')} data-testid="panel-grid" data-panel-tab={chats.length?panelTab:'plugins'}>{chats.length?<><section className="chat-column" aria-label="原生对话">{chats.map(p=>renderPanel(p,active.indexOf(p)))}</section><aside className="plugin-column" aria-label="插件工作区"><div className="rail-title"><h3>插件</h3><small>{tools.length} 个活动面板</small></div>{tools.length?tools.map(p=>renderPanel(p,active.indexOf(p))):<div className="rail-empty"><strong>尚未添加插件</strong><p>在上方选择可用的设备或模拟面板。</p></div>}</aside></>:active.map(renderPanel)}</div></>:<div className="empty"><span>＋</span><h3>创建你的第一个面板</h3><p>试用模拟回显，多实例和布局将持久保存。</p></div>}
          {closed.length>0&&<section className="closed"><h3>已关闭面板</h3>{closed.map(p=><button className="restore" key={p.id} disabled={busy} onClick={()=>void mutate(()=>api.closed(p.sessionId,p.id,false))}>↻ 重开 {p.config.label||p.pluginId}</button>)}</section>}
          <footer>本地工作台 · 操作自动保存 · 拖动 ⠿ 或使用方向按钮排序 · 手机宽度自动单列</footer>
        </>:<div className="empty"><span>▦</span><h3>{selected?'正在读取 Session…':'未选择 Session'}</h3><p>从左侧创建 Session，添加独立面板。</p></div>}
      </main>
    </div>}
  </div>
}
createRoot(document.getElementById('root')!).render(<App/>);
