// Exercise the actual packaged surface in four simultaneous browser views.
// A synthetic full mesh makes removal deterministic. Real sparse snapshots
// are validated separately by projection.mjs.
import {writeFile} from "node:fs/promises"
import assert from "node:assert/strict"
export async function steady(page,out,idx){
 const names=["Harbor","Studio","Review","Mobile"]
 const local=names[idx]
 await page.evaluate(({local,names})=>{
  const channel=new MessageChannel(),node="lab"
  const status={identity:node,write:true,devices:{local:{id:"local",name:local,online:true}},studio:true,identities:{[local]:"local"},view:{studio:true,tasks:[],messages:[]}}
  const peers=names.filter(n=>n!==local)
  let count=0
  window.graphTick=(tick,lost)=>{
   const links=n=>names.filter(m=>m!==n).map(to=>({to,route:lost&&(n==="Mobile"||to==="Mobile")?"available":tick%4===1&&[n,to].sort().join()==="Harbor,Studio"?"relay":"direct"}))
   window.projection={local,mapId:local,profile:{displayName:local},observedAt:Date.now(),leader:"Harbor",
    topology:[local,...peers].map((id,i)=>({id,name:id,rev:tick+1,age:i?(tick%2?i:4-i)*1100+tick:0,links:links(id)})),
    peers:peers.map(n=>({node:n,mapId:n,own:true,online:!lost||n!=="Mobile",connected:!lost||n!=="Mobile",route:links(local).find(v=>v.to===n).route,displayName:n,profile:{displayName:n,os:n==="Mobile"?"android":"windows"}}))}
   if(tick%2)window.projection.peers.reverse()
   channel.port1.postMessage("resume")
  }
  channel.port1.onmessage=e=>{
   const {id,action}=JSON.parse(e.data)
   const value=action==="init"?{node,done:true,device:local,network:"lab"}:action==="panel"?{result:window.projection}:status
   if(action==="panel")window.reads=++count
   channel.port1.postMessage(JSON.stringify({id,value}))
  }
  window.postMessage("studio","*",[channel.port2])
  window.graphTick(0,false)
 },{local,names})
 await page.click('#handNav [data-value="devices"]')
 await page.waitForFunction(()=>document.querySelectorAll(".netVertex tide-mark canvas").length===4&&document.querySelectorAll(".netWires>path").length===6)
 const key=idx===3?"Studio":"Mobile"
 await page.evaluate(k=>document.querySelector('.netVertex[data-key="'+k+'"] .netMachine').click(),key)
 await page.click('[data-cam="home"]')
 await page.click('[data-cam="in"]')
 await page.waitForFunction(()=>document.querySelector('[data-cam="fit"]').textContent==="125%")
 if(idx===0)await page.screenshot({path:out+"/before.png"})
 const result=await page.evaluate(async duration=>{
  const all=s=>[...document.querySelectorAll(s)],one=s=>document.querySelector(s)
  const identity=p=>p.dataset.peer||[p.dataset.from,p.dataset.to].sort().join("/")
  const surface=one(".networkLines"),marks=all(".netVertex tide-mark canvas")
  const paths=new Map(all(".netWires>path").map(p=>[identity(p),p]))
  const locations=()=>all(".netVertex").map(n=>[n.dataset.key,n.style.transform,n.style.left,n.style.top])
  const result={frames:0,rebuilds:0,missing:0,cameraLost:0,positionChanged:0,pathChanged:0,relay:false,updates:0}
  const start=performance.now(),first=JSON.stringify(locations())
  await new Promise(done=>{
   const timer=setInterval(()=>window.graphTick(++result.updates,false),900)
   function check(t){
    result.frames++
    if(one(".networkLines")!==surface)result.rebuilds++
    if(marks.some(v=>!v.isConnected||!v.width||!v.height))result.missing++
    if(one('[data-cam="fit"]')?.textContent!=="125%")result.cameraLost++
    if(JSON.stringify(locations())!==first)result.positionChanged++
    if(all(".netWires>path").some(p=>p!==paths.get(identity(p))))result.pathChanged++
    result.relay ||= !!one('.netWires>path[data-route="relay"]')
    if(t-start>=duration){clearInterval(timer);result.elapsed=Math.round(t-start);done()}else requestAnimationFrame(check)
   }
   requestAnimationFrame(check)
  })
  result.reads=window.reads
  window.checkSteady=()=>marks.every(v=>v.isConnected)&&surface===one(".networkLines")
  return result
 },Number(process.env.HANDSET_OBSERVE_MS||30000))
 result.local=local
 result.edges=[3]
 if(idx!==3)for(const lost of [true,false]){
  await page.evaluate(lost=>window.graphTick(100,lost),lost)
  await page.waitForFunction(n=>document.querySelectorAll(".netWires>path[data-peer]").length===n,lost?2:3)
  result.edges.push(await page.locator(".netWires>path[data-peer]").count())
  if(idx===0)await page.screenshot({path:out+(lost?"/offline.png":"/returned.png")})
 }
 result.stillMounted=await page.evaluate(()=>window.checkSteady())
 await writeFile(out+"/frames-"+idx+".json",JSON.stringify(result,null,2))
 console.log("view",JSON.stringify(result))
 assert.equal(result.missing+result.rebuilds+result.cameraLost+result.positionChanged+result.pathChanged,0)
 assert.ok(result.stillMounted&&result.reads>=Math.floor(result.updates/2)&&result.relay&&result.frames>0)
}
