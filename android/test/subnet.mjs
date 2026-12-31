// USB integration: run the APK's node in a disposable phone directory.
// All registrations, desktop state and model responses are isolated.
import assert from "node:assert/strict"
import {spawn,execFileSync} from "node:child_process"
import {once} from "node:events"
import {mkdtemp,mkdir,writeFile,readFile} from "node:fs/promises"
import {createServer} from "node:http"
import {resolve} from "node:path"


assert.ok(process.argv[2] && process.argv[3], "Specify desktop node and lighthouse paths")
const bin=resolve(process.argv[2])
const folder=await mkdtemp(resolve(".local/phone-eval-"))
const running=[]
let plannerID="",workerID="",chat=0,profile=0,swarm=0,plan=0,steps=0
const mobile=[],responses=[]
let holdPlan=false
const server=createServer(async(req,res)=>{
 res.setHeader("Content-Type","application/json")
 if(req.method!=="POST")return res.end('{"data":[]}')
 let body=""
 req.setEncoding("utf8")
 for await(const part of req)body+=part
 const q=JSON.parse(body)
 if(q.model==="handset-responses"){
   responses.push(q);assert.equal(req.url,"/responses")
   assert.equal(req.headers.authorization,"Bearer mock-credential")
   assert.deepEqual(q.tools.map(t=>t.name),["list_devices","list_plans","list_notices"])
   return res.end(JSON.stringify({status:"completed",output:[{type:"message",role:"assistant",content:[{type:"output_text",text:"RESPONSES-OK"}]}]}))
 }
 if(q.model==="handset-only"){
  mobile.push(q)
  if(mobile.length===1)return res.end(JSON.stringify({choices:[{finish_reason:"tool_calls",message:{role:"assistant",content:"",tool_calls:[{id:"read1",type:"function",function:{name:"list_devices",arguments:"{}"}}]}}]}))
  return res.end(JSON.stringify({choices:[{finish_reason:"stop",message:{role:"assistant",content:q.messages.at(-1).content==="MOBILE-B"?"ANSWER-B":"ANSWER-A"}}]}))
 }
 if(process.env.HANDSET_FIELD){
   const {model}=await import(process.env.HANDSET_LOCALITY?"./locality.mjs":"./field.mjs")
   const out=await model(q).catch(e=>{console.log("model fixture error",e.message.slice(0,80));return {content:JSON.stringify({blocked:"fixture error"})}})
   return res.end(JSON.stringify({choices:[{finish_reason:out.tool_calls?"tool_calls":"stop",message:{role:"assistant",...out}}]}))
 }
 const prompt=JSON.stringify(q.messages)
 let content
 if(prompt.includes("将本子网可承接的工作")){profile++;content=JSON.stringify({answer:"文档核查"})}
 else if(prompt.includes("独立验收员")){
   const n=q.messages.filter(m=>m.role==="tool").length
   if(n<2){
    const test="import {mul} from './integration.test.mjs';import assert from 'node:assert/strict';assert.equal(mul(0,1),0);assert.equal(mul(-8,6),-48);console.log('checked integration file')"
    const args=n?{command:"node review.mjs"}:{path:"review.mjs",text:test}
    return res.end(JSON.stringify({choices:[{finish_reason:"tool_calls",message:{role:"assistant",tool_calls:[{id:"review"+n,type:"function",function:{name:n?"run_command":"write_file",arguments:JSON.stringify(args)}}]}}]}))
   }
   const out=q.messages.at(-1).content;console.log("independent review",out.slice(0,360))
   content=JSON.stringify({status:out.includes("checked integration file")&&!out.includes("ERR_ASSERTION")?"pass":"uncertain",evidence:"独立加载 integration.test.mjs 并检查测试结果",feedback:"请核对交付的测试文件"})
 }
 else if(prompt.includes("本次是离线 Node.js 工程")){
  const stage=q.messages.at(-1).content
  if(stage.includes('"integration":')){
   content=JSON.stringify(/pass 1/.test(q.messages.at(-1).content)?{answer:"PROJECT-OK"}:{blocked:"未通过集成"})
  }else{content=JSON.stringify({steps:[{id:"测试",node:prompt.includes(workerID)&&!stage.includes("correction")?workerID:plannerID,check:"PHONE-BUILD"}]})}
 }
 else if(prompt.includes("PHONE-BUILD")){
  if(q.messages.at(-1).role==="tool"){content="saved"}
  else {
   const body={path:"integration.test.mjs",text:"import test from 'node:test';import assert from 'node:assert/strict';export const mul=(x,y)=>x*y;test('demo',()=>assert.equal(mul(6,7),42))"}
   return res.end(JSON.stringify({choices:[{finish_reason:"tool_calls",message:{role:"assistant",tool_calls:[{id:"save",type:"function",function:{name:"write_file",arguments:JSON.stringify(body)}}]}}]}))
  }
 }
 else if(prompt.includes("你在同一用户的蜂群中负责")||prompt.includes("PHONE-SWARM")&&!prompt.includes("replyFormat")&&!prompt.includes("PHONE-PLAN")){swarm++;content=JSON.stringify({action:"complete",text:process.env.HANDSET_PEOPLE?"PHONE-RECEIPT":"SWARM-OK"})}
 else if(prompt.includes("PHONE-PLAN")&&prompt.includes("replyFormat")){
   plan++
   while(holdPlan&&!res.destroyed)await sleep(100)
   const qtext=q.messages.findLast(m=>m.role==="user").content
   const body=JSON.parse(qtext.slice(qtext.indexOf("{")))
   console.log("plan fixture",body.stage,"worker visible",prompt.includes(workerID),"tool reply",q.messages.at(-1).role)
   if(body.stage==="reconcile"){
     content=JSON.stringify({answer:JSON.stringify(body.results).includes("STEP-42")?"PLAN-OK":"PLAN-INCOMPLETE"})
     if(process.env.HANDSET_RECOVER)content=content.slice(0,-1)
   }
   else if(q.messages.at(-1).role!=="tool"&&!prompt.includes(workerID)&&q.tools?.some(t=>t.function?.name==="find_nodes")){
     return res.end(JSON.stringify({choices:[{finish_reason:"tool_calls",message:{role:"assistant",tool_calls:[{id:"find",type:"function",function:{name:"find_nodes",arguments:JSON.stringify({needs:["document.archive"]})}}]}}]}))
   }else {
     const node=prompt.includes(workerID)?workerID:prompt.includes(plannerID)&&!prompt.includes("指派 Worker")?plannerID:null
     content=JSON.stringify(node?{steps:[{id:"整理",node,delivery:process.env.HANDSET_MIXED==="yes"?undefined:"answer",check:"CHECK-SAMPLE "+(prompt.includes("指派 Worker")?"Worker 整理 PHONE-PLAN":"")}]}:{blocked:"未找到指定设备"})
   }
 }
 else if(prompt.includes("CHECK-SAMPLE")){steps++;content=JSON.stringify({status:"done",result:"STEP-42"})}
 else {chat++;content="PHONE-RECEIPT"}
 res.end(JSON.stringify({choices:[{finish_reason:"stop",message:{role:"assistant",content}}]}))
})
server.listen(0,"127.0.0.1")
await once(server,"listening")
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|HOME$|USERPROFILE$|APPDATA$|LOCALAPPDATA$|XDG_CONFIG_HOME$)/i.test(k)))
import {createInterface} from "node:readline"
import {randomBytes} from "node:crypto"
import {setTimeout as sleep} from "node:timers/promises"
const adb=(...args)=>execFileSync("adb",args,{encoding:"utf8",windowsHide:true}).trim()
const lab="/data/local/tmp/rhyaxon-test-"+randomBytes(12).toString("hex")
let sub="join",legacy=!!process.argv[4]
const light=resolve(process.argv[3])
const node=resolve(folder,"libhandset.so")
execFileSync("python",["-c","import sys,zipfile,pathlib;pathlib.Path(sys.argv[1]).write_bytes(zipfile.ZipFile('.local/clients/android/Rhyaxon-Android.apk').read('lib/arm64-v8a/libhandset.so'))",node],{windowsHide:true})
const site=resolve(folder,"lh")
const tmpPort=createServer()
tmpPort.listen(0,"127.0.0.1");await once(tmpPort,"listening")
const port=tmpPort.address().port
await new Promise(res=>tmpPort.close(res))
const address="127.0.0.1:"+port
const opts={encoding:"utf8",windowsHide:true,stdio:["ignore","pipe","pipe"]}
execFileSync(light,["-state",site,"-init",address],opts)
const code=execFileSync(light,["-state",site,"-invite"],opts).trim()
const lh=spawn(light,["-state",site,"-listen",address,"-tcp-only"],{windowsHide:true})
running.push(lh)
lh.stderr.on("data",b=>console.log("LH",b.toString().slice(0,60)))
const key=()=>randomBytes(16).toString("hex")
const tiny=Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+rCYkAAAAASUVORK5CYII=","base64")
async function pick(name,content,extra={}){
 const id=key(),path=resolve(folder,"pick-"+id),dest=lab+"/"+sub+"/pick-"+id
 await writeFile(path,content)
 await writeFile(path+".json",JSON.stringify({id,name,device:"local",bytes:Buffer.byteLength(content),...extra}))
 adb("push",path,dest);adb("push",path+".json",dest+".json")
 if(extra.pages){await writeFile(path+".0",tiny);adb("push",path+".0",dest+".0")}
 return id
}
async function office(ext,parts){
 const path=resolve(folder,"source."+ext)
 execFileSync("python",["-c","import sys,zipfile,json;z=zipfile.ZipFile(sys.argv[1],'w');[z.writestr(k,v) for k,v in json.loads(sys.argv[2]).items()];z.close()",path,JSON.stringify(parts)],opts)
 return pick("测试."+ext,await readFile(path))
}
async function pc(name,resume=false){
 const home=resolve(folder,name)
 await mkdir(home,{recursive:resume})
 const proc=spawn(bin,["-setup-network","-node","auto","-port","0","-state",resolve(home,"state.json"),"-workspace",home,"-mesh-udp","0.0.0.0:0","-mesh-udp6","[::]:0"],{windowsHide:true,env:{...env,RHYAXON_WINDOW:"1",HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home},cwd:home})
 running.push(proc)
 const url=await new Promise((ok,fail)=>{
   const t=setTimeout(()=>fail(Error("start timeout")),20000)
   proc.stdout.on("data",b=>{let found=String(b).match(/READY (http:\/\/127.0.0.1:\d+)/);if(found){clearTimeout(t);ok(found[1])}})
   proc.once("exit",()=>{clearTimeout(t);fail(Error("PC exit"))})
   proc.stderr.on("data",b=>{if(/panic:|fatal error|desk failed/.test(b))console.log("desktop runtime error",String(b).slice(0,140))})
 })
 async function post(path,obj){
   const res=await fetch(url+"/api/"+path,{method:"POST",headers:{"Content-Type":"application/json",Origin:url,"X-Rhyaxon-Local":"settings"},body:JSON.stringify(obj)})
   if(!res.ok)throw Error(path+" "+obj.op+" "+res.status+" "+(await res.text()).slice(0,86))
   return res.json()
 }
 const setup=(op,data={})=>post("setup",{op,...data})
 if(!resume)await setup("register",{address,code})
 await post("local-model",{action:"apply",name:"offline",base:"http://127.0.0.1:"+server.address().port,protocol:"chat",effort:"high",key:"",save:false})
 const finish=()=>setup("finish",{draft:{name,role:"验证",description:"测试",tags:["文档归档"]}})
 const action=(op,data={})=>post("station",{op,...data})
 const state=()=>fetch(url+"/api/flows").then(r=>r.json())
 return {setup,finish,action,state,url,proc,home}
}
let phone,seq=0
async function boot(){
 const proc=spawn("adb",["shell","-T","cd "+lab+" && mkdir -p "+sub+" && cd "+sub+" && HOME=$PWD TMPDIR=$PWD ../"+(legacy?"legacy.so":"libhandset.so")],{windowsHide:true})
 phone=proc
 proc.stderr.on("data",b=>console.log("mobile log",String(b).slice(0,650)))
 const lines=createInterface({input:proc.stdout})[Symbol.asyncIterator]()
 return async (action,data={})=>{
  proc.stdin.write(JSON.stringify({id:++seq,action,data})+"\n")
  const timeout=setTimeout(()=>proc.kill(),45000)
  const {value}=await lines.next().finally(()=>clearTimeout(timeout))
  if(!value)throw Error("phone connection closed "+action)
  const q=JSON.parse(value);if(q.error)throw Error(action+" "+data.op+" "+q.error)
  return q.value
 }
}
async function poll(fn,n=24){
 for(let i=0;i<n;i++){let v=await fn();if(v)return v;await sleep(550)}
 throw Error("timeout waiting for result")
}
async function shutdown(){
 if(!phone||phone.exitCode!==null)return
 const done=once(phone,"close")
 phone.stdin.end()
 await done
}
let reverse=false,created=false,modelReverse=false,secondPort=0
try{
 adb("shell","mkdir",lab);created=true
 if(legacy){
  const old=resolve(folder,"legacy.so")
  execFileSync("python",["-c","import sys,pathlib,zipfile;pathlib.Path(sys.argv[1]).write_bytes(zipfile.ZipFile(sys.argv[2]).read('lib/arm64-v8a/libhandset.so'))",old,process.argv[4]],opts)
  adb("push",old,lab+"/legacy.so")
  adb("shell","chmod","700",lab+"/legacy.so")
 }
 adb("push",node,lab+"/libhandset.so")
 adb("shell","chmod","700",lab+"/libhandset.so")
 adb("reverse","--no-rebind","tcp:"+port,"tcp:"+port);reverse=true
 adb("reverse","--no-rebind","tcp:"+server.address().port,"tcp:"+server.address().port);modelReverse=server.address().port
 if(process.env.HANDSET_FIELD){
  const {field}=await import("./field.mjs")
  await field({pc,boot,shutdown,poll,address,code,key,lab,sub,adb,folder,server})
 }else if(process.env.HANDSET_PEOPLE){
  const {checkPeople}=await import("./people.mjs")
  await checkPeople({pc,boot,shutdown,poll,address,code,key,pick,lab,sub,adb,legacyLamp:process.env.HANDSET_PEOPLE==="legacy"})
 }else if(process.env.HANDSET_HANDOVER){
  const first=await pc("FirstPC")
  const n=await first.setup("create",{name:"新子网"})
  await first.finish()
  const send=await boot()
  await send("init")
  await send("setup",{op:"register",address,code})
  await send("setup",{op:"join",code:n.offer})
  let current=await send("setup",{op:"finish",name:"手机"})
  if(current.waiting||current.pending)current=await send("setup",{op:"retry"})
  const status=()=>send("status",{device:"local"})
  const panel=async()=>(await send("panel",{device:"local",kind:"devices"})).result
  const info=()=>send("init")
  const change=(op,s,rest={})=>send("setup",{op,device:s.node,...rest})
  const old=await poll(async()=>(await info()).members?.find(m=>m.Pin&&m.Node!==current.node))
  await status()
  await change("remove",current,{peer:old.Node,pin:old.Pin})
  await poll(async()=>!(await first.setup("status")).done)
  for(const path of adb("shell","find",lab+"/"+sub,"-name","owner-desk.json").trim().split(/\s+/)){
   const book=JSON.parse(adb("shell","cat",path))
   console.log("After removal",book.Choice?.version,Object.keys(book.Departed||{}).length,Object.keys(book.Allow||{}).length)
  }
  const invite=await change("renew",current)
  const next=await pc("ReplacementPC")
  await next.setup("join",{code:invite.offer})
  await next.finish()
  await poll(async()=>{
   await status()
   const p=await panel(),r=await next.state()
   console.log("switch",p.leader===p.local,p.peers?.map(s=>[s.online,s.own,s.node===p.leader,s.profile.os]),r.desk.choice.version)
   return r.desk.choice.node===r.node&&r.desk.choice.version>0
  },20)
  console.log("PASS mobile handover to next eligible desktop")
 }else if(process.env.HANDSET_INVITE){
  const a=await pc("Desktop"),b=await pc("Guest")
  const n=await a.setup("create",{name:"受邀子网"})
  const own=(await a.finish()).node
  await b.setup("create",{name:"邀请子网"})
  const other=(await b.finish()).node
  const send=await boot()
  await send("init")
  await send("setup",{op:"register",address,code})
  await send("setup",{op:"join",code:n.offer})
  const first=await send("setup",{op:"finish",name:"手机"})
  if(!first.done)await send("setup",{op:"retry"})
  const device=await poll(async()=>Object.values((await send("status")).devices).find(t=>t.id!=="local"&&t.online)?.id)
  await poll(async()=> (await send("status",{device})).view?.studio,25)
  console.log("PASS authenticated PC view before invitation")
  const codeCard=await a.action("contacts.code",{id:own,material:"收件端"})
  const contact=await b.action("contacts.lookup",{id:other,material:codeCard.private.code})
  await b.action("contacts.add",{id:other,payload:contact})
  for(const kind of ["decline","accept"]){
   const goal="核对邀请 "+kind
   const id=await b.action("coop.start",{payload:{Mode:"simple",Goal:goal,Parties:[{Peer:own}]}})
   const t=await poll(async()=> (await send("status",{device})).view?.tasks?.find(t=>t.inviteFrom&&t.invitation.includes(goal)),36).catch(async err=>{
    const v=await send("status",{device});console.log("invite snapshot",v.unavailable,v.devices[device]?.online,v.view?.studio,kind,(await a.action("coop.list")).Jobs?.[id]?.Phase,(await b.action("coop.list")).Jobs?.[id]?.Phase,JSON.stringify((await send("status",{device})).view?.tasks)?.slice(0,480))
    throw err
   })
   const req={device,key:key(),id:t.id,kind,peer:t.inviteFrom,text:t.invitation,nodeTime:t.updated}
   await assert.rejects(send("collaboration",{...req,peer:"wrong"}))
   await assert.rejects(send("collaboration",{...req,device:"local"}))
   await send("collaboration",req)
   await assert.rejects(send("collaboration",req))
   const end=await poll(async()=>{const j=(await b.action("coop.list")).Jobs[id];return (kind==="accept"?j.Phase==="done":["hung","stopped","left"].includes(j.Phase))&&j},40)
   if(kind==="accept")assert.ok(end.Answer)
   console.log("PASS phone decision on PC invitation, stale decision and phone execution denied",kind)
  }
 }else if(process.env.HANDSET_MIXED||process.env.HANDSET_RECOVER){
  const a=await pc("Desktop")
  const net=await a.setup("create",{name:"兼容验证"})
  await a.finish()
  plannerID=(await a.state()).node
  workerID="no-remote-worker"
  const send=await boot()
  await send("init")
  await send("setup",{op:"register",address,code})
  await send("setup",{op:"join",code:net.offer})
  let me=await send("setup",{op:"finish",name:"手机081"})
  if(me.waiting||me.pending)me=await send("setup",{op:"retry"})
  assert.ok(me.done)
  const status=()=>send("status",{device:"local"})
  await poll(async()=>Object.values((await status()).devices).some(v=>v.online&&v.id!=="local"))
  await poll(async()=>{const v=(await send("panel",{device:"local",kind:"devices"})).result;return v.peers?.some(p=>p.node===v.leader&&p.online)})
  const {result:r}=await send("start",{device:"local",kind:"plan",text:"PHONE-PLAN",key:key()})
  const life=await poll(async()=>{const v=(await status()).plans?.[r.id];return v?.phase==="completed"&&v})
  console.log("legacy",life.creator,life.problem)
  if(process.env.HANDSET_MIXED==="080"||process.env.HANDSET_RECOVER){
   assert.ok(life.creator&&!life.problem)
   const view=await send("detail",{device:"local",id:r.id,term:life.term,revision:life.revision,coordinator:life.coordinator})
   assert.ok(view.task.answer?.includes("PLAN-OK"))
   await shutdown()
   const again=await boot()
   assert.equal((await again("init")).node,me.node)
   await poll(async()=>{const s=await again("status",{device:"local"});return s.plans[r.id]?.phase==="completed"&&s.view.messages.filter(m=>m.planId===r.id).length===2&&Object.values(s.devices).some(v=>v.online&&v.id!=="local")})
   if(process.env.HANDSET_RECOVER){
    assert.match(view.task.answer,/汇总格式异常，已恢复正文/)
    const replies=(await again("status",{device:"local"})).view.messages.filter(m=>m.planId===r.id&&m.text.includes("PLAN-OK"))
    assert.equal(replies.length,1)
    assert.match(replies[0].text,/汇总格式异常，已恢复正文/)
    assert.equal(steps,1)
    console.log("PASS missing brace, one step, recovered body and warning in phone chat and detail after reconnect",r.id)
   }else console.log("PASS 0.8.1 Android with 0.8.0 coordinator, delivery and reconnect preserve one task pair")
  }else{
   assert.ok(life.creator&&life.problem?.includes("旧版"))
   console.log("PASS 0.8.1 on phone and 0.6.0 coordinator, completion without proof labelled unverified")
  }
 }else{
 const a=await pc("PC")
 const n=await a.setup("create",{name:"测试子网"})
 assert.ok(n.offer.startsWith("NET1-"))
 assert.equal((await a.finish()).done,true)
 console.log("PASS stock desktop create")
 let send=await boot()
 assert.equal((await send("init")).done,false)
 await assert.rejects(send("setup",{op:"register",address,code:"123456789012"}))
 assert.equal((await send("setup",{op:"register",address,code})).address,address)
 await assert.rejects(send("setup",{op:"join",code}))
 assert.equal((await send("setup",{op:"join",code:n.offer})).network,"测试子网")
 console.log("PASS LH1 register, NET1 join, reject mixed codes")
 let f=await send("setup",{op:"finish",name:"测试手机"})
 if(f.waiting||f.pending) f=await send("setup",{op:"retry"})
 assert.equal(f.done,true)
 console.log("PASS auto receipt")
 const target=await poll(async()=>Object.values((await send("status")).devices).find(t=>t.id!=="local"&&t.online))
 const device=target.id
 const view=async()=>(await send("status",{device})).view
 await poll(view)
 console.log("PASS remote desktop view")
 const msg={device,text:"PHONE-CHAT",key:key()}
 await send("send",msg);await send("send",msg)
 await poll(async()=>JSON.stringify(await view()).includes("PHONE-RECEIPT"))
 console.log("PASS chat",chat)
 const local=async()=>send("status",{device:"local"})
 const self=await local()
 assert.equal(self.devices.local.name,"测试手机")
 assert.equal(self.view.messages?.length||0,0)
 await assert.rejects(send("send",{device:"local",key:key(),text:"未配置"}),/模型与 API/)
 const config={base:"http://127.0.0.1:"+server.address().port,name:"handset-only",protocol:"chat",effort:"high",key:"mock-credential"}
 const applied=await send("model",{op:"apply",config})
 assert.equal(applied.name,config.name)
 assert.equal(JSON.stringify(applied).includes(config.key),false)
 assert.equal(JSON.stringify(await local()).includes(config.key),false)
 assert.match(await send("model",{op:"check",config}),/目录/)
 const question={device:"local",key:key(),text:"MOBILE-A"}
 await send("send",question); await send("send",question)
 await poll(async()=> (await local()).view.messages?.some(m=>m.text==="ANSWER-A"))
 assert.equal((await local()).view.messages.length,2)
 assert.equal(JSON.stringify(await view()).includes("MOBILE-A"),false)
 assert.equal(mobile.length,2)
 assert.equal(mobile[0].messages.some(m=>m.content.includes("PHONE-CHAT")),false)
 assert.deepEqual(mobile[0].tools.map(t=>t.function.name),["list_devices","list_plans","list_notices"])
 assert.ok(mobile[1].messages.some(m=>m.role==="tool"&&m.content.includes("测试手机")))
 console.log("PASS independent phone API, read-only tool call, isolation and idempotency")
 for(const kind of ["devices","memory","abilities","schedule","transfers","results"]){
  const out=await send("panel",{device:"local",kind})
  assert.ok(out.result)
 }
 console.log("PASS phone read-only panels")

 for(const op of ["edit","pause","stop","resume","guide","upload","adopt","command"])await assert.rejects(send(op,{device}))
 await assert.rejects(send("send",{...msg,file:"abcd"}))
 console.log("PASS read only")
 await shutdown()
 legacy=false
 send=await boot()
 assert.equal((await send("init")).device,"测试手机")
 await poll(view)
 assert.equal((await local()).view.messages.at(-1).text,"ANSWER-A")
 await send("model",{op:"apply",config})
 await send("send",{device:"local",key:key(),text:"MOBILE-B"})
 await poll(async()=> (await local()).view.messages.at(-1)?.text==="ANSWER-B")
 assert.deepEqual(mobile.at(-1).messages.slice(-3).map(m=>m.content),["MOBILE-A","ANSWER-A","MOBILE-B"])
 assert.equal(JSON.stringify(await view()).includes("ANSWER-B"),false)
 assert.equal(JSON.stringify((await local()).view).includes("PHONE-CHAT"),false)
 console.log("PASS restart, multi-turn continuity, isolated PC history")
 const files=[await pick("截图.png",tiny,{image:true}),await pick("摘要.md","PHONE-UTF8-你好"),
  await office("xlsx",{"xl/sharedStrings.xml":"<sst><si><t>PHONE-XLSX</t></si></sst>","xl/worksheets/sheet1.xml":'<sheet><row><c t="s" r="A1"><v>0</v></c><c r="B1"><v>37</v></c></row></sheet>'}),
  await office("docx",{"word/document.xml":"<body><p><t>PHONE-DOCX</t></p></body>"}),
  await office("pptx",{"ppt/slides/slide1.xml":"<p><t>PHONE-PPTX</t></p>"}),await pick("示例.pdf","source",{pages:1})]
 const attached={device:"local",key:key(),text:"",files}
 const beforeMedia=mobile.length
 await assert.rejects(send("send",{...attached,device,files:files.slice(0,1)}),/附件/)
 await assert.rejects(send("send",{...attached,files:["../disk"]}),/附件/)
 await assert.rejects(send("send",{...attached,files:[await pick("bad.xlsx","bad")]}),/文档/)
 assert.equal(mobile.length,beforeMedia)
 await send("send",attached)
 await send("discard",{device:"local",files})
 await send("send",attached)
 await poll(async()=>!(await local()).view.messages.at(-1)?.pending)
 assert.equal(mobile.length,beforeMedia+1)
 const blocks=mobile.at(-1).messages.at(-1).content
 for(const word of ["PHONE-XLSX","PHONE-DOCX","PHONE-PPTX","PHONE-UTF8-你好","37"])assert.ok(JSON.stringify(blocks).includes(word),word)
 assert.equal(blocks.filter(x=>x.type==="image_url"&&x.image_url.url.endsWith(tiny.toString("base64"))).length,2)
 assert.equal((await local()).media[attached.key].length,files.length)
 assert.equal((await send("previewLocal",{device:"local",id:attached.key,files:[files[0]]})).images.length,1)
 assert.equal((await send("previewLocal",{device:"local",id:attached.key,files:[files[1]]})).text,"PHONE-UTF8-你好")
 await assert.rejects(send("previewLocal",{device:"local",id:attached.key,files:[key()]}))
 assert.ok(!JSON.stringify(await view()).includes("PHONE-DOCX"))
 console.log("PASS media Chat wire, Office, UTF-8, image, PDF page, preview, invalid data, dedup and device binding")
 await shutdown();send=await boot();await send("init");await poll(view)
 assert.equal((await local()).media[attached.key].length,files.length)
 await send("model",{op:"apply",config})
 await send("send",{device:"local",key:key(),text:"追问"})
 await poll(async()=>!(await local()).view.messages.at(-1)?.pending)
 assert.ok(JSON.stringify(mobile.at(-1).messages).includes("PHONE-XLSX"))
 console.log("PASS media after restart and follow-up")
 await send("model",{op:"apply",config:{...config,name:"handset-responses",protocol:"responses"}})
 await send("send",{device:"local",key:key(),text:"对话协议验证",files:[await pick("图片.png",tiny,{image:true})]})
 await poll(async()=> (await local()).view.messages.at(-1)?.text==="RESPONSES-OK")
 assert.ok(JSON.stringify(responses.at(-1).input).includes("input_image"))
 assert.ok(JSON.stringify(responses.at(-1).input).includes(tiny.toString("base64")))
 await send("model",{op:"clear"})
 assert.equal((await local()).model,undefined)
 await assert.rejects(send("send",{device:"local",key:key(),text:"清除后不可沿用"}),/模型与 API/)
 console.log("PASS Responses, credential isolation and clearing")
 console.log("PASS restart without pairing")
 const before=await a.state()
 assert.equal(before.desk.choice.node,before.node,"joining a phone must not change the planner")
 assert.equal((await a.action("list",{peer:before.desk.peers[0].node})).some(item=>["plan","swarm"].includes(item.kind)),false)
 const b=await pc("Worker")
 await b.setup("join",{code:n.offer});assert.equal((await b.finish()).done,true)
 const A=await a.state(),B=await b.state()
 plannerID=A.node;workerID=B.node
 // Use the real own-device grant. Manual shares are not eligible for native steps.
 await a.action("refreshPeer",{peer:B.node})
 const choice=(await a.action("desk.index")).choice
 assert.equal(choice.node,A.node)
 const entry=await poll(async()=> (await send("entries",{device:"local"}))?.[0])
 console.log("PASS swarm entries via phone")
 const other=await poll(async()=> (await send("discover")).find(d=>d.id===entry.id))
 assert.equal(other.via,(await local()).devices[device].name)
 assert.equal(other.via,"PC")
 const chosen=await send("select",{id:other.id})
 assert.notEqual(chosen.id,device)
 assert.notEqual(chosen.id,"local")
 await poll(async()=> (await send("status",{device:chosen.id})).view)
 console.log("PASS discovery, authenticated introduction, switch to third device")
 for(const [kind,goal] of [["swarm","PHONE-SWARM"],["plan","PHONE-PLAN"],["plan","指派 Worker 整理 PHONE-PLAN"]]){
    const attempt={device:"local",kind,text:goal,key:key(),peer:entry.id}
    const {result:r}=await send("start",attempt)
    await poll(async()=>{
      const task=(await view())?.tasks?.find(t=>t.id===r.id)
      if(task?.phase==="待处理")throw Error(kind+" blocked "+task.answer)
      return task&&JSON.stringify(task).includes(kind.toUpperCase()+"-OK")
    })
    const seen=await poll(async()=> (await local()).view.tasks?.find(t=>t.id===r.id&&JSON.stringify(t).includes(kind.toUpperCase()+"-OK")),15).catch(()=>null)
    assert.ok(seen,"missing local "+kind+" result")
    if(!process.env.HANDSET_MIXED){
     const pair=await poll(async()=>{const rows=(await local()).view.messages?.filter(m=>m.planId===r.id)||[];return rows.length===2&&rows[1].planPhase==="completed"&&rows},10)
     assert.equal(pair[0].text,goal)
     assert.equal(pair[1].replyTo,pair[0].id)
     assert.equal(pair[0].pending,false)
     assert.ok(pair[1].text.includes(kind.toUpperCase()+"-OK"))
     if(kind==="swarm"||goal==="PHONE-PLAN"){
      const n=swarm
      assert.equal((await send("start",attempt)).result.id,r.id)
      await assert.rejects(send("start",{...attempt,text:"另一项工作"}))
      const same=(await local()).view.messages.filter(m=>m.planId===r.id)
      assert.deepEqual(same.map(m=>m.id),pair.map(m=>m.id))
      assert.equal(swarm,n)
      console.log("PASS",kind,"same-key retry preserves task and response identities")
     }
     console.log("PASS",kind,"conversation goal and reply linked to same plan")
    }
    const life=(await local()).plans[r.id]
    assert.equal(life.deadline||0,0)
    const detail=await send("detail",{device:"local",id:r.id,term:life.term,revision:life.revision})
    assert.equal(detail.state.phase,"completed")
    assert.equal(detail.task.id,r.id)
    if(goal.includes("Worker")){
      assert.ok(detail.task.steps.some(p=>detail.state.pinned?.[p.id]&&p.identity===entry.id))
      console.log("PASS pinned assignment on named device")
    }
    console.log("PASS",kind,"result synchronized to phone with 081 state and full detail")
 }
 await b.action("allowProject",{peer:A.node,tags:["程序设计"]})
 // Wait for the coordinator to observe the worker with capacity after the previous job.
 await poll(async()=>{
   await a.action("refreshPeer",{peer:B.node})
   const w=(await a.action("network",{id:"visible"})).peers.find(p=>p.node===B.node)
   const shares=w?.shares?.filter(g=>g.project&&!g.boundTask)||[]
   if(shares.length)console.log("project capacity",shares.map(g=>[g.profile?.slots,g.profile?.tools?.includes("node")]))
   return w?.online&&shares.some(g=>g.profile?.slots>0&&g.profile?.tools?.includes("node"))
 })
 const newProject=await send("start",{device:"local",kind:"project",text:"用 Node.js 实现一个测试项目",key:key()})
 console.log("PASS remote project RPC")
 let stage=""
 await poll(async()=>{
    const task=(await view())?.tasks?.find(t=>t.id===newProject.result.id)
    if(task?.phase==="待处理")throw Error(task.answer)
    if(task&&stage!==task.phase){stage=task.phase;console.log(stage,task.answer?.slice(0,90))}
    return task?.answer?.includes("PROJECT-OK")&&task.project
 },40)
 await poll(async()=> (await local()).view.tasks?.some(t=>t.id===newProject.result.id&&t.answer?.includes("PROJECT-OK")),60)
 const idProject=newProject.result.id
 const nowProject=await local()
 const check=nowProject.plans[idProject]
 const projectProof=await send("detail",{device:"local",id:idProject,term:check.term,revision:check.revision})
 const [projectStep,tree]=Object.entries(projectProof.proofs).find(([,proof])=>proof.kind==="project")
 assert.ok(tree.saved&&tree.files.includes("integration.test.mjs"))
 const source=await send("output",{device:"local",node:nowProject.identity,id:idProject,step:projectStep,text:"integration.test.mjs",digest:tree.digest,term:check.term,revision:check.revision,coordinator:check.coordinator})
 assert.match(source.text,/export const mul/)
 await poll(async()=>{const pair=(await local()).view.messages?.filter(m=>m.planId===idProject);return pair?.length===2&&pair[1].replyTo===pair[0].id&&pair[1].text.includes("PROJECT-OK")},10)
 console.log("PASS project feedback, verified tree bytes and chat link on phone")
 assert.equal(chat,1);assert.ok(swarm>0&&plan>=2&&steps>0)
 const transfer={device,text:"PHONE-DOCUMENT",key:key(),files:[await pick("example.txt","from Android",{device})]}
 await send("send",transfer)
 await poll(async()=>JSON.stringify(await view())?.includes("PHONE-DOCUMENT"))
 console.log("PASS file delivered to stock desktop")
 const metrics=await poll(async()=>{const v=(await local()).capacity;return Object.values(v).some(r=>r.measured&&r.unlimited&&r.dispatch)&&v},12).catch(async()=>{const v=(await local()).capacity;console.log("metrics",Object.values(v));return v})
 assert.ok(Object.values(metrics).some(r=>r.measured&&r.unlimited&&r.dispatch))
 console.log("PASS authorized unlimited capacity")
 holdPlan=true
 const trial=await send("start",{device:"local",kind:"plan",text:"PHONE-PLAN-CONTROL",key:key()})
 const id=trial.result.id
 const waitLife=async test=>poll(async()=>{const state=(await local()).plans[id];return state&&test(state)&&state})
 const ctrl=(op,s)=>send(op,{device:"local",id,key:key(),revision:s.revision,term:s.term})
 let state=await waitLife(s=>s.phase==="planning")
 await send("model",{op:"apply",config})
 const side=key()
 await send("send",{device:"local",key:side,text:"MOBILE-B"})
 await poll(async()=> (await local()).view.messages.some(m=>m.replyTo===side&&m.text==="ANSWER-B"))
 assert.equal((await local()).plans[id].phase,"planning")
 console.log("PASS ordinary phone dialogue while plan is active")
 await assert.rejects(ctrl("stop",{...state,term:state.term+1}))
 await ctrl("pause",state)
 state=await waitLife(s=>s.paused)
 await ctrl("resume",state)
 state=await waitLife(s=>!s.paused)
 await ctrl("stop",state)
 holdPlan=false
 await waitLife(s=>s.phase==="cancelled")
 console.log("PASS 081 pause, resume, stop and stale coordinator guard")
 console.log("PASS calls",{chat,swarm,plan,steps})
 await shutdown()
 sub="create"
 send=await boot()
 await send("init")
 await send("setup",{op:"register",address,code})
 const first=await send("setup",{op:"create",name:"手机首建"})
 assert.ok(first.offer.startsWith("NET1-"))
 assert.equal((await send("setup",{op:"finish",name:"移动端"})).done,true)
 await send("model",{op:"apply",config})
 assert.equal((await local()).view.messages?.length||0,0)
 await send("send",{device:"local",key:key(),text:"独立对话"})
 await poll(async()=> (await local()).view.messages.at(-1)?.text==="ANSWER-A")
 await assert.rejects(send("start",{device:"local",kind:"plan",text:"没有执行端",key:key()}),/上线/)
 console.log("PASS phone-only conversation without a computer, no execution fallback")
 const c=await pc("FirstPC")
 await c.setup("join",{code:first.offer})
 assert.equal((await c.finish()).done,true)
 await poll(async()=>{
   await send("status")
   const r=await c.state()
   return r.desk.choice.node===r.node&&r.desk.choice.version>0
 })
 console.log("PASS handset creates subnet, first computer becomes planner")
 await shutdown()
 sub="join"
 send=await boot()
 const info=()=>send("init")
 const change=(op,s,rest={})=>send("setup",{op,device:s.node||s.profile,...rest})
 const prior=await info()
 assert.ok(prior.done&&prior.node)
 assert.equal((await local()).identity,prior.node)
 await send("model",{op:"apply",config})
 await assert.rejects(change("switch",prior,{code:"NET1-bad"}))
 await assert.rejects(change("switch",prior,{code:n.offer}))
 await assert.rejects(change("replaceLight",prior,{address,code:"LH1-invalid"}))
 assert.equal((await info()).node,prior.node)
 assert.equal((await info()).address,address)
 console.log("PASS invalid ticket, same network, failed lighthouse replacement keep old identity")
 const added=await change("renew",prior)
 assert.ok(added.offer.startsWith("NET1-"))
 const rotated=await change("renew",prior,{code:added.offer})
 assert.notEqual(rotated.offer,added.offer)
 await assert.rejects(change("revoke",prior,{code:added.offer}))
 assert.ok(!(await change("revoke",prior,{code:rotated.offer})).offer)
 const again=await change("renew",prior)
 const secondSite=resolve(folder,"another-light")
 const spare=createServer()
 spare.listen(0,"127.0.0.1");await once(spare,"listening")
 const port2=spare.address().port,addr2="127.0.0.1:"+port2
 await new Promise(res=>spare.close(res))
 execFileSync(light,["-state",secondSite,"-init",addr2],opts)
 const ticket2=execFileSync(light,["-state",secondSite,"-invite"],opts).trim()
 const secondLight=spawn(light,["-state",secondSite,"-listen",addr2,"-tcp-only"],{windowsHide:true,stdio:"ignore"})
 running.push(secondLight)
 adb("reverse","--no-rebind","tcp:"+port2,"tcp:"+port2);secondPort=port2
 const switchedLight=await change("replaceLight",prior,{address:addr2,code:ticket2})
 assert.equal(switchedLight.address,addr2)
 assert.ok(!switchedLight.offer&&switchedLight.node===prior.node)
 const relit=await change("replaceLight",prior,{address,code})
 assert.ok(again.offer&&!relit.offer&&relit.node===prior.node)
 console.log("PASS issue, rotate, reject stale invitation, revoke, re-register and clear invitation")
 const issued=await c.setup("renew")
 let current=await change("switch",prior,{code:issued.offer})
 if(current.pending)current=await poll(async()=>{const r=await send("setup",{op:"retry"});return r.done&&r},4)
 assert.ok(current.done&&current.profile&&current.node!==prior.node)
 assert.equal(current.device,prior.device)
 assert.equal(current.network,"手机首建")
 assert.equal((await local()).view.messages?.length||0,0)
 await assert.rejects(change("leave",prior))
 const archives=await send("archives")
 assert.equal(archives.length,1)
 const archive=archives[0].id
 const oldChat=await send("archive",{archive})
 assert.ok(oldChat.messages.some(m=>m.text==="MOBILE-A"))
 assert.equal((await send("archiveFile",{archive,id:attached.key,file:files[1]})).text,"PHONE-UTF8-你好")
 await assert.rejects(send("archive",{archive:"../network"}))
 await send("send",{device:"local",key:key(),text:"独立对话"})
 await poll(async()=> (await local()).view.messages.at(-1)?.text==="ANSWER-A")
 assert.ok(!JSON.stringify(mobile.at(-1)).includes("MOBILE-A"))
 console.log("PASS switch isolates history and context, keeps model and archived chat with attachments")
 await shutdown()
 send=await boot()
 assert.equal((await info()).node,current.node)
 assert.equal((await local()).identity,current.node)
 const stC=await c.setup("status")
 const targetC=await poll(async()=> (await info()).members?.find(m=>m.Node===stC.node&&m.Pin))
 await assert.rejects(change("remove",current,{peer:targetC.Node,pin:"wrong"}))
 const removed=await change("remove",current,{peer:targetC.Node,pin:targetC.Pin})
 assert.ok(!removed.members?.some(m=>m.Node===targetC.Node))
 await poll(async()=>!(await c.setup("status")).done)
 console.log("PASS restart uses committed identity, wrong pin rejected, phone removes PC")
 await assert.rejects(send("start",{device:"local",kind:"plan",text:"没有执行端",key:key()}),/上线/)
 const replacementOffer=await change("renew",current)
 const replacement=await pc("ReplacementPC")
 await replacement.setup("join",{code:replacementOffer.offer})
 assert.equal((await replacement.finish()).done,true)
 const replacementStart=Date.now()
 await poll(async()=>{
   const s=await local()
   const r=await replacement.state()
   const ok=r.desk.choice.node===r.node&&r.desk.choice.version>0
   if(!ok&&Date.now()-replacementStart>10000)console.log("planner waiting",Object.values(s.devices).map(x=>x.online),r.desk.choice.version)
   return ok
 },60)
 console.log("replacement convergence ms",Date.now()-replacementStart)
 console.log("PASS phone refuses execution after removing planner, hands off to next computer")
 const exited=await change("leave",current)
 assert.ok(!exited.done&&!exited.node&&exited.address===address&&exited.profile!==current.profile)
 assert.ok((await local()).setupRequired)
 await shutdown()
 send=await boot()
 assert.equal((await info()).profile,exited.profile)
 assert.ok(!(await info()).done)
 assert.equal((await send("archives")).length,2)
 await send("setup",{op:"join",code:n.offer})
 await send("setup",{op:"back"})
 assert.ok(!(await info()).network)
 await send("setup",{op:"join",code:n.offer})
 let rejoin=await send("setup",{op:"finish",name:"测试手机"})
 if(rejoin.pending)rejoin=await send("setup",{op:"retry"})
 assert.ok(rejoin.done&&rejoin.node!==prior.node&&rejoin.node!==current.node)
 console.log("PASS leave, restart, archives, abandon, rejoin with fresh identity and same reusable invitation")
 const stA=await a.setup("status")
 const mobilePeer=await poll(async()=> (await a.setup("status")).members?.find(m=>m.Node===rejoin.node&&m.Pin))
 await a.setup("remove",{device:stA.node,peer:mobilePeer.Node,pin:mobilePeer.Pin})
 await poll(async()=> (await local()).setupRequired&&!(await info()).done)
 const evicted=await info()
 assert.ok(evicted.lastChange.includes("移出")&&evicted.address===address)
 await assert.rejects(send("send",{device:"local",key:key(),text:"不应发送"}))
 console.log("PASS PC removes active phone, workbench invalidated, old identity cannot send")
 await send("setup",{op:"join",code:n.offer})
 let off=await send("setup",{op:"finish",name:"测试手机"})
 if(off.pending)off=await send("setup",{op:"retry"})
 assert.ok(off.done&&off.node!==rejoin.node)
 const offPeer=await poll(async()=> (await a.setup("status")).members?.find(m=>m.Node===off.node&&m.Pin))
 await shutdown()
 await a.setup("remove",{device:stA.node,peer:offPeer.Node,pin:offPeer.Pin})
 send=await boot()
 await poll(async()=> !(await info()).done,50)
 assert.ok((await info()).lastChange.includes("移出"))
 console.log("PASS offline phone receives signed removal after restart")
 if(process.argv[4])console.log("PASS 0.8.0 to 0.8.1 phone runtime upgrade on retained storage")
 // The original issuer of first.offer is still offline. A successful lookup
 // must leave us in a new pending profile, even if there is no receipt.
 await send("setup",{op:"create",name:"离线回执验证"})
 const waitingFrom=await send("setup",{op:"finish",name:"等待手机"})
 await change("switch",waitingFrom,{code:first.offer}).catch(()=>{})
 const waiting=await info()
 assert.ok(waiting.pending&&!waiting.done&&waiting.profile!==waitingFrom.profile&&waiting.network==="手机首建")
 assert.ok((await local()).setupRequired)
 await shutdown()
 send=await boot()
 const resumed=await info()
 assert.ok(resumed.pending&&!resumed.done&&resumed.profile===waiting.profile&&!resumed.node)
 const abandoned=await change("back",resumed)
 assert.ok(!abandoned.network&&!abandoned.done&&abandoned.address===address)
 console.log("PASS offline issuer, committed pending switch survives restart, abandon without rollback")
 await send("setup",{op:"join",code:n.offer})
 let isolated=await send("setup",{op:"finish",name:"离线退出"})
 if(isolated.pending)isolated=await send("setup",{op:"retry"})
 assert.ok(isolated.done)
 const ended=once(lh,"close");lh.kill();await ended
 const leaveOffline=await change("leave",isolated)
 assert.ok(!leaveOffline.done&&leaveOffline.profile!==isolated.profile&&leaveOffline.address===address)
 await shutdown()
 send=await boot()
 assert.equal((await info()).profile,leaveOffline.profile)
 console.log("PASS local leave while lighthouse is offline, restart stays signed out")
 }
}finally{
 await shutdown().catch(()=>{})
 holdPlan=false
 for(const proc of running)proc.kill()
 server.close()
 if(secondPort)adb("reverse","--remove","tcp:"+secondPort)
 if(modelReverse)adb("reverse","--remove","tcp:"+modelReverse)
 if(reverse)adb("reverse","--remove","tcp:"+port)
 if(created)adb("shell","rm","-rf",lab)
}
