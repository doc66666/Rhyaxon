// Exercise the compiled desktop client, with disposable identity and an offline model fixture.
import {chromium} from "playwright-core"
import {spawn} from "node:child_process"
import {mkdtemp, mkdir} from "node:fs/promises"
import {createServer} from "node:http"
import {once} from "node:events"
import {resolve} from "node:path"
import assert from "node:assert/strict"
const root=await mkdtemp(resolve(".local","schedule-"))
const binary=resolve(process.argv[2]||".local/clients/windows-amd64/rhyaxon.exe")
const clean={...process.env}
for (const key of Object.keys(clean))if(/^(RHYAX|OPENAI_|DEEPSEEK_)/i.test(key))delete clean[key]
const listen=async server=>{server.listen(0,"127.0.0.1");await once(server,"listening");return server.address().port}
const temporary=createServer()
const port=await listen(temporary)
await new Promise(done=>temporary.close(done))
const url="http://127.0.0.1:"+port
const errors=[]
const model=createServer(async(req,res)=>{
 if(req.method==="GET")return res.end('{"data":[]}')
 let raw=""
 for await(const b of req)raw+=b
 const payload=JSON.parse(raw)
 const text=payload.messages.at(-1).content
 const draft=text.match(/待确认草稿 (M\d+)/)?.[1]
 const fn=payload.tools?.find(t=>t.function?.name==="suggest_schedule")?.function
 const respond=msg=>{
  res.setHeader("Content-Type","text/event-stream")
  res.end("data: "+JSON.stringify({choices:[{delta:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]})+"\n\ndata: [DONE]\n\n")
 }
 const call=(name,args)=>respond({tool_calls:[{index:0,id:"request_1",type:"function",function:{name,arguments:JSON.stringify(args)}}]})
 const last=payload.messages.at(-1)
 if(!payload.tools){
  if(!text.includes("本轮不再调用工具")||!payload.messages.some(m=>m.content?.endsWith?.("解释一下这个词")))errors.push("wrong recovery context")
  return respond({content:"你指的是哪个词？"})
 }
 if(text.endsWith("解释一下这个词"))return call("fixture_unavailable",{})
 if(last.role==="tool" && payload.messages.at(-2).tool_calls?.[0]?.function?.name==="fixture_unavailable"){
  if(!text.includes("所选工具当前不可用"))errors.push("missing unavailable result")
  if(!fn || !payload.messages.some(m=>m.content?.endsWith?.("解释一下这个词")))errors.push("lost tool choice")
  return respond({content:"你指的是哪个词？"})
 }
 if(text.endsWith("上一次对话发生了什么"))return call("inspect_runtime",{})
 if(last.role==="tool"&&payload.messages.at(-2).tool_calls?.[0]?.function?.name==="inspect_runtime"){
  if(!text.includes("所选工具当前不可用")||!text.includes("近期对话异常"))errors.push("missing diagnostic")
  return respond({content:"上次工具不可用，随后改为追问。"})
 }
 if(last.role==="tool"){
  if(last.tool_call_id!=="request_1" || payload.messages.at(-2).tool_calls[0].function.name!=="list_capabilities")errors.push("lost tool result")
  return respond({content:"想查询哪个城市的天气？"})
 }
 if(text.endsWith("今天天气怎么样"))return call("list_capabilities",{})
 if(text.endsWith("帮我删除一个定时任务")){
  if(!fn?.parameters?.properties?.action||!text.includes("已登记"))errors.push("missing removal context")
  return call("suggest_schedule",{action:"remove"})
 }
 const initial=text.endsWith("的机票")||text.endsWith("一个新闻趣事")
 if(!fn?.parameters?.properties?.goal||(!initial&&(!draft||!text.includes("已登记"))))errors.push("missing schedule context")
 const args=initial?(text.endsWith("的机票")?{when:"每天 08:00",goal:"查询大连飞往郑州的机票"}:{when:"每天 09:00",goal:"查询一个新闻趣事"}):
  {draft,goal:text.endsWith("AI圈的")?"查一条 AI 圈新闻趣事":"",when:text.endsWith("每天")?"每天":"每天 09:00"}
 return call("suggest_schedule",args)
})
const modelPort=await listen(model)
const dir=resolve(root,"data")
await mkdir(dir)
const proc=spawn(binary,["-state",resolve(dir,"test.json"),"-workspace",dir,"-node","auto","-port",String(port)],{windowsHide:true,env:{...clean,RHYAX_BASE_URL:"http://127.0.0.1:"+modelPort,RHYAX_MODEL:"test"}})
proc.stderr.on("data",d=>process.stderr.write(d))
const browser=await chromium.launch({channel:"chrome",headless:true})
const p=await browser.newPage({viewport:{width:1330,height:840}})
p.on("pageerror",e=>errors.push(e.message))
p.setDefaultTimeout(12000)
console.log(root)
const capture=async name=>{await p.mouse.move(1,1);await p.waitForTimeout(400);await p.screenshot({path:resolve(root,name+".png")})}
const status=async()=> (await fetch(url+"/api/state")).json()
try{
 for(let n=0;n<100;n++){try{if((await fetch(url)).ok)break}catch{}await new Promise(r=>setTimeout(r,100))}
 const join=await fetch(url+"/api/enroll",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({mode:"create"})})
 assert(join.ok)
 await p.goto(url)
 await p.click("#firstCard")
 await p.locator("#cardName").waitFor()
 const menu=page=>p.click('#deviceMenu [data-page="'+page+'"]')
 await menu("pair")
 await capture("menu")
 await menu("vectorSettings")
 await p.locator("#embeddingInfo").waitFor()
 const sharing=p.locator("#gpuShare")
 if(await sharing.isVisible()){
  const initial=await sharing.getAttribute("aria-checked")
  await sharing.click()
  await p.locator('#gpuShare[aria-checked="'+String(initial!=="true")+'"]').waitFor()
  assert.equal((await(await fetch(url+"/api/flows")).json()).desk.vectors.sharing,initial!=="true")
 }
 if(process.argv.includes("--scan-gpu")){
  await p.click("#gpuScan")
  await p.waitForFunction(()=>document.querySelector("#gpuDevice").options.length>1)
  const choice=p.locator("#gpuDevice")
  await choice.selectOption({index:1})
  assert.equal(await choice.isEnabled(),true)
  console.log("Selected",await choice.locator("option:checked").textContent())
  assert.equal(await p.locator("#gpuToggle").getAttribute("aria-checked"),"false")
  assert.equal(await p.locator("#gpuSetup").isEnabled(),true)
 }
 await capture("gpu")
 for(const width of [1330,760,390]){
  await p.setViewportSize({width,height:840})
  for(const id of await p.locator("#deviceMenu button:visible").evaluateAll(bs=>bs.map(b=>b.dataset.page))){
   await menu(id)
   await p.locator("#"+id+".currentPage").waitFor()
   const overflow=await p.locator("#station").evaluate(d=>d.scrollWidth-d.clientWidth)
   if(overflow>1)errors.push([width,id,overflow])
  }
 }
 await p.setViewportSize({width:1330,height:840})
 await p.click("#closeStation")
 const send=async q=>{await p.fill("#input",q);await p.click("#send")}
 const timer=p.locator(".scheduleCard[data-kind=timer]")
 const confirm=()=>timer.locator('[data-act="yes"]').click()
 await send("每天早上八点查询大连飞往郑州的机票")
 await confirm()
 await timer.waitFor({state:"hidden"})
 await send("每天早上9点，查询一个新闻趣事")
 await timer.waitFor()
 for(const q of ["AI圈的","每天","就每天九点"]){
  const before=await timer.locator("form").getAttribute("data-schedule")
  await send(q)
  await p.locator('form[data-schedule="'+before+'"]').waitFor({state:"detached"})
  await timer.filter({hasText:"AI 圈新闻趣事"}).waitFor()
  assert.equal(await timer.count(),1)
 }
 await capture("conversation")
 const remove=p.locator(".inlineCard[data-kind=removeSchedule]")
 await send("帮我删除一个定时任务")
 await remove.waitFor()
 assert.equal(await remove.locator('input[type=radio]').count(),2)
 assert.equal(await remove.locator("input:checked").count(),0)
 assert.equal((await status()).timers.length,1)
 await capture("remove")
 await remove.locator("[data-act=no]").click()
 await remove.waitFor({state:"hidden"})
 assert.equal((await status()).timers.length,1)
 await timer.locator('[data-act="changeTime"]').click()
 await timer.locator('input[type="time"]').fill("09:30")
 await timer.getByText("预览").click()
 await timer.filter({hasText:"09:30"}).waitFor()
 await confirm()
 await timer.waitFor({state:"hidden"})
 const s=await status()
 assert.deepEqual(s.timers.map(t=>t.goal),["查询大连飞往郑州的机票","查一条 AI 圈新闻趣事"])
 assert.equal(new Date(s.timers[1].next).getMinutes(),30)
 await p.click('#schedule [data-ui=timer]')
 await p.fill('form[data-schedule] [name=goal]',"提醒我取快递")
 await p.click('form[data-schedule] [data-act=no]')
 await p.locator("form[data-schedule]").waitFor({state:"detached"})
 assert.equal((await status()).timers.length,2)
 await send("帮我删除一个定时任务")
 await remove.locator("label").filter({hasText:"AI 圈新闻趣事"}).click()
 assert.equal((await status()).timers.length,2)
 await remove.locator("button[type=submit]").click()
 await remove.waitFor({state:"hidden"})
 assert.deepEqual((await status()).timers.map(t=>t.goal),["查询大连飞往郑州的机票"])
 await send("今天天气怎么样")
 await p.getByText("想查询哪个城市的天气？",{exact:true}).first().waitFor()
 await capture("follow-up")
 await send("解释一下这个词")
 await p.getByText("你指的是哪个词？",{exact:true}).first().waitFor()
 await send("上一次对话发生了什么")
 await p.getByText("上次工具不可用，随后改为追问。",{exact:true}).first().waitFor()
 await capture("diagnosis")
 await send("帮我设定一个定时任务，一分钟以后执行，查询今天大连天气")
 await timer.waitFor()
 assert.equal(await timer.locator(".draftPreview strong").innerText(),"查询今天大连天气")
 await timer.locator('[data-act="changeTime"]').click()
 assert.equal(await timer.locator('[name="period"]').inputValue(),"延时一次")
 const duration=timer.locator('input[name="duration"]')
 assert.equal(await duration.inputValue(),"1")
 await duration.fill("2")
 await timer.locator(".draftEditor button.primary").click()
 await timer.locator(".draftPreview").filter({hasText:"2分钟后"}).waitFor()
 await p.locator("#schedule .pendingTime").filter({hasText:"2分钟后 · 确认后计时"}).waitFor()
 await capture("delay")
 await timer.locator('.draftPreview [data-act="no"]').click()
 await timer.waitFor({state:"hidden"})
 assert.equal((await status()).timers.length,1)
 assert.deepEqual(errors,[])
 console.log("PASS menu, sharing, multi-turn drafts, edit, confirm, cancel, remove, streamed read, unavailable tool and diagnosis",s.timers.map(t=>[t.when,t.goal]))
} catch(e) {
 await capture("failure")
 console.log(errors, (await status().catch(()=>({}))).messages?.slice(-3))
 throw e
} finally{await browser.close();proc.kill();model.close()}
