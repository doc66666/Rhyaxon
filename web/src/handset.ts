import { groupFiles, clearFileGroups } from "./handset-files"
import { userNetwork, type Sample } from "./handset-people"
import { membership, changeForm, label, networkKey, type Member, type Enrollment, type Change } from "./handset-membership"
import { presets } from "./provider"
import { icon, vignette } from "./art"
import { architecture } from "./presentation"
import { avatar, button as btn, bytes, el, when } from "./ui"
import { mountBrand } from "./brand"
import { drawTaskMap, type TaskPoint } from "./task-map"
import { MemoryFlow } from "./memory-flow"
import { mapCanvas } from "./map-canvas"
import { mapState, topology } from "./topology"
import { esc, stepTitle, swarmStepName, type Device, type Peer, type Profile, type DeskIndex } from "./station"
import type { Knowledge } from "./partners"
import { md } from "./markup"

type Target = {id:string; name:string; online:boolean}
type Step = TaskPoint & {attempt?:string; notes?:string[]; detail?:string}
type Task = {inviteFrom?:string;invitation?:string;id:string; kind:string; title:string; phase:string; done?:number; total?:number; updated?:number; answer?:string; steps?:Step[]; revision?:number; editable?:boolean; control?:boolean; resumable?:boolean; project?:boolean; steer?:string}
type FileItem = {id:string; name:string; bytes?:number; at:number}
type Message = {planId?:string;planMode?:string;planPhase?:string;planStamp?:number;replyTo?:string;failed?:boolean;planRecovered?:boolean;text:string; at:number; role?:string; mine?:boolean; state?:string; pending?:boolean; card?:{kind:string}; id?:string; attachments?:FileItem[]; task?:string}
type Notice = {id:string; at:number; device:string; title:string; failed?:boolean; read?:boolean}
type View = {studio?:boolean; entry?:{id:string; name:string}[]; messages?:Message[]; tasks?:Task[]}
type PhoneModel = typeof presets[string]
type Picked = {id:string;name:string;device?:string;bytes:number;thumb?:string;pages?:number;image?:boolean}
type Capacity = {sample?:Sample;slots:number;unlimited:boolean;queueable:boolean;dispatch:boolean;measured:boolean;online:boolean;path?:string;family?:string}
type PlanState = {outputs?:Record<string,Proof>;round?:number;copy?:boolean;former?:string;home?:string;startedBy?:string;required?:Record<string,number>;applied?:Record<string,number>;editable?:boolean;redo?:Record<string,boolean>;stamp?:string;problem?:string;creator?:boolean;pendingFiles?:boolean;detailDigest?:string;phase:string;paused:boolean;control:boolean;resumable:boolean;deadline?:number;revision:number;term:number;coordinator:string;pinned?:Record<string,boolean>;awaitingAccess?:boolean}
type Proof={kind?:string;sourceGone?:boolean;unreadable?:boolean;missing?:string[];files?:string[];digest?:string;partial?:string;checks?:string[];saved?:boolean}
type PlanDetail = {task:Task;state:PlanState;events?:string[];proofs?:Record<string,Proof>;checks?:string[]}
type Status = {setupRequired?:boolean;identity?:string;plans?:Record<string,PlanState>;capacity?:Record<string,Capacity>;media?:Record<string,Picked[]>;model?:PhoneModel;name:string; devices:Record<string,Target>; write:boolean; studio?:boolean; identities?:Record<string,string>; view?:View; notices?:Notice[]; unavailable?:boolean}
type Machine = Peer & {own:boolean; direct:boolean; profile:Profile}
type Memory = Knowledge & {adopted?:boolean; uses?:number}
type Panel = {mapId?:string;topology?:{id:string;name?:string;rev?:number;age?:number;hops?:number;links?:{to:string;route:string}[]}[];wan?:{registered:boolean;observed:boolean;relayStreams:number;peerActive:number;peerBytes:number;peerCircuits:number};local:string; leader:string; profile:Profile; peers?:Machine[]; knowledge?:Memory[]; screen?:boolean; timers?:{title:string; next:number; paused?:boolean}[]; files?:FileItem[]; items?:{name:string; direction:string; status:string; total:number; bytes:number; at:number; rate:number; kind:string; description:string; online:boolean; disabled:boolean}[]}
type Draft = {files?:Picked[];text:string; key:string; mode:keyof typeof modes; peer?:string}
type Thread = {node:string; name:string; kind:"direct"|"nodes"; epoch?:string; items?:Message[]}
const emptyStatus=():Status=>({name:"",devices:{},write:false})
const uid=()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("")
const input=el("compose") as HTMLTextAreaElement
const sheet=el("sheet") as HTMLDialogElement
const users=userNetwork(api)
const graph=mapCanvas(el("content")), flow=new MemoryFlow()
const drafts=new Map<string,Draft>()
const identities=new Map<string,string>()
const noticesRead=new Set<string>()
let paired=false,foreground=false,network=false,sending=false
let station:Enrollment={address:"",network:"",mode:"",done:false}
let status=emptyStatus(), device="local", page="chat", selected="", step="", map=mapState()
let phoneEntries:NonNullable<View["entry"]>=[]
const entries=()=>device==="local"?phoneEntries:status.view?.entry||[]
let thread:Thread|undefined, data:Panel|undefined
let generation=0, polling=false, last="", lastThread="", sheetSeq=0, toastTimer=0, pollTimer=0
let port:MessagePort, sequence=0
const pending=new Map<number,{resolve:(r:unknown)=>void; reject:(e:Error)=>void}>()
const tabs=[["chat","chat","对话"],["devices","nodes","设备"],["tasks","graph","任务"],["inbox","bell","通知"],["more","more","更多"]]
const links=[["contacts","people","对话与联系人"],["schedule","clock","桌面与日程"],["results","folder","任务成果"],["transfers","transfer","文件传输"],["profiles","pc","设备中心"],["abilities","interlink","能力中心"],["memory","pool","记忆中心"],["settings","nodes","灯塔与子网"]]
const mark=(id:string)=>[...identities].find(([,target])=>id===target)?.[0]||id
const nameOf=()=>status.devices[device]?.name||"选择设备"
const tasks=()=>status.view?.tasks||[]
const summary=()=>tasks().find(t=>t.id===selected)
let detailCache:{stamp:string;value:PlanDetail}|undefined,detailError="",controlling=false
function detailStamp(){
 const t=summary(),m=status.plans?.[selected]
 return JSON.stringify([device,selected,t?.updated,t?.revision,m?.term,m?.revision,m?.phase,m?.paused,m?.stamp,m?.coordinator])
}
const details=()=>detailCache?.stamp===detailStamp()?detailCache.value:undefined
const current=()=>details()?.task||summary()
const lifecycle=(t:Task)=>t.id===selected&&details()?details()!.state:status.plans?.[t.id]
const states:Record<string,string>={receiving:"接收中",syncing:"等待同步",paused:"已暂停",failed:"受阻",planning:"规划中",running:"执行中",review:"复核中",blocked:"待处理",completed:"已完成",cancelled:"已终止",queued:"排队中",recovering:"恢复中",uncertain:"等待核实回执"}
function phase(t:Task){
 const m=lifecycle(t)
 if(!m)return t.phase
 if(m.detailDigest)return "同步完整详情中"
 if(m.problem)return "未完成 · 待核验"
 if(m.pendingFiles)return "正在接收文件"
 const outputs=Object.values(m.outputs||{})
 if(outputs.some(o=>o.sourceGone))return "源件已移除"
 if(outputs.some(o=>o.missing?.length))return "本机缺件"
 if(outputs.some(o=>o.unreadable))return "本机副本不可用"
 return (m.paused?"已暂停 · ":"")+(states[m.phase]||t.phase)
}
function normalize(t:Task,v:Status){
 t.steps?.forEach((p,i)=>{
  if(t.kind==="蜂群")p.name=swarmStepName(p.name,p.deps.length)
  if(t.kind==="计划")p.name=stepTitle(p.name,i)
  const id=v.identities?.[p.identity]
  if(id&&v.devices[id])p.actor=v.devices[id].name
  if(states[p.state])p.status=states[p.state]
 })
}
function ownerOf(m:PlanState){
 const id=identities.get(m.coordinator)
 return id&&(device==="local"||device===id)?status.devices[id]:undefined
}
async function readDetail(gen:number){
 const m=status.plans?.[selected],stamp=detailStamp()
 if(page!=="tasks"||!summary()||!m||details()||m.detailDigest||(!ownerOf(m)&&device!=="local"))return
 try{
  const value=await api<PlanDetail>("detail",{device,id:selected,revision:m.revision,term:m.term,coordinator:m.coordinator})
  if(gen!==generation||stamp!==detailStamp()||value.task.id!==selected)return
  if(value.state.stamp&&value.state.stamp!==m.stamp)return
  normalize(value.task,status)
  detailCache={stamp,value};detailError=""
 }catch{if(gen===generation)detailError="详情暂未同步，已保留上次进度"}
}
async function control(op:string,id:string){
 const t=current(),m=t&&lifecycle(t)
 if(controlling||!t||!m?.control||!status.write||t.id!==id||!ownerOf(m)?.online)return
 const gen=generation
 if(op==="stop"){
  open("终止任务",`<p>${esc(t.title)}</p><small>会向执行设备发送停止请求。离线设备可能收不到，已完成的操作会保留。</small><div class="chips">`+btn("close","","取消","chip")+btn("confirmStop",JSON.stringify([id,m.revision,m.term]),"终止任务","chip")+"</div>")
  return
 }
 controlling=true;render()
 try{
  await api(op==="stopConfirmed"?"stop":op,{device,id,key:uid(),revision:m.revision,term:m.term})
  if(gen===generation)toast(op==="pause"?"已暂停，进行中的调用可能先完成":op==="resume"?"已提交继续请求":"已提交终止请求")
 }finally{controlling=false;detailCache=undefined;void refresh();render()}
}
function capacityLabel(c?:Capacity){
 if(!c?.measured)return "接单能力未同步"
 if(!c.online)return "暂不可派发"
 if(!c.dispatch)return "不接单"
 return c.unlimited?"Axon 并行不限":c.queueable&&c.slots===0?"忙碌，可排队":c.slots+" 个空闲执行位"
}
const sender=()=>[device,thread?.kind,thread?.node,thread?.epoch].join("/")
const hasStudio=()=>!!status.studio&&!!status.view?.studio
const time=(n?:number)=>n?when(n):""
const glyph=(g:string)=>icon(g)
const nothing=(g:string,title:string,hint="")=>`<div class="blank">${vignette(g)}<b>${esc(title)}</b><p>${esc(hint)}</p></div>`
const row=(op:string,value:string,g:string,title:string,sub="",prefix="")=>btn(op,value,
 (prefix||glyph(g))+`<span><b>${esc(title)}</b>${sub?`<small>${esc(sub)}</small>`:""}</span>`+icon("right"),"lineItem")
