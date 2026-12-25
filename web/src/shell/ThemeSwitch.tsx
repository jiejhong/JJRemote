import {useEffect,useState} from 'react';
type Theme='paper'|'graphite'|'rose';
const themes:Record<Theme,string>={paper:'柔白',graphite:'暗灰',rose:'浅红'};
function initial():Theme{try{const x=localStorage.getItem('jjremote.theme');if(x==='paper'||x==='graphite'||x==='rose')return x}catch{}return 'paper'}
export function ThemeSwitch(){
 const [theme,setTheme]=useState<Theme>(initial);
 useEffect(()=>{document.documentElement.dataset.theme=theme;try{localStorage.setItem('jjremote.theme',theme)}catch{}},[theme]);
 return <label className="theme-switch"><span aria-hidden="true">主题</span><select aria-label="主题" value={theme} onChange={e=>setTheme(e.target.value as Theme)}>{Object.entries(themes).map(([id,label])=><option key={id} value={id}>{label}</option>)}</select></label>
}