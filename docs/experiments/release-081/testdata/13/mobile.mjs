
import { createRequire } from "node:module"
import {readFileSync} from "node:fs"
import {join,dirname} from "node:path"
import {fileURLToPath} from "node:url"
import assert from 'node:assert/strict'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const trial=dirname(fileURLToPath(import.meta.url))
const browser=await chromium.launch({channel:'chrome',headless:true})
const page=await browser.newPage({viewport:{width:390,height:844},deviceScaleFactor:2,hasTouch:true,isMobile:true})
page.setDefaultTimeout(6500)
const errors=[]
page.on("pageerror",e=>{console.log("error",e); errors.push(String(e))})
try {
await page.route("http://localhost/**",r=>{
 const name=new URL(r.request().url()).pathname.slice(1)
 if(!['handset.js','handset.html','style.css','station.css','shell.css','handset.css'].includes(name))return r.abort()
 return r.fulfill({path:join(name==='handset.js'?trial:'web',name)})
})
await page.goto("http://localhost/handset.html")
await page.evaluate(()=>{
 const ch=new MessageChannel()
 window.settings={n:3,offline:false,swap:false,count:0}
 ch.port1.onmessage=({data})=>{
   const {id,action}=JSON.parse(data)
   const s=window.settings
   const peers=['b','c','d','e','f'].slice(0,s.n).map(node=>({own:true,node,subject:"home",profile:{displayName:"测试"+node,os:"windows",slots:s.count},online:node!=="b"||!s.offline,connected:node!=="b"||!s.offline,route:node==="b"&&s.offline?"offline":"direct"}))
   const value=action==="init"?{paired:true}:action==="status"?{write:true,devices:{a:{id:'a',online:true,name:'甲',stamp:s.count}},studio:true,view:{studio:true},identities:{a:'a'}}:{result:{local:'a',leader:'a',profile:{slots:s.count++,os:'windows'},peers:s.swap?peers.reverse():peers}}
   ch.port1.postMessage(JSON.stringify({id,value}))
   if(action==="init")ch.port1.postMessage("resume")
 }
 window.postMessage('studio','*',[ch.port2])
})
await page.locator('#handNav [data-value=devices]').click()
await page.locator('.netVertex canvas').nth(3).waitFor()
await page.locator('[data-cam=in]').click()
const old=await page.evaluateHandle(()=>({
 surface:document.querySelector('.networkLines'),plane:document.querySelector('.netPlane'),canvases:[...document.querySelectorAll('.netVertex canvas')],zoom:document.querySelector('[data-cam=fit]').innerText
}))
for(const [n,offline,swap] of [[3,false,true],[3,true,false],[3,false,true],[5,false,true],[3,false,false]]){
 const count=await page.evaluate(changes=>Object.assign(window.settings,changes).count,{n,offline,swap})
 await page.locator('#refresh').click()
 await page.waitForFunction(([count,n,offline])=>window.settings.count>count&&document.querySelectorAll(".netWires>path.connected").length===n-Number(offline),[count,n,offline])
 const stats=await old.evaluate(({surface,plane,canvases,zoom})=>({surface:surface.isConnected,plane:plane.isConnected,retained:canvases.filter(c=>c.isConnected).length,zoom,shown:document.querySelector('[data-cam=fit]').innerText,vertices:document.querySelectorAll('.netVertex').length,paired:!!document.querySelector('.netPair'),live:document.querySelectorAll('.netWires > path.connected').length}))
 console.log(JSON.stringify({n,offline,swap,...stats}))
 assert.ok(stats.surface&&stats.plane&&!stats.paired&&stats.retained===4&&stats.shown===stats.zoom&&stats.vertices===n+1)
}
await page.screenshot({path:join(trial,"handset.png")})
assert.deepEqual(errors,[])
} finally{await browser.close()}