function toast(s:string){
 const t=el("toast");t.textContent=s;t.hidden=false
 clearTimeout(toastTimer);toastTimer=window.setTimeout(()=>t.hidden=true,3600)
}
function fail(e:unknown){const msg=e instanceof Error?e.message:"未能读取内容";if(!paired)el("connection").textContent=msg;else toast(msg)}
function api<T>(action:string,body:object={}):Promise<T>{
 const id=++sequence
 return new Promise((resolve,reject)=>{
  pending.set(id,{resolve:r=>resolve(r as T),reject})
  port.postMessage(JSON.stringify({id,action,data:body}))
 })
}
async function action<T>(op:string,body:object={},target=device){
 const gen=generation
 const res=await api<{result:T}>(op,{...body,device:target})
 if(gen!==generation||!paired)throw Error("已切换视图")
 return res.result
}
function close(){
 if(!paired&&station.pending&&foreground&&sheet.open){
  clearTimeout(retryJoin);retryJoin=window.setTimeout(()=>void submitEntry("retry"),6000)
 }
 ++sheetSeq
 if(sheet.open)sheet.close()
 el("sheetBody").replaceChildren()
 sheet.className=""
}
function open(title:string,html:string,wide=false){
 close()
 sheet.className=wide?"full":""
 el("sheetTop").innerHTML=`<strong>${esc(title)}</strong>`+btn("close","",icon("close"),"","关闭")
 el("sheetBody").innerHTML=html
 sheet.showModal()
 return sheetSeq
}
const field=(id:string)=>el(id) as HTMLInputElement
const note=(text:string,error=false)=>{
 el("connection").textContent=text
 el("connection").dataset.error=String(error)
}
let creating=false,enrolling=false,retryJoin=0
function enrollment(){
 clearTimeout(retryJoin)
 if(station.done){
  paired=true
  el("gate").hidden=true
  el("shell").hidden=false
  navigate("chat")
  return
 }
 const light=!station.address
 const net=!light&&(!station.network)
 const profile=!light&&!net
 const waiting=!!station.pending&&profile
 el("onboard").hidden=false
 el("lightForm").hidden=!light
 el("netForm").hidden=!net
 el("profileForm").hidden=!profile
 el("journey").textContent=light?"01  /  03":net?"02  /  03":"03  /  03"
 el("gateTitle").textContent=light?"接入灯塔":net?"选择子网":"为手机命名"
 el("gateHint").textContent=light?"使用与电脑相同的灯塔，首次登记后自动连接。":net?creating?"第一台能接单的电脑会担任司南。":"已接入 "+station.address:
  "即将加入「"+station.network+"」。任务由子网电脑执行，手机用于对话和查看结果。"
 el("networkModes").hidden=false
 el("join").setAttribute("aria-pressed",String(!creating))
 el("create").setAttribute("aria-pressed",String(creating))
 el("joinField").hidden=creating
 el("createField").hidden=!creating
 el("gateLinks").hidden=!net
 el("change").hidden=!profile
 el("change").textContent=waiting||station.node?"放弃入网":"返回选择子网"
 if(waiting)el("gateTitle").textContent="等待入网回执"
 el("offerBox").hidden=!profile||station.mode!=="create"
 el("offer").textContent=station.offer||""
 if(profile&&station.draft?.name)field("handsetName").value=station.draft.name
 field("handsetName").disabled=waiting
 const renew=profile&&station.mode==="create"&&!station.offer
 el("next").textContent=light?"接入灯塔":net?creating?"创建子网":"下一步":renew?"生成子网邀请码":waiting?"立即重试":"加入子网"
 note(waiting?"等待邀请设备上线，将自动继续。可立即重试或放弃入网。":station.lastChange||"")
 if(waiting&&foreground&&!sheet.open)retryJoin=window.setTimeout(()=>void submitEntry("retry"),6000)
}

