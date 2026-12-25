import {secureRequestID} from '../sdk/uuid';
import {useEffect,useRef,useState} from 'react';
import type {PanelProps} from './registry';
import {APIError} from '../sdk/api';
import type {NativeHistoryItem,NativeConnection} from '../sdk/types';

const liveStatuses=new Set(['starting','running','interrupting','uncertain']);
const labels:Record<string,string>={starting:'启动中',running:'原生执行中',interrupting:'中断请求中',completed:'完成',failed:'失败',interrupted:'已中断',uncertain:'结果待确认'};
export function AgentChatPanel({panel,binding,agentApi,busy,onInvoke}:PanelProps){
 const [text,setText]=useState('');
 const [connection,setConnection]=useState<NativeConnection|undefined>(()=>binding&&agentApi?.getBindingConnection(binding.id));
 const connRef=useRef(connection);const [leaseNotice,setLeaseNotice]=useState('');
 useEffect(()=>{
  if(!binding||!agentApi)return;
  let alive=true;
  const unsubscribe=agentApi.subscribeBindingConnection(binding.id,current=>{connRef.current=current;setConnection(current);if(current)setLeaseNotice('')});
  const timer=window.setInterval(()=>{const c=connRef.current;if(c)void agentApi.heartbeatNative(c).catch(()=>{
    if(alive&&!agentApi.getBindingConnection(binding.id))setLeaseNotice('连接已过期，请明确选择旁观或调试；不自动重发')
  })},5000);
  return()=>{alive=false;unsubscribe();clearInterval(timer);const c=connRef.current;connRef.current=undefined;if(c)void agentApi.releaseNative(c).catch(()=>{})};
 },[binding?.id,agentApi]);

 const pending=useRef<{requestId:string,text:string}|null>(null);
 const key=binding?'jjremote.pending.'+binding.sessionId+'.'+binding.id:'';
 const [pendingID,setPendingID]=useState('');
 const [pendingText,setPendingText]=useState('');
 const [pendingChecked,setPendingChecked]=useState(false);
 const clearPending=()=>{pending.current=null;setPendingID('');setPendingText('');setPendingChecked(false);if(key)try{localStorage.removeItem(key)}catch{}};
 useEffect(()=>{
  if(!key||!binding||!agentApi)return;
  let id='';try{id=localStorage.getItem(key)||''}catch{}
  if(!id)return;
  setPendingID(id);setPendingChecked(false);
  let live=true;
  void agentApi.requestStatus(binding.sessionId,binding.id,id).then(()=>{if(live)clearPending()}).catch(e=>{if(live&&e instanceof APIError&&e.status===404)setPendingChecked(true)});
  return()=>{live=false};
 },[key]);
 useEffect(()=>{if(pendingID&&binding?.requests.some(r=>r.id===pendingID))clearPending()},[binding?.requests,pendingID]);

 const [history,setHistory]=useState<NativeHistoryItem[]>([]);
 const [cursor,setCursor]=useState('');
 const [historyLoaded,setHistoryLoaded]=useState(false);
 const [historyError,setHistoryError]=useState('');
 if(!binding||!agentApi)return <div className="preview-box">原生绑定不存在或当前 Gateway 未启用 Agent，未创建替代会话。</div>;
 const engineLabel=binding.engine==="opencode"?"OpenCode":binding.engine==="claude"?"Claude Code":"Codex";
 const active=binding.requests.find(r=>liveStatuses.has(r.status));
 const send=()=>{
  if(connection?.mode!=="debug"||!text.trim()||busy||active||Boolean(pendingID&&!pendingChecked))return;
  const rid=pendingID||secureRequestID();
  const request={requestId:rid,text};
  pending.current=request;setPendingID(rid);setPendingText(text);setPendingChecked(false);
  try{localStorage.setItem(key,rid)}catch{}
  void onInvoke(async()=>{await agentApi.send(binding.sessionId,binding.id,request.requestId,request.text);clearPending();setText('')});
 };
 const acquire=(mode:"debug"|"observer")=>void onInvoke(async()=>{await agentApi.connectBinding(binding,mode);setLeaseNotice("")});
 const release=()=>void onInvoke(async()=>{const c=connRef.current;if(c)await agentApi.releaseNative(c)});
 const checkPending=()=>{if(!pendingID)return;void onInvoke(async()=>{try{await agentApi.requestStatus(binding.sessionId,binding.id,pendingID);clearPending()}catch(e){if(e instanceof APIError&&e.status===404){setPendingChecked(true);return}throw e}})};
 const read=async(older=false)=>{
  setHistoryError('');
  try{
   const page=await agentApi.history(binding.sessionId,binding.id,older?cursor:'');
   setHistory(old=>older?[...old,...page.items]:page.items);
   setCursor(page.nextCursor||'');setHistoryLoaded(true);
  }catch{setHistoryError('无法读取原生历史：请确认同一专用 Profile 和 native thread ID。')}
 };
 return <div className="native-chat" data-testid="native-chat">
  <div className="native-meta"><span className="mode-label">{engineLabel} 原生会话</span><details className="technical-details" data-testid="native-technical"><summary>技术详情</summary><small>版本与 Profile：{binding.cliVersion} · {binding.profileRef}</small><code data-testid="native-thread">{binding.nativeThreadId}</code></details></div>
  <div className="native-actions">
   <span className="sr-only" data-testid="native-mode">{connection?.mode||'未连接'}</span><span className="mode-label">{connection?.mode==='debug'?'调试 · 单写':connection?.mode==='observer'?'旁观 · 只读':'未连接'}</span>
   <button disabled={busy||connection?.mode==='debug'} onClick={()=>acquire('debug')}>申请调试</button>
   <button disabled={busy||connection?.mode==='observer'} onClick={()=>acquire('observer')}>仅旁观</button>
   <button disabled={busy||!connection} onClick={release}>释放连接</button>

   <button disabled={busy||connection?.mode!=="debug"||Boolean(active&&active.status!=='uncertain')} onClick={()=>void onInvoke(()=>agentApi.resume(binding.sessionId,binding.id))}>恢复原线程</button>
   <button disabled={busy} onClick={()=>void read()}>读取原生历史</button>
   <button disabled={busy||connection?.mode!=="debug"||active?.status!=='running'||!active.nativeTurnId} onClick={()=>active&&void onInvoke(()=>agentApi.interrupt(binding.sessionId,binding.id,active.id))}>中断本轮</button>
  </div>
  {leaseNotice&&<p className="error">{leaseNotice}</p>}
  <div className="transcript" aria-live="polite">
  {historyLoaded&&<div className="native-history"><h4>原生历史（最近在前）</h4>
    {history.length===0&&<p className="muted">尚无可读取的持久化历史。</p>}
    {history.map(item=><div data-testid="history-item" className="history-item" key={item.id}><small>{item.type==='userMessage'||item.type==='user'?'你':item.type==='agentMessage'||item.type==='assistant'?'助手':'原生记录'}</small><p>{item.text||'工具事件 · 内容不公开'}</p></div>)}
    {cursor&&<button onClick={()=>void read(true)}>读取前一页</button>}
  </div>}
   {binding.requests.length===0&&!pendingID&&<div className="muted">尚无本工作台发送的消息。消息通过原生 Agent，非模拟回复。</div>}
   {binding.requests.map(r=><section className="native-turn" key={r.id} data-testid="native-turn">
    <div className="bubble user"><small>你</small><p>{r.input}</p></div>
    <div className="bubble assistant"><small>{engineLabel} · <span data-testid="native-status">{labels[r.status]||r.status}</span></small>
      <p data-testid="native-output">{r.output||'…'}</p>{r.detail&&<span className="muted">{r.detail}</span>}
    </div>
   </section>)}
   {pendingID&&!binding.requests.some(r=>r.id===pendingID)&&<section data-testid="pending-turn" className="native-turn"><div className="bubble user"><small>待核对</small><p>{pendingText||'上次发送结果尚未确认'}</p></div></section>}
  </div>
  {pendingID&&<div className="error">发送状态尚待确认，不会自动重发。<button type="button" disabled={busy} onClick={checkPending}>核对上次请求</button>{pendingChecked&&<span>服务端尚无此 ID；若确认重试，请输入原文，保留同一请求 ID。</span>}</div>}
  {active?.status==='uncertain'&&<div className="error">本轮结果未确认，请先恢复原线程；系统不会重复发送。</div>}
  <form onSubmit={e=>{e.preventDefault();send()}} className="native-composer">
   <label>原生输入<textarea aria-label="原生输入" rows={3} maxLength={8192} value={text} onChange={e=>setText(e.target.value)} placeholder={`仅向当前专用 ${engineLabel} 线程发送`} /></label>
   <button type="submit" className="primary" disabled={busy||connection?.mode!=="debug"||!!active||!text.trim()||Boolean(pendingID&&!pendingChecked)}>{pendingID?"重试同一请求":"发送原生消息"}</button>
  </form>
  <details className="technical-details"><summary>连接与权限说明</summary><p className="muted">{binding.engine!=="codex"?"对话模式，拒绝工具权限":"只读 sandbox"} · 不自动批准权限请求 · 忙时不追加输入 · 浏览器以事件游标增量恢复。</p></details>
  {historyError&&<div role="alert" className="error">{historyError}</div>}

 </div>
}
