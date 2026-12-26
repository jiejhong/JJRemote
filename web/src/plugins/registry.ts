import type {ComponentType} from 'react';
import type {Manifest,PanelInstance,PanelSDK,AgentBinding,AgentPanelSDK,DeviceState,DevicePanelSDK,ArtifactPanelSDK} from '../sdk/types';
import {DemoEchoPanel} from './DemoEchoPanel';
import {AgentChatPanel} from './AgentChatPanel';
import {DevicePanel} from './DevicePanel';
import {ArtifactPanel} from './ArtifactPanel';

export interface PanelProps {
  panel:PanelInstance;
  sdk:PanelSDK;
  binding?:AgentBinding;
  agentApi?:AgentPanelSDK;
 artifactApi?:ArtifactPanelSDK;
 deviceApi?:DevicePanelSDK;deviceState?:DeviceState;
  busy:boolean;
  onInvoke:(action:()=>Promise<unknown>)=>Promise<void>;
}
export interface PanelRegistration {
  component:ComponentType<PanelProps>;
  native?:true;
 device?:true;
 artifact?:true;
  fields:readonly {key:string;label:string;placeholder:string;maxLength:number}[];
}
// Static frontend registration; no dynamic code execution.
const registry:Readonly<Record<string,PanelRegistration>>=Object.freeze({
  DemoEchoPanel:{
    component:DemoEchoPanel,
    fields:[{key:'label',label:'模拟面板名称',placeholder:'面板名称（可选）',maxLength:80}],
  },
  ArtifactPanel:{component:ArtifactPanel,artifact:true,fields:[{key:'label',label:'文件面板名称',placeholder:'可选名称',maxLength:80}]},
  DevicePanel:{component:DevicePanel,device:true,fields:[{key:"label",label:"设备面板名称",placeholder:"可选名称",maxLength:80}]},
  AgentChatPanel:{
    component:AgentChatPanel,native:true,
    fields:[{key:'label',label:'Codex 面板名称',placeholder:'面板名称（可选）',maxLength:80}],
  },
});
export function registration(manifest?:Manifest):PanelRegistration|undefined {
  if(manifest?.apiVersion!==1||!Object.hasOwn(registry,manifest.frontend))return undefined;
  const item=registry[manifest.frontend];
  return item&&Boolean(item.native||item.device||item.artifact)===!manifest.simulated?item:undefined;
}