async function submitEntry(op:string,fields:Record<string,string>={}){
 if(enrolling||paired||changing||sheet.open)return
 clearTimeout(retryJoin)
 enrolling=true
 el("retryInit").hidden=true
 for(const b of document.querySelectorAll<HTMLButtonElement>("#onboard button"))b.disabled=true
 note(op==="finish"||op==="retry"?"正在加入子网…":"正在连接…")
 try{
  const res=op==="init"?await api<Enrollment>("init"):await api<Enrollment>("setup",{op,...fields})
  station=res
  if(op==="register")field("ticket").value=""
  if(op==="join")field("code").value=""
  enrollment()
 }catch(err){
  if(op==="init")el("retryInit").hidden=false
  if(op==="create"||op==="finish"||op==="retry"){
   try{station=await api<Enrollment>("init");enrollment()}catch{}
  }
  if(!station.done)note(err instanceof Error?err.message:"未能连接，请重试",true)
 }finally{
  enrolling=false
  for(const b of document.querySelectorAll<HTMLButtonElement>("#onboard button"))b.disabled=false
 }
}
el("join").onclick=()=>{creating=false;enrollment()}
el("create").onclick=()=>{creating=true;enrollment()}
el("change").onclick=()=>{
 creating=false
 if(station.pending||station.node)askChange(station.node?"leave":"back")
 else void submitEntry("back")
}
el("retryInit").onclick=()=>void submitEntry("init")
el("copyOffer").onclick=async()=>{
 if(!station.offer)return
 try{await navigator.clipboard.writeText(station.offer);note("已复制子网邀请码")}
 catch{const r=document.createRange();r.selectNodeContents(el("offer"));getSelection()?.removeAllRanges();getSelection()?.addRange(r);note("已选中邀请码，长按复制。")}
}
el("onboard").onsubmit=e=>{
 e.preventDefault()
 const value=(id:string)=>field(id).value.trim()
 if(!station.address){
  if(!value("address")||!value("ticket"))return note("请填写灯塔地址和灯塔邀请码",true)
  void submitEntry("register",{address:value("address"),code:value("ticket")})
 }else if(!station.network){
  if(creating)void submitEntry("create",{name:value("networkName")})
  else void submitEntry("join",{code:value("code")})
 }else if(station.mode==="create"&&!station.offer)void submitEntry("renew",{device:networkKey(station)})
 else if(station.pending)void submitEntry("retry")
 else if(!value("handsetName"))note("请填写设备名称",true)
 else void submitEntry("finish",{name:value("handsetName")})
}
window.addEventListener("message",event=>{
 if(port||event.data!=="studio"||!event.ports[0])return
 port=event.ports[0]
 port.onmessage=({data})=>{
  if(data==="resume"||data==="pause"){
   foreground=data==="resume"
   users.foreground(foreground)
   if(foreground&&paired)void refresh()
   if(foreground&&!paired&&station?.pending&&!enrolling)enrollment()
   if(!foreground){clearTimeout(retryJoin);clearTimeout(pollTimer);if(document.getElementById("desktop"))close()}
   return
  }
  const v=JSON.parse(data), entry=pending.get(v.id)
  pending.delete(v.id)
  if(v.error)entry?.reject(new Error(v.error))
  else entry?.resolve(v.value)
 }
 void submitEntry("init")
})
mountBrand(el("signature"));mountBrand(el("logo"))
el("refresh").innerHTML=icon("sync")
el("users").innerHTML=icon("people")
el("send").innerHTML=icon("send")
el("photo").innerHTML=icon("picture")
el("filePick").innerHTML=icon("attach")
el("handNav").innerHTML=tabs.map(([k,g,n])=>btn("tab",k,icon(g)+`<span>${n}</span>`,"",n)).join("")
function draft(){
 const k=sender()
 if(!drafts.has(k))drafts.set(k,{text:"",key:uid(),mode:"device"})
 return drafts.get(k)!
}
let picking=false
const ready=(d:Draft)=>!!(d.text.trim()||d.files?.length)
function discard(target:string,files:Picked[]){
 if(files.length)void api("discard",{device:target,files:files.map(f=>f.id)}).catch(()=>{})
}
function fileIcon(f:Picked){
 return f.thumb?.startsWith("data:image/jpeg;base64,")?`<img alt="" src="${esc(f.thumb)}">`:icon(f.image?"picture":"file")
}
function fileCaption(f:Picked){
 return `<span><b>${esc(f.name)}</b><small>${f.pages?f.pages+" 页 · ":""}${bytes(f.bytes)}</small></span>`
}
function draftBar(d:Draft){
 const list=d.files||[],box=el("draftFiles")
 const stamp=JSON.stringify([device,list.map(f=>f.id),sending])
 box.hidden=!list.length
 if(box.dataset.stamp!==stamp){
  box.dataset.stamp=stamp
  box.innerHTML=list.map(f=>`<div class="pickTile">${fileIcon(f)}${fileCaption(f)}${btn("unpick",f.id,icon("close"),"","移除 "+f.name)}</div>`).join("")
 }
 for(const id of ["photo","filePick"]){
  const b=el(id) as HTMLButtonElement
  b.hidden=d.mode!=="device"
  b.disabled=picking||sending
 }
 input.readOnly=sending
 ;(el("mode") as HTMLButtonElement).disabled=picking||sending
}
async function pick(kind:string){
 const id=sender(),target=device,d=draft()
 if(thread||d.mode!=="device"||picking||sending||!status.write||!status.view)return
 if(target!=="local"&&d.files?.length){toast("电脑会话每条消息支持一个附件，最大 512 KiB");return}
 picking=true;chat()
 try{
  const files=await api<Picked[]>("pick",{kind,device:target})
  if(!files.length)return
  if(drafts.get(id)!==d||files.some(f=>f.device!==target)){discard(target,files);return}
  const next=[...d.files||[],...files]
  if(next.reduce((sum,f)=>sum+f.bytes,0)>(target==="local"?12<<20:512<<10)||target!=="local"&&next.length>1){
   discard(target,files);toast(target==="local"?"附件合计超过 12 MiB，请分开发送":"电脑会话每条消息支持一个附件，最大 512 KiB");return
  }
  d.files=next;d.key=uid()
  if(target!=="local")toast("将发送给 "+nameOf()+" · 每条消息一个附件，最大 512 KiB")
 }finally{picking=false;if(page==="chat")chat()}
}
function mediaBody(r:{text:string;images?:string[]}){
 return (r.images||[]).filter(s=>/^data:image\/(png|jpeg);base64,/.test(s)).map(s=>`<img class="phoneImage" alt="附件图片" src="${esc(s)}">`).join("")+
   (r.text?`<pre class="fileExtract">${esc(r.text)}</pre>`:"")
}
async function showMedia(ref:string){
 const [id,file]=ref.split("/")
 const picked=status.media?.[id]?.find(f=>f.id===file)
 if(thread||device!=="local"||!picked)return
 const seq=open(picked.name,"<p>正在读取…</p>",true)
 try{
  const r=await api<{text:string;images?:string[]}>("previewLocal",{device,id,files:[file]})
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML=mediaBody(r)
 }catch(err){if(seq===sheetSeq){close();fail(err)}}
}
function fit(){
 input.style.height="auto";input.style.height=Math.min(input.scrollHeight,144)+"px"
}
input.oninput=()=>{const d=draft();d.text=input.value;d.key=uid();fit();(el("send") as HTMLButtonElement).disabled=sending||picking||!network||!ready(d)}
function notices(){
 const list=[...(status.notices||[])]
 for(const t of tasks())if(t.kind==="定时"&&t.id&&!list.some(n=>n.id===t.id&&n.device===device))list.push({id:t.id,device,title:t.title,at:t.updated||0,failed:t.phase==="未完成"})
 return list.sort((a,b)=>b.at-a.at)
}
function header(){
 el("device").innerHTML=`<i class="presence ${network&&status.view?"online":""}"></i><b>${esc(device==="local"?"本机 · "+nameOf():nameOf())}</b>`+icon("down")
 for(const b of el("handNav").querySelectorAll("button")){
  if(b.dataset.value===(page==="projects"?"tasks":tabs.some(t=>t[0]===page)?page:"more"))b.setAttribute("aria-current","page")
  else b.removeAttribute("aria-current")
  b.classList.toggle("unread",b.dataset.value==="inbox"&&notices().some(n=>!n.read&&!noticesRead.has(n.device+n.id)))
 }
 const text=!network?"正在恢复连接…":!device?"等待子网电脑上线":status.unavailable?"设备暂时离线或已移除":!status.studio?"当前仅开放对话和任务摘要":status.view&&!hasStudio()?"这台电脑仅提供基础信息":""
 el("strip").textContent=text;el("strip").hidden=!text
}
function navigate(to:string,room?:Thread){
 ++generation;detailCache=undefined;detailError="";close();flow.clear();last=lastThread="";data=undefined;thread=room;page=to
 if(to!=="tasks")selected=step=""
 el("content").replaceChildren();graph.sync()
 el("work").hidden=to==="chat";el("chat").hidden=to!=="chat"
 el("messages").replaceChildren();el("work").scrollTop=0
 header();render();void refresh()
}
function choose(id:string,to="chat"){
 if(!status.devices[id])return
 if(id!==device){device=id;status.view=undefined;status.unavailable=false;map=mapState();selected=step=""}
 navigate(to)
}
function deviceRows(){
 return Object.values(status.devices).sort((a,b)=>Number(b.id==="local")-Number(a.id==="local")||Number(b.online)-Number(a.online)||a.name.localeCompare(b.name)).map(t=>row("choose",t.id,"pc",t.name,
  [t.id==="local"?"本机 Rhyax":"",t.id===device?"当前设备":"",t.online?"在线":"暂离",t.id==="local"?"只读，不接单":t.online?capacityLabel(status.capacity?.[mark(t.id)]):"",status.capacity?.[mark(t.id)]?.path].filter(Boolean).join(" · "),avatar(mark(t.id),t.online))).join("")
}
async function picker(){
 const seq=open("切换设备",deviceRows()+'<div id="indirect"><small>正在查找子网设备…</small></div>')
 el("sheetBody").querySelector(`[data-value="${device}"]`)?.setAttribute("aria-current","true")
 try{
  const extra=await api<{id:string;name:string;via:string}[]>("discover")
  if(sheetSeq!==seq)return
  el("indirect").innerHTML=extra.map(t=>row("introduce",t.id,"nodes",t.name,"经 "+t.via+" 连接")).join("")
 }catch{if(sheetSeq===seq)el("indirect").textContent="暂时无法获取更多设备"}
}
async function introduce(id:string){
 const seq=sheetSeq
 const host=el("indirect")
 host.textContent="正在建立子网连接…"
 try{
  const target=await api<Target>("select",{id})
  if(seq!==sheetSeq)return
  status.devices[target.id]=target;choose(target.id)
 }catch(e){if(seq===sheetSeq)host.textContent=e instanceof Error?e.message:"连接失败"}
}
function syncTimeout(){
 clearTimeout(pollTimer)
 if(foreground&&paired)pollTimer=window.setTimeout(refresh,document.hidden?10000:page==="chat"||page==="tasks"?3200:7500)
}
async function refresh(){
 if(!paired||polling||!foreground)return
 const gen=generation
 polling=true;clearTimeout(pollTimer)
 try{
  const v=await api<Status>("status",{device})
  if(gen!==generation)return
  if(v.setupRequired||v.identity&&station.node&&v.identity!==station.node){
   const next=await api<Enrollment>("init")
   if(gen===generation&&(!next.done||next.node!==station.node))resetNetwork(next)
   return
  }
  if(document.getElementById("manageNet")&&!changing){
   const next=await api<Enrollment>("init")
   if(gen!==generation)return
   if(!next.done||next.node!==station.node){resetNetwork(next);return}
   if(document.getElementById("manageNet")&&JSON.stringify(next)!==JSON.stringify(station))renderManager(next)
  }
  network=true;status=v
  for(const task of v.view?.tasks||[])normalize(task,v)
  for(const k of drafts.keys())if(!v.devices[k.split("/")[0]]){discard(k.split("/")[0],drafts.get(k)?.files||[]);drafts.delete(k)}
  if(!v.devices[device]){
   const id=v.devices.local?.id
   if(id){choose(id);return}
   device="";close();data=thread=undefined;flow.clear();el("content").replaceChildren();last=""
  }
  identities.clear();for(const [node,id] of Object.entries(v.identities||{}))identities.set(node,id)
  if(v.unavailable){data=undefined;thread=undefined;flow.clear();el("content").replaceChildren();last=""}
  header();render()
  if(!hasStudio())return
  if(page==="tasks"&&selected){await readDetail(gen);if(gen!==generation)return}
  if(thread){
   const r=await action<{items:Message[];epoch:string}>("history",{peer:thread.node,kind:thread.kind})
   if(thread){thread.items=r.items;thread.epoch=r.epoch}
  }else if(["devices","profiles","contacts","memory","schedule","results","abilities","transfers","handoff"].includes(page)){
   const kind=["profiles","contacts","handoff"].includes(page)?"devices":page
   data=await action<Panel>("panel",{kind},page==="devices"&&status.devices.local?"local":device)
   if(kind==="devices"){
    const enrich=(node:string,p:Profile)=>{
     const c=status.capacity?.[node]
     if(c?.measured)Object.assign(p,{slots:c.slots,queueable:c.queueable,unlimited:c.unlimited})
    }
    enrich(data.local,data.profile)
    for(const n of data.peers||[])if(n.own)enrich(n.node,n.profile)
   }
  }
  render()
 }catch(e){
  if(gen===generation&&paired){
   network=false
   if(!last)el("content").innerHTML=nothing("sync","暂时无法同步","请确认设备在线，点右上角重试。")
   header();if(page==="chat")chat()
  }
 }finally{
  polling=false
  if(gen!==generation&&paired)void refresh()
  else syncTimeout()
 }
}

