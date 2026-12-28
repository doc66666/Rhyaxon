// Windows role-archive smoke test. No Start script, lighthouse, credentials, LAN or outside model.
import assert from "node:assert/strict"
import { once } from "node:events"
import { execFile,spawn } from "node:child_process"
import { existsSync } from "node:fs"
import { mkdtemp,mkdir,readFile,unlink } from "node:fs/promises"
import { createServer } from "node:http"
import { resolve,join,dirname } from "node:path"
import { fileURLToPath } from "node:url"
import { setTimeout as delay } from "node:timers/promises"
import { promisify } from "node:util"

const run=promisify(execFile)
assert.equal(process.platform,"win32","Windows + Windows PowerShell 5.1 required")
let root,output,modelPort,responder
const kits=resolve(".local/tonight")
const roles=[..."ABCD"], active=new Set(), testCLI=!process.argv.includes("--setup-only")
const ps=join(process.env.SystemRoot,"System32/WindowsPowerShell/v1.0/powershell.exe")
const restricted=Object.fromEntries(Object.entries(process.env).filter(([k])=>
  /^(SystemRoot|PATHEXT|ComSpec|windir|SystemDrive|ProgramFiles(\(x86\))?|ProgramData|PROCESSOR_ARCHITECTURE|NUMBER_OF_PROCESSORS)$/i.test(k)))
