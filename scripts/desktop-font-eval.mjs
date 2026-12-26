// Run after building the Windows desktop. A fresh identity, no provider or network fixtures.
import assert from "node:assert/strict"
import {spawn} from "node:child_process"
import {once} from "node:events"
import {mkdtemp,mkdir} from "node:fs/promises"
import {resolve} from "node:path"
import {createInterface} from "node:readline"
import {chromium} from "playwright-core"

const out=resolve(".local/desktop-build/font-check")
await mkdir(out,{recursive:true})
const home=await mkdtemp(resolve(out,"cold-"))
const env={...process.env,RHYAXON_WINDOW:"1"}
for(const k of Object.keys(env))if(/^(DEEPSEEK_|OPENAI_|RHYAX_)/.test(k))delete env[k]
const node=spawn(resolve(".local/desktop-build/app/rhyaxon-node.exe"),
 ["-node","auto","-port","0","-state",resolve(home,"state.json"),"-workspace",home],
 {env,windowsHide:true,stdio:["pipe","pipe","inherit"]})
let browser
try{
 const [line]=await once(createInterface({input:node.stdout}),"line")
 assert.match(line,/^READY http:\/\/127\.0\.0\.1:/)
 const url=line.slice(6)
 browser=await chromium.launch({channel:"chrome",headless:true})
 const r=await fetch(new URL("/api/enroll",url),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({mode:"create"})})
 assert.ok(r.ok)
 for(const [scale,width,height] of [[1,1366,768],[1.25,1230,735],[1.5,1240,742],[2,960,640]]){
  const page=await browser.newPage({viewport:{width,height},deviceScaleFactor:scale,locale:"zh-CN"})
  const c=await page.context().newCDPSession(page)
  await c.send("DOM.enable")
  await c.send("CSS.enable")
  await page.goto(url)
  await page.waitForSelector("#stationOpen",{state:"attached"})
  await page.evaluate(()=>document.fonts.ready)
  await page.waitForTimeout(450)
  const {root}=await c.send("DOM.getDocument")
  const {nodeId}=await c.send("DOM.querySelector",{nodeId:root.nodeId,selector:"#scope button"})
  const {fonts}=await c.send("CSS.getPlatformFontsForNode",{nodeId})
  const info=await page.evaluate(()=>({
    scale:devicePixelRatio, width:innerWidth, actual:document.body.scrollWidth,
    loaded:[...document.fonts].some(f=>f.family.includes("Rhyaxon SC")&&f.status==="loaded")
  }))
  console.log(info,fonts.map(f=>[f.familyName,f.isCustomFont,f.glyphCount]))
  assert.ok(info.loaded && info.scale===scale && info.actual<=info.width)
  if(width>1000)assert.ok(fonts.some(f=>f.isCustomFont&&f.glyphCount>=4))
  await page.screenshot({path:resolve(out,"workspace-"+Math.round(100*scale)+".png")})
  await page.close()
 }
} finally{
 await browser?.close()
 node.stdin.end()
}
