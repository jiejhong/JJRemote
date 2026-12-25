import {useEffect,useRef,useState} from 'react';
import type {ArtifactItem,ArtifactPanelSDK,ArtifactScope} from '../sdk/types';
import type {PanelProps} from './registry';
import {APIError} from '../sdk/api';

const chunk=16*1024*1024;
const fullLimit=64*1024*1024;
function prettySize(n:number){
 if(!Number.isSafeInteger(n)||n<0)return '未知大小';
 if(n<1024)return n+' B';
 if(n<1048576)return (n/1024).toFixed(1)+' KiB';
 return (n/1048576).toFixed(1)+' MiB';
}
const messages:Record<string,string>={artifact_not_found:'没有访问权限或文件已移除。',artifact_changed:'文件或授权根已变化，请刷新列表。',artifact_unavailable:'文件服务暂不可用。',artifact_busy:'文件服务繁忙，请稍后重试。',artifact_range_required:'较大文件必须分段读取。',native_debug_lease:'连接已过期，请重新选择旁观或调试。',native_permission_denied:'没有访问该会话产物的权限。',unauthorized:'请重新登录。'};
function errorText(e:unknown){return e instanceof APIError?messages[e.code]||e.code:'文件读取失败。'}
function canBlob(item:ArtifactItem){return Number.isSafeInteger(item.size)&&item.size>=0&&item.size<=fullLimit}
const raster=new Set(['image/png','image/jpeg','image/gif','image/webp']);
const video=new Set(['video/mp4','video/webm']);
function mimeForPreview(item:ArtifactItem){const mime=item.mime||'';return (item.preview==='image'&&raster.has(mime))||(item.preview==='video'&&video.has(mime))?mime:''}

export function ArtifactPanel({panel,artifactApi}:PanelProps){
 if(!artifactApi)return <p className="muted">当前文件服务不可用。</p>;
 return <ArtifactBrowser key={panel.sessionId} api={artifactApi} scope={{sessionId:panel.sessionId}}/>;
}

