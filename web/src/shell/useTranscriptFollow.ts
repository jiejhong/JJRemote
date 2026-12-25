import {useLayoutEffect,useRef,type UIEvent} from 'react';

/** Default to the newest visible history. Follow further output only while the
 * reader is near the bottom; never pull a reader away from older messages. */
export function useTranscriptFollow(key:string,hasContent:boolean){
 const ref=useRef<HTMLDivElement>(null);
 const following=useRef(true),previousKey=useRef('');
 const stick=()=>{
  const el=ref.current;
  if(el&&following.current)el.scrollTop=el.scrollHeight;
 };
 useLayoutEffect(()=>{
  if(key!==previousKey.current){previousKey.current=key;following.current=true}
  if(hasContent)stick();
 });
 useLayoutEffect(()=>{
  if(!key||!ref.current||typeof ResizeObserver==='undefined')return;
  const observer=new ResizeObserver(()=>stick());
  observer.observe(ref.current);
  return()=>observer.disconnect();
 },[key]);
 const onScroll=(event:UIEvent<HTMLDivElement>)=>{
  const el=event.currentTarget;
  following.current=el.scrollHeight-el.clientHeight-el.scrollTop<=56;
 };
 return {ref,onScroll};
}
