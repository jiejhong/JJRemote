import type {Snapshot,EventPage} from '../sdk/types';
export const PROJECTION_VERSION:1;
export function acceptSnapshot(current:Snapshot|null,incoming:Snapshot,sid:string):Snapshot|null;
export function applyPage(current:Snapshot|null,page:EventPage,sid:string):Snapshot|null;
