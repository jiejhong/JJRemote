export interface Manifest {
  id: string; version: string; apiVersion: number; kind: 'panel'; title: string;
  frontend: string; provider: string; capabilities: string[];
  multiInstance: boolean; simulated: boolean; configSchema: Record<string,unknown>;
}
export interface LabSession { id: string; title: string; columns: 1|2; seq: number; createdAt: string }
export interface PanelInstance {
  id: string; sessionId: string; pluginId: string; pluginVersion: string;
  config: {label?: string;targetId?:string}; position: number; closed: boolean; lastReply: string;
}
export interface Snapshot { schemaVersion:1; watermark:number; session: LabSession; panels: PanelInstance[]; agents: AgentBinding[];devices?:DeviceState[] }
export interface JournalEvent {
  id:string; seq: number; sessionId: string; type: string; instanceId?: string; ts: string; payload: unknown;
}
export interface EventPage { schemaVersion:1; sessionId:string; afterSeq:number; events: JournalEvent[]; latestSeq: number; hasMore: boolean }
export interface PanelContext { sessionId: string; instanceId: string; permissions: readonly string[] }
export interface PanelSDK {
  readonly apiVersion: 1;
  readonly context: PanelContext;
  invoke(method: string, params: Record<string,unknown>): Promise<{reply:string}>;
  subscribe(topic: 'session.events', cursor: number, signal?: AbortSignal): Promise<EventPage>;
}

export interface AgentBinding {
  id:string; sessionId:string; panelId:string; engine:string; nativeThreadId:string; cwd:string;
  profileRef:string; cliVersion:string; requests:AgentRequest[];
}
export interface AgentRequest {
  id:string; bindingId:string; input:string; nativeTurnId?:string; status:string; output:string; detail?:string;
}
export interface NativeHistoryItem { id:string; turnId:string; type:string; clientId?:string; text?:string }
export interface NativeHistoryPage { items:NativeHistoryItem[]; nextCursor?:string; olderCursor?:string }
export interface AgentPanelSDK {
 getBindingConnection(id:string):NativeConnection|undefined;
 subscribeBindingConnection(id:string,listener:(value:NativeConnection|undefined)=>void):()=>void;
 connectBinding(binding:AgentBinding,mode:"debug"|"observer"):Promise<NativeConnectResult>;
 releaseNative(c:NativeConnection):Promise<void>;
 heartbeatNative(c:NativeConnection):Promise<void>;
  send(sid:string,bid:string,requestId:string,text:string):Promise<AgentRequest>;
  requestStatus(sid:string,bid:string,requestId:string):Promise<AgentRequest>;
  resume(sid:string,bid:string):Promise<void>;
  interrupt(sid:string,bid:string,requestId:string):Promise<void>;
  history(sid:string,bid:string,cursor?:string):Promise<NativeHistoryPage>;
}
export interface DeviceTarget{id:string;kind:string;label:string;fixture:boolean;transport:string;identity?:string}
export interface DeviceLog{seq:number;utc:string;monoNs:number;runId:string;direction:string;data:string;requestId?:string}
export interface DeviceState{panelId:string;sessionId:string;targetId:string;kind:string;status:string;mode:string;detail:string;logSeq:number;logs:DeviceLog[]}
export interface DeviceLease{leaseToken:string;mode:'writer'|'observer';expiresInSeconds:number}
export interface DeviceReceipt{id:string;status:string}
export interface DeviceLogPage{logs:DeviceLog[];earliestSeq:number;latestSeq:number;hasMore:boolean}
export interface DevicePanelSDK{
 deviceConnect(sid:string,pid:string,mode:string):Promise<DeviceLease>;
 deviceHeartbeat(sid:string,pid:string,leaseToken:string):Promise<void>;
 deviceDisconnect(sid:string,pid:string,leaseToken:string):Promise<void>;
 deviceWrite(sid:string,pid:string,leaseToken:string,requestId:string,data:string):Promise<DeviceReceipt>;
 deviceLogs(sid:string,pid:string,after:number):Promise<DeviceLogPage>;
 deviceReceipt(sid:string,pid:string,rid:string):Promise<DeviceReceipt>;
}

export interface NativeScope{engine:string;profileScopeId:string;nativeSessionId:string}
export interface HostInfo{hostId:string;name:string;protocolVersion:number;principal:{id:string;role:string};capabilities:string[]}
export interface EngineInfo{engine:string;version:string;profileScopeId:string;status:string;capabilities:string[];label?:string;catalogOnly?:boolean;count?:number}
export interface NativeEntry{engine:string;profileRef:string;nativeThreadId:string;cwd:string;cliVersion:string;title:string;updatedAt:number;status:string;materialized:boolean;labSessionId:string;bindingId?:string;managed:boolean;debugAvailable:boolean;debugReadiness?:string;observerAvailable:boolean;catalogOnly?:boolean;source?:string;handoffReady?:boolean;handoffRequired?:boolean;handoffManagedScope?:string}
export interface NativePage{sessions:NativeEntry[];nextCursor?:string;total?:number}
export interface NativeConnection{connectionId:string;clientConnectionId:string;hostId:string;scope:NativeScope;userId:string;mode:'debug'|'observer';leaseId?:string;fence:number;expiresInSeconds:number;binding:AgentBinding}
export interface NativeConnectResult{connection:NativeConnection;snapshot:Snapshot;watermark:number}

export interface ExternalObserverConnection{connectionId:string;hostId:string;scope:{engine:string;profileScopeId:string;nativeSessionId:string};userId:string;mode:"observer";expiresInSeconds:number}
export type ArtifactScope={sessionId:string}|{connectionId:string}|{externalConnectionId:string};
export interface ArtifactItem{id:string;name:string;kind:'dir'|'file';size:number;modified?:string;mime?:string;preview?:'text'|'image'|'video'}
export interface ArtifactPage{items:ArtifactItem[];nextCursor?:number;truncated?:boolean}
export interface ArtifactText{item:ArtifactItem;text:string;truncated:boolean}
export interface ArtifactPanelSDK {
 artifactList(scope:ArtifactScope,dir?:string,cursor?:number,signal?:AbortSignal):Promise<ArtifactPage>;
 artifactMetadata(scope:ArtifactScope,id:string,signal?:AbortSignal):Promise<ArtifactItem>;
 artifactText(scope:ArtifactScope,id:string,signal?:AbortSignal):Promise<ArtifactText>;
 artifactBytes(scope:ArtifactScope,id:string,start?:number,end?:number,signal?:AbortSignal,onProgress?:(received:number)=>void):Promise<ArrayBuffer>;
}
