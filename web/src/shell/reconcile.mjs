/** Versioned reducer: only coherent pages advance the authoritative watermark. */
export const PROJECTION_VERSION=1;
const safeSeq=n=>Number.isSafeInteger(n)&&n>=0;
const clone=v=>structuredClone(v);
const sorted=rows=>rows.sort((a,b)=>Number(a.closed)-Number(b.closed)||a.position-b.position||a.id.localeCompare(b.id));
export function acceptSnapshot(current,incoming,sid){
 if(!incoming||incoming.schemaVersion!==1||incoming.session?.id!==sid||!safeSeq(incoming.watermark)||incoming.watermark!==incoming.session.seq||!Array.isArray(incoming.panels)||!Array.isArray(incoming.agents))return current;
 if(current?.session.id===sid&&incoming.watermark<=current.watermark)return current;
 if(incoming.panels.some(p=>p.sessionId!==sid)||incoming.agents.some(a=>a.sessionId!==sid)||(incoming.devices||[]).some(d=>d.sessionId!==sid))return current;
 return clone(incoming);
}
export function applyPage(current,page,sid){
 if(!current||current.session.id!==sid||page?.schemaVersion!==1||page.sessionId!==sid||!safeSeq(page.afterSeq)||!safeSeq(page.latestSeq)||page.afterSeq>current.watermark||page.latestSeq<page.afterSeq||!Array.isArray(page.events))return null;
 if(page.events.some((e,i)=>e.sessionId!==sid||e.seq!==page.afterSeq+i+1||e.id!==sid+':'+e.seq)||page.afterSeq+page.events.length>page.latestSeq||page.hasMore!==(page.afterSeq+page.events.length<page.latestSeq))return null;
 if(page.latestSeq<current.watermark&&page.events.every(e=>e.seq<=current.watermark))return current;
 let next=clone(current);next.devices??=[];
 for(const e of page.events){
  if(e.seq<=next.watermark)continue;
  if(e.seq!==next.watermark+1)return null;
  const p=e.payload;if(!p||p.projectionVersion!==1)return null;
  const panel=next.panels.find(x=>x.id===e.instanceId);
  if(e.type==='panel.created'){
   if(panel||p.id!==e.instanceId||p.sessionId!==sid)return null;
   const {projectionVersion,...value}=p;next.panels.push(value);
  }else if(e.type==='agent.bound'){
   if(panel||p.panel?.id!==e.instanceId||p.panel.sessionId!==sid||p.binding?.sessionId!==sid||p.binding.panelId!==e.instanceId||p.binding.id!==p.bindingId||p.binding.nativeThreadId!==p.nativeThreadId||p.binding.engine!==p.engine||next.agents.some(a=>a.id===p.binding.id))return null;
   next.panels.push(p.panel);next.agents.push(p.binding);
  }else if(e.type==='panel.closed'||e.type==='panel.reopened'){
   if(!panel||typeof p.closed!=='boolean'||p.closed!==(e.type==='panel.closed')||!safeSeq(p.position))return null;
   panel.closed=p.closed;panel.position=p.position;
  }else if(e.type==='layout.changed'){
   if(![1,2].includes(p.columns)||!Array.isArray(p.order)||p.order.length!==next.panels.filter(x=>!x.closed).length||new Set(p.order).size!==p.order.length)return null;
   for(let i=0;i<p.order.length;i++){const item=next.panels.find(x=>x.id===p.order[i]&&!x.closed);if(!item)return null;item.position=i}
   next.session.columns=p.columns;
  }else if(e.type==='plugin.invoked'){
   if(!panel||typeof p.reply!=='string')return null;panel.lastReply=p.reply;
  }else if(e.type==='device.created'||e.type==='device.state'||e.type==='device.log'){
   if(!panel||!panel.pluginId.startsWith('device.'))return null;
   const d=next.devices.find(x=>x.panelId===e.instanceId);
   if(e.type==='device.created'){if(d||p.device?.panelId!==e.instanceId||p.device?.sessionId!==sid||p.device?.targetId!==panel.config.targetId)return null;next.devices.push(p.device)}
   else if(e.type==='device.state'){if(!d||p.device?.panelId!==d.panelId||p.device.sessionId!==sid||p.device.targetId!==d.targetId||p.device.kind!==d.kind||p.device.logSeq!==d.logSeq)return null;const logs=d.logs;Object.assign(d,p.device,{logs})}
   else {if(!d||p.log?.seq!==d.logSeq+1||!Number.isSafeInteger(p.log.seq))return null;d.logSeq=p.log.seq;d.logs.push(p.log);d.logs=d.logs.slice(-64)}
  }else if(e.type.startsWith('agent.')){
   const b=next.agents.find(x=>x.id===p.bindingId&&x.panelId===e.instanceId&&x.sessionId===sid);
   if(!b||!panel||typeof p.requestId!=='string')return null;
   const existing=b.requests.find(x=>x.id===p.requestId);
   if(e.type==='agent.request.accepted'){
    if(existing||p.request?.id!==p.requestId||p.request.bindingId!==b.id||p.request.status!=='starting')return null;
    b.requests.push(p.request);b.requests=b.requests.slice(-20);
   }else{
    if(!existing||typeof p.status!=='string'||!['starting','running','interrupting','uncertain','failed','interrupted','completed'].includes(p.status)||typeof p.nativeTurnId!=='string'||(existing.nativeTurnId&&existing.nativeTurnId!==p.nativeTurnId)||typeof p.detail!=='string')return null;
    const append=typeof p.appendOutput==='string',replace=typeof p.replaceOutput==='string';if(append===replace)return null;
    existing.output=append?existing.output+p.appendOutput:p.replaceOutput;
    existing.status=p.status;existing.nativeTurnId=p.nativeTurnId;existing.detail=p.detail;
   }
  }else if(e.type!=='session.created'&&e.type!=='session.redacted')return null;
  next.session.seq=e.seq;next.watermark=e.seq;
 }
 next.panels=sorted(next.panels);return next;
}
