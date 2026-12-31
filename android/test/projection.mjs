// Replay the same-window, anonymized projections in the actual APK UI.
import {readFile,writeFile} from "node:fs/promises"
import assert from "node:assert/strict"
export async function projection(page,path){
 const {phone,views,start,end}=JSON.parse(await readFile(path+"/observation.json","utf8"))
 const expect=new Set()
 const edge=(a,b)=>[a,b].sort().join("-")
 for(const v of views){
  for(const [a,b,route] of v.activity){
   assert.equal(route,"direct")
   assert.ok(views.some(x=>x.activity.some(([from,to,r])=>from===b&&to===a&&r==="direct")))
   expect.add(edge(a,b))
  }
 }
 assert.ok(expect.size>=views.length-1&&expect.size<views.length*(views.length-1)/2)
 assert.ok(phone.peers.length<views.length-1)
 await page.evaluate(phone=>{
  const channel=new MessageChannel()
  const node="lab-phone"
  const local={id:"local",online:true,name:"测试手机"}
  const status={identity:node,write:true,devices:{local},studio:true,identities:{[phone.local]:"local"},view:{studio:true,tasks:[],messages:[]}}
  window.projection=phone
  window.mobileFixture=status
  channel.port1.onmessage=e=>{
   const {id,action,data}=JSON.parse(e.data)
   if(action==="redo")window.redoEnvelope=data
   const value=action==="init"?{node,done:true,device:local.name,network:"验收"}:action==="panel"?{result:window.projection}:action==="detail"?window.taskReceipt:action==="output"?{text:"<h1>验收</h1>",bytes:15,sha256:"0".repeat(64)}:status
   channel.port1.postMessage(JSON.stringify({id,value}))
  }
  window.syncProjection=()=>channel.port1.postMessage("resume")
  window.postMessage("studio","*",[channel.port2])
  window.syncProjection()
 },phone)
 await page.click('#handNav [data-value="devices"]')
 const graph=page.locator(".netMap")
 await graph.waitFor()
 await page.waitForFunction(n=>document.querySelectorAll(".netWires path[data-route][d]").length>=n,expect.size,{timeout:5500}).catch(()=>{})
 const g=await graph.evaluate(g=>({
  nodes:[...g.querySelectorAll(".netVertex")].map(e=>({key:e.dataset.key,name:e.querySelector(".netLabel b").textContent})),
  edges:[...g.querySelectorAll(".netWires path[data-route]")].map(e=>({from:e.dataset.from||"",to:e.dataset.to||e.dataset.peer,route:e.dataset.route,note:e.textContent,drawn:!!e.getAttribute("d")})),
  summary:g.querySelector(".netTop small").textContent
 }))
 const key=k=>!k?phone.mapId:k.startsWith("via-")?k.slice(4):phone.peers.find(p=>p.node===k).mapId
 const model={start,end,summary:g.summary,nodes:g.nodes.map(n=>({...n,mapId:key(n.key)})),edges:g.edges.map(e=>({...e,from:key(e.from),to:key(e.to)}))}
 await writeFile(path+"/rendered.json",JSON.stringify(model,null,2))
 await page.screenshot({path:path+"/topology.png"})
 assert.equal(model.nodes.length,views.length)
 assert.deepEqual(new Set(model.nodes.map(n=>n.mapId)),new Set(views[0].vertices))
 assert.equal(model.edges.length,expect.size)
 assert.deepEqual(new Set(model.edges.map(e=>edge(e.from,e.to))),expect)
 assert.ok(model.edges.every(e=>e.route==="direct"&&e.drawn))
 assert.ok(g.edges.filter(e=>e.from).every(e=>e.note.includes("报告")&&e.note.includes("秒前")))
 await page.click('[data-ui="paths"]')
 await page.locator(".routeSummary").waitFor()
 await page.screenshot({path:path+"/sources.png"})
 await page.click('#sheetTop [data-ui="close"]')
 await page.click('.netVertex[data-key^="via-"] button.netMachine')
 assert.equal(await page.locator('.netFoot [data-ui="desk"]').count(),0)
 await page.evaluate(()=>{
  const p=window.projection
  p.topology=p.topology.slice(0,1)
  p.peers=p.peers.slice(0,1)
  p.peers[0].connected=false
  p.peers[0].online=true
  p.peers[0].route="available"
  window.syncProjection()
 })
 await page.waitForFunction(()=>document.querySelectorAll(".netVertex").length===2&&document.querySelectorAll(".netWires path[data-route]").length===0,null,{timeout:10000})
 console.log(`PASS APK map, ${views.length} unique vertices, ${expect.size} proven links, source and age, expiration and standby`)
 page.setDefaultTimeout(6000)
 await page.evaluate(()=>{
  const v=window.mobileFixture
  v.devices.a={id:"a",name:"Harbor",online:true}
  v.identities.pc="a"
  const state={revision:3,term:1,coordinator:"pc",phase:"blocked",stamp:"r3",editable:true,creator:true,resumable:true,control:true,redo:{s:true}}
  const task={updated:Date.now(),id:"t",kind:"计划",phase:"待处理",title:"交付验证",steps:[{name:"评审",id:"s",state:"failed",actor:"Harbor",status:"未完成",identity:"pc",deps:[]}]}
  v.plans={t:state}
  v.view.tasks=[task]
  window.taskReceipt={task,state,proofs:{s:{kind:"verify",partial:"评审暂未通过"}}}
  window.syncProjection()
 })
 await page.click('#handNav [data-value="tasks"]')
 await page.click('[data-ui=task]')
 await page.locator(".stepDetail").getByText("评审暂未通过").waitFor()
 await page.click('[data-ui=redo]')
 await page.fill("#redoText","重新验证")
 await page.click('[data-ui=submitRedo]')
 await page.waitForFunction(()=>!!window.redoEnvelope)
 const edit=JSON.parse(await page.evaluate(()=>JSON.stringify(window.redoEnvelope)))
 assert.ok(edit.key&&edit.revision===3&&edit.term===1&&edit.coordinator==="pc"&&edit.id==="t"&&edit.step==="s"&&edit.text==="重新验证")
 await page.evaluate(()=>{
  const {task,state}=window.taskReceipt
  Object.assign(state,{phase:"completed",revision:4,stamp:"wait",redo:{},detailDigest:"pending"})
  task.answer="仅为摘要"
  task.steps[0].state="completed"
  task.steps[0].status="已完成"
  window.syncProjection()
 })
 await page.getByText("同步完整详情中",{exact:false}).waitFor()
 assert.equal(await page.locator(".report,.deliveryFile").count(),0)
 await page.evaluate(()=>{
  const v=window.taskReceipt
  Object.assign(v.state,{stamp:"downloading",detailDigest:"",pendingFiles:true})
  v.proofs.s={kind:"files",files:["index.html"],digest:"1".repeat(64)}
  window.syncProjection()
 })
 await page.locator(".phoneDelivery").getByText("等待同步",{exact:false}).waitFor()
 assert.equal(await page.locator(".deliveryFile").count(),0)
 await page.evaluate(()=>{
  const v=window.taskReceipt
  Object.assign(v.state,{stamp:"ready",pendingFiles:false})
  v.proofs.s.saved=true
  v.task.answer="已验证"
  window.syncProjection()
 })
 await page.click(".deliveryFile")
 await page.locator("#receiptPreview pre").getByText("<h1>验收</h1>").waitFor()
 assert.equal(await page.locator("#receiptPreview h1").count(),0)
 assert.equal(await page.locator("[data-ui=exportPlan]").count(),1)
 console.log("PASS APK redo binding, detail progress, local file readiness and inert preview")
 await page.click("#sheetTop [data-ui=close]")
 await page.evaluate(()=>{
  const v=window.taskReceipt
  Object.assign(v.proofs.s,{saved:false,sourceGone:true,files:["index.html","notes.md"],missing:["notes.md"]})
  Object.assign(v.state,{stamp:"lost",outputs:{s:v.proofs.s}})
  window.mobileFixture.view.messages=[{id:"pair",role:"assistant",text:"已恢复正文",planId:"t",planPhase:"completed",at:Date.now()}]
  window.syncProjection()
 })
 await page.locator(".phoneDelivery").getByText("源件已移除",{exact:false}).waitFor()
 for(const group of [".phoneDelivery","#messages"]){
  if(group==="#messages")await page.click('#handNav [data-value="chat"]')
  const box=page.locator(group)
  const toggle=box.locator("button[data-filegroup]")
  await toggle.waitFor()
  assert.equal(await box.locator(".deliveryFile:visible").count(),0)
  await toggle.click()
  await box.getByText("notes.md · 本机缺件").waitFor()
  assert.equal(await box.locator(".deliveryFile:visible").count(),1)
  await toggle.click()
  assert.equal(await box.locator(".deliveryFile:visible").count(),0)
 }
 await page.click("#messages button[data-filegroup]")
 await page.click("#messages .deliveryFile")
 await page.locator("#receiptPreview pre").getByText("<h1>验收</h1>").waitFor()
 assert.equal(await page.locator("[data-ui=exportPlan]").count(),1)
 console.log("PASS APK chat and task file groups, missing copy, source removed, surviving preview and export action")
}