const modes={device:"对话",plan:"司南计划",swarm:"蜂群协作",project:"工程协作"}
function readable(d:Proof,name:string){
 return !d.unreadable && (!!d.saved||!!d.missing?.length&&!d.missing.includes(name))
}
function fileStatus(d:Proof){
 const parts=[]
 if(d.sourceGone)parts.push("源件已移除")
 if(d.unreadable)parts.push("本机副本暂不可用")
 else if(d.missing?.length)parts.push("本机缺少 "+d.missing.length+" 个文件")
 else if(d.saved)parts.push("已校验并保存到本机")
 else if(!d.sourceGone)parts.push("等待同步")
 return parts.join(" · ")
}
function deliveryRows(task:string,id:string,d:Proof,chat:boolean){
 return (d.files||[]).map((name,i)=>readable(d,name)?
   btn("output",JSON.stringify(chat?[id,i,task,d.digest]:[id,i]),icon("file")+esc(name)+icon("right"),"deliveryFile"):
   `<p>${esc(name)}${d.missing?.includes(name)?" · 本机缺件":""}</p>`)
}
function chatDelivery(id:string){
 const rows:string[]=[],notes=new Set<string>()
 for(const [step,d] of Object.entries(status.plans?.[id]?.outputs||{})){
   rows.push(...deliveryRows(id,step,d,true))
   if(!d.saved||d.sourceGone)notes.add(fileStatus(d))
 }
 return (notes.size?`<small class="fileNote">${esc([...notes].join(" · "))}</small>`:"")+groupFiles("out/"+id,rows)
}
function chat(){
 const d=draft(),writing=status.write&&!!status.view&&!thread
 const local=!thread&&device==="local"
 const label=thread?.name||(local?"手机 Rhyax":nameOf())
 el("threadTitle").innerHTML=(thread?btn("tab","contacts",icon("back"),"","返回联系人"):"")+
 avatar(thread?.node||mark(device),!!status.view)+`<span><strong>${esc(label)}</strong><small>${thread?thread.kind==="direct"?"用户对话 · 只读":"设备交接 · 只读":local?esc(status.model?.name||"尚未配置手机模型"):status.write?"Rhyax · 电脑处理":"仅查看"}</small></span>`+
 (local?btn("model","",icon("settings")+"模型与 API","phoneEdit"):btn("tab",thread?"contacts":"schedule",icon(thread?"people":"pc"),"",thread?"联系人":"桌面与日程"))
 const active=tasks().find(t=>["planning","running","review","blocked"].includes(status.plans?.[t.id]?.phase||""))
 el("planPeek").hidden=!!thread||!active
 el("planPeek").innerHTML=active&&!thread?btn("task",String(tasks().indexOf(active)),icon("graph")+`<b>${esc(active.title)}</b><span>${esc(phase(active))}</span>`+icon("right")):""
 const msgs=thread?thread.items||[]:status.view?.messages||[]
 const stamp=JSON.stringify([msgs,status.plans,status.media,thread?.epoch,device,status.view!==undefined,status.write,status.model])
 const host=el("messages")
 if(stamp!==lastThread){
  const bottom=!lastThread||host.scrollHeight-host.scrollTop-host.clientHeight<100
  lastThread=stamp
  host.innerHTML=msgs.map(m=>{
   const mine=m.mine||m.role==="user"
   const who=mine?(thread?.kind==="nodes"?nameOf():"你"):label
   const delivery=m.planId&&m.failed?" · "+(m.planPhase==="blocked"?"待处理":"上次答复，仅供回看"):m.state==="failed"?" · 发送失败":m.state==="out"?" · 待送达":""
   const linked=m.planId?tasks().find(t=>t.id===m.planId):undefined
   const planLabel=linked?phase(linked):states[m.planPhase||""]||"等待同步"
   const card=m.planId?btn("linkedPlan",m.planId,icon("graph")+esc((m.planMode||"计划")+" · "+planLabel)+icon("right"),"planBadge"):""
   const localFiles=local&&mine&&m.id?status.media?.[m.id]||[]:[]
   const files=groupFiles(JSON.stringify([sender(),m.id||m.at]),[
    ...localFiles.map(f=>btn("showMedia",m.id+"/"+f.id,fileIcon(f)+fileCaption(f),"pickTile","预览 "+f.name)),
    ...(m.attachments||[]).map(f=>row("attachment",f.id,"file",f.name,bytes(f.bytes||0)))])+
    (local&&!mine&&m.planId?chatDelivery(m.planId):"")
   return `<article class="turn ${mine?"sentByMe":""}">${mine?"":avatar(thread?.node||mark(device))}
    <div><small>${esc(who)}　<time>${time(m.at)}</time>${delivery}</small>
    <div class="paper">${card}${m.task?`<small>${esc(m.task)}</small>`:""}${md.render(m.text||(m.pending?"正在处理…":""))}${files}</div></div></article>`
  }).join("")||(local&&status.view?
  nothing("chat",status.model?"和手机 Rhyax 聊聊":"开启手机对话",status.model?"对话保存在本机。要交给电脑执行，可在输入框下方切换协作模式。":"使用手机自己的模型和对话记录。电脑离线时也能聊。")+
  (status.model?"":btn("model","","配置手机模型","phoneStart")):nothing(thread?"people":"chat",status.view?thread?"还没有往来记录":"从这台设备开始":device?"等待设备同步":"等待子网电脑上线",!device?"请让电脑加入同一子网，连接后即可对话。":status.view&&!thread&&status.write?"可以直接提问，也可以选择协作模式交给电脑完成。":""))
  if(bottom)host.scrollTop=host.scrollHeight
 }
 el("composer").hidden=!writing
 el("mode").hidden=!!thread||!hasStudio()
 el("mode").innerHTML=icon(d.mode==="device"?"chat":d.mode==="plan"?"graph":d.mode==="project"?"folder":"swarm")+modes[d.mode]+icon("down")
 const replying=local&&msgs.some(m=>m.pending)
 el("status").textContent=sending?"正在发送":!network?"等待连接":local?(d.mode!=="device"?"交给电脑":replying?"正在回复":status.model?"本机对话":"待配置"):status.view?"已同步":"同步中"
 draftBar(d)
 input.placeholder=d.mode==="device"?(d.files?.length?"想了解附件里的什么？":"问问 Rhyax…"):"描述要交给电脑的任务…"
 if(input.value!==d.text)input.value=d.text
 ;(el("send") as HTMLButtonElement).disabled=sending||picking||!network||!writing||!ready(d)
 if(writing)fit()
}
el("composer").onsubmit=async event=>{
 event.preventDefault()
 const d=draft(),text=d.text.trim(),id=sender(),key=d.key
 const files=d.files||[],targetDevice=device
 if(!ready(d)||picking||sending||!network||!status.view||!status.write||thread||files.length&&d.mode!=="device")return
 if(d.mode!=="device"&&!hasStudio())return
 if(device==="local"&&d.mode==="device"&&!status.model){modelSettings();return}
 if(d.mode==="swarm"&&!entries().some(p=>p.id===d.peer)){
  showModes()
  return
 }
 input.blur()
 const op=d.mode==="device"?"send":"start"
 const gen=generation
 sending=true;chat()
 try{
  const params=op==="start"?{kind:d.mode,peer:d.peer}:files.length?{files:files.map(f=>f.id)}:{}
  const out=await api<{result?:{id:string;owner:string}}>(op,{device,key,text,...params})
  if(drafts.get(id)?.key===key){drafts.delete(id);discard(targetDevice,files)}
  if(gen!==generation)return
  if(op==="start"){
   const target=identities.get(out.result?.owner||"")
   selected=out.result?.id||"";step=""
   if(device!=="local"&&target&&target!==device){device=target;status.view=undefined;map=mapState()}
   navigate("tasks")
   toast(target?"已交给 "+status.devices[target].name:"已提交，等待电脑同步进度")
  }else if(device!=="local")toast("已送达 "+nameOf())
  void refresh()
 }catch(err){if(gen===generation)fail(err)}
 finally{sending=false;if(page==="chat"&&paired)chat()}
}
function showModes(){
 const list=entries()
 open("对话与协作",row("modeSet","device","chat","对话",device==="local"?"使用手机自己的模型与上下文":"发送给 "+nameOf()+" 上的 Rhyax")+
 row("modeSet","plan","graph","司南计划","由子网司南分解任务并汇总结果")+
 (device==="local"?row("swarmPicker","","swarm","蜂群协作","选择第一台协作电脑"):list.length===1?row("swarmEntry",list[0].id,"swarm","蜂群协作","从 "+list[0].name+" 开始，按需转交"):
 list.length?row("swarmPicker","","swarm","蜂群协作","选择第一台协作电脑"):
 '<div class="block"><b>蜂群协作</b><small>暂无可接单的设备</small></div>')+
 row("modeSet","project","folder","工程协作","交给电脑进行工程分工与验收")+row("projects","","graph","工程记录","查看进度与结果"))
 const d=draft()
 const choice=d.mode==="swarm"?'[data-ui="swarmEntry"],[data-ui="swarmPicker"]':'[data-value="'+d.mode+'"]'
 el("sheetBody").querySelector(choice)?.setAttribute("aria-current","true")
}
function progress(t:Task){
 const bar=t.total?`<div class="meter"><i style="width:${Math.min(100,100*(t.done||0)/t.total)}%"></i></div>`:""
 return `<span class="taskMeta">${icon(t.kind==="蜂群"?"swarm":t.kind==="定时"?"clock":t.kind==="本机"?"pc":"graph")}${esc(t.project&&t.kind==="计划"?"工程协作":t.kind)}
  <small>${time(t.updated)}</small><em>${t.total?`${t.done||0}/${t.total} · `:""}${esc(phase(t))}</em></span><strong>${esc(t.title)}</strong>${bar}`
}
function taskList(){
 const t=current()
 if(!t){
  return tasks().map((v,i)=>btn("task",String(i),progress(v),"taskRow")).join("")||nothing("graph","还没有任务","计划、蜂群和定时任务会在这里更新。")
 }
 const points=t.steps||[],active=points.find(p=>p.id===step)||points.find(p=>p.state==="failed")||points.find(p=>p.state==="running")||points[0]
 step=active?.id||""
 const m=lifecycle(t),owner=m&&ownerOf(m),live=m&&["planning","running","review"].includes(m.phase)
 let ops=t.inviteFrom&&device!=="local"?`<p>${esc(t.invitation||t.title)}</p><small>来自 ${esc(t.inviteFrom.slice(-8))} · 由 ${esc(nameOf())} 所在子网执行${t.project?"，运行工程并同步源码":""}</small>`+
  (controlling?"<small>等待电脑回执…</small>":network&&status.write?btn("inviteYes",t.id,"同意","chip")+btn("inviteNo",t.id,"拒绝","chip"):"<small>等待电脑重新连接</small>"):""
 if(m?.control&&status.write&&(live||m.phase==="blocked")){
  if(controlling)ops="<small>正在等待回执…</small>"
  else if(!owner?.online||!network)ops="<small>等待协调设备上线，任务状态以回执为准</small>"
  else ops=(m.paused||m.resumable?btn("resume",t.id,"继续","chip"):live?btn("pause",t.id,"暂停","chip"):"")+btn("stop",t.id,"终止","chip")
 }
 const roleLabel=(id?:string)=>{
  if(!id)return ""
  const target=identities.get(id)
  return id===m?.coordinator&&owner?owner.name:target&&status.devices[target]?status.devices[target].name:id.slice(-6)
 }
 const info=m?[m.creator?"由本机发起":m.startedBy?"发起 "+roleLabel(m.startedBy):"",m.copy?"经子网同步":"",m.round?"第 "+m.round+" 轮":"",m.term?"任期 "+m.term:"",m.revision?"修订 "+m.revision:"",m.former?"原司南 "+roleLabel(m.former):"",m.home?"归属 "+roleLabel(m.home):""].filter(Boolean).join(" · "):""
 const meta=m?`<small class="lifeInfo">${esc(info)}<br>司南 ${esc(roleLabel(m.coordinator))} · ${m.deadline&&m.deadline>0?"截止 "+esc(new Date(m.deadline).toLocaleString()):"不限时"}${m.awaitingAccess?" · 等待授权":""}</small>`:""
 const evidence=details(),proof=active&&evidence?.proofs?.[active.id]
 const events=evidence?.events||[]
 const wait=m?.problem|| (m?.detailDigest?"正在校验完整详情，连接恢复后自动继续。":m?.pendingFiles?"文件正在同步到手机，连接恢复后自动继续。":"")
 const files=evidence?.proofs?Object.entries(evidence.proofs).map(([id,d])=>{
  const name=d.kind==="project"?"工程交付":points.find(p=>p.id===id)?.name
  return !d.files?.length?"":`<div class="phoneDelivery"><small>${esc(name||"文件")} · ${esc(fileStatus(d))}</small>
   ${groupFiles("task/"+t.id+"/"+id,deliveryRows(t.id,id,d,false))}
   <small>SHA-256 · ${esc(d.digest||"等待核验")}</small></div>`
 }).join(""):""
 const log=events.length?`<section class="lifeLog"><h3>任务记录</h3>${events.map(e=>`<p>${esc(e)}</p>`).join("")}</section>`:""
 let detail=""
 if(active){
  detail=`<div class="stepDetail"><small>${esc(active.actor)} · ${esc(active.status)}${m?.pinned?.[active.id]?" · 已指定设备":""}</small><h3>${esc(active.name)}</h3>
    ${m?.required?.[active.id]!==undefined&&m.required[active.id]!==m.applied?.[active.id]?"<small>修改待应用</small>":""}
    ${proof?.kind?`<small>${esc(({files:"文件交付",action:"执行操作",answer:"答复",verify:"实测验收",swarm:"蜂群工作"} as Record<string,string>)[proof.kind]||proof.kind)}</small>`:""}
    ${proof?.partial||active.detail?`<p>${esc(proof?.partial||active.detail||"")}</p>`:""}
    ${(proof?.checks||[]).map(c=>`<pre class="phoneCheck">${esc(c)}</pre>`).join("")}
    ${m?.redo?.[active.id]&&owner?.online&&network?btn("redo",active.id,"补充并继续","chip"):""}${(active.notes||[]).map(n=>`<blockquote>${esc(n)}</blockquote>`).join("")}
    </div>`
 }
 return `<div class="taskRow">${progress(t)}${meta}<div class="chips">${ops}</div></div>${points.length?'<div id="miniGraph"></div>':""}${detail}
 ${wait?`<p class="deliveryState">${esc(wait)}</p>`:""}${files}
 ${(evidence?.checks||[]).map(c=>`<pre class="phoneCheck">${esc(c)}</pre>`).join("")}
 ${t.answer&&!m?.detailDigest?`<div class="report"><h3>${m?.problem?"未核验的答复":m?.pendingFiles?"司南答复":m?.stamp&&!evidence?"任务摘要":"执行结果"}</h3>${md.render(t.answer)}</div>`:""}${log}<small>${esc(detailError)}</small>`
}
function noticeList(){
 const alerts=tasks().filter(t=>["未完成","请在电脑确认","待处理","已挂起","待选接手方"].includes(t.phase)&&t.kind!=="定时")
 const list=notices()
 return (alerts.map(t=>row("task",String(tasks().indexOf(t)),"bell",t.title,nameOf()+" · "+t.phase)).join("")+
 list.map((n,i)=>row("notice",String(i),"clock",n.title,[status.devices[n.device]?.name,time(n.at),n.failed?"未完成":"已完成"].join(" · "))).join(""))||nothing("bell","暂无新通知","子网设备的定时结果和当前设备的待处理事项会在这里显示。")
}
async function notice(n:Notice){
 const seq=open(n.title,"<p>正在读取来源设备…</p>")
 try{
  const r=await action<{body:string;title:string}>("result",{id:n.id},n.device)
  if(sheetSeq!==seq)return
  noticesRead.add(n.device+n.id);header()
  el("sheetBody").innerHTML=`<small>${esc(status.devices[n.device]?.name)} · ${time(n.at)}</small><div class="report">${md.render(r.body)}</div>`+
    row("choose",n.device,"pc","进入来源设备")
 }catch(err){if(seq===sheetSeq){close();fail(err)}}
}

