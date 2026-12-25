export interface Manifest {
  id: string; version: string; apiVersion: number; kind: 'panel'; title: string;
  frontend: string; provider: string; capabilities: string[];
  multiInstance: boolean; simulated: boolean; configSchema: Record<string,unknown>;
}
export interface LabSession { id: string; title: string; columns: 1|2; seq: number; createdAt: string }
export interface PanelInstance {
  id: string; sessionId: string; pluginId: string; pluginVersion: string;
  config: {label?: string}; position: number; closed: boolean; lastReply: string;
}
export interface Snapshot { session: LabSession; panels: PanelInstance[] }
export interface JournalEvent {
  seq: number; sessionId: string; type: string; instanceId?: string; ts: string; payload: unknown;
}
export interface EventPage { events: JournalEvent[]; latestSeq: number; hasMore: boolean }
export interface PanelContext { sessionId: string; instanceId: string; permissions: readonly string[] }
export interface PanelSDK {
  readonly apiVersion: 1;
  readonly context: PanelContext;
  invoke(method: string, params: Record<string,unknown>): Promise<{reply:string}>;
  subscribe(topic: 'session.events', cursor: number, signal?: AbortSignal): Promise<EventPage>;
}
