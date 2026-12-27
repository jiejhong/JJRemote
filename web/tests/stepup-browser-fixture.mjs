import {chromium} from 'playwright';
const [gateway,issuer,pins]=process.argv.slice(2);
if(!gateway.startsWith('https://127.0.0.1:')||!issuer.startsWith('https://127.0.0.1:')||!/^[A-Za-z0-9+/=,]+$/.test(pins))throw Error('fixture origins only');
const browser=await chromium.launch({headless:true,executablePath:process.env.JJREMOTE_STEPUP_CHROMIUM||undefined,args:[`--ignore-certificate-errors-spki-list=${pins}`]});
try {
 const ctx=await browser.newContext();
 await ctx.route('**/*',route=>[gateway,issuer].includes(new URL(route.request().url()).origin)?route.continue():route.abort());
 const p=await ctx.newPage();
 await p.goto(gateway);
 await p.locator('#start').click();
 await p.waitForURL(issuer+'/authorize**');
 await p.locator('#confirm').click();
 await p.waitForURL(gateway+'/');
 const cookies=await ctx.cookies(gateway);
 const c=cookies.find(x=>x.name==='__Host-jjremote-stepup');
 if(!c||!c.httpOnly||!c.secure||c.sameSite!=='Strict'||c.path!=='/'||await p.evaluate(()=>document.cookie.includes('__Host-jjremote-stepup=')))throw Error('cookie attributes');
 const status=async(want)=>{await p.waitForFunction(v=>document.querySelector('#status').textContent===v,String(want))};
 await p.locator('#lease').click();await status(200);
 await p.locator('#mock').click();await status(204);
 await p.locator('#logout').click();await status(204);
 await p.locator('#mock').click();await status(403);
 if((await ctx.cookies(gateway)).some(x=>x.name==='__Host-jjremote-stepup'))throw Error('session cookie not cleared');
 console.log('Chromium synthetic reauthentication / exact mock lease / logout PASS');
}finally{await browser.close()}