function showPaths(){
 const live=data
 if(!live?.mapId)return
 const rows=live.topology||[],wan=live.wan
 // Connection statistics describe the whole subnet even when the list is filtered.
 const snapshot=document.createElement("template")
 snapshot.innerHTML=devices(live,mapState())
 const count=snapshot.content.querySelectorAll(".netWires path[data-peer]").length
 const reports=Array.from(snapshot.content.querySelectorAll(".netWires path[data-from] title")).map(t=>t.textContent)
 const links=(live.peers||[]).filter(n=>n.own).map(n=>{
  const label=n.connected&&n.online&&n.route==="direct"?"本机直连":n.connected&&n.online&&n.route==="relay"?"灯塔中继":n.route==="pending"?"等待探测":n.online?"备用 · 未建立会话":"暂不可达"
  return "<p>"+esc(n.displayName||person(n))+" · "+label+"</p>"
 })
 const sources=rows.slice(1).map(r=>"<p>"+esc(r.name||r.id.slice(-6))+" · "+(r.hops||1)+" 跳 · "+Math.floor((r.age||0)/1000)+" 秒前</p>")
 open("手机观测到的连接",`<div class="routeSummary"><h3>已配对 ${links.length} 台 · ${count} 条本机活动连接</h3>${links.join("")}
 ${reports.length?"<h3>邻居报告</h3>"+reports.map(v=>"<p>"+esc(v||"")+"</p>").join(""):""}
 ${sources.length?"<h3>报告来源</h3>"+sources.join(""):""}
 ${wan?`<h3>灯塔与转发</h3><p>灯塔${wan.registered?"已登记":"未登记"} · ${wan.observed?"可观测":"等待探测"}</p><p>累计灯塔中继流 ${wan.relayStreams} · 本机辅助转发 ${wan.peerActive} 路</p><p>累计转发 ${bytes(wan.peerBytes)} · ${wan.peerCircuits} 路</p>`:""}</div>`)
}
function devices(p:Panel,navigation=map){
 const machines=p.peers||[],own=machines.filter(n=>n.own)
 const peers=navigation.scope==="own"?own:machines.filter(n=>!n.own)
 const profiles=new Map(peers.map(n=>[n.node,{...n.profile,displayName:status.devices[identities.get(n.node)||""]?.name||n.profile.displayName}]))
 const station={node:p.local,resources:p.profile,enabled:true,networkSetup:!!p.mapId,desk:{choice:{node:p.leader}}} as Device
 const rows=p.topology?.[0]?.id===p.mapId?p.topology:undefined
 const input={handset:true,device:station,rows,localName:rows?.[0].name||status.devices.local?.name||nameOf(),peers,profiles,ownCount:new Set([p.mapId,...own.map(n=>n.mapId||n.node),...(rows||[]).map(r=>r.id)]).size,navigation,canUse:(n:string)=>identities.has(n)}
 const html=topology(input)
 if(navigation.scope!=="own"||!p.mapId)return html
 // Only measured local paths are lines. Diff the final paths, never filter the live drawing.
 const view=document.createElement("template")
 view.innerHTML=html
 const endpoints=new Map(peers.map(n=>[n.node,n]))
 for(const w of view.content.querySelectorAll<SVGPathElement>(".netWires path[data-peer]")){
  const n=endpoints.get(w.dataset.peer||"")
  if(!n?.own||!n.connected||!n.online||!["direct","relay"].includes(n.route))w.remove()
  else w.dataset.route=n.route
 }
 view.content.querySelector(".netTop")?.insertAdjacentHTML("beforeend",btn("paths","","连接详情","netPair"))
 return view.innerHTML
}
function person(p:Machine){
 return status.devices[identities.get(p.node)||""]?.name||p.profile.displayName||"已连接设备"
}
function profile(p:Profile,label:string){
 const specs=[p.os,architecture(p.arch),p.role,p.cpu&&p.cpu+" 逻辑核",p.os==="android"?"只读，不接单":p.node?capacityLabel(status.capacity?.[p.node]):""].filter(Boolean)
 return `<section class="block"><div class="identity">${avatar(p.node)}<span><b>${esc(label)}</b><small>${esc(specs.join(" · "))}</small></span></div>
 ${p.description?`<p>${esc(p.description)}</p>`:""}
 <div class="labels">${[...(p.tools||[]),...(p.tags||[])].map(t=>`<span>${esc(t)}</span>`).join("")}</div>
 ${(p.devices||[]).map(d=>`<p>${icon("plug")} ${esc(d.kind||d.source)} · ${d.online?d.busy?"忙碌":"在线":"离线"}${d.viewOnly?" · 只读":""}</p>`).join("")}</section>`
}
function more(){
 return `<div class="block">${avatar(mark(device),!!status.view,true)}<h2>${esc(nameOf())}</h2><small>${esc(station.network)} · ${status.write?"可对话":"只读"}</small></div>`+
  row("model","","settings","手机模型与 API",status.model?.name||"未配置")+
  row("users","","people","用户网络","私聊、名片和委托")+
  row("archives","","clock","历史对话","查看曾加入子网时的手机对话")+
  links.map(([k,g,n])=>row(k==="settings"?"settings":"tab",k,g,n)).join("")
}
function panel(p:Panel){
 const peers=p.peers||[]
 switch(page){
  case "devices":return devices(p)
  case "profiles":return profile(p.profile,nameOf())+peers.map(n=>profile(n.profile,person(n))).join("")
  case "contacts":return row("users","","people","用户网络","使用手机身份私聊和添加联系人")+`<h3>设备对话</h3>`+deviceRows()+row("picker","","nodes","查找子网设备")+
   (device==="local"?"":`<h3>电脑联系人 · 只读</h3>`+(peers.filter(n=>n.direct).map(n=>row("direct",n.node,"people",person(n),n.subject)).join("")||"<p>尚无可用联系人。</p>"))+
   `<h3>设备交接 · 只读</h3>`+(peers.filter(n=>n.own).map(n=>row("nodes",n.node,"nodes",person(n),n.own?"我的子网":n.subject)).join("")||"<p>暂无已连接设备</p>")
  case "schedule":if(device==="local")return row("picker","","pc","选择电脑","查看该电脑的桌面与日程")+row("tab","inbox","bell","查看定时结果")
   return `<h3>桌面画面</h3>`+(p.screen?row("screen","","pc",nameOf(),"已共享 · 点击查看实时画面"):nothing("pc","桌面未共享","请在电脑上向这台手机共享窗口。"))+
   "<h3>定时任务</h3>"+((p.timers||[]).map(t=>`<div class="block"><b>${esc(t.title)}</b><small>${t.paused?"已暂停":t.next?"下次执行 · "+time(t.next):"等待排期"}</small></div>`).join("")||"<p>暂无日程</p>")+row("tab","inbox","bell","查看定时结果")
  case "results":return ((p.files||[]).map(f=>row("file",f.id,"file",f.name,time(f.at))).join("")+
   tasks().flatMap((t,i)=>t.answer?[row("task",String(i),"graph",t.title,t.kind+" · "+time(t.updated))]:[]).join(""))||nothing("folder","还没有可查看的成果")
  case "transfers":return (p.items||[]).map(v=>`<div class="block"><small>${esc(v.direction)} · ${time(v.at)}</small><b>${esc(v.name)}</b>
   <p>${esc(v.status)} · ${bytes(v.bytes)} / ${bytes(v.total)} ${v.rate?bytes(v.rate)+"/s":""}</p>
   <progress value="${v.bytes}" max="${Math.max(1,v.total)}"></progress></div>`).join("")||nothing("transfer","还没有传输记录","这里显示所选电脑本次运行的文件收发进度。")
  case "abilities":if(device==="local")return profile(p.profile,nameOf())+'<h3>手机只读工具</h3><div class="block"><b>设备、协作进度与通知</b><p>可以查阅子网信息。手机不接单，不运行命令。</p></div>'
   return profile(p.profile,nameOf())+["MCP","技能"].map(k=>`<h3>${k}</h3>`+((p.items||[]).filter(v=>v.kind===k).map(v=>`<div class="block"><b>${esc(v.name)}</b><small>${v.disabled?"已停用":v.online?"可用":"暂不可用"}</small>${v.description?`<p>${esc(v.description)}</p>`:""}</div>`).join("")||"<p>尚未配置</p>")).join("")+"<p>安装、配置与权限变更请在电脑端完成。</p>"
  case "memory":return '<section id="memoryFlow"></section>'+((p.knowledge||[]).some(m=>m.method)?"<h3>工作方法</h3>":"")+
   (p.knowledge||[]).filter(m=>m.method).map(m=>row("methodView",m.id,"pool",m.summary,(m.source===p.local?"本机发布":m.adopted?"已采用":"可查看")+(m.uses?" · 使用 "+m.uses+" 次":""))).join("")
 }
 return ""
}
function render(){
 if(!paired)return
 if(page==="chat"){chat();return}
 const detail=page==="tasks"&&!!current()
 const title=detail?"任务流程":page==="projects"?"工程协作":([...tabs,...links].find(v=>v[0]===page)?.[2]||"工作台")
 const back=detail?"tasks":page==="projects"?"chat":tabs.some(t=>t[0]===page)?"":"more"
 el("heading").innerHTML=(back?btn("tab",back,icon("back"),"","返回"):"")+`<h2>${title}</h2>`+(page==="devices"?btn("picker","",icon("pc")+"切换设备","chip"):"")
 const host=el("content")
 const stamp=JSON.stringify([page,device,selected,step,status.write,status.studio,status.view?.studio,!!status.view,status.unavailable,status.model,page==="tasks"||page==="projects"||page==="inbox"||page==="results"?tasks():null,page==="inbox"?notices():null,data,map,status.devices,status.plans,status.capacity,details(),detailError,controlling])
 if(stamp===last)return
 const old=host.querySelector("task-scene")
 const info=host.querySelector<HTMLDetailsElement>("details.netInfo[open]")?.dataset.node
 const html=page==="projects"?(tasks().map((t,i)=>t.project?btn("task",String(i),progress(t),"taskRow"):"").join("")||nothing("folder","暂无工程协作","电脑端发起工程后，可在此查看进度与成果。")):page==="more"?more():page==="tasks"?taskList():page==="inbox"?noticeList():!device?nothing("nodes","没有可用的设备"):status.unavailable?nothing("nodes","设备暂时不可用"):
  status.view&&!hasStudio()?nothing("lock","工作台暂不可用","请检查电脑连接后重试。"):
  data?panel(data):"<p>正在同步…</p>"
 last=stamp
 if(page!=="devices"||!("update" in graph)||typeof graph.update!=="function"||!graph.update(html))host.innerHTML=html
 if(page==="devices"&&data){
  const details=host.querySelector<HTMLDetailsElement>("details.netInfo")
  if(details&&info===details.dataset.node)details.open=true
  graph.sync()
 }
 if(page==="memory"&&data){
  const peers=(data.peers||[]).map(p=>({node:p.node,name:person(p),online:p.online,allowed:false,slots:0}))
  const desk:DeskIndex={node:data.local,choice:{node:data.leader,version:0},notices:[],peers,knowledge:[]}
  flow.sync(el("memoryFlow"),data.knowledge||[],desk,data.local,nameOf(),false)
 }
 const chart=host.querySelector<HTMLElement>("#miniGraph"),t=current()
 if(chart&&t?.steps){
  if(old&&old.getAttribute("data-task")===t.id)chart.append(old)
  drawTaskMap(chart,{id:t.id,points:t.steps.map(s=>({...s,flagged:!!s.notes?.length})),empty:"还没有步骤"},id=>{step=id;render()},step)
  chart.firstElementChild?.setAttribute("data-task",t.id)
 }
}
async function preview(f:FileItem,attachment=false){
 const seq=open(f.name,"<p>正在从设备读取…</p>",true)
 try{
  const raw=await action<string>(attachment?"attachment":"file",{id:f.id,peer:attachment?thread?.node:undefined,kind:attachment?"direct":undefined})
  if(seq!==sheetSeq)return
  const buf=Uint8Array.from(atob(raw),c=>c.charCodeAt(0))
  const ext=f.name.toLowerCase().split(".").pop()||""
  const h=el("sheetBody")
  h.replaceChildren()
  if(/^(png|jpg|jpeg|gif|webp)$/.test(ext)){
   const img=new Image();img.src="data:image/"+(ext==="jpg"?"jpeg":ext)+";base64,"+raw;img.alt=f.name;h.append(img)
  }else if(/^(mp4|webm|mp3|ogg|wav)$/.test(ext)){
   const tag=/^(mp4|webm)$/.test(ext)?"video":"audio"
   const media=document.createElement(tag)
   media.controls=true;media.src="data:"+tag+"/"+ext+";base64,"+raw;h.append(media)
  }else{
   try{
    const val=new TextDecoder("utf-8",{fatal:true}).decode(buf)
    if(val.includes("\0"))throw Error()
    const pre=document.createElement("pre");pre.textContent=val;h.append(pre)
   }catch{h.insertAdjacentHTML("beforeend","<p>请在来源电脑查看此格式</p>")}
  }
 }catch{if(seq===sheetSeq)el("sheetBody").innerHTML="<p>文件已变化、不可用或超过 512 KB，请在来源电脑查看。</p>"}
}
async function desktop(){
 const seq=open(nameOf()+" · 仅查看",'<div class="capture"><img id="desktop" alt="正在获取已共享的桌面"></div><small>点按画面切换原始大小</small>',true)
 const img=el("desktop") as HTMLImageElement
 img.onclick=()=>img.classList.toggle("zoom")
 while(seq===sheetSeq&&foreground&&paired){
  try{
   const raw=await action<string>("screen")
   if(seq!==sheetSeq||!foreground)return
   img.src="data:image/jpeg;base64,"+raw
   await new Promise(done=>setTimeout(done,1600))
  }catch{if(seq===sheetSeq){close();toast("画面暂不可用或共享已结束")}return}
 }
}
function modelSettings(){
 const current=status.model
 const seq=open("手机模型与 API",`<form id="phoneModel" autocomplete="off">
 <div class="modelPick" role="group" aria-label="模型服务">
 <button type="button" data-service="DeepSeek">DeepSeek</button>
 <button type="button" data-service="OpenAI">OpenAI</button>
 <button type="button" data-service="custom">自定义</button></div>
 <label>API 根地址<input id="apiBase" type="url" required spellcheck="false" autocapitalize="off" placeholder="https://…"></label>
 <label>模型名称<input id="apiName" required spellcheck="false" autocapitalize="off" placeholder="模型 ID"></label>
 <label>API 密钥<input id="apiKey" type="password" spellcheck="false" autocomplete="new-password"></label>
 <div class="modelPick" role="group" aria-label="接口类型">
 <button type="button" data-protocol="chat">Chat Completions</button>
 <button type="button" data-protocol="responses">Responses</button></div>
 <div class="modelPick" role="group" aria-label="思考强度">
 <button type="button" data-effort="low">低</button><button type="button" data-effort="high">高</button><button type="button" data-effort="max">最高</button></div>
 <small>密钥仅在此手机加密保存。手机对话直接调用所选服务，协作仍使用电脑的模型。</small>
 <output id="modelNote" role="status"></output>
 <div class="modelButtons"><button type="submit">应用配置</button><button type="button" id="checkModel">检查连接</button>
 ${current?'<button type="button" id="clearModel">清除</button>':""}</div></form>`)
 const form=el("phoneModel") as HTMLFormElement,base=field("apiBase"),name=field("apiName"),key=field("apiKey")
 const note=el("modelNote")
 let config={...(current||presets.DeepSeek)}
 const sync=()=>{
  key.placeholder=current&&current.base===base.value.trim().replace(/\/+$/,"")?"已配置，留空沿用":"粘贴手机使用的密钥"
  const service=Object.keys(presets).find(k=>presets[k].base===base.value)||"custom"
  for(const b of form.querySelectorAll<HTMLButtonElement>(".modelPick button")){
   b.setAttribute("aria-pressed",String(b.dataset.service===service||b.dataset.protocol===config.protocol||b.dataset.effort===config.effort))
  }
 }
 base.value=config.base;name.value=config.name;sync()
 for(const b of form.querySelectorAll<HTMLButtonElement>(".modelPick button")){
  b.onclick=()=>{
   note.textContent=""
   if(b.dataset.service){
    const next=presets[b.dataset.service]
    if(next.base!==base.value){
     config={...next};base.value=config.base;name.value=config.name;key.value=""
    }
   }
   if(b.dataset.protocol)config.protocol=b.dataset.protocol
   if(b.dataset.effort)config.effort=b.dataset.effort
   sync()
  }
 }
 base.oninput=()=>{key.value="";note.textContent="";sync()}
 const submit=async(op:"check"|"apply"|"clear")=>{
  if(op!=="clear"&&!form.reportValidity())return
  const q={...config,base:base.value.trim().replace(/\/+$/,""),name:name.value.trim(),key:key.value.trim()}
  const setBusy=(busy:boolean)=>form.querySelectorAll<HTMLButtonElement>("button").forEach(b=>b.disabled=busy)
  setBusy(true)
  note.textContent=op==="check"?"正在读取模型目录…":"正在更新…"
  try{
   const v=await api<PhoneModel|string>("model",op==="clear"?{op}:{op,config:q})
   if(op==="check"){note.textContent=String(v);return}
   key.value=""
   status.model=op==="clear"?undefined:v as PhoneModel
   if(seq===sheetSeq)close()
   last=lastThread=""
   render();void refresh()
   toast(op==="clear"?"已清除手机模型配置":"已应用手机模型")
  }catch(e){note.textContent=e instanceof Error?e.message:"配置未更新"}
  finally{setBusy(false)}
 }
 form.onsubmit=e=>{e.preventDefault();void submit("apply")}
 el("checkModel").onclick=()=>void submit("check")
 if(current)el("clearModel").onclick=()=>void submit("clear")
}
let changing=false
function resetNetwork(next:Enrollment){
 users.reset()
 ++generation
 clearTimeout(pollTimer);clearTimeout(retryJoin);clearTimeout(toastTimer)
 el("toast").hidden=true
 close()
 paired=network=creating=false
 for(const [key,d] of drafts)discard(key.split("/")[0],d.files||[])
 drafts.clear();identities.clear();noticesRead.clear();phoneEntries=[]
 clearFileGroups();status=emptyStatus();device="local";page="chat";data=thread=detailCache=undefined
 last=lastThread=selected=step=detailError=""
 map=mapState();flow.clear()
 for(const id of ["messages","content","device","draftFiles","threadTitle","heading","planPeek","strip"])el(id).replaceChildren()
 el("draftFiles").removeAttribute("data-stamp")
 input.value=""
 el("shell").hidden=true;el("gate").hidden=false
 ;(el("onboard") as HTMLFormElement).reset()
 station=next
 enrollment()
}
function renderManager(next:Enrollment,message=""){
 station=next
 let box=document.getElementById("manageNet")
 if(!box){
  open("灯塔与子网",'<div class="networkPane" id="manageNet"></div>',true)
  box=el("manageNet")
 }
 const y=sheet.scrollTop
 box.innerHTML=membership(next)
 el("netMessage").textContent=message
 sheet.scrollTop=y
}
async function settings(){
 const seq=open("灯塔与子网","<p>正在读取本机网络…</p>",true)
 try{
  const next=await api<Enrollment>("init")
  if(sheetSeq!==seq)return
  if(!next.done||next.node!==station.node){resetNetwork(next);return}
  renderManager(next)
 }catch(err){if(seq===sheetSeq){close();fail(err)}}
}
function askChange(op:Change,p?:Member){
 if(changing||enrolling||op==="remove"&&!p)return
 clearTimeout(retryJoin)
 const prior=station
 const seq=open(label(op,prior),changeForm(prior,op,p))
 const form=el("changeNetwork") as HTMLFormElement
 form.onsubmit=async e=>{
  e.preventDefault()
  if(changing||seq!==sheetSeq)return
  const device=networkKey(prior)
  const code=op==="switch"||op==="replaceLight"?field("newTicket").value.trim():op==="revoke"||op==="renew"?prior.offer:undefined
  const address=op==="replaceLight"?field("newAddress").value.trim():undefined
  changing=true
  const busy=(on:boolean)=>sheet.querySelectorAll<HTMLButtonElement|HTMLInputElement>("button,input").forEach(b=>b.disabled=on)
  busy(true)
  el("netMessage").textContent=op==="switch"?"正在验证新子网并等待回执…":op==="replaceLight"?"正在验证新灯塔…":"正在处理…"
  try{
   const next=await api<Enrollment>("setup",{op,device,peer:p?.Node,pin:p?.Pin,address,code})
   if(seq!==sheetSeq)return
   if(!next.done||next.node!==prior.node){resetNetwork(next);return}
   const message=op==="remove"?"已移除设备，已保存的副本保留":op==="revoke"?"邀请已撤销":op==="renew"?"新邀请码已生成":"灯塔已更换"
   renderManager(next,message)
   void refresh()
  }catch(error){
   if(seq!==sheetSeq)return
   const msg=error instanceof Error?error.message:"操作未完成，请核对当前网络"
   try{
    const next=await api<Enrollment>("init")
    if(seq!==sheetSeq)return
    if(networkKey(next)!==device||next.done!==prior.done||next.pending!==prior.pending||next.network!==prior.network){
     resetNetwork(next);if(!next.done)note(msg,true)
    }else if(p||next.offer!==prior.offer)renderManager(next,msg)
    else el("netMessage").textContent=msg
   }catch{if(seq===sheetSeq){close();if(paired)void refresh();else note(msg,true)}}
  }finally{changing=false;if(seq===sheetSeq)busy(false)}
 }
}
type Archive={id:string;at:number}
async function archives(){
 const seq=open("历史对话","<p>正在读取…</p>",true)
 try{
  const rows=await api<Archive[]>("archives")
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML='<p>仅保存在这台手机上，不会加入当前子网的对话上下文。</p>'+
   (rows.map(r=>row("archive",r.id,"chat","手机 Rhyax · "+r.id.slice(-6),new Date(r.at).toLocaleString())).join("")||"<p>暂无其他子网的手机对话。</p>")
 }catch(e){if(seq===sheetSeq)el("sheetBody").textContent="未能读取历史对话"}
}
async function previousChat(archive:string){
 const seq=open("历史对话","<p>正在读取…</p>",true)
 try{
  const old=await api<{messages:Message[];media:Record<string,Picked[]>}>("archive",{archive})
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML=btn("archives","",icon("back")+"全部历史对话","netBtn")+(old.messages||[]).map(m=>
   `<div class="block"><small>${m.role==="user"?"你":"手机 Rhyax"} · ${time(m.at)}</small><div class="fileExtract">${esc(m.text)}</div>`+
    (old.media?.[m.id||""]||[]).map(f=>btn("archiveFile",[archive,m.id,f.id].join("/"),fileIcon(f)+fileCaption(f),"pickTile")).join("")+"</div>").join("")
 }catch{if(seq===sheetSeq)el("sheetBody").textContent="历史对话暂不可用"}
}
async function previousFile(ref:string){
 const [archive,id,file]=ref.split("/")
 const seq=open("历史附件","<p>正在读取…</p>",true)
 try{
  const r=await api<{text:string;images?:string[]}>("archiveFile",{archive,id,file})
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML=btn("archive",archive,icon("back")+"返回历史对话","netBtn")+mediaBody(r)
 }catch{if(seq===sheetSeq)el("sheetBody").textContent="该附件未保存在本机"}
}
async function method(id:string){
 const k=data?.knowledge?.find(m=>m.id===id)
 if(!k)return
 const seq=open(k.summary,"<p>正在按需读取…</p>")
 try{
  const r=await action<{body:string}>("method",{id})
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML=`<div class="report">${md.render(r.body)}</div>`
 }catch(e){if(seq===sheetSeq){close();fail(e)}}
}

