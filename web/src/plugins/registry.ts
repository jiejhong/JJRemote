import type {ComponentType} from 'react';
import type {Manifest,PanelInstance,PanelSDK} from '../sdk/types';
import {DemoEchoPanel} from './DemoEchoPanel';

export interface PanelProps {
  panel:PanelInstance;
  sdk:PanelSDK;
  busy:boolean;
  onInvoke:(action:()=>Promise<unknown>)=>Promise<void>;
}
export interface PanelRegistration {
  component:ComponentType<PanelProps>;
  fields:readonly {key:string;label:string;placeholder:string;maxLength:number}[];
}
// Static frontend registration. New built-ins add their component here and
// the backend manifest/provider; the shell never branches on plugin IDs.
const registry:Readonly<Record<string,PanelRegistration>>=Object.freeze({
  DemoEchoPanel:{
    component:DemoEchoPanel,
    fields:[{key:'label',label:'模拟面板名称',placeholder:'面板名称（可选）',maxLength:80}],
  },
});
export function registration(manifest?:Manifest):PanelRegistration|undefined {
  return manifest?.apiVersion===1&&manifest.simulated&&Object.hasOwn(registry,manifest.frontend) ? registry[manifest.frontend]:undefined;
}
