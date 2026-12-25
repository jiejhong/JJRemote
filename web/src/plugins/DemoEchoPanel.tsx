import {useState} from 'react';
import type {PanelInstance,PanelSDK} from '../sdk/types';
interface Props {panel:PanelInstance;sdk:PanelSDK;busy:boolean;onInvoke:(action:()=>Promise<unknown>)=>Promise<void>}
export function DemoEchoPanel({panel,sdk,busy,onInvoke}:Props) {
  const [text,setText]=useState('');
  return <div className="echo-panel">
    <div className="preview-box"><span className="preview-icon">↳</span><span>这是本地模拟插件，不连接真实 Agent 或设备。</span></div>
    <form onSubmit={e=>{e.preventDefault();if(text.trim())void onInvoke(async()=>{await sdk.invoke('demo.echo',{text});setText('')})}}>
      <label>测试内容<input aria-label="测试内容" value={text} maxLength={500} placeholder="输入一行文字" onChange={e=>setText(e.target.value)}/></label>
      <button type="submit" className="primary" disabled={busy||!text.trim()}>回显</button>
    </form>
    <div className="output"><span>最近回显 · 持久化</span><output aria-live="polite">{panel.lastReply||'暂无输出'}</output></div>
  </div>
}