const findTool=name=>process.env.PATH.split(";").find(d=>d&&!/WindowsApps/i.test(d)&&existsSync(join(d,name+".exe")))
restricted.PATH=[dirname(process.execPath),findTool("git"),findTool("python"),join(process.env.SystemRoot,"System32"),dirname(ps),process.env.SystemRoot].filter(Boolean).join(";")
function environment(home) {
  return {...restricted, USERPROFILE:home,HOME:home,LOCALAPPDATA:home,APPDATA:home,TEMP:home,TMP:home,
    NO_PROXY:"127.0.0.1,localhost",RHYAX_MODEL:"night-fixture",RHYAX_BASE_URL:"http://127.0.0.1:"+modelPort}
}
const decode=bytes=>bytes.toString("utf8").includes("�")?new TextDecoder("gbk").decode(bytes):bytes.toString("utf8")
const exec=async(command,args,cwd,home=root)=>{
  try {
    const {stdout}=await run(command,args,{cwd,env:environment(home),encoding:"buffer",windowsHide:true,timeout:command===process.execPath?180000:35000})
    return decode(stdout)
  } catch(err) {
    throw Error([err.code,err.stdout&&decode(err.stdout),err.stderr&&decode(err.stderr)].join(" ").slice(0,1200))
  }
}
async function unpack() {
  const version=await exec(ps,["-NoProfile","-NonInteractive","-Command","$PSVersionTable.PSVersion.ToString()"],root)
  assert.match(version,/^5\.1\./)
  console.log("PowerShell",version.trim(),"isolated run",root)
  await exec("python",["-I","-c",String.raw`
from pathlib import Path
import hashlib,sys,zipfile
base=Path(sys.argv[1])
checks=dict(line.strip().split("  ")[::-1] for line in (base/"SHA256-roles.txt").read_text("ascii").splitlines() if line.strip())
for role in "ABCD":
    name="Rhyaxon-"+role+"-x64.zip"
    fn=base/name
    if hashlib.sha256(fn.read_bytes()).hexdigest()!=checks[name]: raise ValueError(name+" checksum")
    items=["rhyaxon.exe","Local.ps1","Lab/role.txt"]+["Lab/"+s+"/"+f for s in ("campus","peers") for f in ("course.md","guides.json","profile.json")]
    with zipfile.ZipFile(fn) as z:
        for entry in items:
            dst=Path(role)/entry
            dst.parent.mkdir(parents=True,exist_ok=True)
            with dst.open("xb") as output: output.write(z.read(entry))
        if z.read("Lab/role.txt").decode().strip()!=role: raise ValueError("wrong role")
`,kits],root)
}
const bind=async server=>{
  server.listen(0,"127.0.0.1")
  await once(server,"listening")
  return server.address().port
}
const freePort=async()=>{
  const socket=createServer()
  const port=await bind(socket)
  await new Promise(done=>socket.close(done))
  return port
}
const calls=[]
const model=createServer(async(req,res)=>{
  try {
    if(req.method==="GET")return res.end('{"data":[]}')
    let body=""
    req.setEncoding("utf8")
    for await(const bytes of req)body+=bytes
    const data=JSON.parse(body)
    assert.equal(data.model,"night-fixture")
    calls.push(data)
    const reply=await responder(data)
    const message={role:"assistant",...(typeof reply==="string"?{content:reply}:reply)}
    res.setHeader("Content-Type","application/json")
    res.end(JSON.stringify({choices:[{finish_reason:message.tool_calls?.length?"tool_calls":"stop",message}]}))
  }catch(error){
    console.error("local model fixture",error.message)
    res.writeHead(400)
    res.end("local model fixture error")
  }
})
const wait=async(check,what,ms=14000)=>{
  const end=Date.now()+ms
  while(Date.now()<end) {
    const result=await check()
    if(result)return result
    await delay(220)
  }
  throw Error("Timed out: "+what)
}
async function launch(role,stage,previous) {
  const kit=join(root,role), scene=join(kit,"Lab",stage)
  const home=join(kit,stage==="peers"&&"CD".includes(role)?"classmate":"self")
  const workspace=join(home,"workspace")
  await mkdir(workspace,{recursive:true})
  const book=JSON.parse(await readFile(join(scene,"guides.json"),"utf8"))
  const profile=JSON.parse(await readFile(join(scene,"profile.json"),"utf8"))
  const port=await freePort(), mesh=previous?.mesh??await freePort()
  const proc=spawn(join(kit,"rhyaxon.exe"),[
    "-node","auto","-port",String(port),"-state",join(home,"private.json"),"-workspace",workspace,
    "-guides",join(scene,"guides.json"),"-mesh-listen","127.0.0.1:"+mesh,
  ],{windowsHide:true,cwd:kit,env:environment(home),stdio:["ignore","ignore","pipe"]})
  let stderr=""
  proc.stderr.on("data",b=>{stderr=(stderr+b).slice(-800)})
  active.add(proc)
  proc.on("close",()=>active.delete(proc))
  const url="http://127.0.0.1:"+port
  await wait(async()=>{
    if(proc.exitCode!==null)throw Error(role+" client stopped "+stderr)
    return fetch(url+"/",{redirect:"error"}).then(r=>r.ok).catch(()=>false)
  },"startup "+role)
  const api=async(path,data)=>{
    const r=await fetch(url+path,{signal:AbortSignal.timeout(15000),redirect:"error",...(data?{
      method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(data)}:{})})
    if(!r.ok)throw Error(role+" "+(data?.op||path)+" HTTP "+r.status()+" "+(await r.text()).slice(0,160))
    return r.json()
  }
  const post=(op,data={})=>api("/api/station",{op,...data})
  const local=async(action,recipient)=>exec(ps,["-NoProfile","-NonInteractive","-File",join(kit,"Local.ps1"),
    "-Port",String(port),"-Action",action,...(recipient?["-Recipient",recipient.slice(-8)]:[])],kit,home)
  return {role,stage,port,mesh,post,api,book,profile,local,workspace,home,flows:()=>api("/api/flows")}
}
const stop=()=>Promise.all([...active].map(async proc=>{
  const closed=once(proc,"close")
  proc.kill()
  await closed
}))
async function enroll(client,owner) {
  const created=await client.api("/api/enroll",owner?{mode:"join",invitation:await owner.post("inviteOwn")}:{mode:"create"})
  client.id=created.node
  if(owner)await owner.post("complete",{payload:created.acceptance})
}
async function link(a,b) {
  const payload=await a.post("invite")
  await a.post("complete",{payload:await b.post("accept",{payload})})
}
async function checkProfile(x) {
  const {role,stage,book,profile,post}=x
  await x.local("Profile")
  const {resources,draft}=await post("profile.review")
  assert.equal(draft.version,1)
  assert.equal(draft.name,profile.name)
  assert.equal(resources.material,profile.material)
  assert.equal(book.collection,"night-"+stage+"-"+role.toLowerCase())
  const term=(stage==="campus"?{A:"报告初稿",B:"累计确认",C:"旧触发条件",D:"采样编号"}:
    {A:"累计 ACK",B:"P12.1",C:"载荷每字节",D:"P12.2"})[role]
  const lookup=collection=>post("read",{payload:{provider:"learning",capability:"learning.search",version:1,
    arguments:{collection,current:book.current,text:term}}})
  const {result}=await lookup(book.collection)
  assert(result.sources?.length,"missing local material "+stage+" "+role)
  await assert.rejects(lookup(book.collection.replace(stage,stage==="peers"?"campus":"peers")))
  console.log(stage,role,"local profile and guide",result.sources.length)
}
async function grant(a,x,kind) {
  await x.local(kind,a.id)
  const offered=await wait(async()=>{
    const list=await a.post("list",{peer:x.id})
    return list?.find(v=>v.kind===(kind==="Project"?"plan":kind.toLowerCase())&&!v.boundTask&&!!v.project===(kind==="Project"))
  },kind+" grant from "+x.role)
  if(kind==="Project")assert(!offered.profile.material)
  else assert.equal(offered.profile.material,x.profile.material)
  assert.equal(offered.profile.devices?.length??0,0)
  if(kind==="Plan")assert.equal(offered.profile.peerReads,true)
  console.log(x.role,"→ A",kind,"authorized")
  return offered
}
async function start(stage,previous) {
  const nodes={}
  for(const role of roles){
    const same=previous&&"AB".includes(role)?previous[role]:null
    const x=nodes[role]=await launch(role,stage,same)
    if(same){
      x.id=(await x.post("desk.index")).node
      assert.equal(x.id,same.id)
    }else await enroll(x,stage==="campus"?nodes.A===x?undefined:nodes.A:undefined)
    if(previous && !same)assert.notEqual(x.id,previous[role].id)
  }
  const {A,B,C,D}=nodes
  if(stage==="peers"){
    await link(A,C)
    await link(A,D)
    assert.equal(new Set([A,C,D].map(x=>x.id.split("/")[0])).size,3)
    const own=(await A.post("desk.index")).peers
    assert(own.some(p=>p.node===B.id))
    assert(!own.some(p=>p.node===C.id||p.node===D.id))
    await assert.rejects(C.post("desk.allow",{peer:A.id}))
  }
  for(const x of Object.values(nodes))await checkProfile(x)
  return nodes
}
const prompts=JSON.parse(await readFile("lab/night/learning/prompts.json","utf8"))
const method=JSON.parse(await readFile("lab/night/learning/memory.json","utf8"))
let campusNodes
const observed=new Set()
const attempts=[]
async function fixture(data) {
  const all=JSON.stringify(data.messages)
  const last=String(data.messages.findLast(m=>m.role==="user")?.content??"")
  const answer=value=>JSON.stringify({answer:value})
  if(all.includes("将本子网可承接的工作"))return answer("核对讲义与勘误")
  if(all.includes("你在同一用户的蜂群中负责") || last.includes('"swarm"')){
    if(process.argv.includes("--verbose"))console.log("swarm input",last.slice(-1150).replace(/u-\w+\/d-\w+/g,"device"))
    const goal=all.includes("P8")?"swarm":all.includes("勘误版 P12.2")?"handoff":"delegate"
    if(goal==="swarm" && !observed.has("gather")){
      observed.add("gather")
      return JSON.stringify({action:"gather",text:"本地样例查课件",requests:[{
        kind:"consult",node:campusNodes.B.id,requires:{material:campusNodes.B.profile.material},question:"例题 P8 到达次序"
      }]})
    }
    if(last.includes("L 4201/120、R 4441/80、M 4321/120"))observed.add("tcp-evidence")
    observed.add(goal)
    return JSON.stringify({action:"complete",text:"合成回执 "+goal})
  }
  if(last.includes('"replyFormat"')&&last.includes('"stage"')){
    const env=JSON.parse(last.slice(last.indexOf("{")))
    if(env.stage==="reconcile"){
      console.log("plan review",Object.keys(env.results??{}))
      if(process.argv.includes("--verbose"))console.log("result",JSON.stringify(env.results).slice(0,800))
      if(env.results?.原表?.includes("S3 20秒 30.2、S4 30秒 缺测")&&env.results?.归档?.includes("严格大于")&&env.results?.现行?.includes("达到或超过"))observed.add("plan-evidence")
      if(last.includes(prompts.planFollowup))observed.add("plan-followup")
      return answer("合成回执 plan")
    }
    observed.add("plan")
    const targets=[["B","现行","实验 07 第 2.1 节 触发条件"],["C","归档","实验 07 旧触发条件"],["D","原表","实验 07 原表 readings.csv 采样编号 S1 到 S6"]]
    const steps=targets.map(([role,id,check])=>({
      id,check,node:campusNodes[role].id,requires:{material:campusNodes[role].profile.material}
    }))
    steps.push({id:"复述",check:"复述当前规则",node:campusNodes.B.id,depends:["现行"]})
    return JSON.stringify({steps})
  }
  if(all.includes("复述当前规则")){
    await delay(2400)
    return "合成回执 复述"
  }
  if(last.includes("读书会")){
    observed.add("control")
    if(last.includes(method.body))attempts.push("method included in unrelated query")
    return "合成回执 methodControl"
  }
  if(all.includes("模拟电压")){
    if(all.includes(method.body))observed.add("method")
    return "合成回执 methodTest"
  }
  console.log("local fixture unclassified",data.messages[0]?.content?.slice?.(0,45),last.slice(0,45))
  return "合成回执"
}
async function cli(x,...args) {
  console.log("CLI",...args.slice(0,2))
  const result=await exec(process.execPath,["scripts/night.mjs","--port",String(x.port),"--out",output,...args],process.cwd())
  if(process.argv.includes("--verbose"))console.log(result.slice(0,450))
  return result
}
async function bindRoles(stage,{A,B,C,D}) {
  const bind=stage==="campus"?[B,C,D]:[C,D]
  await cli(A,"status")
  await cli(A,"bind",stage,...bind.map(x=>x.role+"="+x.id.slice(-8)))
}
async function methods({A,B,C,D}) {
  await cli(A,"publish","--send")
  for(const x of [B,C,D])await x.post("methods.refresh")
  const visible=async x=>((await x.post("desk.index")).methods??[]).filter(m=>m.source===A.id)
  const card=await wait(async()=>(await visible(B)).find(m=>m.title===method.title),"authorized title")
  assert(!card.adopted)
  assert.equal((await visible(C)).length,0)
  assert.equal((await visible(D)).length,0)
  const input={id:card.id,peer:A.id,payload:{version:card.version}}
  await assert.rejects(C.post("methods.preview",input))
  await assert.rejects(B.post("methods.adopt",input))
  assert.equal((await B.post("methods.preview",input)).body,method.body)
  await B.post("methods.adopt",input)
  await A.post("methods.refresh")
  await wait(async()=>(await visible(A)).find(m=>m.adoptedBy?.includes(B.id)),"adoption ack")
  await A.post("desk.allow",{peer:B.id})
  await B.post("desk.allow",{peer:A.id})
  await cli(A,"run","methodTest","--send")
  const used=await wait(async()=>{
    if(observed.has("method") && (await visible(B))[0]?.uses>0)return "applied"
    const state=await B.api("/api/state")
    if(JSON.stringify(state).includes('"kind":"when"'))return "unexpected timer suggestion"
  },"local adopted method in model request")
  if(used!=="applied")attempts.push(used)
  const count=(await visible(B))[0].uses
  await cli(A,"run","methodControl","--send")
  await wait(async()=>observed.has("control")&&JSON.stringify(await B.api("/api/state")).includes("合成回执 methodControl"),"control response")
  assert.equal((await visible(B))[0].uses,count,"method recalled on unrelated control")
  console.log("OK unrelated prompt delivered to model; use count unchanged",count)
  await A.post("methods.forget",input)
  await B.post("methods.refresh")
  await wait(async()=>!(await visible(B)).length,"revoke method")
  console.log("only B adopted, then revoked;",used)
}
async function mission(nodes,kind) {
  const follow=kind==="plan"?["--append","--seconds","3"]:[]
  await cli(nodes.A,"run",kind,"--send",...follow)
  const result=await wait(async()=>{
    const job=(await nodes.A.flows()).plans?.find(p=>p.goal===prompts[kind])
    if(job && ["failed","blocked","cancelled"].includes(job.phase))throw Error(kind+" "+JSON.stringify(job).slice(0,1300))
    return job?.phase==="completed" && job
  },kind+" completion",22000)
  assert.equal(result.answer,"合成回执 "+kind)
  assert.equal(!!result.swarm,kind==="swarm")
  assert(observed.has(kind))
  if(kind==="plan"){
    await cli(nodes.A,"watch","--case","plan-1","--seconds","1")
    if(result.revision!==2||result.changes?.length!==1||result.changes[0].text!==prompts.planFollowup||!observed.has("plan-followup"))attempts.push("plan follow-up did not reach review exactly once")
  }
  const verified=observed.has(kind==="swarm"?"tcp-evidence":"plan-evidence")
  if(!verified)attempts.push("local guide evidence missing for "+kind)
  console.log("fixture",kind,"steps",result.steps.length,"evidence",verified)
}
async function single(a,partner,other,kind) {
  await cli(a,"run",kind,"--send")
  const jobs=async x=>(await x.post("coop.list")).Jobs??{}
  const offer=await wait(async()=>Object.values(await jobs(partner)).find(j=>j.Spec.Goal===prompts[kind]),kind+" invite")
  assert.equal(offer.Phase,"invited")
  assert.equal(offer.Spec.Mode,"simple")
  assert.equal(offer.Spec.Origin,a.id)
  assert(!offer.Spec.Project)
  assert.deepEqual(offer.Spec.Parties.map(p=>p.Peer),[partner.id])
  const id=offer.Spec.ID
  assert(!(await jobs(other))[id])
  await partner.post("coop.accept",{id})
  const closed=await wait(async()=>{
    const j=(await jobs(a))[id]
    if(["hung","stopped"].includes(j?.Phase))throw Error("simple task "+j.Phase+" "+j.Reason)
    return j?.Phase==="done"&&j
  },kind+" return",20000)
  assert.match(JSON.stringify(closed),new RegExp("合成回执 "+kind))
  assert(!(await jobs(other))[id])
  console.log("OK simple",kind,"returned from",partner.role)
}
async function discuss({A,C,D}) {
  await cli(A,"run","discuss","--send")
  const history=async x=>{
    const entry=(await x.post("network")).peers.find(p=>p.node===A.id)
    assert(entry?.chatEpoch)
    const params=new URLSearchParams({peer:A.id,kind:"direct",op:"history",before:"0",epoch:entry.chatEpoch})
    const r=await fetch("http://127.0.0.1:"+x.port+"/api/chat?"+params,{
      method:"POST",redirect:"error",headers:{"X-Rhyaxon-Chat":"1"},signal:AbortSignal.timeout(5000)})
    assert(r.ok)
    return ((await r.json()).items??[]).filter(t=>t.text===prompts.discuss && !t.mine)
  }
  await wait(async()=>(await history(C)).length,"message received by C")
  assert.equal((await history(C)).length,1)
  assert.equal((await history(D)).length,0)
  console.log("OK single direct message from A to C only")
}
async function exercise({nodes:campus}) {
  const {A,B,C,D}=campus
  if(testCLI)await bindRoles("campus",campus)
  await grant(A,B,"Swarm")
  if(testCLI)await mission(campus,"swarm")
  for(const x of [B,C,D])await grant(A,x,"Plan")
  if(testCLI){
    await mission(campus,"plan")
    await methods(campus)
    await cli(A,"snapshot")
  }
  await stop()
  const peers=await start("peers",campus)
  if(testCLI){
    await bindRoles("peers",peers)
    await single(peers.A,peers.C,peers.D,"delegate")
    await discuss(peers)
    await single(peers.A,peers.D,peers.C,"handoff")
    await cli(peers.A,"snapshot")
  }
  if(!testCLI)assert(calls.every(c=>JSON.stringify(c.messages).includes("将本子网可承接的工作")))
  console.log("local-only fixture calls",calls.length)
  assert.deepEqual(attempts,[])
  console.log("OK archived clients, Windows PowerShell profiles, local-only materials, scoped grants, distinct owners")
  if(testCLI)console.log("OK controlled loopback flows, plan amendment, work methods, two simple delegations, direct chat")
}
export async function withNightFixture(respond,task) {
  assert(!root,"one isolated fixture per process")
  root=await mkdtemp(resolve(".local/night-rehearsal-"))
  output=join(root,"controller")
  responder=respond
  modelPort=await bind(model)
  try {
    await unpack()
    campusNodes=await start("campus")
    return await task({nodes:campusNodes,cli,grant,bindRoles,root,output,calls})
  } finally {
    await stop()
    model.closeAllConnections()
    model.close()
    // Retain the synthetic state and operator receipts, not four extra copies of the packaged binary.
    for(const role of roles)await unlink(join(root,role,"rhyaxon.exe")).catch(err=>{
      if(err.code!=="ENOENT")console.warn("could not remove test executable",role,err.code)
    })
  }
}
if(process.argv[1]&&resolve(process.argv[1])===fileURLToPath(import.meta.url))await withNightFixture(fixture,exercise)
