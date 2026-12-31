import {groupFiles} from "./handset-files"
import qrcode from "qrcode-generator"
import jsQR from "jsqr"
import { icon } from "./art"
import { esc } from "./station"
import { bytes, when } from "./ui"

type Card={name:string;invite:{inviter:{node:string};expiresAt:string};signature:string}
type Board={status:"ready"|"offline"|"unavailable";cards:Card[]|null;public?:Card;private?:{code:string;card:Card}}
type FileItem={id:string;name:string;bytes:number}
type Entry={id:string;at:number;text:string;mine:boolean;state:string;attachments?:FileItem[]}
type History={before:number;items:Entry[]|null;version:number}
type Peer={name:string;node:string;ref:string;epoch:string;online:boolean;pending:boolean;route:string;family?:string;sample?:Sample;version:number;unread:number}
type Delivery={Name:string;Size:number;Hash:string}
type Job={
 Spec:{Origin:string;ID:string;Goal:string;Mode:string;Project:boolean;Round:number;Until:number;Contract?:string;Parties:{Peer:string;Role?:string;Preference?:string;Depends?:number[]}[]}
 Answer:string;Reason:string;Phase:string;Updated:number;Paused:boolean;Previous?:string;Bound:boolean;Index:number
 Reports?:{Graph?:{Name:string}[];State:string;Progress?:{Done:number;Steps:number;Active:number};Reason?:string;Version:number;Reused?:boolean}[]
 PeerStates?:string[];Notes?:string[];NoteBy?:Record<number,string>;Files?:Delivery[];Versions?:Delivery[];HandoffNames?:string[]
 Attachments?:{Name:string;Peer:string;Local?:string;Share:{id:string;artifact:{sha256:string;bytes:number}}}[]
 Build?:{Web?:{entry:string;mount:string};WebURL?:string;Missing?:Record<number,number>;Checks?:string[]}
}
type Jobs={Key:string;Self:string;Jobs:Record<string,Job>|null;Peers?:{Peer:string;Owner:string;Online:boolean}[]}
type RevisionDraft={text:string;key:string;inherit?:boolean;target?:string}
type Api=<T>(action:string,body?:object)=>Promise<T>
type Draft={text:string;files:FileItem[];key:string}
type Page="inbox"|"discover"|"lookup"|"mine"|"chat"|"label"|"delegate"|"jobs"|"legacy"
export type Sample={directMs:number;relayMs:number;at:number;preferRelay:boolean}
export function sampleInfo(s?:Sample){
 if(!s||!s.at||Date.now()-s.at>=30000||s.directMs<=0||s.relayMs<=0)return ""
 return "直连 "+s.directMs+" ms · 中继 "+s.relayMs+" ms"+(s.preferRelay?" · 短请求优先中继":"")
}
const short=(s:string)=>s.slice(-8)
const uid=()=>crypto.randomUUID().replaceAll("-","")
const expiry=(c:Card)=>new Date(c.invite.expiresAt).toLocaleString("zh-CN",{month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit"})
const btn=(op:string,label:string,v="",style="")=>`<button type="button" data-user="${op}" data-value="${esc(v)}" class="${style}">${label}</button>`
const pic=(op:string,g:string,title:string)=>`<button type="button" data-user="${op}" aria-label="${title}">${icon(g)}</button>`
const face=(name:string)=>`<span class="dmFace">${esc(Array.from(name)[0]||"人")}</span>`
const title=(name:string,sub:string)=>`<span class="dmInfo"><b>${esc(name)}</b><small>${esc(sub)}</small></span>`
const tabNames={inbox:"私聊",discover:"发现",lookup:"联系码",mine:"我的名片",jobs:"委托"}
const labels:Record<string,string>={recovering:"待恢复",failed:"受阻",disconnected:"连接中断",bound:"已就绪",accepted:"已接单",waiting:"等待中",asking:"等待对方确认",draft:"准备中",invited:"待处理",preparing:"准备中",binding:"正在连接",running:"执行中",review:"核对交付",done:"已完成",hung:"已挂起",stopped:"已停止",left:"已退出"}
const reach=(p:Peer)=>p.pending?"待回执":!p.online?"离线":p.route==="direct"?"已直连"+(p.family?" · "+p.family:""):p.route==="relay"?"经中继":"在线"

export function userNetwork(api:Api){
 const host=document.getElementById("userNetwork")!
 const el=(id:string)=>host.querySelector<HTMLElement>("#"+id)!
 const input=(id:string)=>el(id) as HTMLInputElement
 let destination="",me="",myName="",query="",code="",legacy="",note="",revision=0,busy=false,polling=false
 let page:Page="inbox",peers:Peer[]=[],peer:Peer|undefined,board:Board|undefined,found:Card|undefined,jobs:Jobs|undefined
 let cards:Card[]=[],items:Entry[]=[],before=0,version=-1,active=true,timer=0
 const drafts=new Map<string,Draft>()
 const aliases=new Map<string,string>()
 const current=(n:number)=>revision===n&&!host.hidden
 const call=<T>(op:string,data:object={})=>api<T>("people",{op,node:me,...data})
 const key=(id:string)=>JSON.stringify(["contact-label",me,id])
 function alias(id:string){
  try{return aliases.get(id)??localStorage.getItem(key(id))??""}catch{return aliases.get(id)||""}
 }
 function rename(id:string,name:string){
  aliases.set(id,name.trim())
  try{if(name.trim())localStorage.setItem(key(id),name.trim());else localStorage.removeItem(key(id))}catch{}
 }
 const nameOf=(p:Peer)=>alias(p.node)||p.name||"用户 "+short(p.node)
 const bind=(p:Peer)=>({peer:p.node,epoch:p.epoch})
 function draft(p:Peer){
  let d=drafts.get(p.epoch)
  if(!d){d={text:"",files:[],key:uid()};drafts.set(p.epoch,d)}
  return d
 }
 function discard(epoch:string,files:FileItem[]){
  if(files.length)void api("discard",{device:"dm:"+epoch,files:files.map(f=>f.id)}).catch(()=>{})
 }
 function hide(){
  revision++;clearTimeout(timer);host.hidden=true;host.replaceChildren()
  document.getElementById("shell")!.inert=false
  busy=false;board=found=jobs=peer=undefined;peers=[];cards=[];items=[];note=query=legacy=code=""
 }
 function reset(){
  hide()
  for(const [epoch,d] of drafts)discard(epoch,d.files)
  drafts.clear();aliases.clear();changes.clear();preview=previewJob=nextJob=focusedJob='';needsSnapshot=true;me=myName=""
 }
 function feedback(s=""){
  note=s
  const e=el("dmNote")
  if(e){e.textContent=s;e.hidden=!s}
 }
 function listPeople(){
  const q=query.trim().toLowerCase()
  const lookup=page==="lookup"
  cards=lookup?(found?[found]:[]):(board?.cards||[]).filter(c=>(c.name+" "+c.invite.inviter.node+" "+alias(c.invite.inviter.node)).toLowerCase().includes(q))
  const empty=q?"没有匹配的用户":board?.status==="offline"?"灯塔暂时离线":board?.status==="unavailable"?"在线目录不可用，请确认灯塔已升级到 0.6.0":board?"还没有公开名片的用户":"正在读取在线目录…"
  el("dmCards").innerHTML=cards.map((c,i)=>{
   const id=c.invite.inviter.node,p=peers.find(p=>p.node===id),name=alias(id)||c.name
   return `<div class="dmRow">${face(name)}${title(name,(name!==c.name?c.name+" · ":"")+short(id)+" · "+(p?reach(p):lookup?"有效至 "+expiry(c):"在线"))}${btn("add",p?"私聊":"添加",String(i),"netBtn")}</div>`
  }).join("")||(lookup?"":`<div class="dmEmpty"><p>${empty}</p>${btn("lookup","用联系码添加","","netBtn")}</div>`)
 }
 function inbox(){
  el("dmRows").innerHTML=peers.map(p=>btn("talk",face(nameOf(p))+title(nameOf(p),short(p.node)+" · "+reach(p))+(p.unread?`<b class="dmBadge">${p.unread}</b>`:icon("right")),p.node,"dmRow")).join("")||
    `<div class="dmEmpty">${icon("people")}<h3>添加第一位联系人</h3><p>可以与其他子网的用户私聊和互发文件。联系人无法查看你的子网设备。</p>${btn("discover","发现用户","","netBtn primary")}${btn("lookup","输入联系码","","netBtn")}</div>`
 }
 function mine(){
  const c=board?.public,saved=board?.private,ready=board?.status==="ready"
  el("dmRows").innerHTML=`<section class="netCard"><label>对外显示名称<input id="publicName" value="${esc(c?.name||myName)}" ${c?"readonly":""}></label>
   <div class="netLine"><div><b>同灯塔可见</b><small>${c?ready?"已公开至 "+esc(expiry(c))+"，退出应用后隐藏。":"恢复主灯塔连接后重新展示。":ready?"开启后，同一灯塔的用户可按名称或 ID 添加你。":board?.status==="offline"?"主灯塔离线，私下码仍可查看。":"在线发现需要 0.6.0 灯塔，可使用私下联系码。"}</small></div>
   <button type="button" data-user="${c?"hide":"show"}" role="switch" class="dmSwitch" aria-label="同灯塔可见" aria-checked="${!!c}" ${!ready&&!c?"disabled":""}></button></div></section>
   <section class="netCard dmCode"><h3>我的私下联系码</h3>${saved?`<small>${esc(saved.card.name)} · 有效至 ${esc(expiry(saved.card))}</small><canvas id="dmQR" aria-label="联系码二维码"></canvas><input readonly aria-label="我的联系码" id="dmKey" value="${esc(saved.code)}">
   <div class="netButtons">${btn("copy","复制联系码","","netBtn primary")}${btn("revoke","撤销","","netBtn warn")}</div>`:btn("code","生成联系码","","netBtn primary")}
   <p>24 小时内可重复使用。持码者可直接添加你，请私下分享。撤销不会移除已有联系人。</p></section>`
  if(saved){
   const qr=qrcode(0,"M");qr.addData(saved.code);qr.make()
   const canvas=el("dmQR") as HTMLCanvasElement,n=qr.getModuleCount()
   canvas.width=canvas.height=8*(n+8)
   const ctx=canvas.getContext("2d")!
   ctx.fillStyle="#fff";ctx.fillRect(0,0,canvas.width,canvas.height);ctx.fillStyle="#000"
   for(let r=0;r<n;r++)for(let c=0;c<n;c++)if(qr.isDark(r,c))ctx.fillRect((c+4)*8,(r+4)*8,8,8)
  }
 }
 let focusedJob="",nextJob="",preview="",previewJob="",previewHash="",previewName="",needsSnapshot=true
 const changes=new Map<string,RevisionDraft>()
 const ticket=(j:Job)=>({id:j.Spec.ID,origin:j.Spec.Origin,round:j.Spec.Round})
 const editKey=(j:Job,next=false)=>JSON.stringify(["coop-v1",me,ticket(j),next])
 function loadEdit(k:string):RevisionDraft{
  const active=changes.get(k)
  if(active)return active
  try{const x=JSON.parse(localStorage.getItem(k)||"null");if(x&&typeof x.text==="string"&&typeof x.key==="string"){changes.set(k,x);return x}}catch{}
  return {text:"",key:uid()}
 }
 function saveEdit(k:string,d?:RevisionDraft){
  if(d)changes.set(k,d);else changes.delete(k)
  try{if(d)localStorage.setItem(k,JSON.stringify(d));else localStorage.removeItem(k)}catch{}
 }
 function who(id:string){
  const p=peers.find(x=>x.node===id)
  return id==="former"?"原协作者":id===me?"我":p?nameOf(p):alias(id)||short(id||"")
 }
 const state=(j:Job)=>(j.Paused?"已暂停 · ":"")+(labels[j.Phase]||j.Phase||"等待状态")
 const closed=(j:Job)=>["left","done","stopped","hung"].includes(j.Phase)
 function jobList(){
  const rows=Object.values(jobs?.Jobs||{}).sort((a,b)=>b.Updated-a.Updated)
  if(page==="chat"){
   const related=rows.filter(j=>j.Spec.Origin===peer?.node||j.Spec.Parties?.some(p=>p.Peer===peer?.node))
   el("dmJobs").innerHTML=related.slice(0,3).map(j=>btn("openJob",title(j.Spec.Goal,"第 "+j.Spec.Round+" 轮 · "+state(j))+icon("right"),j.Spec.ID,"dmRow")).join("")
   return
  }
  if(page!=="jobs")return
  const box=el("dmRows")
  // Keep the Android keyboard and composition intact across poll ticks.
  if(box.contains(document.activeElement)&&document.activeElement?.tagName==="TEXTAREA")return
  const selected=rows.find(j=>j.Spec.ID===focusedJob)
  if(selected&&previewJob===focusedJob&&![...selected.Files||[],...selected.Versions||[]].some(f=>f.Hash===previewHash&&f.Name===previewName))previewJob=preview=""
  const next=selected?btn("allJobs","全部委托","","netBtn")+jobCard(selected):rows.map(j=>{
   const own=j.Spec.Origin===me
   return btn("openJob",title(j.Spec.Goal,(own?"发给 "+(j.Spec.Parties||[]).filter(p=>p.Peer!==me).map(p=>who(p.Peer)).join("、"):"来自 "+who(j.Spec.Origin))+" · 第 "+j.Spec.Round+" 轮 · "+state(j))+
    (j.Answer?"<small>"+esc(j.Answer.slice(0,90))+"</small>":"")+icon("right"),j.Spec.ID,"dmRow jobRow")
  }).join("")||'<div class="dmEmpty">从私聊右上角发起委托，进度和结果会显示在这里。</div>'
  if(box.innerHTML!==next)box.innerHTML=next
 }
 function jobCard(j:Job){
  const s=j.Spec,own=s.Origin===me,id=s.ID
  const action=(op:string,label:string,value="",style="")=>btn("job:"+op,esc(label),JSON.stringify([ticket(j),value]),"netBtn "+style)
  const parties=s.Parties||[],part=j.Reports?.[j.Index]
  const body=parties.map((p,i)=>{
   const r=j.Reports?.[i],progress=r?.Progress,link=j.PeerStates?.[i],deadline=j.Build?.Missing?.[i]||0
   const swap=own&&p.Peer!==me&&j.Bound&&s.Project&&j.Phase==="running"&&(r?.State==="left"||deadline>0&&deadline<=Date.now())
   return `<div class="jobBranch"><b>${esc(who(p.Peer))}</b> · ${esc(p.Role||"协作方 "+(i+1))}
    <small>${esc([p.Preference,p.Depends?.length?"依赖 "+p.Depends.map(x=>who(parties[x]?.Peer)).join("、"):"",link&&"连接 "+(labels[link]||link),r?.State&&"执行 "+(labels[r.State]||r.State),progress&&progress.Done+"/"+progress.Steps+" 步",r?.Reused&&"沿用已完成分支",r?.Graph?.[0]?.Name,r?.Reason].filter(Boolean).join(" · "))}</small>
    ${swap?peers.filter(a=>!parties.some(m=>m.Peer===a.node)).map(a=>action("replace","改由 "+nameOf(a)+" 接手",JSON.stringify([p.Peer,a.node,a.epoch]))).join(""):""}</div>`
  }).join("")
  const notes=(j.Notes||[]).map((text,i)=>`<p>${i+1}. ${esc(who(j.NoteBy?.[i]||s.Origin))} · ${esc(text)}</p>`).join("")
  const files=(heading:string,items?:Delivery[])=>items?.length?`<h4>${heading}</h4>`+items.map(f=>{
   const ref=JSON.stringify([f.Name,f.Hash])
   const original=j.Attachments?.find(a=>a.Local===f.Name)
   return `<p>${esc(original?.Name||f.Name)} · ${bytes(f.Size)}${original?" · 已领取":""}</p><div class="netButtons">${action("preview","查看",ref)}${action("save","另存为",ref)}</div>`
  }).join(""):""
  const attachments=(j.Attachments||[]).map(a=>`<p>${esc(a.Name)} · 来自 ${esc(who(a.Peer))} ${a.Local?"已领取":!a.Share?.artifact?"等待附件同步":action("fetch","领取",JSON.stringify([a.Share.id,a.Share.artifact.sha256]))}</p>`).join("")
  const next=nextJob===id&&own&&closed(j),k=editKey(j,next),d=loadEdit(k)
  let controls="",editor=""
  if(!closed(j)){
   if(own)controls=(j.Paused||j.Phase==="recovering"?action("resume","继续"):action("pause","暂停"))+action("stop","终止整项","","warn")
   else if(j.Phase==="invited")controls=s.Until>Date.now()?action("decline","拒绝","","warn")+"<small>手机不接单，请对方改发给电脑。</small>":"<small>邀请已过期</small>"
   else controls=action("exit","退出我的分支","","warn")
  }else if(own&&s.Mode==="simple"&&!s.Project)controls=action("nextForm",next?"收起下一轮":"发起下一轮")
  if(next||!closed(j)&&(own||s.Mode==="joint"&&j.Bound&&!!part&&["bound","running","done"].includes(part.State))){
   const chosen=d.target||parties[0]?.Peer
   const originals=(j.Files||[]).filter(f=>!j.Attachments?.some(a=>a.Local===f.Name)).map(f=>f.Name)
   editor=`<h4>${next?"下一轮委托":"补充要求"}</h4><textarea data-edit="${esc(k)}" rows="3" placeholder="${next?"下一轮的目标":"本轮新增的要求"}">${esc(d.text)}</textarea>`+
   (next?`<small>选一位接收人</small><div class="netButtons">${peers.map(p=>action("recipient",nameOf(p),p.node,p.node===chosen?"primary":"")).join("")}</div>
    <p>可继承 · ${esc([j.Answer&&"上轮答复",j.Notes?.length&&j.Notes.length+" 条补充",...originals].filter(Boolean).join("、")||"无")}</p><small>不沿用验收结论，对方需要重新接单。</small>`+action("inherit",d.inherit?"✓ 继承上轮资料":"不继承资料"):"")+
    action(next?"next":"addNote",next?"发出委托":"发送补充","","primary")
  }else if(d.text)editor=`<small>未发送的补充</small><p>${esc(d.text)}</p>`+action("discard","丢弃草稿")
  let site=""
  if(own&&j.Phase==="done"&&j.Build?.Web){
   const u=j.Build.WebURL
   site="<h4>已验收网站</h4><p>"+esc(j.Build.Web.mount+" · "+j.Build.Web.entry)+"</p>"+(u?action("browse","浏览器打开",u)+action("copy","复制地址",u)+action("stopSite","停止"):action("startSite","启动站点"))
  }
  return `<section class="netCard jobCard"><small>${s.Project?"联合工程":s.Mode==="joint"?"联合计划":"直接委托"} · 第 ${s.Round} 轮 · ${esc(when(j.Updated))}</small><h3>${esc(s.Goal)}</h3><p>${esc(state(j))}</p>
   ${j.Previous?btn("openJob","查看上一轮",j.Previous,"netBtn"):""}<div class="netButtons">${controls}</div>${j.Reason?"<p>"+esc(j.Reason)+"</p>":""}
   ${body}${s.Contract?"<p>"+esc(s.Contract)+"</p>":""}${notes?"<h4>补充记录</h4>"+notes:""}${editor}
   ${j.Answer?"<h4>本轮答复</h4><p>"+esc(j.Answer)+"</p>":""}
   ${j.Build?.Checks?.length?"<h4>验收记录</h4><p>"+esc(j.Build.Checks.join("\n"))+"</p>":""}${site}
   ${files("当前交付",j.Files)}${files("历史版本",j.Versions)}${attachments?"<h4>另发附件</h4>"+attachments:""}
   ${j.HandoffNames?.length?"<h4>继承文件</h4><p>"+esc(j.HandoffNames.join("\n"))+"</p>":""}
   ${previewJob===id&&preview?action("close","关闭预览")+"<pre>"+esc(preview)+"</pre>":""}</section>`
 }
 function history(r:History,older=false){
  const box=el("dmTimeline"),oldHeight=box.scrollHeight,near=oldHeight-box.clientHeight-box.scrollTop<65
  const seen=new Set((r.items||[]).map(m=>m.id))
  if(older){items=[...r.items||[],...items];before=r.before}
  else{
   if(version<0||r.before===0){items=r.items||[];before=r.before}
   else{
    const first=items.findIndex(m=>seen.has(m.id))
    if(first<0){items=r.items||[];before=r.before}
    else items=[...items.slice(0,first),...r.items||[]]
   }
   version=r.version
  }
  box.innerHTML=(before?btn("older","查看更早的消息","","netBtn"):"")+items.map((m,i)=>
   `<article class="turn ${m.mine?"sentByMe":""}"><div><div class="paper">${esc(m.text)}${groupFiles("dm/"+peer?.epoch+"/"+m.id,(m.attachments||[]).map((f,j)=>btn("save",icon("file")+title(f.name,bytes(f.bytes)),""+i+"/"+j,"dmFile")))}</div><small>${when(m.at)}${m.state==="out"?" · 发送中":m.state==="failed"?" · 未送达 "+btn("retry","重试",m.id):""}</small></div></article>`
  ).join("")||'<div class="dmEmpty">这是你们的私聊，消息不会发送给手机模型。</div>'
  if(older)box.scrollTop+=box.scrollHeight-oldHeight
  else if(near)box.scrollTop=box.scrollHeight
 }
 function composer(){
  if(page!=="chat"||!peer||!el("dmText"))return
  const d=draft(peer),box=el("dmText") as HTMLTextAreaElement
  if(box.value!==d.text)box.value=d.text
  el("dmFiles").innerHTML=d.files.map((f,i)=>btn("drop",title(f.name,bytes(f.bytes))+icon("close"),String(i),"dmFile")).join("")
  for(const b of host.querySelectorAll<HTMLButtonElement>("#dmComposer button"))b.disabled=busy||b.dataset.user==="send"&&!d.text.trim()&&!d.files.length
 }
 function render(){
  const room=page==="chat"||page==="delegate"||page==="label"
  const banner=room&&peer?nameOf(peer):page==="legacy"?"旧版邀请与回执":"用户网络"
  const body=page==="chat"?'<div id="dmJobs"></div><div id="dmTimeline"></div>':
   page==="label"?`<label>本机备注<input id="dmAlias" placeholder="填写备注或留空恢复" value="${esc(alias(peer!.node))}"></label><p>${esc(peer!.node)}</p>${btn("rename","保存备注","","netBtn primary")}<p id="dmSample">${esc(sampleInfo(peer!.sample))}</p><p id="dmCounts"></p>`:
   page==="delegate"?`<h3>委托给 ${esc(banner)} · ${esc(short(peer!.node))}</h3><p>由对方的电脑执行，是否接单由对方决定。联合计划和工程协作需要从执行电脑发起。</p><textarea id="dmGoal" rows="5" placeholder="描述希望对方完成的工作"></textarea>${btn("assign","发送委托","","netBtn primary")}`:
   page==="legacy"?`<p>与旧版客户端联系时，生成邀请发给对方，或粘贴对方的邀请与回执。</p><textarea id="dmLegacy" rows="6" placeholder="粘贴邀请或回执">${esc(legacy)}</textarea><div class="netButtons">${btn("invite","生成邀请","","netBtn")}${btn("legacyCopy","复制","","netBtn")}${btn("accept","导入","","netBtn primary")}</div>`:
   page==="discover"?`<input id="dmSearch" aria-label="搜索用户" placeholder="搜索名称或设备 ID" value="${esc(query)}"><div id="dmCards"></div>`:
   page==="lookup"?`<label>对方的联系码<input id="dmTicket" placeholder="CT1-…" value="${esc(code)}" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <div class="netButtons">${btn("scan",icon("picture")+"导入二维码","","netBtn")}${btn("check","查找","","netBtn primary")}</div>
    <div id="dmCards"></div>${btn("legacy","旧版邀请与回执 "+icon("right"),"","dmLegacyLink")}`:'<div id="dmRows"></div>'
  host.innerHTML=`<div class="dmTop">${pic("back","back","返回")}${page==="chat"?btn("label",title(banner,""),"","dmName"):title(banner,"")}${page==="chat"?btn("delegate","委托","","netBtn"):!room&&page!=="legacy"?pic("reload","sync","刷新"):""}</div>
   ${room||page==="legacy"?"":`<nav>${Object.entries(tabNames).map(([k,v])=>btn(k,v,"",k===page?"selected":"")).join("")}</nav>`}
   <div id="dmNote" role="status" hidden></div>
   <div id="dmMain" class="${page==="chat"?"room":""}">${body}</div>
   ${page==="chat"?`<div id="dmComposer"><div id="dmFiles"></div><textarea id="dmText" aria-label="私聊消息" rows="2" placeholder="发消息给对方…"></textarea>
    <div>${pic("photo","picture","私聊图片")}${pic("file","attach","私聊附件")}${pic("send","send","发送私聊")}</div></div>`:""}`
  if(page==="chat"){composer();route();jobList()}
  if(page==="label"){
   const rev=revision
   const captions:Record<string,string>={pathTrials:"路径测量",pathPromotions:"优先中继",pathRollbacks:"恢复直连",interactiveRelays:"短请求中继"}
   void call<Record<string,number>>("diagnostics").then(counts=>{
    if(!current(rev))return
    const text=Object.entries(captions).filter(([k])=>counts[k]>0).map(([k,c])=>c+" "+counts[k]).join(" · ")
    if(text)el("dmCounts").textContent="本机累计 · "+text
   }).catch(()=>{})
  }
  if(page==="lookup"||page==="discover")listPeople()
  if(page==="inbox")inbox()
  if(page==="mine")mine()
  if(page==="jobs")jobList()
  feedback(note)
 }
 function route(){
  if(!peer)return
  const line=host.querySelector(".dmName small")
  if(line)line.textContent=[short(peer.node),reach(peer)].filter(Boolean).join(" · ")
 }
 function schedule(){
  clearTimeout(timer)
  if(active&&!host.hidden&&["chat","jobs","inbox","discover"].includes(page))timer=window.setTimeout(()=>void sync(),page==="chat"?2400:6000)
 }
 async function sync(force=false){
  if(host.hidden||!active||busy||polling){schedule();return}
  const rev=revision
  polling=true
  try{
   const snapshot=await call<Peer[]>("inbox")
   if(!current(rev)||busy)return
   const reconnected=snapshot.some(p=>p.online&&!peers.some(x=>x.node===p.node&&x.epoch===p.epoch&&x.online))
   peers=snapshot
   if(page==="jobs"||page==="chat"){
    try{
     const v=await call<Jobs|false>("jobs",{text:force||needsSnapshot||reconnected?"":jobs?.Key||""})
     if(!current(rev)||busy)return
     if(v&&v.Self===me){jobs=v;needsSnapshot=false}
     if(v&&v.Self!==me){jobs=undefined;needsSnapshot=true}
     jobList()
    }catch{needsSnapshot=true;if(page==="jobs")feedback("正在恢复协作记录，已保留草稿")}
    if(page==="jobs")return
   }
   if(page==="inbox"&&destination){
    peer=peers.find(x=>x.ref===destination)
    destination=""
    if(peer){go("chat");return}
    go("inbox","该设备没有可用的私聊配对");return
   }
   if(page==="chat"&&peer){
    const p=peers.find(x=>x.node===peer?.node&&x.epoch===peer.epoch)
    if(!p){go("inbox","这段联系已发生变化");return}
    peer=p;route()
    if(version!==p.version||force){
     const v=await call<History>("history",bind(p))
     if(current(rev)&&!busy)history(v)
    }
   }else if(page==="inbox")inbox()
   else if(page==="mine"||page==="discover"){
    const v=await call<Board>("list")
    if(!current(rev)||busy)return
    board=v
    if(page==="discover")listPeople()
    else if(document.activeElement!==el("publicName"))mine()
   }
  }catch{needsSnapshot=true;if(current(rev))feedback("暂时无法更新，请稍后刷新。")}
  finally{polling=false;if(!host.hidden&&!busy&&rev!==revision)void sync(true);else schedule()}
 }
 function go(next:Page,msg=""){
  if(next!=="inbox")destination=""
  if(next!=="jobs"){focusedJob=nextJob=preview=previewJob=""}
  ++revision;busy=false;page=next;note=msg;version=-1;before=0;items=[]
  if(next!=="lookup"){code="";found=undefined}
  if(next!=="discover")query=""
  if(next!=="legacy")legacy=""
  render();schedule()
  if(["inbox","jobs","discover","mine","chat"].includes(next))void sync(true)
 }
 function back(){
  if(host.hidden)return false
  if(busy)return true
  if(page==="jobs"&&focusedJob){focusedJob=nextJob=preview=previewJob="";go("jobs")}
  else if(page==="inbox")hide()
  else if(page==="legacy")go("lookup")
  else if(page==="label"||page==="delegate")go("chat")
  else go("inbox")
  return true
 }
 async function update(op:string,v:string,rev:number){
  const p=peer
  if(op==="reload"){busy=false;await sync(true);return}
  if(op==="copy"||op==="legacyCopy"){
   const field=input(op==="copy"?"dmKey":"dmLegacy")
   try{await navigator.clipboard.writeText(field.value);if(current(rev))feedback("已复制")}
   catch{if(current(rev)){field.select();feedback("请长按复制")}}
   return
  }
  if(op==="invite"||op==="accept"){
   let result:unknown
   if(op==="invite")result=await call("invite")
   else{
    const x=JSON.parse(input("dmLegacy").value)
    if(!x||x.joinerAudience&&x.joinerAudience!=="member")throw Error()
    result=await call(x.inviter?"acceptContact":"complete",{payload:x})
   }
   if(!current(rev))return
   if(result===true||typeof result==="string"){go("inbox","已建立联系");return}
   const o=result as {receipt?:unknown;queued?:boolean}
   input("dmLegacy").value=legacy=JSON.stringify(o.receipt||o)
   feedback(o.queued?"已保存，等待对方上线自动回传回执。":op==="invite"?"将邀请私发给对方":"请复制回执发给对方")
   return
  }
  if(["show","hide","code","revoke"].includes(op)){
   const name=input("publicName").value.trim()
   if(!name&&(op==="show"||op==="code")){feedback("请先填写显示名称");return}
   const next=await call<Board>(op,{text:name})
   if(!current(rev))return
   board=next;myName=name;mine()
   feedback(op==="show"?!board.public?"公开失败，请核对灯塔版本":"已向同灯塔用户公开":op==="hide"?"名片已隐藏，已有联系人不受影响":op==="code"?"请私下分享联系码":"已撤销，已有联系人不受影响")
   return
  }
  if(op==="check"||op==="scan"){
   if(op==="scan"){
    const images=await api<string[]>("pick",{kind:"photo",device:"qr"})
    if(!current(rev)||!images.length)return
    const img=new Image()
    img.src=images[0];await img.decode()
    const canvas=document.createElement("canvas")
    canvas.width=img.width;canvas.height=img.height
    const ctx=canvas.getContext("2d")!
    ctx.drawImage(img,0,0)
    const value=jsQR(ctx.getImageData(0,0,img.width,img.height).data,img.width,img.height)?.data
    if(!current(rev))return
    if(!value?.startsWith("CT1-")){feedback("未识别到联系码，请选择清晰的二维码图片");return}
    input("dmTicket").value=code=value
   }
   found=undefined;listPeople()
   const text=code.trim()
   if(!text.startsWith("CT1-")){feedback("请输入 CT1- 联系码，灯塔码和子网码用于设备入网");return}
   const c=await call<Card>("lookup",{text})
   if(!current(rev)||text!==code.trim())return
   found=c;listPeople();feedback("请核对名称和短 ID 后添加")
   return
  }
  if(op==="add"||op==="talk"){
   const card=op==="add"?cards[Number(v)]:undefined,id=card?card.invite.inviter.node:v
   if(!id)return
   let msg=""
   if(card&&!peers.some(x=>x.node===id)){
    const r=await call<true|{receipt?:unknown;queued?:boolean}>("add",{payload:card})
    if(!current(rev))return
    if(!alias(id))rename(id,card.name)
    if(r!==true){
     if(!r.queued){legacy=JSON.stringify(r.receipt||r);go("legacy","请复制回执发给对方");return}
     msg="待回执，对方上线后将自动重试。"
    }
   }
   const fresh=await call<Peer[]>("inbox")
   if(!current(rev))return
   peers=fresh;peer=fresh.find(x=>x.node===id)
   if(!peer){go("inbox","正在同步联系人，请稍后刷新");return}
   go("chat",msg);return
  }
  if(op==="openJob"||op==="allJobs"){
   focusedJob=op==="openJob"?v:"";preview=previewJob=nextJob=""
   go("jobs");return
  }
  if(op.startsWith("job:")){
   const [ref,arg]=JSON.parse(v),j=jobs?.Jobs?.[ref.id]
   if(!j||ref.origin!==j.Spec.Origin||ref.round!==j.Spec.Round)throw Error("本轮协作已变化，请刷新")
   const key=editKey(j,nextJob===j.Spec.ID),d=loadEdit(key),kind=op.slice(4)
   if(kind==="nextForm"){
    nextJob=nextJob?"":j.Spec.ID
    if(nextJob&&!loadEdit(editKey(j,true)).text)saveEdit(editKey(j,true),{text:j.Spec.Goal,key:uid()})
   }else if(kind==="recipient"||kind==="inherit"){
    saveEdit(key,kind==="inherit"?{...d,inherit:!d.inherit}:{...d,target:arg})
   }else if(kind==="discard")saveEdit(key)
   else if(kind==="close")preview=previewJob=""
   else if(kind==="save"||kind==="preview"){
    const [text,digest]=JSON.parse(arg)
    const name=j.Attachments?.find(a=>a.Local===text)?.Name||text
    if(kind==="save"){
     if(await api("saveCoopFile",{...ref,node:me,text,digest,name})&&current(rev))feedback("已保存到所选位置")
     return
    }
    const r=await call<{text?:string;truncated?:boolean;bytes:number;sha256:string}>("jobFile",{...ref,text,digest})
    if(!current(rev))return
    previewJob=ref.id;previewHash=digest;previewName=text
    preview=name+" · "+bytes(r.bytes)+"\nSHA-256 "+r.sha256+"\n"+(r.text??"请另存为后在其他应用中打开")+(r.truncated?"\n仅展示开头，另存为可获取全文":"")
   }else if(kind==="browse"||kind==="copy"){
    const fresh=await call<Jobs>("jobs",{text:""})
    if(!current(rev))return
    const site=fresh.Jobs?.[ref.id]
    if(!site?.Build?.Web||site.Spec.Origin!==me||site.Phase!=="done"||site.Build.WebURL!==arg||!/^http:\/\/127\.0\.0\.1:\d+\//.test(arg))throw Error("网站地址已变更，请刷新后重试")
    if(kind==="browse")await api("openSite",{url:arg})
    else {await navigator.clipboard.writeText(arg);feedback("已复制网站地址")}
    return
   }else{
    let newID=""
    if(kind==="addNote"){
     if(!d.text.trim())throw Error("请填写补充要求")
     await call(kind,{...ref,text:d.text,key:d.key})
     if(loadEdit(key).key===d.key)saveEdit(key)
    }else if(kind==="next"){
     const to=peers.find(x=>x.node===(d.target||j.Spec.Parties?.[0]?.Peer))
     if(!d.text.trim()||!to)throw Error("请选择联系人并填写目标")
     newID=await call<string>("next",{...ref,...bind(to),text:d.text,inherit:!!d.inherit})
     if(loadEdit(key).key===d.key)saveEdit(key)
    }else if(kind==="replace"){
     const [target,peer,epoch]=JSON.parse(arg)
     await call(kind,{...ref,target,peer,epoch})
    }else if(kind==="startSite"||kind==="stopSite")await call("site",{...ref,text:kind==="startSite"?"start":"stop"})
    else if(kind==="fetch"){
     const [target,digest]=JSON.parse(arg)
     await call(kind,{...ref,target,digest})
    }else if(["pause","resume","stop","exit","decline"].includes(kind))await call(kind,ref)
    else return
    if(!current(rev))return
    if(newID){focusedJob=newID;nextJob=""}
    needsSnapshot=true
    const fresh=await call<Jobs>("jobs",{text:""})
    if(!current(rev))return
    if(fresh&&fresh.Self===me){jobs=fresh;needsSnapshot=false}
    feedback(kind==="addNote"?"补充已提交":kind==="fetch"?"已领取，文件可在当前交付中查看":"")
   }
   jobList()
   if(kind==="preview")el("dmRows").querySelector("pre")?.scrollIntoView({block:"start"})
   return
  }
  if(!p)return
  if(op==="rename"){rename(p.node,input("dmAlias").value);go("chat");return}
  if(op==="assign"){
   const text=input("dmGoal").value.trim()
   if(!text){feedback("请填写委托内容");return}
   const id=await call<string>("delegate",{...bind(p),text})
   if(current(rev))focusedJob=id
   if(current(rev))go("jobs","已发出委托")
   return
  }
  if(op==="older"){
   const r=await call<History>("history",{...bind(p),before})
   if(current(rev))history(r,true)
   return
  }
  if(op==="save"){
   const [i,j]=v.split("/").map(Number),m=items[i],file=m.attachments![j]
   const ok=await api("saveContactFile",{...bind(p),node:me,id:file.id,mine:m.mine,name:file.name})
   if(current(rev))feedback(ok?"已保存附件":"")
   return
  }
  if(op==="retry"){await call("retry",{...bind(p),id:v});return}
  const d=draft(p)
  if(op==="file"||op==="photo"){
   const files=await api<FileItem[]>("pick",{kind:op,device:"dm:"+p.epoch})
   if(!current(rev)){discard(p.epoch,files);return}
   if([...d.files,...files].reduce((n,f)=>n+f.bytes,0)>64<<20){discard(p.epoch,files);feedback("附件合计超过 64 MiB，请分开发送");return}
   d.files.push(...files);d.key=uid();return
  }
  if(op==="drop"){discard(p.epoch,d.files.splice(Number(v),1));d.key=uid();return}
  if(op==="send"&&(d.text.trim()||d.files.length)){
   if(new TextEncoder().encode(d.text).length>128<<10){feedback("正文超过 128 KiB，请分开发送");return}
   await call("send",{...bind(p),key:d.key,text:d.text,files:d.files.map(f=>f.id)})
   discard(p.epoch,d.files);drafts.delete(p.epoch)
   if(current(rev)){version=-1;el("dmTimeline").scrollTop=el("dmTimeline").scrollHeight}
  }
 }
 async function execute(op:string,value:string){
  if(busy)return
  if(op==="back"){back();return}
  if(Object.hasOwn(tabNames,op)||op==="legacy"||op==="label"||op==="delegate"){go(op as Page);return}
  const rev=revision
  busy=true;feedback();composer()
  if(page==="chat")input("dmText").readOnly=true
  try{await update(op,value,rev)}
  catch(e){
   if(current(rev))feedback(op==="check"?"没找到该联系码，请核对有效期和灯塔":op==="scan"?"请检查二维码和有效期":op==="accept"?"邀请或回执无效":op==="add"?"未能建立联系，请刷新后再试":e instanceof Error?e.message:"操作失败，请稍后重试")
  }finally{
   if(current(rev)){
    busy=false;composer()
    if(page==="chat"){
     input("dmText").readOnly=false
     if(op==="send"||op==="retry")void sync(true)
    }
   }
  }
 }
 host.onclick=e=>{
  const b=(e.target as HTMLElement).closest<HTMLElement>("[data-user]")
  if(b)void execute(b.dataset.user!,b.dataset.value||"")
 }
 host.oninput=e=>{
  const f=e.target as HTMLInputElement
  if(f.dataset.edit)saveEdit(f.dataset.edit,{...loadEdit(f.dataset.edit),text:f.value,key:uid()})
  if(f.id==="dmSearch"){query=f.value;listPeople()}
  if(f.id==="dmTicket"){code=f.value;found=undefined;feedback();listPeople()}
  if(f.id==="publicName")myName=f.value
  if(f.id==="dmText"&&peer){
   const d=draft(peer);d.text=f.value;d.key=uid()
   composer()
  }
 }
 return {open(node:string,name:string,ref=""){
  if(!node)return
  if(node!==me)reset()
  destination=ref;me=node;myName=name;host.hidden=false
  document.getElementById("shell")!.inert=true
  go("inbox")
 },reset,back,visible:()=>!host.hidden,foreground(on:boolean){active=on;if(!on)clearTimeout(timer);else if(!host.hidden)void sync(true)}}
}
