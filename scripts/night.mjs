// Operator-side controls. No HTTP listener, remote shell, or ambient API credentials.
import {readFileSync,writeFileSync,mkdirSync,existsSync,renameSync,appendFileSync} from "node:fs"
import {randomUUID,createHash} from "node:crypto"
import {parseArgs} from "node:util"
import {setTimeout as delay} from "node:timers/promises"
import {resolve,join} from "node:path"
import {fileURLToPath} from "node:url"

const root=fileURLToPath(new URL("../",import.meta.url))
const {values:opts,positionals:args}=parseArgs({allowPositionals:true,options:{
  port:{type:"string",default:"47831"},out:{type:"string"},send:{type:"boolean"},
  follow:{type:"boolean"},append:{type:"boolean"},seconds:{type:"string",default:"180"},
  step:{type:"string"},case:{type:"string"},round:{type:"string"},dry:{type:"boolean"}
}})
const [action="help",scene,...params]=args
const port=Number(opts.port)
const base="http://127.0.0.1:"+port
const out=resolve(opts.out||join(root,".local","night-ops",String(port)))
const lab=join(root,"lab","night")
const read=f=>readFileSync(f,"utf8").replace(/^\uFEFF/,"").trim()
const data=f=>JSON.parse(read(f))
const prompts=data(join(lab,"learning/prompts.json"))
const method=data(join(lab,"learning/memory.json"))
prompts.engineering=read(join(lab,"engineering/brief.txt"))
prompts.engineeringFollowup=read(join(lab,"engineering/followup.txt"))
const modes={plan:"campus",engineering:"campus",swarm:"campus",methodTest:"campus",methodControl:"campus",delegate:"peers",discuss:"peers",handoff:"peers"}
const hash=s=>createHash("sha256").update(s).digest("hex")
const now=()=>new Date().toISOString()
const say=(...words)=>console.log(...words)
const requireOk=(v,msg)=>{if(!v)throw Error(msg)}
const safeID=s=>String(s||"").slice(-8)
const save=(f,v)=>{
  const temp=f+"."+randomUUID()
  writeFileSync(temp,JSON.stringify(v,null,2)+"\n",{mode:0o600})
  renameSync(temp,f)
}
const format=(obj)=>JSON.stringify(obj,null,2)
async function post(path,body,headers={},timeout=18000){
  const json=!(body instanceof FormData)
  let r
  try{
    r=await fetch(base+path,{method:"POST",redirect:"error",headers:{Origin:base,...(json?{"Content-Type":"application/json"}:{}),...headers},body:json?JSON.stringify(body):body,signal:AbortSignal.timeout(timeout)})
  }catch{throw Error("本机工作台未响应。若刚发送任务，请先核对原任务，勿重复提交。")}
  if(!r.ok) throw Error("工作台 "+(body.op||"chat")+" 返回 HTTP "+r.status+"。检查配对、档案、授权与任务状态。")
  return r.json()
}
const op=(op,params={})=>post("/api/station",{op,...params})
const owner=n=>n?.split("/")[0]
const code=n=>hash("night-peer-"+n).slice(0,12)
const material=(stage,role)=>"night-"+stage+"-"+role.toLowerCase()+".r1"
async function state(){
  const [review,book,net]=await Promise.all(["profile.review","desk.index","network"].map(x=>op(x)))
  requireOk(book.node&&review.resources?.node===book.node,"客户端身份不一致，先完成设备配对")
  const stage=["campus","peers"].find(s=>review.resources.material===material(s,"A"))
  requireOk(stage,"请在控制机 A 上使用本轮专包启动。此命令不会控制普通用户环境。")
  return {stage,book,net,review,me:book.node,peers:net.peers||[]}
}
function active(g){
  return (g.shares||[]).filter(s=>!s.boundTask&&Date.parse(s.expires)>Date.now())
}
function status(s){
  say("A",safeID(s.me),s.stage,"档案版本",s.review.draft.version,"可用执行位",s.review.resources.slots,
      "默认司南",s.book.choice.node===s.me?"本机":safeID(s.book.choice.node))
  for(const p of s.peers) say(safeID(p.node),owner(p.node)===owner(s.me)?"同子网":"其他用户",p.online||p.connected?"在线":"待探测",p.route,
    active(p).map(g=>g.project?"工程":g.kind).join(" "))
  say("可用灯塔",(s.net.wan?.lighthouses||[]).filter(l=>l.reserved).length,"GPU 提供者",s.book.vectors?.providers||0)
}
const bindFile=st=>join(out,"binding-"+st+".json")
const matchPin=(p,x)=>p&&p.chatEpoch&&hash(p.node+"\n"+p.chatEpoch)===x
function bind(s){
  requireOk(scene===s.stage,"客户端所选场次与绑定命令不同。切换后再绑定。")
  const allowed=scene==="campus"?["B","C","D"]:["C","D"]
  const map={}
  for(const value of params){
    const [letter,short]=value.split("=")
    requireOk(allowed.includes(letter)&&!map[letter]&&/^[a-f0-9]{8}$/i.test(short),"绑定格式示例 B=1e2d3c4b")
    const matches=s.peers.filter(p=>safeID(p.node)===short.toLowerCase())
    const p=matches[0]
    requireOk(matches.length===1&&p.chatEpoch,"短码未匹配唯一配对设备 "+letter)
    requireOk((owner(s.me)===owner(p.node))===(scene==="campus"),"用户归属错误，检查是否用了正确的设备邀请")
    map[letter]={pin:hash(p.node+"\n"+p.chatEpoch),owner:code(owner(p.node))}
  }
  requireOk(allowed.every(k=>map[k])&&new Set(allowed.map(k=>map[k].pin)).size===allowed.length,"请一次填入所有角色，并检查是否重复")
  if(scene==="peers")requireOk(map.C.owner!==map.D.owner,"乙丙应属于两个独立用户")
  save(bindFile(scene),{issuer:code(s.me),map})
  say("已在控制机记录",scene,"对应关系，未修改网络或授予权限。")
}
function roles(s){
  const path=bindFile(s.stage)
  requireOk(existsSync(path),"先用 status 核对短码，再执行 bind "+s.stage)
  const config=data(path)
  requireOk(config.issuer===code(s.me),"控制机身份有变化，请重新核对")
  const map={}
  for(const [role,x] of Object.entries(config.map)){
    const p=s.peers.find(n=>matchPin(n,x.pin))
    requireOk(p,"设备 "+role+" 的配对已变化。需重新核对后绑定。")
    map[role]=p
  }
  return map
}
function audit(s,map){
  const counters=Object.fromEntries(Object.entries(s.net.stats||{}).filter(([,v])=>Number.isSafeInteger(v)))
  const peers=Object.entries(map).map(([role,p])=>({role,connected:p.connected,online:p.online,route:p.route,tier:p.tier,
    grants:active(p).filter(g=>["swarm","plan"].includes(g.kind)).map(g=>g.project?"engineering":g.kind)}))
  const gpu=s.book.vectors||{}
  return {at:now(),stage:s.stage,peers,counters,methods:(s.book.methods||[]).map(m=>({method:hash(m.id).slice(0,10),adopted:m.adopted,receivers:m.adoptedBy?.length||0,uses:m.uses||0})),
    gpu:{providers:gpu.providers,indexed:gpu.indexed,pending:gpu.pending},lights:(s.net.wan?.lighthouses||[]).map(l=>({reserved:l.reserved,observed:l.observed,streams:l.relayStreams}))}
}
function event(file,e){
  appendFileSync(file,JSON.stringify(e)+"\n",{mode:0o600})
}
function projectGate(s,p,key,role){
  const g=active(p).find(g=>(g.kind===(key==="swarm"?"swarm":"plan"))&&!!g.project===(key==="engineering")&&g.peer===s.me)
  requireOk(g?.profile,"请在 "+role+" 打开 Rhyaxon.cmd，选择 "+({swarm:1,plan:2,engineering:3})[key]+" 给 A 本轮授权")
  requireOk(g.profile.slots>0,"设备 "+role+" 未配置模型或正在忙碌")
  if(key!=="engineering")requireOk(g.profile.material===material("campus",role),"请确认 "+role+" 的讲义授权和角色绑定")
  else requireOk(g.profile.tools?.includes("node"),role+" 未向本次工程提供 Node.js")
}
async function prepare(s,m,key){
  if(["swarm","plan","engineering"].includes(key)){
    const required=key==="swarm"?["B"]:["B","C","D"]
    if(key!=="swarm") requireOk(s.book.choice.node===s.me,"请先在 A 工作台选择本机为司南")
    // A concurrent directory update may hide a cached grant even after a refresh.
    const lists=await Promise.allSettled(required.map(k=>op("list",{peer:m[k].node})))
    const fresh=await state()
    requireOk(fresh.stage===s.stage&&fresh.me===s.me,"设备身份已变化，请停止")
    requireOk(fresh.review.resources.slots>0&&fresh.review.draft.version,"请先确认 A 的身份和模型执行能力")
    if(key==="engineering")requireOk(fresh.review.resources.tools?.includes("node"),"请在 A 准备并确认 Node.js 能力")
    const freshRoles=roles(fresh)
    const issues=[]
    for(const [index,letter] of required.entries()){
      requireOk(freshRoles[letter].node===m[letter].node,"角色已变，请重新核对")
      if(lists[index].status==="rejected"){
        issues.push(letter+" 未返回授权列表，请检查客户端连接")
        continue
      }
      freshRoles[letter].shares=lists[index].value
      try{projectGate(fresh,freshRoles[letter],key,letter)}
      catch(err){issues.push(err.message);continue}
      m[letter]=freshRoles[letter]
    }
    requireOk(!issues.length,issues.join("\n"))
    Object.assign(s,fresh)
  }
  if(key==="methodTest"||key==="methodControl")
    requireOk(s.book.peers?.find(p=>p.node===m.B.node)?.allowed,"A、B 双向授权工作台后才可发往 B")
}
async function dispatch(s,m,key,goal,id){
  if(["swarm","plan","engineering"].includes(key)){
    const required=key==="swarm"?["B"]:["B","C","D"]
    const payload={goal,peers:required.map(x=>m[x].node),project:key==="engineering",swarm:key==="swarm",discover:false}
    if(payload.swarm)payload.entry=m.B.node
    return {kind:"plan",id:await op("plan",{id,payload})}
  }
  if(key==="methodTest"||key==="methodControl"){
    await op("desk.send",{peer:m.B.node,payload:{key:id,text:goal}})
    return {kind:"chat",id}
  }
  if(key==="discuss"){
    const form=new FormData()
    form.append("text",goal)
    const query=new URLSearchParams({op:"send",kind:"direct",peer:m.C.node,epoch:m.C.chatEpoch,id})
    await post("/api/chat?"+query,form,{"X-Rhyaxon-Chat":"1"})
    return {kind:"message",id}
  }
  requireOk(key==="delegate"||key==="handoff","未登记的场景")
  const target=m[key==="delegate"?"C":"D"]
  requireOk(owner(target.node)!==owner(s.me),"禁止把个人工作台当成同学")
  return {kind:"coop",id:await op("coop.start",{payload:{Mode:"simple",Goal:goal,Project:false,Parties:[{Peer:target.node}]}})}
}

