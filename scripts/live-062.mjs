// Black-box Windows acceptance: bootstrap isolated profiles, then interact
// with the shipped WebView2 composer. Never submit tasks via HTTP fixtures.
import {chromium} from "playwright-core"
import {spawn,execFileSync} from "node:child_process"
import {mkdtemp,writeFile,appendFile,mkdir,readFile,stat} from "node:fs/promises"
import {resolve,join} from "node:path"
import {createSocket} from "node:dgram"
import {createServer} from "node:net"
import {createHash,randomBytes} from "node:crypto"
import {setTimeout as sleep} from "node:timers/promises"
import assert from "node:assert/strict"
const resume=process.argv.includes("--resume")
const previous=resume?JSON.parse(await readFile(resolve(process.argv[process.argv.indexOf("--resume")+1]),"utf8")):null
if(resume)assert(/^desktop-[a-zA-Z0-9]{6}$/.test(previous.folder)&&/^accept-[0-9a-f]{12}$/.test(previous.profile)&&/^127\.0\.0\.1:\d+$/.test(previous.address))
const root=resume?resolve(process.argv[2],previous.folder):await mkdtemp(resolve(process.argv[2],"desktop-"))
const bin=resolve(process.argv[3]), light=resolve(process.argv[2],"lighthouse.exe")
const key=process.env.RHYAX_API_KEY,model=process.env.RHYAX_MODEL,live=process.argv.includes("--live")
delete process.env.RHYAX_API_KEY
const env={...process.env}
for(const k of ["RHYAX_MODEL","OPENAI_API_KEY","DEEPSEEK_API_KEY","RHYAX_BASE_URL"])delete env[k]
assert(key&&model)
const children=[],runId=previous?.profile??"accept-"+randomBytes(6).toString("hex")
const authRoot=join(env.APPDATA,"Rhyaxon","Profiles","profile-"+runId)
const opts={cwd:root,windowsHide:true,env}
const hash=b=>createHash("sha256").update(b).digest("hex")
const log=async(step,data={})=>{
 const row={at:new Date(),step,...data}
 console.log(JSON.stringify(row))
 await appendFile(join(root,"timeline.jsonl"),JSON.stringify(row)+"\n")
}
const save=(name,data)=>writeFile(join(root,name+".json"),JSON.stringify(data,null,2))
const port=async()=>{const s=createServer();await new Promise(r=>s.listen(0,"127.0.0.1",r));const p=s.address().port;await new Promise(r=>s.close(r));return p}
const wait=async(fn,label,timeout=60000)=>{
 const start=Date.now()
 do{const value=await fn();if(value)return value;await sleep(400)}while(Date.now()-start<timeout)
 throw Error("timeout "+label)
}
function launch(exe,args,options={}){
 const p=spawn(exe,args,{...opts,...options,stdio:["ignore","ignore","pipe"]})
 children.push(p)
 p.stderr.on("data",b=>appendFile(join(root,p.pid+".log"),b))
 return p
}
let browser,page,a,b,c,networkCode
const nodes=[]
async function connect(n,url,name){
 assert.match(url,/^http:\/\/127\.0\.0\.1:\d+$/)
 const work=resolve(root,"workspace"+n)
 await mkdir(work,{recursive:true})
 const api=async(path,body)=>{
  if(path==="/api/command")assert.equal(body.op,"workspace")
  if(path==="/api/station")assert.equal(body.op,"desk.choose")
  const r=await fetch(url+path,{redirect:"error",headers:{Origin:url,"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},method:body?"POST":"GET",body:body&&JSON.stringify(body),signal:AbortSignal.timeout(60000)})
  if(!r.ok)throw Error(path+" "+(body?.op||"")+" "+r.status+" "+(path.includes("model")?"model config failed":(await r.text()).slice(0,120)))
  const text=await r.text()
  return text?JSON.parse(text):{}
 }
 const setup=(op,args)=>api("/api/setup",{op,...args})
 await wait(()=>fetch(url+"/").then(r=>r.ok).catch(()=>false),"backend")
 if(!resume)await setup("register",{address,code:ticket})
 await api("/api/local-model",{action:"apply",name:model,base:"https://api.openai.com/v1",protocol:"responses",effort:"high",key,save:false})
 let v
 if(resume){
   const setupState=await setup("status")
   assert(setupState.done,"profile not joined")
   v=await api("/api/flows")
   assert(v.node.endsWith(previous.ids[n]),"changed identity")
 }else{
 if(!n){const v=await setup("create",{name:"潮生协作实测"});networkCode=v.offer;assert(networkCode)}
 else await setup("join",{code:networkCode})
 v=await setup("finish",{draft:{name,role:["前端开发","独立验收","服务发布"][n],description:"开发与验证小型应用，运行 Node 脚本",tags:["node","coding","web"]}})
 if(!v.done) v=await wait(async()=>{const s=await setup("status");return s.done&&s},"join")
 if(!n)await api("/api/command",{op:"workspace",text:work})
 }
 const st=()=>api("/api/state"),flows=()=>api("/api/flows")
 const s=await st()
 assert.equal(resolve(s.workspace),work)
 const node={name,url,work,st,flows,api,id:v.node}
 nodes.push(node)
 await log(resume?"restored":"enrolled",{name,model:s.model,id:v.node.slice(-6)})
 return node
}
async function helper(n,name){
 const p=await port()
 const work=join(root,"workspace"+n)
 await mkdir(work,{recursive:true})
 launch(join(bin,"rhyaxon-node.exe"),["-setup-network","-node","auto","-port",String(p),"-state",join(root,n+".json"),"-workspace",work,"-mesh-udp","127.0.0.1:0"])
 return connect(n,"http://127.0.0.1:"+p,name)
}
async function dualPort(){
 for(;;){
  const p=await port(),s=createSocket("udp4")
  const ok=await new Promise(r=>{s.once("error",()=>r(false));s.bind(p,"127.0.0.1",()=>r(true))})
  s.close()
  if(ok)return p
 }
}
const state=join(root,"lighthouse"),address=previous?.address??"127.0.0.1:"+await dualPort()
if(!resume)execFileSync(light,["-state",state,"-init",address],opts)
const ticket=resume?"":execFileSync(light,["-state",state,"-invite"],opts).toString().trim()
async function open(){
 launch(light,["-state",state,"-listen",address])
 const debug=await port()
 const desktop=launch(join(bin,"Rhyaxon.exe"),["--profile",runId],{env:{...env,WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS:"--remote-debugging-port="+debug}})
 const endpoint="http://127.0.0.1:"+debug
 await wait(async()=>{if(desktop.exitCode!=null)throw Error("desktop exit "+desktop.exitCode);return fetch(endpoint+"/json/version").then(r=>r.ok).catch(()=>false)},"WebView2")
 browser=await chromium.connectOverCDP(endpoint)
 page=await wait(()=>browser.contexts().flatMap(c=>c.pages()).find(p=>p.url().startsWith("http://127.0.0.1:")),"workbench")
 const origin=new URL(page.url()).origin
 assert((await readFile(join(authRoot,"desktop.log"),"utf8")).includes(origin))
 page.on("pageerror",err=>log("page-error",{error:err.message.slice(0,180)}))
 a=await connect(0,origin,"工作笔记本")
 b=await helper(1,"云电脑")
 c=await helper(2,"云服务器")
 if(!resume)await writeFile(join(root,"resume.json"),JSON.stringify({folder:root.split(/[\\/]/).at(-1),profile:runId,address,ids:nodes.map(n=>n.id.slice(-6)),code}))
 if(resume)await wait(async()=>{const f=await a.flows();return f.desk.choice.node===c.id && f.desk.peers.filter(p=>p.allowed).length>=2},"same coordinator")
 else await wait(async()=>{try{const f=await a.flows();await a.api("/api/station",{op:"desk.choose",peer:c.id,afterSeq:f.desk.choice.version});return true}catch{return false}},"remote coordinator")
 await page.reload({waitUntil:"domcontentloaded"})
 await page.locator("#input").waitFor({state:"visible"})
 await sleep(2200)
 await log("desktop",{exe:hash(await readFile(join(bin,"Rhyaxon.exe"))),node:hash(await readFile(join(bin,"rhyaxon-node.exe"))),role:(await a.flows()).desk.choice.node.slice(-6)})
 await page.screenshot({path:join(root,resume?"restart.png":"desktop.png")})
}
const snap=async(label)=>{
 for(const [i,x] of nodes.entries()){
  const f=await x.flows(),s=await x.st()
  await save(label+"-"+i,{model:s.model,version:s.version,usage:s.usage,messages:s.messages,tasks:s.tasks,plans:f.plans})
 }
}
async function send(mode,text){
 await page.locator("#execScope").waitFor({state:"visible"})
 await page.locator("#execScope").selectOption(mode,{timeout:6000})
 await page.locator("#input").fill(text)
 await page.locator("#send").click({timeout:10000})
 await page.locator("#messages .mine .bubble").filter({hasText:text}).last().waitFor({timeout:20000})
 await log("composer",{mode,text})
}
const shots=name=>page.screenshot({path:join(root,name+".png")})
async function chat(text,has){
 await send("device",text)
 const answer=await wait(async()=>{
  const ms=(await a.st()).messages??[],id=ms.findLast(m=>m.role==="user"&&m.text===text)?.id
  return id&&ms.find(m=>m.replyTo===id)
 },"chat reply",180000)
 await log("chat-reply",{text:answer.text.slice(0,250),id:answer.id,replyTo:answer.replyTo})
 assert(!answer.failed&&answer.text.includes(has))
}
const code=previous?.code??"晴岚"+randomBytes(3).toString("hex").toUpperCase()
async function round(mode,question,label,concurrent=false){
 await send(mode,question)
 const user=await wait(async()=>((await a.st()).messages??[]).find(m=>m.text===question&&m.planId),"stored plan")
 const id=user.planId
 const bubble=page.locator('#messages article[data-plan="'+id+'"]')
 await bubble.first().waitFor()
 await shots(label+"-sent")
 const leader=mode==="swarm"?a:c
 let previous="",during
 const plan=await wait(async()=>{
  const v=(await leader.flows()).plans.find(p=>p.id===id)
  if(!v)return false
  const next=JSON.stringify(v)
  if(next!==previous){
    previous=next
    await appendFile(join(root,label+".jsonl"),JSON.stringify({at:new Date(),v})+"\n")
    await log(label,{id,state:v.state,phase:v.phase,round:v.round,last:v.events?.at(-1)?.slice(0,115)})
  }
  if(concurrent&&!during&&v.phase==="running"){
    during=chat("计划继续执行。单独告诉我，17 乘 23 等于多少？","391").then(async()=>{await shots(label+"-chat");return true}).catch(e=>({err:String(e)}))
  }
  if(["completed","failed","cancelled","blocked"].includes(v.phase)&&v.answer)return v
 },label+" terminal",2700000)
 await snap(label+"-terminal")
 if(during)assert.equal(await during,true)
 assert.equal(plan.phase,"completed",plan.answer.slice(0,160))
 assert(plan.answer.length>2)
 const copy=await wait(async()=>{
  const v=(await a.flows()).plans.find(p=>p.id===id)
  if(v?.phase!=="completed"||v.detailDigest||v.answer!==plan.answer)return false
  return Object.values(v.deliveries??{}).every(d=>!d.digest||d.folder)&&v
 },label+" materialized",120000)
 await wait(async()=>((await a.st()).messages??[]).some(m=>m.replyTo===user.id&&m.planId===id&&m.text),"reply link")
 await bubble.locator(".reply .md").waitFor()
 await shots(label+"-done")
 await page.reload({waitUntil:"domcontentloaded"})
 await bubble.locator(".reply .md").waitFor()
 assert.equal(await bubble.count(),2)
 const state=await a.st(),turn=state.messages.filter(m=>m.planId===id)
 assert.equal(turn.length,2)
 assert.equal(turn[1].replyTo,turn[0].id)
 assert(!turn[1].notice&&!turn[1].failed)
 assert.equal((state.tasks??[]).filter(t=>t.approval).length,0)
 assert(!plan.events.some(e=>e.includes("需要修订")||e.includes("等待确认")))
 for(const s of plan.steps){
    const accepted=plan.events.filter(e=>e.startsWith(s.id+" ")&&e.endsWith(" 接手"))
    assert(accepted.length<=1,"repeated execution: "+s.id)
 }
 assert.equal(plan.round,1)
 assert(!turn[1].text.includes("协作面板"))
 const files=[]
 for(const [step,d] of Object.entries(copy.deliveries??{})){
  assert.equal(d.digest,plan.deliveries[step].digest)
  for(const name of d.files??[]){
    const path=join(d.folder,name),buf=await readFile(path)
    files.push({step,name,path,bytes:buf.length,sha256:hash(buf)})
  }
 }
 await save(label+"-files",files)
 await snap(label+"-synchronized")
 await log("reloaded",{label,id,request:turn[0].id,answer:turn[1].id,chars:turn[1].text.length,files:files.length})
 return {files,plan,turn}
}
async function releaseTrial(){
 let first
 if(resume){
   const [event]= (await readFile(join(root,"timeline.jsonl"),"utf8")).trim().split("\n").map(JSON.parse).filter(r=>r.step==="reloaded"&&r.label==="blog")
   const plan=JSON.parse((await readFile(join(root,"blog.jsonl"),"utf8")).trim().split("\n").at(-1)).v
   const files=JSON.parse(await readFile(join(root,"blog-files.json"),"utf8"))
   const turn=(await a.st()).messages.filter(m=>m.planId===event.id)
   assert.equal(turn.length,2)
   assert.equal(turn[0].id,event.request)
   assert.equal(turn[1].id,event.answer)
   assert.equal(turn[1].replyTo,event.request)
   assert.equal(turn[1].text,plan.answer)
   assert.equal(await page.locator('#messages article[data-plan="'+plan.id+'"]').count(),2)
   await log("restarted",{id:plan.id,request:turn[0].id,answer:turn[1].id})
   first={files,plan,turn}
 }else first=await round("plan","沿用刚才的项目代号，做一个原生静态博客。云电脑负责开发，本机负责独立测试，云服务器负责发布。首页显示项目代号，收录《潮汐笔记》和《星空手记》两篇原创短文，各有独立 HTML 详情页，首页可以按标题搜索，找不到要有提示。开发交付实际网页，测试交付原文件和测试报告，发布到当前任务的 publish 目录，在回环地址临时起 HTTP 服务实测首页及两篇正文后关闭，交付发布目录和实测记录。答复说明代号和发布情况。","blog",true)
 assert.equal(first.plan.coordinator,c.id)
 assert.deepEqual(new Set(first.plan.steps.map(s=>s.node)),new Set([a.id,b.id,c.id]))
 assert(first.turn[1].text.includes(code))
 const html=first.files.filter(f=>/(^|[\\/])publish[\\/].*\.html$/i.test(f.name))
 assert(html.length>=3,"missing published pages")
 const publisher=first.plan.steps.find(s=>s.node===c.id&&first.files.some(f=>f.step===s.id&&f.name.endsWith("publish/index.html")))
 assert(publisher)
 const proof=first.plan.deliveries[publisher.id]
 assert(proof.checks?.some(line=>line.includes("exit 0")))
 for(const f of first.files.filter(f=>f.step===publisher.id&&f.name.startsWith("publish/"))){
   assert.equal(hash(await readFile(f.path)),f.sha256)
   for(const source of [a,b]){
     assert(first.files.some(r=>r.sha256===f.sha256&&first.plan.steps.some(s=>s.id===r.step&&s.node===source.id)))
   }
 }
 await log("published",{id:first.plan.id,kind:proof.kind,checks:proof.checks.length,pages:html.length})
 const second=await round("swarm","给刚才同代号的博客制作一份离线访问统计程序。请用 Node.js 按文章统计独立访客。刚才第一篇文章的读者依次是 A、B、A、C，第二篇为 A、B、B、D、E，机器人不计。自测重复、机器人和空列表，交付可运行程序与含项目代号、原文标题、各篇独立人数及全站独立人数的 JSON。答复列出代号、标题和数字。","visitors")
 assert(second.files.some(f=>/\.[cm]?js$/i.test(f.name))&&second.files.some(f=>/\.json$/i.test(f.name)))
 for(const v of [code,"潮汐笔记","星空手记","3","4","5"])assert(second.turn[1].text.includes(v),"missing "+v)
 const third=await round("plan","据前面的博客和访问统计做交付归档。工作笔记本制作 Markdown 交接清单，云电脑独立复算访客去重，核对两篇重合人数。交付清单和复核报告，最终答复注明项目代号、两篇标题、各篇独立访客数、重合人数及全站去重人数。","audit")
 assert(third.files.some(f=>/\.md$/i.test(f.name)))
 for(const v of [code,"潮汐笔记","星空手记","3","4","2","5"])assert(third.turn[1].text.includes(v),"missing "+v)
 await chat("之前三次协作一直使用的项目代号是什么？只答代号。",code)
 await shots("follow-up")
}
async function exercise(){
 await snap(resume?"after-restart":"before")
 if(resume){assert(live&&process.argv.includes("--release"));return releaseTrial()}
 if(!live)return
 await chat("这一批交付的项目代号是"+code+"。请只复述代号。",code)
 if(process.argv.includes("--release"))return releaseTrial()
 const first=await round("plan","沿用刚才的项目代号。本机负责开发离线订单看板，云电脑负责独立测试，云服务器负责发布。数据为东区甲店收款120元、甲店退款15元、西区乙店收款80元、乙店收款35元。用原生 HTML 展示代号、分区净额及总净额，提供区域切换。开发交付 index.html 和可复算的订单数据。测试实际运行校验、交付测试报告和原文件。发布到本轮目录 publish 下并实测读取发布页，不启动常驻服务。给我代号和结果。","orders",true)
 assert.equal(first.plan.coordinator,c.id)
 assert.deepEqual(new Set(first.plan.steps.map(s=>s.node)),new Set([a.id,b.id,c.id]))
 assert(first.turn[1].text.includes(code)&&first.turn[1].text.includes("220"))
 const html=first.files.find(f=>/(^|\/)publish\/index\.html$/i.test(f.name))
 assert(html,"no published page")
 const offline=await browser.contexts()[0].browser().version()
 const data=await readFile(html.path,"utf8")
 assert(data.includes(code))
 await log("publication",{sha:html.sha256,webview:offline,code})
 const second=await round("swarm","沿用同一项目代号。做一个离线可运行的 Node.js 库存核对程序。仓库初始 X 为50件，Y 为20件。X 先出库13再退货4，Y 先入库7再出库8。对重复的单据号只算一次，负库存必须拒绝并留下原因。交付程序、含重复和超额出库边界的自动测试以及库存结果 JSON，实际运行验证，最终回复注明代号和两种结余。","stock")
 assert(second.turn[1].text.includes(code)&&second.turn[1].text.includes("41")&&second.turn[1].text.includes("19"))
 assert(second.files.some(f=>/\.[cm]?js$/i.test(f.name))&&second.files.some(f=>/\.json$/.test(f.name)))
 const third=await round("plan","给刚才的同一个项目做一次交叉复核。本机按上面两项结果生成一份 Markdown 交接清单，列出项目代号、订单总净额、X 与 Y 库存和库存合计；云电脑用独立计算复核，交付清单和复核报告。最终答复给出关键数字。","handover")
 assert(third.files.some(f=>/\.md$/i.test(f.name)))
 for(const v of [code,"220","41","19","60"])assert(third.turn[1].text.includes(v),"missing "+v)
 await chat("之前三次协作一直使用的项目代号是什么？只答代号。",code)
 await shots("follow-up")
}
try{
 console.log(root)
 await open()
 await exercise()
 await log("pass")
} catch(e){
 await log("failed",{reason:String(e).replaceAll(key,"[redacted]").slice(0,350)})
 if(page&&await page.locator("#input").count().catch(()=>0))await page.screenshot({path:join(root,"error.png")}).catch(()=>{})
 process.exitCode=1
} finally{
 await snap(resume?"after-resume":"after").catch(()=>{})
 if(browser)await browser.close().catch(()=>{})
 for(const p of children.reverse())p.kill()
}
