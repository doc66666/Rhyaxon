// Packaged desktop acceptance. Four independent state directories and a private
// loopback lighthouse. No live desktop, credentials, enrollment or paid API.
import { chromium } from "playwright-core"
import { spawn, execFileSync } from "node:child_process"
import { once } from "node:events"
import { mkdtemp, mkdir, rm, readFile, writeFile } from "node:fs/promises"
import { tmpdir } from "node:os"
import { resolve } from "node:path"
import { createServer } from "node:http"
import { setTimeout as sleep } from "node:timers/promises"
import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
const v6=process.argv.includes("--ipv6")
const root=await mkdtemp(resolve(tmpdir(),"rhyax-lab-"))
const out=resolve(".local/desktop-check",new Date().toISOString().replace(/[:.]/g,"-"))
await mkdir(out,{recursive:true})
const home=resolve(".local/clients/windows-amd64"),light=resolve(root,"isolated-light.exe")
const app=process.argv.includes("--desktop") ? resolve(".local/desktop-build/app/rhyaxon-node.exe") : resolve(home,"rhyaxon.exe")
const children=[],log=[],errors=[]
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX|OPENAI|DEEPSEEK)/i.test(k)))
const options={windowsHide:true,env,stdio:"ignore"}
const roleNames=["A · 主工作台","B · 课程资料","C · 代码与复核","D · 数据分析"]
const tag=randomUUID()
let calls=0,browser
const stub=createServer(async(req,res)=>{
 if(req.headers.authorization!=="Bearer "+tag){res.writeHead(401);res.end();return}
 if(req.url==="/models")return res.end(JSON.stringify({data:[{id:"demo-model"}]}))
 if(req.url==="/chat/completions"){
   let data=""
   for await(const c of req)data+=c
   if(JSON.parse(data).model==="demo-model")calls++
   return res.end(JSON.stringify({choices:[{message:{role:"assistant",content:"已收到本机设置验证"}}]}))
 }
 res.writeHead(404);res.end()
})
async function listen(s){s.listen(0,"127.0.0.1");await once(s,"listening");return s.address().port}
async function port(){const s=createServer(),p=await listen(s);await new Promise(r=>s.close(r));return p}
function launch(exe,args){const p=spawn(exe,args,options);children.push(p);return p}
async function stop(p){if(p.exitCode===null&&p.signalCode===null){const ended=once(p,"exit");p.kill();await ended}}
const elapsed=Date.now()
function record(step,detail){const at=Math.round((Date.now()-elapsed)/1000);log.push({step,at,detail});console.log(at,step,JSON.stringify(detail))}
async function until(fn,limit=35000){
 const start=Date.now()
 while(Date.now()-start<limit){if(await fn())return;await sleep(500)}
 throw Error("timeout: "+fn.toString().slice(0,100))
}
const nodes=[]
async function client(i){
 const dir=resolve(root,"client"+i),p=await port(),url="http://127.0.0.1:"+p
 await mkdir(dir,{recursive:true})
 const proc=launch(app,["-node","auto","-workspace",dir,"-state",resolve(dir,"state.json"),"-port",String(p),"-mesh-udp","127.0.0.1:0",...(v6?["-mesh-udp6","[::1]:0"]:[]),"-mesh-stun","127.0.0.1:1","-mesh-lighthouse",resolve(root,"light/lighthouse.json")])
 await until(async()=>{if(proc.exitCode!=null)throw Error("startup "+i+" exit "+proc.exitCode);return fetch(url).then(r=>r.ok,()=>false)})
 const post=async(data,path="/api/station")=>{
   const r=await fetch(url+path,{method:"POST",headers:{"Content-Type":"application/json","Origin":url,"X-Rhyaxon-Local":"settings"},body:JSON.stringify(data)})
   if(!r.ok)throw Error(path+" "+r.status+" "+(await r.text()).slice(0,60))
   return r.json()
 }
 nodes[i]={dir,proc,url,post,net:()=>post({op:"network",id:"visible"})}
 return nodes[i]
}
async function snapshot(step){
 const views=await Promise.all(nodes.map(n=>n.net()))
 const detail=views.map(n=>({names:n.topology?.map(r=>r.name||"?").sort(),routes:n.peers.map(p=>p.route).sort(),family:n.peers.map(p=>p.directFamily||"-"),edges:n.topology?.map(r=>r.links?.length||0).sort()}))
 record(step,detail)
 return views
}
function complete(n,i){return n.peers.length===(i?1:3)&&n.peers.every(p=>p.online&&p.displayName)&&n.topology?.length===4&&roleNames.every(name=>n.topology.some(r=>r.name===name))}
async function all(){return (await Promise.all(nodes.map(n=>n.net()))).every(complete)}
async function pageFor(i){
 const page=await browser.newPage({viewport:{width:1440,height:940}})
 page.on("pageerror",e=>errors.push(e.message))
 page.setDefaultTimeout(12000)
 await page.goto(nodes[i].url)
 await sleep(600)
 if(await page.locator('#station[open]').count())await page.keyboard.press("Escape")
 return page
}
async function screenshot(page,name){
 await page.screenshot({path:resolve(out,name+".png")})
}
async function modelTest(){
 const b=nodes[1],local="/api/local-model"
 const page=await pageFor(1)
 try {
 await page.locator("#firstModel").waitFor()
 await screenshot(page,"home")
 await page.fill("#input","保留这份草稿")
 await page.locator("#send").click()
 const form=page.locator("#providerForm")
 const key=form.locator("[name=key]"),keyState=form.locator("#providerKeyState")
 const assertMasked=async()=>{
   await keyState.waitFor()
   assert.match(await keyState.innerText(),/已配置/)
   assert.equal(await key.inputValue(),"")
   assert.match(await key.getAttribute("placeholder"),/^•{6,}/)
 }
 await form.waitFor()
 assert.equal(await page.inputValue("#input"),"保留这份草稿")
 assert.ok(!await form.locator("[name=base]").isVisible())
 assert.ok(await form.locator("[name=key]").isVisible())
 await form.locator('[name="provider"]').selectOption("OpenAI")
 assert.match(await form.locator("#providerTarget").innerText(),/api\.openai\.com/)
 await sleep(350)
 await screenshot(page,"model-preset")
 await form.locator("[name=key]").fill("local-test-only")
 await form.locator('[name="provider"]').selectOption("custom")
 assert.equal(await form.locator('[name="key"]').inputValue(),"")
 assert.ok(await form.locator("[name=base]").isVisible())
 const base="http://127.0.0.1:"+await listen(stub)
 await form.locator('[name="base"]').fill(base)
 await form.locator('[name="name"]').fill("demo-model")
 await form.locator('[name="save"]').check()
 await screenshot(page,"model")
 await form.locator('[name="key"]').fill(tag)
 await form.locator('[data-model=check]').click()
 await page.getByText(/目录中有指定模型/).waitFor()
 await form.locator('button[type=submit]').click()
 await page.getByText(/配置已应用/).waitFor()
 await page.locator("#firstModel").waitFor({state:"hidden"})
 await assertMasked()
 await screenshot(page,"model-applied")
 await page.keyboard.press("Escape")
 await page.locator("#panel").waitFor({state:"hidden"})
 await page.click("header [data-act=settings]")
 await page.click("#panel nav [data-act=settingTab][data-id=provider]")
 await assertMasked()
 await form.locator("[name=base]").fill(base+"/other")
 assert.ok(await keyState.isHidden())
 assert.ok(!/•/.test(await key.getAttribute("placeholder")))
 await form.locator("[name=provider]").selectOption("OpenAI")
 assert.ok(await keyState.isHidden())
 await form.locator("[name=provider]").selectOption("custom")
 await assertMasked()
 await form.locator("[name=effort]").selectOption("low")
 await form.locator("[data-model=check]").click()
 await page.getByText(/目录中有指定模型/).waitFor()
 await form.locator("button[type=submit]").click()
 await page.getByText(/配置已应用/).waitFor()
 await assertMasked()
 assert.equal(await page.inputValue("#input"),"保留这份草稿")
 assert.equal(calls,0)
 const status=await b.post({action:"status"},local)
 assert.ok(status.saved&&status.keyRef&&status.config.effort==="low"&&!JSON.stringify(status).includes(tag))
 assert.equal((await fetch(b.url+local,{method:"POST",body:"{}"})).status,403)
 for(const path of ["/api/flows","/api/state"])assert.ok(!(await (await fetch(b.url+path)).text()).includes(tag))
 assert.ok(!(await readFile(resolve(b.dir,"state.json.provider"))).includes(tag))
 await b.post({op:"chat",text:"你好，请回复收到。"},"/api/command")
 await until(()=>calls>0)
 await until(async()=>(await (await fetch(b.url+"/api/state")).text()).includes("已收到本机设置验证"))
 record("B masked settings + catalog + edit without re-entry + chat",{calls})
 }catch(e){await screenshot(page,"model-error");throw e}finally{await page.close()}
}
try{
 console.log(out)
 const address="127.0.0.1:"+await port(),state=resolve(root,"light")
 // Pair return is part of the lighthouse protocol. Never test today's client
 // against an arbitrary cached binary or silently supply a manual receipt.
 execFileSync("go",["build","-tags=mesh","-o",light,"./cmd/lighthouse"],{...options,stdio:"inherit"})
 execFileSync(light,["-init",address,"-state",state],options)
 // The lighthouse's TCP-only flag disables its UDP observations. Peers
 // on loopback still exchange ICE host candidates and should upgrade.
 // TestLighthouseStrictNATFailover separately forces a relay-only network.
 const udpObservation=process.argv.includes("--udp")&&!v6
 const family=v6?"IPv6":"IPv4"
 const connected=(n,i)=>complete(n,i)&&n.peers.every(p=>p.route==="direct"&&p.directFamily===family)
 const startLight=()=>launch(light,["-listen",address,"-state",state,...(udpObservation?[]:["-tcp-only"])])
 const beacon=startLight()
 const a=await client(0)
 await a.post({mode:"create"},"/api/enroll")
 browser=await chromium.launch({channel:"chrome",headless:true})
 if(!process.argv.includes("--short")){
   const solo=await pageFor(0)
   let reads=0
   solo.on("request",req=>{
     if(req.url().endsWith("/api/flows") || req.url().endsWith("/api/station") && req.postDataJSON()?.op==="network")reads++
   })
   await sleep(12000)
   record("solo idle reads in 12s",reads)
   assert.ok(reads>=2 && reads<=6)
   await solo.close()
 }
 const invitation=await a.post({op:"inviteOwn"})
 for(let i=0;i<4;i++){
  const n=nodes[i]||await client(i)
  if(i){
   if(i===1 && process.argv.includes("--interrupt")){
     // No manual fallback: the browser must deliver the same signed reply
     // after an outage, without a second enrollment or a copied response.
     const p=await browser.newPage()
     try {
       await p.goto(n.url)
       await p.fill("#invitation",JSON.stringify(invitation))
       await stop(beacon)
       await p.click("#join")
       await p.locator("#reply").waitFor()
       const before=await n.post({op:"network"})
       assert.equal(before.peers.length,1)
       assert.equal(await a.post({op:"invitePending",id:invitation.id}),true)
       startLight()
       await p.locator("#firstModel").waitFor({timeout:22000})
       await until(async()=>(await a.post({op:"network"})).peers.length>=i)
       assert.equal((await n.post({op:"network"})).peers[0].node,before.peers[0].node)
       record("automatic recovery after lighthouse restart",i)
     }finally{await p.close()}
   }else{
     const member=await n.post({mode:"join",invitation},"/api/enroll")
     assert.ok(!member.acceptance,"automatic receipt failed on "+i)
   }
   assert.equal(await a.post({op:"invitePending",id:invitation.id}),true)
   assert.equal((await a.post({op:"network"})).peers.length,i)
   record("automatic receipt",i)
  }
  const {scan,draft}=await n.post({op:"profile.review"})
  await n.post({op:"profile.save",payload:{scan,draft:{...draft,name:roleNames[i]}}})
 }
 record("four enrolled, no page open",{family,udpObservation})
 await sleep(3000)
 await snapshot("first observation")
 await until(all,30000)
 await until(async()=> (await Promise.all(nodes.map(n=>n.net()))).every(connected))
 await snapshot("converged")
 if(!process.argv.includes("--short")){
  await sleep(66000)
  const idle=await snapshot("idle 66s, no page open")
  assert.ok(idle.every(connected))
 }
 for(let i=0;i<4;i++){
  const page=await pageFor(i)
  try{
   await page.click('#dockTabs [data-value="network"]')
   await page.waitForFunction(()=>document.querySelectorAll(".netMachine").length===4)
   await sleep(650)
   const text=await page.locator("body").innerText()
   assert.ok(!/[ud]-[0-9a-f]{32}/.test(text),"raw identity on screen")
   const labels=await page.locator(".netMachine").allTextContents()
   for(const name of roleNames)assert.ok(labels.some(s=>s.includes(name)),name+" missing on "+i)
   const edges=await page.locator(".netWires > path[data-peer][d], .netWires > path[data-from][d]").count()
   assert.equal(await page.locator(".netWires > path[data-from][d]").count(),i?2:0)
   assert.equal(edges,3)
   await screenshot(page,roleNames[i][0]+"-map")
   if(i===0){
     let fail=true
     await page.route("**/api/flows",route=>fail?route.abort():route.continue())
     await page.route("**/api/station",route=>fail && route.request().postDataJSON()?.op==="network"?route.abort():route.continue())
     await page.waitForFunction(()=>document.querySelectorAll("#peers .peer[data-online=false]").length===3)
     assert.equal(await page.locator(".netMachine").count(),4)
     assert.equal(await page.locator(".netMachine").filter({hasText:"已直连"}).count(),0)
     fail=false
     await page.waitForFunction(()=>document.querySelectorAll("#peers .peer[data-online=true]").length===3)
     record("local read failure retained names and recovered",true)
     await page.click('#dock [data-ui="collapse"]')
     await page.click('#channels [data-ui="deskManage"]')
     await page.locator('#deskPermissions').filter({hasText:roleNames[3]}).waitFor()
     for (const name of roleNames.slice(1)) {
       for(const scope of ["#deskPermissions","#recipient","#leader","#projectBackup"])
         assert.ok((await page.locator(scope).textContent()).includes(name),scope+" missing "+name)
     }
     assert.equal(await page.locator("#planGoal,#planChoices,#profileTools,#matchNodes").count(),0)
     assert.ok(await page.locator("#shareProgress").isHidden())
     await sleep(250)
     await screenshot(page,"device-names")
     await page.click("#closeStation")
     await page.fill("#input","检查课程资料中的关键结论")
     for(const mode of ["swarm","plan","project","device"]){
       await page.selectOption("#execScope",mode)
       assert.equal(await page.inputValue("#input"),"检查课程资料中的关键结论")
       assert.ok(await page.isHidden("#station"))
       assert.equal(await page.isVisible("#workMode"),mode==="device")
     }
     assert.equal(await page.locator("#channelsList .deviceChannel").count(),3)
     for(const name of roleNames.slice(1))
       assert.equal(await page.locator("#channelsList .channel").filter({hasText:name}).count(),1)
     await screenshot(page,"chat")
     await page.click('#dockTabs [data-value="transfers"]')
     await page.locator("#transferTo").waitFor()
     assert.ok(await page.locator("#dockBody").evaluate(el=>el.clientHeight>innerHeight*.7))
     assert.ok(!await page.isVisible("#station"))
     const picker = page.waitForEvent("filechooser")
     const recipient=await page.locator("#transferTo option").filter({hasText:roleNames[1]}).getAttribute("value")
     await page.selectOption("#transferTo",recipient)
     await (await picker).setFiles({name:"课程目录.txt",mimeType:"text/plain",buffer:Buffer.from("local fixture")})
     await page.locator('#dockBody [data-ui="revoke"]').first().waitFor()
     await screenshot(page,"transfers")
     await page.keyboard.press("Escape")
     assert.equal(await page.inputValue("#input"),"检查课程资料中的关键结论")
     record("named recipients, composer modes, full workspace and direct upload",true)
   }
   record("render "+roleNames[i][0],{labels:labels.map(s=>s.trim()),edges})
  }catch(e){await screenshot(page,"error-"+i);throw e}finally{await page.close()}
 }
 await modelTest()
 const b=nodes[1]
 await stop(b.proc)
 await until(async()=> (await a.net()).peers.some(p=>p.displayName===roleNames[1]&&!p.online),45000)
 await until(async()=> (await nodes[2].net()).topology?.some(r=>r.links?.some(l=>l.route==="offline")),35000)
 const away=await nodes[2].net()
 const label=away.topology.find(r=>r.name===roleNames[1])
 assert.ok(label&&!label.links?.length,"offline identity missing or still routing")
 assert.ok(away.topology.some(r=>r.links?.some(e=>e.to===label.id&&e.route==="offline")))
 record("B offline visible on C",true)
 const fresh=await client(1)
 const restored=await fresh.post({action:"status"},"/api/local-model")
 assert.ok(restored.saved&&restored.keyRef&&restored.config.name==="demo-model"&&restored.config.effort==="low")
 await until(all,50000)
 await until(async()=>{
  const nets=await Promise.all(nodes.map(n=>n.net()))
  return nets.every((n,i)=>connected(n,i)&&n.topology.every(r=>r.links?.length&&r.links.every(e=>e.route==="direct")))
 },45000)
 await snapshot("B reconnected, same state")
 await fresh.post({op:"chat",text:"你好。"},"/api/command")
 await until(()=>calls>=2)
 await until(async()=>{
  try {await fresh.post({action:"clear"},"/api/local-model");return true}
  catch(e){if(!e.message.includes("正在执行"))throw e;return false}
 })
 const cleared=await fresh.post({action:"status"},"/api/local-model")
 assert.ok(!cleared.saved&&!cleared.keyRef)
 assert.deepEqual(errors,[])
 record("passed",{calls})
} catch(e){
 record("failure",e.message)
 if(nodes.length)await snapshot("failure diagnostics").catch(()=>{})
 throw e
}finally{
 await writeFile(resolve(out,"results.json"),JSON.stringify(log,null,2))
 await browser?.close()
 stub.close()
 await Promise.all(children.map(stop))
 await rm(root,{recursive:true,force:true,maxRetries:4,retryDelay:300})
}