const followups={plan:prompts.planFollowup,engineering:prompts.engineeringFollowup}
const terminal=new Set(["completed","cancelled","done","left","stopped","blocked","failed","rejected","hung","expired","declined","paused"])
const token=(value)=>/^[a-zA-Z0-9_-]{1,100}$/.test(value)
function layout(){
  for(const d of ["control","runs","photos","video","checks"])mkdirSync(join(out,d),{recursive:true})
  for(const file of ["shoot.csv","field.csv"]){
    const csv=join(out,file)
    if(!existsSync(csv)){
      const sheet=read(join(lab,"learning/organizer",file)).replace(/\r?\n/g,"\r\n")
      writeFileSync(csv,"\uFEFF"+sheet+"\r\n",{flag:"wx"})
    }
  }
}
function record(s,key,goal){
  const round=opts.round||"1"
  requireOk(token(round),"轮次只接受英文、数字、下划线、连字符")
  const name=key+"-"+round
  const f=join(out,"control",name+".json")
  const item={name,issuer:code(s.me),key,stage:s.stage,at:now(),goal:hash(goal),keyID:randomUUID(),kind:"pending"}
  try{writeFileSync(f,format(item),{flag:"wx",mode:0o600})}
  catch{throw Error("已有同轮记录或目录不可写。先核对是否已发出，另开一轮请指定 --round 2 等。")}
  return item
}
const receipt=r=>join(out,"control",r.name+".json")
const logfile=r=>join(out,"runs",r.name+".jsonl")
const latest=()=>join(out,"current.json")
function getCase(s){
  const name=opts.case||(existsSync(latest())&&data(latest()).name)
  requireOk(name&&token(name)&&existsSync(join(out,"control",name+".json")),"找不到场次记录，请指定 --case plan-1 等")
  const r=data(join(out,"control",name+".json"))
  requireOk(r.name===name&&r.issuer===code(s.me)&&r.stage===s.stage&&r.id,"所选场次未确认提交或所属设备、场次不符")
  return r
}
async function progress(r,map){
  if(r.kind==="coop"){
    const j=(await op("coop.list")).Jobs?.[r.id]
    if(!j)return {}
    return {summary:{phase:j.Phase,round:j.Spec?.Round,states:(j.Reports||[]).map(x=>x.State),answer:j.Answer?hash(j.Answer):undefined}}
  }
  const p=(await op("plans")||[]).find(x=>x.id===r.id)
  if(!p)return {}
  const steps=p.steps||[]
  const idx=id=>steps.findIndex(x=>x.id===id)+1
  return {p,summary:{phase:p.paused?"paused":p.phase,round:p.round,revision:p.revision,
    takeovers:p.takeovers?.length||0,changes:p.changes?.length||0,checks:p.checks?.length||0,hasFolder:!!p.folder,
    answer:p.answer?hash(p.answer):undefined,
    steps:steps.map(x=>({n:idx(x.id),role:Object.keys(map).find(k=>map[k].node===x.node)||"other",
      parents:(x.depends||[]).map(idx),state:p.state?.[x.id],active:!!p.targets?.[x.id]}))}}
}
async function amend(r,p){
  if(!p||p.phase!=="running"||p.paused||!Object.keys(p.targets||{}).length)return
  const text=followups[r.key]
  if((p.changes||[]).some(c=>c.text===text))return
  const edit={kind:"delivery",step:"",revision:p.revision,id:randomUUID(),text}
  if(r.key==="engineering"){
    const candidates=(p.steps||[]).filter(x=>p.targets[x.id])
    const target=opts.step?candidates.find(x=>x.id===opts.step||String(p.steps.indexOf(x)+1)===opts.step):
      candidates.find(x=>/中断|丢包|统计|分析|回放|指标|聚合|outage|replay|metric|summary|aggregate/i.test(x.id+" "+x.check+" "+x.capability))
    if(!target)return
    Object.assign(edit,{kind:"guide",step:target.id,attempt:p.targets[target.id]})
  }
  const marker=receipt(r)+".edit"
  writeFileSync(marker,format({at:now(),digest:hash(text),edit:edit.id}),{flag:"wx",mode:0o600})
  await op("editPlan",{id:r.id,payload:edit})
  r.amended=true
  save(receipt(r),r)
  event(logfile(r),{at:now(),type:"append",revision:p.revision,step:edit.step?p.steps.findIndex(x=>x.id===edit.step)+1:null,digest:hash(text)})
  say("补充已提交，需核对最终结果是否采纳。")
}
async function watch(s,r){
  const map=roles(s)
  if(!["plan","coop"].includes(r.kind)){say("对话或方法卡请在界面核对送达与采纳。");return}
  if(opts.append){
    requireOk(opts.send&&followups[r.key],"该场景无追加，或缺少 --send")
    requireOk(!existsSync(receipt(r)+".edit"),"本轮有追加记录。先核对原任务，避免重复发送。")
  }
  const deadline=Date.now()+Number(opts.seconds)*1000
  let prev=""
  do{
    const {p,summary}=await progress(r,map)
    if(summary&&JSON.stringify(summary)!==prev){
      prev=JSON.stringify(summary)
      event(logfile(r),{at:now(),type:"progress",...summary})
      say(r.name,summary.phase,summary.steps?.map(x=>x.n+"-"+x.role+" "+x.state+(x.active?" *":"")).join(" / ")||summary.states?.join(" ")||"")
    }
    if(terminal.has(summary?.phase))break
    if(opts.append&&!r.amended)await amend(r,p)
    if(Date.now()>=deadline){say("观察窗口已结束，未取消任务。");break}
    await delay(1100)
  }while(true)
  if(opts.append&&!r.amended)say("未捕捉到匹配的执行环节，本轮没有追加。")
  const end=await state()
  if(end.me===s.me&&end.stage===s.stage)event(logfile(r),{type:"end",...audit(end,roles(end))})
}
async function main(){
  requireOk(Number.isInteger(port)&&port>0&&port<65536&&Number.isFinite(+opts.seconds)&&+opts.seconds>=0,"检查本机端口及观察时长")
  requireOk(!(opts.dry&&opts.send),"--dry 与 --send 不可并用")
  if(action==="help"){
    say("node scripts/night.mjs init | list | status | ready 场景 | bind campus B=短码 C=短码 D=短码 | bind peers C=短码 D=短码 | snapshot")
    say("run 场景 [--send] [--round 2] [--follow] [--append] [--step 序号] [--seconds 180] | publish [--send] | watch [--case plan-1]")
    return
  }
  if(action==="list"){for(const [k,v] of Object.entries(modes))say(v,k,prompts[k].slice(0,35));return}
  requireOk(["init","status","run","publish","bind","snapshot","watch","ready"].includes(action),"未知命令")
  const key=action==="publish"?"publish":scene
  if(action==="run")requireOk(Object.hasOwn(modes,key),"请选择 list 中的场景")
  if(action==="run"||action==="publish"){
    if(opts.append)requireOk(action==="run"&&followups[key],"只有两种子网内计划支持追加")
    if(!opts.send){say(key==="publish"?format(method):prompts[key]);if(followups[key])say("\n候选追加\n"+followups[key]);return}
  }
  requireOk(!opts.dry,"--dry 只用于 run 或 publish")
  layout()
  if(action==="init"){say("留证目录",out);return}
  const s=await state()
  if(action==="status")return status(s)
  if(action==="bind")return bind(s)
  const map=roles(s)
  if(action==="snapshot"){
    const v=audit(s,map)
    event(join(out,"network.jsonl"),v)
    say(format(v));return
  }
  if(action==="watch")return watch(s,getCase(s))
  requireOk(s.stage===(key==="publish"?"campus":modes[key]),"当前并非该场景所属阶段")
  if(key==="publish")requireOk(!(s.book.methods||[]).some(m=>m.title===method.title),"已存在同名方法，请先确认来源和送达状态")
  const goal=key==="publish"?format(method):prompts[key]
  await prepare(s,map,key)
  if(action==="ready"){say("已检查",key,"的本机状态和可见授权。没有派发任务。");return}
  const r=record(s,key,goal)
  event(logfile(r),{type:"before",goal:r.goal,...audit(s,map)})
  const result=key==="publish"?{kind:"method",id:await op("methods.publish",{payload:{...method,peers:[map.B.node]}})}:
      await dispatch(s,map,key,goal,r.keyID)
  Object.assign(r,result)
  save(receipt(r),r)
  save(latest(),{name:r.name})
  event(logfile(r),{type:"submitted",at:now(),ref:code(String(r.id)),kind:r.kind})
  say("已提交",r.name,"请在界面核对实际结果。")
  if(opts.follow||opts.append)await watch(s,r)
}
main().catch(err=>{console.error(err.message);process.exitCode=1})
