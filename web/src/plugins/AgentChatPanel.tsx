import {useRef,useState} from 'react';
import type {PanelProps} from './registry';
import type {NativeHistoryItem} from '../sdk/types';

const liveStatuses=new Set(['starting','running','interrupting','uncertain']);
const labels:Record<string,string>={starting:'启动中',running:'原生执行中',interrupting:'中断请求中',completed:'完成',failed:'失败',interrupted:'已中断',uncertain:'结果待确认'};
export function AgentChatPanel({panel,binding,agentApi,busy,onInvoke}:PanelProps){
 const [text,setText]=useState('');
 const pending=useRef<{requestId:string,text:string}|null>(null);
 const [history,setHistory]=useState<NativeHistoryItem[]>([]);
 const [cursor,setCursor]=useState('');
 const [historyLoaded,setHistoryLoaded]=useState(false);
 const [historyError,setHistoryError]=useState('');
 if(!binding||!agentApi)return <div className="preview-box">原生绑定不存在或当前 Gateway 未启用 Agent，未创建替代会话。</div>;
 const engineLabel=binding.engine==="opencode"?"OpenCode":binding.engine==="claude"?"Claude Code":"Codex";
 const active=binding.requests.find(r=>liveStatuses.has(r.status));
 const send=()=>{
  if(!text.trim()||busy||active)return;
  const request=pending.current?.text===text?pending.current:{requestId:crypto.randomUUID(),text};
  pending.current=request;
  void onInvoke(async()=>{await agentApi.send(binding.sessionId,binding.id,request.requestId,request.text);pending.current=null;setText('')});
 };
 const read=async(older=false)=>{
  setHistoryError('');
  try{
   const page=await agentApi.history(binding.sessionId,binding.id,older?cursor:'');
   setHistory(old=>older?[...old,...page.items]:page.items);
   setCursor(page.nextCursor||'');setHistoryLoaded(true);
  }catch{setHistoryError('无法读取原生历史：请确认同一专用 Profile 和 native thread ID。')}
 };
 return <div className="native-chat" data-testid="native-chat">
  <div className="native-meta"><span className="native-pill">原生 {engineLabel}</span><span>{binding.cliVersion} · {binding.profileRef}</span><code data-testid="native-thread">{binding.nativeThreadId}</code></div>
  <div className="native-actions">
   <button disabled={busy||Boolean(active&&active.status!=='uncertain')} onClick={()=>void onInvoke(()=>agentApi.resume(binding.sessionId,binding.id))}>恢复原线程</button>
   <button disabled={busy} onClick={()=>void read()}>读取原生历史</button>
   <button disabled={busy||active?.status!=='running'||!active.nativeTurnId} onClick={()=>active&&void onInvoke(()=>agentApi.interrupt(binding.sessionId,binding.id,active.id))}>中断本轮</button>
  </div>
  <div className="transcript" aria-live="polite">
   {binding.requests.length===0&&<div className="muted">尚无本工作台发送的消息。消息通过原生 Agent，非模拟回复。</div>}
   {binding.requests.map(r=><section className="native-turn" key={r.id} data-testid="native-turn">
    <div className="bubble user"><small>你</small><p>{r.input}</p></div>
    <div className="bubble assistant"><small>{engineLabel} · <span data-testid="native-status">{labels[r.status]||r.status}</span>{r.nativeTurnId&&<code>{r.nativeTurnId}</code>}</small>
      <p data-testid="native-output">{r.output||'…'}</p>{r.detail&&<span className="muted">{r.detail}</span>}
    </div>
   </section>)}
  </div>
  {active?.status==='uncertain'&&<div className="error">本轮结果未确认，请先恢复原线程；系统不会重复发送。</div>}
  <form onSubmit={e=>{e.preventDefault();send()}} className="native-composer">
   <label>原生输入<textarea aria-label="原生输入" rows={3} maxLength={8192} value={text} onChange={e=>setText(e.target.value)} placeholder={`仅向当前专用 ${engineLabel} 线程发送`} /></label>
   <button type="submit" className="primary" disabled={busy||!!active||!text.trim()}>发送原生消息</button>
  </form>
  <p className="muted">{binding.engine!=="codex"?"对话模式，拒绝工具权限":"只读 sandbox"} · 不自动批准权限请求 · 忙时不追加输入 · 浏览器以事件游标增量恢复。</p>
  {historyError&&<div role="alert" className="error">{historyError}</div>}
  {historyLoaded&&<div className="native-history"><h4>原生历史（最近在前）</h4>
    {history.length===0&&<p className="muted">尚无可读取的持久化历史。</p>}
    {history.map(item=><div data-testid="history-item" className="history-item" key={item.id}><small>{item.type} · turn {item.turnId}</small><p>{item.text||'工具事件 · 内容不公开'}</p></div>)}
    {cursor&&<button onClick={()=>void read(true)}>读取前一页</button>}
  </div>}
 </div>
}
