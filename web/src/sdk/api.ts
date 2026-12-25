import type { DeviceTarget,DeviceLease,DeviceReceipt,DeviceLogPage,AgentBinding, AgentRequest, NativeHistoryPage, EventPage, LabSession, Manifest, PanelContext, PanelInstance, PanelSDK, Snapshot } from './types';

export class APIError extends Error {
  constructor(readonly status:number, readonly code:string) { super(code); }
}

export class WorkbenchAPI {
  constructor(private readonly token: string) {}
  private async request<T>(path:string, method='GET', body?:unknown, signal?:AbortSignal): Promise<T> {
    const response=await fetch('/api/v1'+path, {
      method, headers:{Authorization:'Bearer '+this.token,...(body!==undefined?{'Content-Type':'application/json'}:{})},
      body:body===undefined?undefined:JSON.stringify(body),signal,cache:'no-store',credentials:'omit',
    });
    if(!response.ok) {
      let code='request_failed';
      try{code=(await response.json()).error ?? code}catch{/* no response body */}
      throw new APIError(response.status,code);
    }
    return response.status===204 ? undefined as T : await response.json() as T;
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
  bindAgent(sid:string,mode:'create'|'attach',nativeThreadId:string,label:string,engine='codex'){return this.request<AgentBinding>('/sessions/'+sid+'/agents','POST',{mode,nativeThreadId,label,engine})}
  send(sid:string,bid:string,requestId:string,text:string){return this.request<AgentRequest>('/sessions/'+sid+'/agents/'+bid+'/messages','POST',{requestId,text})}
  requestStatus(sid:string,bid:string,rid:string){return this.request<AgentRequest>('/sessions/'+sid+'/agents/'+bid+'/requests/'+rid)}
  resume(sid:string,bid:string){return this.request<void>('/sessions/'+sid+'/agents/'+bid+'/resume','POST',{})}
  interrupt(sid:string,bid:string,requestId:string){return this.request<void>('/sessions/'+sid+'/agents/'+bid+'/interrupt','POST',{requestId})}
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