export function ArtifactBrowser({api,scope}:{api:ArtifactPanelSDK;scope:ArtifactScope}){
 const scopeKey='sessionId' in scope?'s:'+scope.sessionId:'externalConnectionId' in scope?'e:'+scope.externalConnectionId:'c:'+scope.connectionId;
 const [trail,setTrail]=useState<ArtifactItem[]>([]);
 const [items,setItems]=useState<ArtifactItem[]>([]);
 const [next,setNext]=useState(0);const [truncated,setTruncated]=useState(false);
 const [selected,setSelected]=useState<ArtifactItem|null>(null);
 const [text,setText]=useState('');const [textTruncated,setTextTruncated]=useState(false);
 const [objectURL,setObjectURL]=useState('');const [mediaType,setMediaType]=useState('');
 const [mediaError,setMediaError]=useState('');
 const [listBusy,setListBusy]=useState(false);const [readBusy,setReadBusy]=useState(false);
 const [error,setError]=useState('');const [offset,setOffset]=useState('0');
 const listAbort=useRef<AbortController|null>(null);const readAbort=useRef<AbortController|null>(null);
 const dir=trail.at(-1)?.id||'';

 function clearSelection(){
  readAbort.current?.abort();readAbort.current=null;setReadBusy(false);setSelected(null);setText('');setTextTruncated(false);setObjectURL('');setMediaType('');setMediaError('');setOffset('0');
 }
 async function list(cursor=0){
  listAbort.current?.abort();const c=new AbortController();listAbort.current=c;setListBusy(true);setError('');
  try{
   const p=await api.artifactList(scope,dir,cursor,c.signal);
   if(c.signal.aborted)return;
   setItems(old=>cursor?[...old,...p.items.filter(x=>!old.some(y=>y.id===x.id))]:p.items);
   setNext(p.nextCursor||0);setTruncated(!!p.truncated);
  }catch(e){if(!c.signal.aborted)setError(errorText(e))}
  finally{if(!c.signal.aborted)setListBusy(false)}
 }
 useEffect(()=>{
  setItems([]);setNext(0);setTruncated(false);clearSelection();void list();
  return()=>{listAbort.current?.abort();readAbort.current?.abort()};
 },[api,scopeKey,dir]);
 useEffect(()=>()=>{if(objectURL)URL.revokeObjectURL(objectURL)},[objectURL]);

 function choose(item:ArtifactItem){
  if(item.kind==='dir'){setTrail(old=>[...old,item]);return}
  clearSelection();const c=new AbortController();readAbort.current=c;setReadBusy(true);setError('');
  void (async()=>{try{
   const meta=await api.artifactMetadata(scope,item.id,c.signal);
   if(c.signal.aborted)return;setSelected(meta);
   if(meta.preview==='text'){
    const preview=await api.artifactText(scope,meta.id,c.signal);
    if(!c.signal.aborted){setText(preview.text);setTextTruncated(preview.truncated)}
   }
  }catch(e){if(!c.signal.aborted)setError(errorText(e))}
  finally{if(!c.signal.aborted)setReadBusy(false)}})();
 }
 async function readFull(item:ArtifactItem,c:AbortController,mime:string){
  if(!canBlob(item))throw new Error('bounded file required');
  const parts:ArrayBuffer[]=[];
  if(item.size===0)parts.push(await api.artifactBytes(scope,item.id,undefined,undefined,c.signal));
  for(let pos=0;pos<item.size;pos+=chunk){
   if(c.signal.aborted)throw new DOMException('Aborted','AbortError');
   const end=Math.min(item.size-1,pos+chunk-1);
   const b=await api.artifactBytes(scope,item.id,pos,end,c.signal);
   if(b.byteLength!==end-pos+1)throw new Error('short file content');
   parts.push(b)
  }
  return new Blob(parts,{type:mime})
 }
 function save(blob:Blob,name:string){
  const url=URL.createObjectURL(blob),a=document.createElement('a');
  a.href=url;a.download=name;a.rel='noopener';document.body.append(a);a.click();a.remove();window.setTimeout(()=>URL.revokeObjectURL(url),30000);
 }
 function runFile(kind:'preview'|'download'|'segment'){
  const item=selected;if(!item||readBusy)return;
  const c=new AbortController();readAbort.current?.abort();readAbort.current=c;setReadBusy(true);setError('');setMediaError('');
  void (async()=>{try{
   if(kind==='segment'){
    const start=Number(offset);if(!Number.isSafeInteger(start)||start<0||start>=item.size||!Number.isSafeInteger(item.size))throw new Error('invalid segment');
    const end=Math.min(item.size-1,start+chunk-1);
    const b=await api.artifactBytes(scope,item.id,start,end,c.signal);
    if(!c.signal.aborted)save(new Blob([b],{type:'application/octet-stream'}),item.name+'.part-'+start+'-'+end);
   } else {
    const mime=kind==='preview'?mimeForPreview(item):'application/octet-stream';if(!mime)throw new Error('unsupported preview');
    if(kind==='preview'&&mime.startsWith('video/')&&!document.createElement('video').canPlayType(mime)){setObjectURL('');setMediaError('当前浏览器不支持此视频格式，可下载后查看。');return}
    const blob=await readFull(item,c,mime);if(c.signal.aborted)return;
    if(kind==='preview'){setMediaType(mime);setObjectURL(URL.createObjectURL(blob))}
    else save(blob,item.name)
   }
  }catch(e){if(!c.signal.aborted)setError(errorText(e))}
  finally{if(!c.signal.aborted)setReadBusy(false)}})()
 }

 return <div className="artifact-browser" data-testid="artifact-browser">
  <div className="artifact-toolbar"><strong>会话文件 / 产物 · 只读</strong><button onClick={()=>{clearSelection();void list()}} disabled={listBusy}>刷新文件</button></div>
  <nav className="artifact-trail" aria-label="Artifact path">
   <button onClick={()=>setTrail([])} disabled={!trail.length}>授权根</button>{trail.map((t,i)=><button key={t.id} onClick={()=>setTrail(old=>old.slice(0,i+1))} disabled={i===trail.length-1}>{t.name}</button>)}
  </nav>
  {error&&<p className="error" role="alert">{error}</p>}
  {!items.length&&!listBusy&&<p className="muted">{dir?'目录无可见文件。':'当前会话没有显式授权的文件根。'}</p>}
  <ul className="artifact-list">{items.map(item=><li key={item.id}><button data-testid="artifact-item" onClick={()=>choose(item)}><span>{item.kind==='dir'?'📁':'📄'} {item.name}</span><small>{item.kind==='dir'?'目录':prettySize(item.size)}</small></button></li>)}</ul>
  {listBusy&&<p className="muted">读取目录中…</p>}
  {!!next&&<button onClick={()=>void list(next)} disabled={listBusy}>下一页文件</button>}
  {truncated&&<p className="muted">目录扫描达到上限，刷新或由主机配置更小的授权根。</p>}
  {selected&&<section className="artifact-preview" data-testid="artifact-selected">
   <strong>{selected.name}</strong><small>{prettySize(selected.size)} · {selected.modified||'未知时间'} · {selected.mime||'未知类型'}</small>
   {selected.preview==='text'&&<><pre data-testid="artifact-text">{text}</pre>{textTruncated&&<p className="muted">仅显示前 256 KiB。可安全下载查看完整文件。</p>}</>}
   {objectURL&&mediaType.startsWith('image/')&&<img data-testid="artifact-image" src={objectURL} alt={selected.name} onError={()=>{setObjectURL('');setMediaError('图片无法解码，可下载后查看。')}}/>}
   {objectURL&&mediaType.startsWith('video/')&&<video data-testid="artifact-video" controls playsInline preload="metadata" src={objectURL} onError={()=>{setObjectURL('');setMediaError('当前浏览器无法解码此视频，可下载后查看。')}}/>}
   {mediaError&&<p role="status" data-testid="artifact-media-error" className="muted">{mediaError}</p>}
   <div className="artifact-toolbar">
    {!!mimeForPreview(selected)&&canBlob(selected)&&<button onClick={()=>runFile('preview')} disabled={readBusy}>预览媒体</button>}
    {canBlob(selected)&&<button onClick={()=>runFile('download')} disabled={readBusy}>下载文件</button>}
   </div>
   {!canBlob(selected)&&Number.isSafeInteger(selected.size)&&<form className="artifact-toolbar" onSubmit={e=>{e.preventDefault();runFile('segment')}}><label>分段起始字节<input aria-label="Artifact offset" type="number" min="0" max={selected.size-1} value={offset} onChange={e=>setOffset(e.target.value)}/></label><button disabled={readBusy} type="submit">下载分段 (最多 16 MiB)</button></form>}
   {!selected.preview&&<p className="muted">此类型仅安全下载，不嵌入执行或预览。</p>}
   {readBusy&&<p className="muted">读取中…</p>}
  </section>}
  <small className="muted">仅显示明确授权的会话根；无上传、删除或任意路径访问。</small>
 </div>
}
