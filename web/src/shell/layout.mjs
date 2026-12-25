// Pure layout operation shared by the drag UI and lightweight tests.
/** @param {string[]} ids @param {string} from @param {string} to */
export function movePanel(ids,from,to) {
  const i=ids.indexOf(from),j=ids.indexOf(to);
  if(i<0||j<0||i===j)return [...ids];
  const next=[...ids];next.splice(i,1);next.splice(j,0,from);return next;
}
/** @param {{sessionId:string,seq:number}[]} events @param {string} sessionId @param {number} cursor */
export function contiguous(events,sessionId,cursor) {
  return events.every((e,index)=>e.sessionId===sessionId&&e.seq===cursor+index+1);
}