el("content").addEventListener("input",e=>{
 const field=e.target as HTMLInputElement
 if(field.id!=="mapSearch")return
 map.query=field.value;map.page=0
 const pos=field.selectionStart
 render()
 const next=document.getElementById("mapSearch") as HTMLInputElement|null
 next?.focus({preventScroll:true});next?.setSelectionRange(pos,pos)
})
async function click(op:string,k:string){
 switch(op){
 case "close":if(!changing)close();return
 case "pair":if(map.scope==="own"){await settings();return}
 case "people":case "users":users.open(station.node||"",station.device||"手机");return
 case "paths":showPaths();return
 case "settings":case "rights":await settings();return
 case "netAsk":askChange(k as Change);return
 case "netRemove":{
  const p=station.members?.find(p=>p.Node===k)
  if(p?.Pin)askChange("remove",p)
  return
 }
 case "netCancel":if(!changing){if(paired)renderManager(station);else close()}return
 case "copyNet":{
  if(!station.offer)return
  try{await navigator.clipboard.writeText(station.offer);el("netMessage").textContent="已复制子网邀请码"}
  catch{const r=document.createRange();r.selectNodeContents(el("netCode"));getSelection()?.removeAllRanges();getSelection()?.addRange(r);el("netMessage").textContent="已选中邀请码，请长按复制"}
  return
 }
 case "archives":await archives();return
 case "archive":await previousChat(k);return
 case "archiveFile":await previousFile(k);return
 case "home":navigate("chat");return
 case "local":choose("local");return
 case "model":modelSettings();return
 case "introduce":await introduce(k);return
 case "tab":selected=step="";navigate(k);return
 case "refresh":void refresh();return
 case "picker":await picker();return
 case "choose":choose(k);return
 case "desk":choose(identities.get(k)||"");return
 case "linkedPlan":{
  if(!tasks().some(t=>t.id===k)){toast("任务暂未同步，已保留原对话");return}
  selected=k;step="";navigate("tasks");return
 }
 case "taskView":navigate("tasks");return
 case "output":case "exportPlan":{
  const [sid,i,chatID,digest]=JSON.parse(k) as [string,number,string?,string?]
  const v=chatID?undefined:details(),m=chatID?status.plans?.[chatID]:v?.state
  const proof=chatID?m?.outputs?.[sid]:v?.proofs?.[sid],name=proof?.files?.[i]
  if(!m||!proof||!name||!readable(proof,name)||chatID&&(device!=="local"||digest!==proof.digest||page!=="chat"))return
  const currentStamp=()=>chatID?JSON.stringify([station.node,sender(),page,chatID,status.plans?.[chatID]?.stamp]):detailStamp()
  const stamp=currentStamp()
  const q={id:chatID||selected,device,node:station.node,coordinator:m.coordinator,revision:m.revision,term:m.term,step:sid,digest:proof.digest,text:name}
  if(op==="exportPlan"){
   if(el("receiptPreview").dataset.stamp!==stamp)throw Error("交付已更新，请重新打开")
   if(await api("savePlanFile",{...q,name:name.split("/").pop()}))toast("已另存文件")
   return
  }
  const info=await api<{sha256:string;bytes:number;text?:string;truncated?:boolean}>("output",q)
  if(stamp!==currentStamp())return
  open(name,`<div id="receiptPreview" data-stamp="${esc(stamp)}"><p>手机本地副本 · ${bytes(info.bytes)}</p><small>SHA-256 · ${esc(info.sha256)}</small>
   <div class="chips">${btn("exportPlan",k,"另存到…","chip")}</div>${info.text===undefined?"<p>另存后可用系统应用打开。</p>":`<pre class="phoneCheck">${esc(info.text)}</pre>${info.truncated?"仅预览前 128 KiB":""}`}</div>`,true)
  return
 }
 case "redo":{
  const v=details(),p=v?.task.steps?.find(x=>x.id===k)
  if(!v||!p||!v.state.redo?.[k])return
  const id=uid(),stamp=detailStamp()
  open("补充并继续",`<p>${esc(p.name)} · 仅重做失败步骤和依赖它的后续步骤</p><textarea id="redoText" rows="5" placeholder="填写补充要求"></textarea><div class="chips">${btn("submitRedo",id,"继续","chip")}</div>`)
  const submit=sheet.querySelector<HTMLButtonElement>('[data-ui="submitRedo"]')!
  submit.onclick=async e=>{
   e.stopPropagation()
   const text=field("redoText").value.trim()
   if(!text){field("redoText").focus();return}
   if(stamp!==detailStamp()){close();toast("任务版本已更新，请重新选择步骤");return}
   submit.disabled=true
   const seq=sheetSeq
   try{
    await api("redo",{device,id:selected,step:k,text,key:id,node:station.node,revision:v.state.revision,term:v.state.term,coordinator:v.state.coordinator})
    if(sheetSeq===seq)close()
    toast("已提交补充，等待司南回执")
   }catch(err){fail(err);submit.disabled=false}
   finally{detailCache=undefined;void refresh()}
  }
  return
 }
 case "inviteYes":case "inviteNo":{
  const t=current()
  if(controlling||device==="local"||!t?.inviteFrom||k!==t.id||!status.write)return
  controlling=true;render()
  try{
   await api("collaboration",{device,id:k,kind:op==="inviteYes"?"accept":"decline",key:uid(),nodeTime:t.updated,peer:t.inviteFrom,text:t.invitation||""})
   toast(op==="inviteYes"?"电脑已接单":"已拒绝邀请")
  }finally{controlling=false;void refresh();render()}
  return
 }
 case "resume":case "pause":case "stop":await control(op,k);return
 case "confirmStop":{
  close()
  const t=current(),m=t&&lifecycle(t)
  if(!t||!m||JSON.stringify([t.id,m.revision,m.term])!==k){toast("任务已变化，请重新核对");return}
  await control("stopConfirmed",t.id);return
 }
 case "task":{
  const task=tasks()[Number(k)]
  if(!task)return
  if(!task.id){open(task.title,`<div class="report">${md.render(task.answer||task.phase)}</div>`);return}
  selected=task.id;step="";navigate("tasks");return
 }
 case "pick":await pick(k);return
 case "showMedia":await showMedia(k);return
 case "unpick":{
  if(sending||picking)return
  const d=draft(),f=d.files?.find(f=>f.id===k)
  if(f){discard(device,[f]);d.files=d.files?.filter(f=>f.id!==k);d.key=uid();chat()}
  return
 }
 case "mode":
  if(draft().files?.length){toast("附件将发送到当前对话，请先发送或移除");return}
  showModes();return
 case "projects":navigate("projects");return
 case "swarmPicker":{
  if(device==="local"){
   const seq=open("选择蜂群入口","<p>正在查询司南…</p>")
   try{
    const next=await api<NonNullable<View["entry"]>>("entries",{device})
    if(seq!==sheetSeq)return
    phoneEntries=next
   }catch(e){if(seq===sheetSeq){close();fail(e)}return}
  }
  open("选择蜂群入口",entries().map(p=>row("swarmEntry",p.id,"pc",p.name)).join("")||"<p>暂时没有可接单的电脑</p>")
  return
 }
 case "swarmEntry":case "modeSet":{
  if(thread||!hasStudio()||draft().files?.length||sending||picking)return
  const d=draft()
  if(op==="swarmEntry"){
   if(!entries().some(p=>p.id===k)){showModes();return}
   d.mode="swarm";d.peer=k
  }else if(k==="device"||k==="plan"||k==="project"){d.mode=k;delete d.peer}
  else return
  d.key=uid()
  close();chat();return
 }
 case "notice":await notice(notices()[Number(k)]);return
 case "methodView":await method(k);return
 case "screen":await desktop();return
 case "file":case "attachment":{
  const f=(op==="file"?data?.files:thread?.items?.flatMap(m=>m.attachments||[]))?.find(x=>x.id===k)
  if(f)await preview(f,op==="attachment")
  return
 }
 case "nodes":case "direct":{
  if(op==="direct"&&(device==="local"||!!data?.mapId)){users.open(station.node||"",station.device||"手机",k);return}
  const n=data?.peers?.find(x=>x.node===k)
  if(n)navigate("chat",{node:k,name:person(n),kind:op})
  return
 }
 case "map":map=mapState(k);break
 case "subnet":map=mapState("people",k);break
 case "mapPage":map.page+=k==="prev"?-1:1;break
 case "layout":map.layout=k==="index"?"index":"detail";break
 case "clearMap":map.query="";break
 case "locate":case "node":map.layout="detail";map.node=k;break
 case "gear":case "profile":{
  const n=data?.peers?.find(p=>p.node===k)
  if(data)open(n?person(n):nameOf(),profile(n?.profile||data.profile,n?person(n):nameOf()))
  return
 }
 default:return
 }
 render()
 if(op==="locate")graph.locate(k)
}
document.addEventListener("click",ev=>{
 const target=ev.target as Element
 if(target.closest("a")){ev.preventDefault();toast("外部链接请复制后在浏览器打开");return}
 const button=target.closest<HTMLElement>("[data-ui]")
 if(button){ev.preventDefault();void click(button.dataset.ui!,button.dataset.value||"").catch(fail)}
})
sheet.oncancel=e=>{e.preventDefault();if(!changing)close()}
sheet.onclick=e=>{if(!changing&&e.target===sheet&&e.clientY<sheet.getBoundingClientRect().top)close()}
Object.assign(window,{studioBack(){
 if(document.activeElement instanceof HTMLInputElement||document.activeElement instanceof HTMLTextAreaElement){
  document.activeElement.blur()
  return true
 }
 if(users.back())return true
 if(sheet.open){if(!changing)close();return true}
 if(!paired)return false
 if(thread){navigate("contacts");return true}
 if(page==="tasks"&&selected){selected=step="";navigate("tasks");return true}
 if(page==="projects"){navigate("chat");return true}
 if(page!=="chat"){navigate(tabs.some(t=>t[0]===page)?"chat":"more");return true}
 return false
}})
