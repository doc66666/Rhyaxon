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
type Message = {text:string; at:number; role?:string; mine?:boolean; state?:string; pending?:boolean; card?:{kind:string}; id?:string; attachments?:FileItem[]; task?:string}
type Notice = {id:string; at:number; device:string; title:string; failed?:boolean; read?:boolean}
type View = {studio?:boolean; entry?:{id:string; name:string}[]; messages?:Message[]; tasks?:Task[]}
type Status = {name:string; devices:Record<string,Target>; write:boolean; studio?:boolean; identities?:Record<string,string>; until:number; view?:View; notices?:Notice[]; unavailable?:boolean}
type Machine = Peer & {own:boolean; direct:boolean; profile:Profile}
type Memory = Knowledge & {adopted?:boolean; uses?:number}
type Panel = {local:string; leader:string; profile:Profile; peers?:Machine[]; knowledge?:Memory[]; screen?:boolean; timers?:{title:string; next:number; paused?:boolean}[]; files?:FileItem[]; items?:{name:string; direction:string; status:string; total:number; bytes:number; at:number; rate:number; kind:string; description:string; online:boolean; disabled:boolean}[]}
type Quote = {title:string; run?:string; card?:string; steer?:string}
type Draft = {attachment?:{file:string;name:string};text:string; key:string; mode:"device"|"plan"|"swarm"; peer?:string; quote?:Quote}
type Thread = {node:string; name:string; kind:"direct"|"nodes"; epoch?:string; items?:Message[]}
const emptyStatus=():Status=>({name:"",devices:{},write:false,until:0})
const uid=()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("")
const input=el("compose") as HTMLTextAreaElement
const pin=el("pin") as HTMLInputElement
const sheet=el("sheet") as HTMLDialogElement
const graph=mapCanvas(el("content")), flow=new MemoryFlow()
const drafts=new Map<string,Draft>()
const identities=new Map<string,string>()
const noticesRead=new Set<string>()
let paired=false,foreground=false,network=false,sending=false
let station={origin:"",fingerprint:"",paired:false}
let status=emptyStatus(), device="", page="chat", selected="", step="", map=mapState()
let thread:Thread|undefined, data:Panel|undefined
let generation=0, polling=false, last="", lastThread="", sheetSeq=0, toastTimer=0, pollTimer=0, expiry=0
let port:MessagePort, sequence=0
const pending=new Map<number,{resolve:(r:unknown)=>void; reject:(e:Error)=>void}>()
const tabs=[["devices","nodes","设备"],["chat","chat","对话"],["tasks","graph","任务"],["inbox","bell","通知"],["more","more","更多"]]
const links=[["contacts","people","对话与联系人"],["schedule","clock","桌面与日程"],["results","folder","任务成果"],["transfers","transfer","文件传输"],["profiles","pc","设备中心"],["abilities","interlink","能力中心"],["memory","pool","记忆中心"],["settings","lock","连接设备"]]
const mark=(id:string)=>[...identities].find(([,target])=>id===target)?.[0]||id
const nameOf=()=>status.devices[device]?.name||"选择设备"
const tasks=()=>status.view?.tasks||[]
const current=()=>tasks().find(t=>t.id===selected)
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
function reset(){
 paired=false;network=false;generation++;clearTimeout(expiry);clearTimeout(pollTimer)
 drafts.clear();identities.clear();noticesRead.clear();close();flow.clear()
 device=selected=step=last=lastThread="";thread=undefined;data=undefined;status=emptyStatus();page="chat"
 for(const id of ["content","messages","context","device","heading","threadTitle","status","strip","toast"])el(id).replaceChildren()
 graph.sync()
 input.value=pin.value=""
 el("shell").hidden=el("toast").hidden=true
 el("gate").hidden=el("pairing").hidden=false
 el("connection").textContent="配对码可在 24 小时内重复使用"
}
function ready(){
 paired=true;el("gate").hidden=true;el("shell").hidden=false
 navigate("chat")
}
window.addEventListener("message",async event=>{
 if(port||event.data!=="studio"||!event.ports[0])return
 port=event.ports[0]
 port.onmessage=({data})=>{
  if(data==="resume"||data==="pause"){
   foreground=data==="resume"
   if(foreground&&paired)void refresh()
   if(!foreground){clearTimeout(pollTimer);if(document.getElementById("desktop"))close()}
   return
  }
  const v=JSON.parse(data), entry=pending.get(v.id)
  pending.delete(v.id)
  if(v.code===401)reset()
  if(v.error)entry?.reject(new Error(v.error))
  else entry?.resolve(v.value)
 }
 try{
  station=await api<typeof station>("init")
  if(station.paired)ready();else reset()
 }catch(err){fail(err)}
})
el("pairing").onsubmit=async e=>{
 e.preventDefault()
 if(!/^\d{12}$/.test(pin.value))return
 pin.blur()
 const button=el("pair") as HTMLButtonElement
 button.disabled=true
 el("connection").textContent="正在验证配对码…"
 try{
  const r=await api<{persistent:boolean}>("pair",{code:pin.value})
  pin.value="";ready()
  if(!r.persistent)toast("本次连接仅在应用打开时有效")
 }catch(err){fail(err)}finally{button.disabled=false}
}
mountBrand(el("signature"));mountBrand(el("logo"))
el("refresh").innerHTML=icon("sync")
el("send").innerHTML=icon("send");el("pick").innerHTML=icon("attach")
el("handNav").innerHTML=tabs.map(([k,g,n])=>btn("tab",k,icon(g)+`<span>${n}</span>`,"",n)).join("")
function draft(){
 const k=sender()
 if(!drafts.has(k))drafts.set(k,{text:"",key:uid(),mode:"device"})
 return drafts.get(k)!
}
function fit(){
 input.style.height="auto";input.style.height=Math.min(input.scrollHeight,144)+"px"
}
input.oninput=()=>{const d=draft();d.text=input.value;d.key=uid();fit()}
function notices(){
 const list=[...(status.notices||[])]
 for(const t of tasks())if(t.kind==="定时"&&t.id&&!list.some(n=>n.id===t.id&&n.device===device))list.push({id:t.id,device,title:t.title,at:t.updated||0,failed:t.phase==="未完成"})
 return list.sort((a,b)=>b.at-a.at)
}
function header(){
 el("device").innerHTML=`<i class="presence ${network&&status.view?"online":""}"></i><b>${esc(nameOf())}</b>`+icon("down")
 for(const b of el("handNav").querySelectorAll("button")){
  if(b.dataset.value===(tabs.some(t=>t[0]===page)?page:"more"))b.setAttribute("aria-current","page")
  else b.removeAttribute("aria-current")
  b.classList.toggle("unread",b.dataset.value==="inbox"&&notices().some(n=>!n.read&&!noticesRead.has(n.device+n.id)))
 }
 const text=!network?"正在恢复连接…":!device?"暂无已配对设备":status.unavailable?"设备暂时离线或已移除":!status.studio?"旧版连接，请更新接入站后重新配对":status.view&&!hasStudio()?"这台电脑需升级客户端以显示完整工作台":""
 el("strip").textContent=text;el("strip").hidden=!text
}
function navigate(to:string,room?:Thread){
 ++generation;close();flow.clear();last=lastThread="";data=undefined;thread=room;page=to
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
function picker(){
 open("切换设备",Object.values(status.devices).map(t=>row("choose",t.id,"pc",t.name,
  [t.id===device?"当前设备":"",t.online?"在线":"暂离"].filter(Boolean).join(" · "),avatar(mark(t.id),t.online))).join("")||nothing("nodes","暂无已配对设备"))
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
  network=true;status=v
  for(const task of v.view?.tasks||[]){
   task.steps?.forEach((p,i)=>{
    if(task.kind==="蜂群")p.name=swarmStepName(p.name,p.deps.length)
    if(task.kind==="计划")p.name=stepTitle(p.name,i)
    const id=v.identities?.[p.identity]
    if(id&&v.devices[id])p.actor=v.devices[id].name
   })
  }
  clearTimeout(expiry)
  if(v.until)expiry=window.setTimeout(()=>{
   void api("logout").catch(()=>{})
   reset()
  },Math.max(0,v.until*1000-Date.now()))
  for(const k of drafts.keys())if(!v.devices[k.split("/")[0]])drafts.delete(k)
  if(!v.devices[device]){
   const id=Object.keys(v.devices)[0]
   if(id){choose(id);return}
   device="";close();data=thread=undefined;flow.clear();el("content").replaceChildren();last=""
  }
  identities.clear();for(const [node,id] of Object.entries(v.identities||{}))identities.set(node,id)
  if(v.unavailable){close();data=undefined;thread=undefined;flow.clear();el("content").replaceChildren();last=""}
  header();render()
  if(!hasStudio())return
  if(thread){
   const r=await action<{items:Message[];epoch:string}>("history",{peer:thread.node,kind:thread.kind})
   if(thread){thread.items=r.items;thread.epoch=r.epoch}
  }else if(["devices","profiles","contacts","memory","schedule","results","abilities","transfers","handoff"].includes(page)){
   const kind=["profiles","contacts","handoff"].includes(page)?"devices":page
   data=await action<Panel>("panel",{kind})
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

const modes={device:"当前设备",plan:"司南计划",swarm:"蜂群协作"}
function chat(){
 const d=draft(),writing=status.write&&!!status.view&&(!thread||thread.kind==="direct"&&!!thread.epoch)
 const label=thread?.name||nameOf()
 el("threadTitle").innerHTML=(thread?btn("tab","contacts",icon("back"),"","返回联系人"):"")+
 avatar(thread?.node||mark(device),!!status.view)+`<span><strong>${esc(label)}</strong><small>${thread?thread.kind==="direct"?"用户对话":"设备交接 · 只读":status.write?"设备对话":"设备对话 · 只读"}</small></span>`+
 btn("tab",thread?"contacts":"schedule",icon(thread?"people":"pc"),"",thread?"联系人":"桌面与日程")
 const msgs=thread?thread.items||[]:status.view?.messages||[]
 const invites=thread?.kind==="direct" ? (status.view?.tasks||[]).filter(t=>t.inviteFrom===thread?.node) : []
 const stamp=JSON.stringify([msgs,thread?.epoch,device,status.view!==undefined,invites,status.write])
 const host=el("messages")
 if(stamp!==lastThread){
  const bottom=!lastThread||host.scrollHeight-host.scrollTop-host.clientHeight<100
  lastThread=stamp
  host.innerHTML=msgs.map(m=>{
   const mine=m.mine||m.role==="user"
   const who=mine?(thread?.kind==="nodes"?nameOf():"你"):label
   const delivery=m.state==="failed"?" · 发送失败":m.state==="out"?" · 待送达":""
   const files=(m.attachments||[]).map(f=>row("attachment",f.id,"file",f.name,bytes(f.bytes||0))).join("")
   const card=m.card?.kind==="timer"&&writing?btn("timerYes",m.id||"","确认","chip")+btn("timerNo",m.id||"","取消","chip"):""
   return `<article class="turn ${mine?"sentByMe":""}">${mine?"":avatar(thread?.node||mark(device))}
    <div><small>${esc(who)}　<time>${time(m.at)}</time>${delivery}</small>
    <div class="paper">${m.task?`<small>${esc(m.task)}</small>`:""}${md.render(m.text||(m.pending?"正在处理…":""))}${files}${card}</div></div></article>`
  }).join("")||nothing(thread?"people":"chat",status.view?thread?"还没有往来记录":"从这台设备开始":"等待设备同步",status.view&&!thread&&status.write?"直接提问，或在输入框下方选择协作方式。":"")
  if(invites.length)host.insertAdjacentHTML("beforeend",invites.map(t=>`<div class="block"><b>${t.project?"工程协作 · 沙箱执行并返回成果":"协作邀请"}</b><p>${esc(t.invitation||t.title)}</p>${status.write?btn("acceptInvite",t.id,"同意","solid")+btn("declineInvite",t.id,"拒绝","chip"):"只读"}</div>`).join(""))
  if(bottom)host.scrollTop=host.scrollHeight
 }
 el("composer").hidden=!writing
 el("pick").hidden=!hasStudio()||!!d.quote||d.mode!=="device"||!!d.attachment
 el("mode").hidden=!!thread||!hasStudio()||!!d.quote||!!d.attachment
 el("mode").innerHTML=icon(d.mode==="device"?"pc":d.mode==="plan"?"graph":"swarm")+modes[d.mode]+icon("down")
 el("context").hidden=!d.quote&&!d.attachment
 el("context").innerHTML=d.attachment?icon("file")+"<span>"+esc(d.attachment.name)+"</span>"+btn("unquote","",icon("close"),"","移除附件"):d.quote?icon("bookmark")+`<span>${esc(d.quote.title)}</span>`+btn("unquote","",icon("close"),"","取消引用"):""
 el("status").textContent=sending?"正在发送":!network?"等待连接":status.view?"已同步":"同步中"
 input.placeholder=thread?"发送消息…":d.quote?"补充你的要求…":"发给这台电脑…"
 if(input.value!==d.text)input.value=d.text
 ;(el("send") as HTMLButtonElement).disabled=sending||!network||!writing
 if(writing)fit()
}
function quote(id:string,q:Quote){
 if(!status.devices[id]||!status.write)return
 choose(id)
 const d=draft()
 delete d.attachment;d.quote=q;d.mode="device";d.key=uid()
 chat();input.focus()
}
el("composer").onsubmit=async event=>{
 event.preventDefault()
 const d=draft(),text=d.text.trim(),id=sender(),key=d.key
 if(!text&&d.attachment){toast("请同时填写附件说明");return}
 if(!text||sending||!network||!status.view||!status.write)return
 input.blur()
 const op=thread?"direct":d.attachment?"document":d.mode==="device"?"send":"start"
 const t=thread
 const gen=generation
 sending=true;chat()
 try{
  const params= t?{kind:t.kind,peer:t.node,id:t.epoch}:op==="start"?{kind:d.mode,peer:d.peer}:{run:d.quote?.run,card:d.quote?.card,steer:d.quote?.steer}
  const out=await api<{result?:{id:string;owner:string}}>(op,{device,key,text,...params,...d.attachment})
  if(drafts.get(id)?.key===key)drafts.delete(id)
  if(gen!==generation)return
  if(op==="start"){
   const target=identities.get(out.result?.owner||"")
   selected=out.result?.id||"";step=""
   if(target&&target!==device){device=target;status.view=undefined;map=mapState()}
   navigate("tasks")
   toast(target?"已交给 "+nameOf():"已提交，等待司南同步进度")
  }else toast(t?"消息已交给设备":"已送达 "+nameOf())
  void refresh()
 }catch(err){if(gen===generation)fail(err)}
 finally{sending=false;if(page==="chat"&&paired)chat()}
}
function showModes(){
 const list=status.view?.entry||[]
 open("执行范围",row("modeSet","device","pc","当前设备","只交给 "+nameOf())+
 row("modeSet","plan","graph","司南计划","按当前子网的司南设置分工")+
 `<h3>蜂群协作 · 选择首台设备</h3>`+
 (list.map(n=>row("modeSet",n.id,"swarm",n.name,"从这台设备开始，按需转交")).join("")||"<p>暂无可接单的蜂群设备</p>"))
}
function progress(t:Task){
 const bar=t.total?`<div class="meter"><i style="width:${Math.min(100,100*(t.done||0)/t.total)}%"></i></div>`:""
 return `<span class="taskMeta">${icon(t.kind==="蜂群"?"swarm":t.kind==="定时"?"clock":t.kind==="本机"?"pc":"graph")}${esc(t.kind)}
  <small>${time(t.updated)}</small><em>${t.total?`${t.done||0}/${t.total} · `:""}${esc(t.phase)}</em></span><strong>${esc(t.title)}</strong>${bar}`
}
function taskList(){
 const t=current()
 if(!t){
  return tasks().map((v,i)=>btn("task",String(i),progress(v),"taskRow")).join("")||nothing("graph","还没有任务","计划、蜂群和定时任务会在这里更新。")
 }
 const points=t.steps||[],active=points.find(p=>p.id===step)||points.find(p=>p.state==="running")||points[0]
 step=active?.id||""
 const writable=status.write&&hasStudio()
 const terminal=["已完成","已停止","未完成"].includes(t.phase)
 const hasOps=writable&&t.control&&!terminal
 let ops=""
 if(writable&&t.inviteFrom)ops+=`<p>${esc(t.invitation||t.title)}${t.project?" · 将在沙箱内执行工程并返回成果":""}</p>`+btn("acceptInvite",t.id,"同意","solid")+btn("declineInvite",t.id,"拒绝","chip")
 if(hasOps){
  if(t.phase==="已暂停"||t.resumable)ops+=btn("command","resume",icon("play")+"继续","chip")
  else ops+=btn("command","pause",icon("pause")+"暂停","chip")
  ops+=btn("stop","","终止","chip")
 }
 if(writable&&t.steer)ops+=btn("steer","",icon("steer")+"补充需求","chip")
 if(writable&&t.kind==="定时")ops+=btn("quote",t.id,icon("chat")+"引用结果","chip")
 let detail=""
 if(active){
  const local=t.kind==="本机"
  let controls=""
  if(t.editable&&writable){
   if(local)controls+=btn("edit","note","批注","chip")+btn("edit","mark","标记","chip")
   if(local&&!terminal||!local&&active.attempt)controls+=btn("edit","guide","补充要求","chip")
   if(!local&&t.kind!=="蜂群"){
    if(["queued","completed"].includes(active.state))controls+=btn("edit","redo",active.state==="completed"?"修改并重做":"修改要求","chip")
    if((terminal||!t.project)&&["running","recovering","completed","queued"].includes(active.state))controls+=btn("edit","continue","从这里继续","chip")
   }
  }
  detail=`<div class="stepDetail"><small>${esc(active.actor)} · ${esc(active.status)}</small><h3>${esc(active.name)}</h3>
    ${active.detail&&active.detail.trim()!==t.answer?.trim()?`<p>${esc(active.detail)}</p>`:""}${(active.notes||[]).map(n=>`<blockquote>${esc(n)}</blockquote>`).join("")}
    <div class="chips">${controls}</div></div>`
 }
 return `<div class="taskRow">${progress(t)}<div class="chips">${ops}</div></div>${points.length?'<div id="miniGraph"></div>':""}${detail}
 ${t.answer?`<div class="report"><h3>执行结果</h3>${md.render(t.answer)}</div>`:""}`
}
function showEdit(kind:string){
 const t=current(),s=t?.steps?.find(p=>p.id===step)
 if(!t||!s)return
 const key=uid()
 const warn=kind==="redo"&&s.state==="completed"?"将重新执行这个步骤与受影响的后续步骤。":""
 open(s.name,`<form id="editStep"><p role="status">${warn}</p><textarea rows="4" id="annotation" placeholder="输入这一步的${kind==="note"?"批注":kind==="mark"?"标记":"要求"}…" required maxlength="1000"></textarea>
 <button class="solid">${warn?"确认重做":"提交"}</button></form>`)
 const field=el("annotation") as HTMLTextAreaElement
 field.focus()
 el("editStep").onsubmit=e=>{
  e.preventDefault()
  if(!field.value.trim())return
  void mutate("edit",{key,id:t.id,step:s.id,revision:t.revision,attempt:s.attempt,kind,text:field.value})
 }
}
async function mutate(op:string,body:object){
 if(sending)return
 const gen=generation
 sending=true
 try{
  await action(op,body)
  close();toast("设备已确认");void refresh()
 }catch(err){if(gen===generation){
    const hint=sheet.open?el("sheetBody").querySelector<HTMLElement>("[role=status]"):null
    if(hint)hint.textContent=err instanceof Error?err.message:"未能提交"
    else {close();fail(err)}
  }}
 finally{sending=false}
}
function noticeList(){
 const alerts=tasks().filter(t=>["未完成","请在电脑确认","待处理","已挂起","待选接手方"].includes(t.phase)&&t.kind!=="定时")
 const list=notices()
 return (alerts.map(t=>row("task",String(tasks().indexOf(t)),"bell",t.title,nameOf()+" · "+t.phase)).join("")+
 list.map((n,i)=>row("notice",String(i),"clock",n.title,[status.devices[n.device]?.name,time(n.at),n.failed?"未完成":"已完成"].join(" · "))).join(""))||nothing("bell","暂无新通知","已配对设备的定时结果和当前设备的待处理事项会在这里显示。")
}
async function notice(n:Notice){
 const seq=open(n.title,"<p>正在读取来源设备…</p>")
 try{
  const r=await action<{body:string;title:string}>("result",{id:n.id},n.device)
  if(sheetSeq!==seq)return
  noticesRead.add(n.device+n.id);header()
  el("sheetBody").innerHTML=`<small>${esc(status.devices[n.device]?.name)} · ${time(n.at)}</small><div class="report">${md.render(r.body)}</div>`+
    (status.write?btn("replyNotice","",icon("chat")+"引用结果继续","solid"):row("choose",n.device,"pc","进入来源设备"))
  el("sheetBody").querySelector<HTMLElement>('[data-ui="replyNotice"]')?.addEventListener("click",()=>quote(n.device,{run:n.id,title:r.title}))
 }catch(err){if(seq===sheetSeq){close();fail(err)}}
}

function devices(p:Panel){
 const machines=p.peers||[],own=machines.filter(n=>n.own)
 const peers=map.scope==="own"?own:machines.filter(n=>!n.own)
 const profiles=new Map(peers.map(n=>[n.node,{...n.profile,displayName:status.devices[identities.get(n.node)||""]?.name||n.profile.displayName}]))
 const station={node:p.local,resources:p.profile,enabled:true,desk:{choice:{node:p.leader}}} as Device
 return topology({device:station,localName:nameOf(),peers,profiles,ownCount:1+own.length,navigation:map,canUse:n=>identities.has(n)})
}
function person(p:Machine){
 return status.devices[identities.get(p.node)||""]?.name||p.profile.displayName||"已连接设备"
}
function profile(p:Profile,label:string){
 const specs=[p.os,architecture(p.arch),p.role,p.cpu&&p.cpu+" 逻辑核",Number.isInteger(p.slots)?p.slots+" 个空闲执行位":""].filter(Boolean)
 return `<section class="block"><div class="identity">${avatar(p.node)}<span><b>${esc(label)}</b><small>${esc(specs.join(" · "))}</small></span></div>
 ${p.description?`<p>${esc(p.description)}</p>`:""}
 <div class="labels">${[...(p.tools||[]),...(p.tags||[])].map(t=>`<span>${esc(t)}</span>`).join("")}</div>
 ${(p.devices||[]).map(d=>`<p>${icon("plug")} ${esc(d.kind||d.source)} · ${d.online?d.busy?"忙碌":"在线":"离线"}${d.viewOnly?" · 只读":""}</p>`).join("")}</section>`
}
function more(){
 return `<div class="block">${avatar(mark(device),!!status.view,true)}<h2>${esc(nameOf())}</h2><small>${status.studio?"移动工作台":"基础授权"} · ${status.write?"可发送":"只读"} · ${status.until?time(status.until*1000)+" 到期":"已配对"}</small></div>`+
  links.map(([k,g,n])=>row(k==="settings"?"settings":"tab",k,g,n)).join("")
}
function panel(p:Panel){
 const peers=p.peers||[]
 switch(page){
  case "devices":return devices(p)
  case "profiles":return profile(p.profile,nameOf())+peers.map(n=>profile(n.profile,person(n))).join("")
  case "contacts":return `<h3>设备对话</h3>`+Object.values(status.devices).map(n=>row("choose",n.id,"pc",n.name,n.online?"在线":"暂离",avatar(mark(n.id),n.online))).join("")+
   `<h3>用户对话</h3>`+(peers.filter(n=>n.direct).map(n=>row("direct",n.node,"people",person(n),n.subject)).join("")||"<p>尚无可用联系人。子网内的对话自动同步。</p>")+
   `<h3>设备交接 · 只读</h3>`+(peers.map(n=>row("nodes",n.node,"nodes",person(n),n.own?"我的子网":n.subject)).join("")||"<p>暂无已连接设备</p>")
  case "schedule":return `<h3>桌面画面</h3>`+(p.screen?row("screen","","pc",nameOf(),"已共享 · 点击查看实时画面"):nothing("pc","桌面未共享","请在电脑上向接入站共享屏幕。"))+
   "<h3>定时任务</h3>"+((p.timers||[]).map(t=>`<div class="block"><b>${esc(t.title)}</b><small>${t.paused?"已暂停":t.next?"下次执行 · "+time(t.next):"等待排期"}</small></div>`).join("")||"<p>暂无日程</p>")+row("tab","inbox","bell","查看定时结果")
  case "results":return ((p.files||[]).map(f=>row("file",f.id,"file",f.name,time(f.at))).join("")+
   tasks().flatMap((t,i)=>t.answer?[row("task",String(i),"graph",t.title,t.kind+" · "+time(t.updated))]:[]).join(""))||nothing("folder","还没有可查看的成果")
  case "transfers":return (p.items||[]).map(v=>`<div class="block"><small>${esc(v.direction)} · ${time(v.at)}</small><b>${esc(v.name)}</b>
   <p>${esc(v.status)} · ${bytes(v.bytes)} / ${bytes(v.total)} ${v.rate?bytes(v.rate)+"/s":""}</p>
   <progress value="${v.bytes}" max="${Math.max(1,v.total)}"></progress></div>`).join("")||nothing("transfer","还没有传输记录","这里显示所选电脑本次运行的文件收发进度。")
  case "abilities":return profile(p.profile,nameOf())+["MCP","技能"].map(k=>`<h3>${k}</h3>`+((p.items||[]).filter(v=>v.kind===k).map(v=>`<div class="block"><b>${esc(v.name)}</b><small>${v.disabled?"已停用":v.online?"可用":"暂不可用"}</small>${v.description?`<p>${esc(v.description)}</p>`:""}</div>`).join("")||"<p>尚未配置</p>")).join("")+"<p>安装、配置与权限变更请在电脑端完成。</p>"
  case "memory":return '<section id="memoryFlow"></section>'+((p.knowledge||[]).some(m=>m.method)?"<h3>工作方法</h3>":"")+
   (p.knowledge||[]).filter(m=>m.method).map(m=>row("methodView",m.id,"pool",m.summary,(m.source===p.local?"本机发布":m.adopted?"已采用":"可查看")+(m.uses?" · 使用 "+m.uses+" 次":""))).join("")
 }
 return ""
}
function render(){
 if(!paired)return
 if(page==="chat"){chat();return}
 const detail=page==="tasks"&&!!current()
 const title=detail?"任务流程":([...tabs,...links].find(v=>v[0]===page)?.[2]||"工作台")
 const back=detail?"tasks":tabs.some(t=>t[0]===page)?"":"more"
 el("heading").innerHTML=(back?btn("tab",back,icon("back"),"","返回"):"")+`<h2>${title}</h2>`+(page==="devices"?btn("picker","",icon("pc")+"切换设备","chip"):"")
 const host=el("content")
 const stamp=JSON.stringify([page,device,selected,step,status.write,status.studio,status.view?.studio,!!status.view,status.unavailable,page==="tasks"||page==="inbox"||page==="results"?tasks():null,page==="inbox"?notices():null,data,map,status.devices])
 if(stamp===last)return
 const old=host.querySelector("task-scene")
 const info=host.querySelector<HTMLDetailsElement>("details.netInfo[open]")?.dataset.node
 const html=page==="more"?more():page==="tasks"?taskList():page==="inbox"?noticeList():!device?nothing("nodes","没有可用的设备"):status.unavailable?nothing("nodes","设备暂时不可用"):
  status.view&&!hasStudio()?nothing("lock","工作台暂不可用","请更新接入站和电脑客户端后重新配对。"):
  data?panel(data):"<p>正在同步…</p>"
 last=stamp
 host.innerHTML=html
 if(page==="devices"&&data){
  host.querySelector(".netPair")?.remove()
  const profileLink=host.querySelector<HTMLElement>('[data-ui="profile"]')
  if(profileLink)profileLink.textContent="设备详情"
  const rights=host.querySelector<HTMLElement>('[data-ui="rights"]')
  if(rights)rights.textContent="连接信息"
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
  h.innerHTML=btn("save","",icon("fetch")+"保存到手机 · "+bytes(buf.length),"chip")
  h.querySelector("button")!.onclick=()=>void api("save",{file:raw,name:f.name}).catch(fail)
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
   }catch{h.insertAdjacentHTML("beforeend","<p>此格式可保存后查看</p>")}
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
function settings(){
 open("连接设备",`<div class="block"><b>接入站</b><p>${esc(station.origin)}</p><small>证书指纹 · SHA-256</small><code>${esc(station.fingerprint)}</code></div>`+
 (paired?`<div class="block"><b>${esc(status.name)}</b><small>${status.write?"允许发送":"只读"} · ${status.studio?"完整工作台":"基础授权"} · ${status.until?time(status.until*1000)+" 到期":"已配对"}</small><p>${Object.values(status.devices).map(t=>esc(t.name)).join("、")}</p></div>`+btn("logout","","断开配对","solid"):""))
}
async function method(id:string){
 const k=data?.knowledge?.find(m=>m.id===id)
 if(!k)return
 const seq=open(k.summary,"<p>正在按需读取…</p>")
 try{
  const r=await action<{body:string}>("method",{id})
  if(seq!==sheetSeq)return
  el("sheetBody").innerHTML=`<div class="report">${md.render(r.body)}</div>`+
   (k.source!==data?.local&&!k.adopted&&status.write?btn("adopt",id,"在当前设备采用","solid"):"")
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
 const t=current()
 switch(op){
 case "close":close();return
 case "settings":case "rights":settings();return
 case "logout":{
  const out=await api<{offline?:boolean}>("logout")
  reset()
  if(out.offline)el("connection").textContent="本机已退出，请在接入站确认撤销"
  return
 }
 case "home":case "local":navigate("chat");return
 case "tab":selected=step="";navigate(k);return
 case "refresh":void refresh();return
 case "picker":picker();return
 case "choose":choose(k);return
 case "desk":choose(identities.get(k)||"");return
 case "taskView":navigate("tasks");return
 case "task":{
  const task=tasks()[Number(k)]
  if(!task)return
  if(!task.id){open(task.title,`<div class="report">${md.render(task.answer||task.phase)}</div>`);return}
  selected=task.id;step="";navigate("tasks");return
 }
 case "mode":showModes();return
 case "modeSet":{
  const d=draft();d.key=uid();d.mode=k==="device"||k==="plan"?k:"swarm";d.peer=d.mode==="swarm"?k:undefined
  close();chat();return
 }
 case "pick":{
  const d=draft(),file=await api<{file:string;name:string}>("pick")
  if(file.file&&d===draft()&&paired&&d.mode==="device"&&!d.quote){d.attachment=file;d.key=uid();chat()}
  return
 }
 case "unquote":delete draft().attachment;delete draft().quote;draft().key=uid();chat();return
 case "notice":await notice(notices()[Number(k)]);return
 case "quote":if(t)quote(device,{title:t.title,run:t.id});return
 case "steer":if(t)quote(device,{title:t.title,steer:t.steer});return
 case "timerYes":case "timerNo":
   if(!status.write||sending||!k)return
   sending=true
   try{await api("send",{device,key:uid(),card:k,text:op==="timerYes"?"是":"取消"});await refresh()}
   finally{sending=false}
   return
 case "edit":showEdit(k);return
 case "stop":open("终止任务","<p>本次执行会停止。如需稍后继续，请使用暂停。</p>"+btn("command","stop","确认终止","solid"));return
 case "command":if(t)await mutate(k,{key:uid(),id:t.id,revision:t.revision});return
 case "methodView":await method(k);return
 case "acceptInvite":case "declineInvite":await mutate("collaboration",{id:k,key:uid(),kind:op==="acceptInvite"?"accept":"decline"});return
 case "adopt":await mutate("adopt",{id:k,key:uid()});return
 case "screen":await desktop();return
 case "file":case "attachment":{
  const f=(op==="file"?data?.files:thread?.items?.flatMap(m=>m.attachments||[]))?.find(x=>x.id===k)
  if(f)await preview(f,op==="attachment")
  return
 }
 case "nodes":case "direct":{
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
sheet.oncancel=e=>{e.preventDefault();close()}
sheet.onclick=e=>{if(e.target===sheet&&e.clientY<sheet.getBoundingClientRect().top)close()}
Object.assign(window,{studioBack(){
 if(document.activeElement instanceof HTMLInputElement||document.activeElement instanceof HTMLTextAreaElement){
  document.activeElement.blur()
  return true
 }
 if(sheet.open){close();return true}
 if(!paired)return false
 if(thread){navigate("contacts");return true}
 if(page==="tasks"&&selected){selected=step="";navigate("tasks");return true}
 if(page!=="chat"){navigate(tabs.some(t=>t[0]===page)?"chat":"more");return true}
 return false
}})
