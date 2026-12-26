import {secureRequestID} from './uuid';
import type { ArtifactScope,ArtifactItem,ArtifactPage,ArtifactText,HostInfo,EngineInfo,NativeEntry,NativePage,NativeConnection,ExternalObserverConnection,NativeConnectResult,DeviceTarget,DeviceLease,DeviceReceipt,DeviceLogPage,AgentBinding, AgentRequest, NativeHistoryPage, EventPage, LabSession, Manifest, PanelContext, PanelInstance, PanelSDK, Snapshot } from './types';

export class APIError extends Error {
  constructor(readonly status:number, readonly code:string) { super(code); }
}

export class WorkbenchAPI {
  constructor(private readonly token: string) {}
 private connections=new Map<string,NativeConnection>();private connectionListeners=new Map<string,Set<(value:NativeConnection|undefined)=>void>>();private clientID=secureRequestID();private host?:HostInfo;
  private async request<T>(path:string, method='GET', body?:unknown, signal?:AbortSignal,extra:Record<string,string>={}): Promise<T> {
    const response=await fetch('/api/v1'+path, {
      method, headers:{Authorization:'Bearer '+this.token,...(body!==undefined?{'Content-Type':'application/json'}:{}),...extra},
      body:body===undefined?undefined:JSON.stringify(body),signal,cache:'no-store',credentials:'omit',
    });
    if(!response.ok) {
      let code='request_failed';
      try{code=(await response.json()).error ?? code}catch{/* no response body */}
      throw new APIError(response.status,code);
    }
    return response.status===204 ? undefined as T : await response.json() as T;
  }
  async hostInfo(){const info=await this.request<HostInfo>('/host');let saved='';try{saved=localStorage.getItem('jjremote.host.identity')||''}catch{};const pin=new URLSearchParams(location.hash.slice(1)).get('hostId');if((this.host&&this.host.hostId!==info.hostId)||(saved&&saved!==info.hostId)||(pin&&pin!==info.hostId))throw new APIError(409,'host_identity_changed');try{localStorage.setItem('jjremote.host.identity',info.hostId)}catch{};this.host=info;return info}
  hostEngines(signal?:AbortSignal){return this.request<EngineInfo[]>('/agents','GET',undefined,signal)}
  nativeSessions(engine:string,scope:string,cursor='',signal?:AbortSignal){return this.request<NativePage>('/agents/'+engine+'/sessions?scope='+encodeURIComponent(scope)+'&cursor='+encodeURIComponent(cursor),'GET',undefined,signal)}
  async connectExternal(entry:Pick<NativeEntry,'engine'|'profileRef'|'nativeThreadId'>){
    const h=this.host||await this.hostInfo();
    const result=await this.request<ExternalObserverConnection>('/external-session-connections','POST',{hostId:h.hostId,engine:entry.engine,profileScopeId:entry.profileRef,nativeSessionId:entry.nativeThreadId,mode:'observer',clientConnectionId:this.clientID});
    if(result.hostId!==h.hostId||result.mode!=='observer'||result.scope.engine!==entry.engine||result.scope.profileScopeId!==entry.profileRef||result.scope.nativeSessionId!==entry.nativeThreadId)throw new APIError(409,'host_identity_changed');return result;
  }
  externalHistory(c:ExternalObserverConnection,cursor='',signal?:AbortSignal){return this.request<NativeHistoryPage>('/external-session-connections/'+c.connectionId+'/history?cursor='+encodeURIComponent(cursor),'GET',undefined,signal)}
  releaseExternal(c:ExternalObserverConnection){return this.request<void>('/external-session-connections/'+c.connectionId+'/release','POST',{})}
  async connectNative(entry:Pick<NativeEntry,'engine'|'profileRef'|'nativeThreadId'|'labSessionId'>,mode:'debug'|'observer'){
    const h=this.host||await this.hostInfo();
    const result=await this.request<NativeConnectResult>('/session-connections','POST',{hostId:h.hostId,engine:entry.engine,profileScopeId:entry.profileRef,nativeSessionId:entry.nativeThreadId,labSessionId:entry.labSessionId,mode,clientConnectionId:this.clientID});
    if(result.connection.hostId!==h.hostId||result.connection.scope.nativeSessionId!==entry.nativeThreadId)throw new APIError(409,'host_identity_changed');return result;
  }
  async connectBinding(binding:AgentBinding,mode:'debug'|'observer'){const old=this.connections.get(binding.id);if(old)await this.releaseNative(old).catch(()=>{});const result=await this.connectNative({...binding,labSessionId:binding.sessionId},mode);this.publishBindingConnection(binding.id,result.connection);return result}
  getBindingConnection(id:string){return this.connections.get(id)}
  private publishBindingConnection(id:string,value:NativeConnection|undefined){
    if(value)this.connections.set(id,value);else this.connections.delete(id);
    this.connectionListeners.get(id)?.forEach(listener=>listener(value));
  }
  // Binding projection can arrive via WSS before the connect POST response.
  // Subscribe to lease state itself, not only to changes in the binding UUID.
  subscribeBindingConnection(id:string,listener:(value:NativeConnection|undefined)=>void){
    let listeners=this.connectionListeners.get(id);
    if(!listeners){listeners=new Set();this.connectionListeners.set(id,listeners)}
    listeners.add(listener);listener(this.getBindingConnection(id));
    return()=>{listeners!.delete(listener);if(!listeners!.size&&this.connectionListeners.get(id)===listeners)this.connectionListeners.delete(id)};
  }
  private leaseHeaders(bid:string){const c=this.connections.get(bid);if(c?.mode!=='debug')throw new APIError(409,'native_debug_lease');return {'X-JJRemote-Connection':c.connectionId,'X-JJRemote-Lease':c.leaseId||'','X-JJRemote-Fence':String(c.fence)}}
  async heartbeatNative(c:NativeConnection){try{await this.request<void>('/session-connections/'+c.connectionId+'/heartbeat','POST',{leaseId:c.leaseId||'',fence:c.fence})}catch(e){if(this.connections.get(c.binding.id)?.connectionId===c.connectionId)this.publishBindingConnection(c.binding.id,undefined);throw e}}
  async releaseNative(c:NativeConnection){if(this.connections.get(c.binding.id)?.connectionId===c.connectionId)this.publishBindingConnection(c.binding.id,undefined);await this.request<void>('/session-connections/'+c.connectionId+'/release','POST',{})}
  nativeSnapshot(c:NativeConnection,signal?:AbortSignal){return this.request<Snapshot>('/session-connections/'+c.connectionId+'/snapshot','GET',undefined,signal)}
  nativeEvents(c:NativeConnection,after:number,signal?:AbortSignal){return this.request<EventPage>('/session-connections/'+c.connectionId+'/events?after_seq='+after,'GET',undefined,signal)}
  async nativeStream(c:NativeConnection,after:number,signal:AbortSignal){const path='/session-connections/'+c.connectionId;const ticket=await this.request<{ticket:string;protocol:string}>(path+'/stream-ticket','POST',{afterSeq:after},signal);if(signal.aborted)throw new DOMException('aborted','AbortError');const url=new URL('/api/v1'+path+'/stream',location.href);url.protocol=location.protocol==='https:'?'wss:':'ws:';return new WebSocket(url,[ticket.protocol,'ticket.'+ticket.ticket])}
  nativeHistory(c:NativeConnection,cursor=''){return this.request<NativeHistoryPage>('/session-connections/'+c.connectionId+'/history?cursor='+encodeURIComponent(cursor))}
  nativeReceipt(c:NativeConnection,rid:string){return this.request<AgentRequest>('/session-connections/'+c.connectionId+'/requests/'+rid)}
  nativeSend(c:NativeConnection,requestId:string,text:string){return this.request<AgentRequest>('/session-connections/'+c.connectionId+'/messages','POST',{leaseId:c.leaseId||'',fence:c.fence,requestId,text})}
  nativeResume(c:NativeConnection){return this.request<void>('/session-connections/'+c.connectionId+'/resume','POST',{leaseId:c.leaseId||'',fence:c.fence})}
  nativeInterrupt(c:NativeConnection,requestId:string){return this.request<void>('/session-connections/'+c.connectionId+'/interrupt','POST',{leaseId:c.leaseId||'',fence:c.fence,requestId})}
  private artifactPath(scope:ArtifactScope,id?:string){
    const root='sessionId' in scope?'/sessions/'+encodeURIComponent(scope.sessionId):'externalConnectionId' in scope?'/external-session-connections/'+encodeURIComponent(scope.externalConnectionId):'/session-connections/'+encodeURIComponent(scope.connectionId);
    return root+'/artifacts'+(id?'/'+encodeURIComponent(id):'');
  }
  artifactList(scope:ArtifactScope,dir='',cursor=0,signal?:AbortSignal){
    return this.request<ArtifactPage>(this.artifactPath(scope)+'?dir='+encodeURIComponent(dir)+'&cursor='+cursor,'GET',undefined,signal)
  }
  artifactMetadata(scope:ArtifactScope,id:string,signal?:AbortSignal){return this.request<ArtifactItem>(this.artifactPath(scope,id)+'/metadata','GET',undefined,signal)}
  artifactText(scope:ArtifactScope,id:string,signal?:AbortSignal){return this.request<ArtifactText>(this.artifactPath(scope,id)+'/text','GET',undefined,signal)}
  async artifactBytes(scope:ArtifactScope,id:string,start?:number,end?:number,signal?:AbortSignal,onProgress?:(received:number)=>void){
    const range=start!==undefined&&end!==undefined?'bytes='+start+'-'+end:undefined;
    const r=await fetch('/api/v1'+this.artifactPath(scope,id)+'/content',{headers:{Authorization:'Bearer '+this.token,...(range?{Range:range}:{})},signal,credentials:'omit',cache:'no-store'});
    if(!r.ok){let code='artifact_unavailable';try{code=(await r.json()).error||code}catch{};throw new APIError(r.status,code)}
    if(range&&(r.status!==206||!r.headers.get('Content-Range')?.startsWith('bytes '+start+'-'+end+'/')))throw new APIError(409,'artifact_changed');
    const rawSize=r.headers.get('Content-Length');const size=rawSize===null?NaN:Number(rawSize);
    if(!Number.isSafeInteger(size)||size<0||size>16*1024*1024||(range&&size!==end!-start!+1))throw new APIError(409,'artifact_changed');
    // Keep the same prevalidated 16 MiB length/range contract. Progress is
    // observed bytes only; never grow a buffer beyond the advertised length.
    if(onProgress&&r.body){
      const b=new Uint8Array(size);const reader=r.body.getReader();let received=0;
      try{
        while(true){
          const {done,value}=await reader.read();if(done)break;
          if(signal?.aborted)throw new DOMException('Aborted','AbortError');
          if(value.byteLength>size-received)throw new APIError(409,'artifact_changed');
          b.set(value,received);received+=value.byteLength;onProgress(received);
        }
        if(received!==size)throw new APIError(409,'artifact_changed');return b.buffer;
      }finally{try{await reader.cancel()}catch{}reader.releaseLock()}
    }
    const b=await r.arrayBuffer();if(b.byteLength!==size)throw new APIError(409,'artifact_changed');onProgress?.(b.byteLength);return b
  }
  plugins(){return this.request<Manifest[]>('/plugins')}
  engines(){return this.request<string[]>("/agent-engines")}
  sessions(){return this.request<LabSession[]>('/sessions')}
  create(title:string){return this.request<LabSession>('/sessions','POST',{title})}
  snapshot(sid:string,signal?:AbortSignal){return this.request<Snapshot>('/sessions/'+sid+'/snapshot','GET',undefined,signal)}
  events(sid:string,after:number,signal?:AbortSignal){return this.request<EventPage>('/sessions/'+sid+'/events?after_seq='+after,'GET',undefined,signal)}
  async stream(sid:string,after:number,signal:AbortSignal){
    const info=await this.request<{ticket:string;protocol:string}>('/sessions/'+sid+'/stream-ticket','POST',{afterSeq:after},signal);
    if(signal.aborted)throw new DOMException('aborted','AbortError');
    const url=new URL('/api/v1/sessions/'+sid+'/stream',location.href);url.protocol=location.protocol==='https:'?'wss:':'ws:';
    return new WebSocket(url,[info.protocol,'ticket.'+info.ticket]);
  }
  addPanel(sid:string,pluginId:string,config:Record<string,unknown>){return this.request<PanelInstance>('/sessions/'+sid+'/panels','POST',{pluginId,config})}
  closed(sid:string,pid:string,closed:boolean){return this.request<void>('/sessions/'+sid+'/panels/'+pid+(closed?'/close':'/reopen'),'POST',{})}
  layout(sid:string,expectedSeq:number,columns:1|2,order:string[]){return this.request<void>('/sessions/'+sid+'/layout','PUT',{expectedSeq,columns,order})}
  async bindAgent(sid:string,mode:'create'|'attach',nativeThreadId:string,label:string,engine='codex',access:'debug'|'observer'='debug'){const b=await this.request<AgentBinding>('/sessions/'+sid+'/agents','POST',{mode,nativeThreadId,label,engine});await this.connectBinding(b,access);return b}
  send(sid:string,bid:string,requestId:string,text:string){return this.request<AgentRequest>('/sessions/'+sid+'/agents/'+bid+'/messages','POST',{requestId,text},undefined,this.leaseHeaders(bid))}
  requestStatus(sid:string,bid:string,rid:string){return this.request<AgentRequest>('/sessions/'+sid+'/agents/'+bid+'/requests/'+rid)}
  resume(sid:string,bid:string){return this.request<void>('/sessions/'+sid+'/agents/'+bid+'/resume','POST',{},undefined,this.leaseHeaders(bid))}
  interrupt(sid:string,bid:string,requestId:string){return this.request<void>('/sessions/'+sid+'/agents/'+bid+'/interrupt','POST',{requestId},undefined,this.leaseHeaders(bid))}
  history(sid:string,bid:string,cursor=''){return this.request<NativeHistoryPage>('/sessions/'+sid+'/agents/'+bid+'/history?cursor='+encodeURIComponent(cursor))}
  deviceTargets(){return this.request<DeviceTarget[]>('/device-targets')}
  private devicePath(sid:string,pid:string){return '/sessions/'+sid+'/panels/'+pid+'/device'}
  deviceConnect(sid:string,pid:string,mode:string){return this.request<DeviceLease>(this.devicePath(sid,pid)+'/connect','POST',{mode})}
  deviceHeartbeat(sid:string,pid:string,leaseToken:string){return this.request<void>(this.devicePath(sid,pid)+'/heartbeat','POST',{leaseToken})}
  deviceDisconnect(sid:string,pid:string,leaseToken:string){return this.request<void>(this.devicePath(sid,pid)+'/disconnect','POST',{leaseToken})}
  deviceWrite(sid:string,pid:string,leaseToken:string,requestId:string,data:string){return this.request<DeviceReceipt>(this.devicePath(sid,pid)+'/write','POST',{leaseToken,requestId,data})}
  deviceLogs(sid:string,pid:string,after:number){return this.request<DeviceLogPage>(this.devicePath(sid,pid)+'/logs?after_seq='+after)}
  deviceReceipt(sid:string,pid:string,rid:string){return this.request<DeviceReceipt>(this.devicePath(sid,pid)+'/requests/'+rid)}
  panel(context:PanelContext):PanelSDK{
    return {
      apiVersion:1,context,
      invoke:(method,params)=>context.permissions.includes(method)?this.request('/sessions/'+context.sessionId+'/panels/'+context.instanceId+'/invoke','POST',{method,params}):Promise.reject(new APIError(422,'unsupported')),
      subscribe:(topic,cursor,signal)=>{
        if(topic!=='session.events')return Promise.reject(new Error('unsupported topic'));
        return this.events(context.sessionId,cursor,signal);
      }
    }
  }
}
