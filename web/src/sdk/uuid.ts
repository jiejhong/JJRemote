// randomUUID is a secure-context API; getRandomValues is available on
// direct development HTTP. Never use Math.random or a weaker ID generator.
export function secureRequestID():string {
 const c=globalThis.crypto;
 if(typeof c?.randomUUID==='function')return c.randomUUID();
 if(!c||typeof c.getRandomValues!=='function')throw new Error('secure randomness unavailable');
 const b=c.getRandomValues(new Uint8Array(16));
 b[6]=(b[6]!&0x0f)|0x40;b[8]=(b[8]!&0x3f)|0x80;
 const h=Array.from(b,v=>v.toString(16).padStart(2,'0')).join('');
 return [h.slice(0,8),h.slice(8,12),h.slice(12,16),h.slice(16,20),h.slice(20)].join('-');
}
