import qrcode from "qrcode-generator"
import jsQR from "jsqr"
import { call, esc, refreshContacts, refreshStation, stationView } from "./station"
import { contactName, renameContact } from "./contact"
import { icon } from "./art"

type Invite={ id:string; inviter:{node:string;subject:string};expiresAt:string;joinerAudience:string }
type Card={name:string; invite:Invite;signature:string}
type Board={ cards:Card[]|null;public?:Card;private?:{code:string;card:Card};status:"ready"|"offline"|"unavailable" }
const expire=(c:Card)=>new Date(c.invite.expiresAt).toLocaleString("zh-CN",{month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit"})
const face=(name:string)=>`<span class="face">${esc(Array.from(name)[0]||"人")}</span>`
export function setupPeople(chat:(peer:string)=>Promise<boolean>,legacy:()=>void) {
 const dialog=document.createElement("dialog")
 dialog.id="peopleHub"
 dialog.setAttribute("aria-label","添加联系人")
 document.body.append(dialog)
 const el=(key:string)=>dialog.querySelector<HTMLElement>("#people-"+key)!
 const input=(key:string)=>el(key) as HTMLInputElement
 let me="",name="",mode="",query="",code="",sequence=0,busy=false
 let view:Board|undefined, preview:Card|undefined, picks:Card[]=[]
 const req=<T>(op:string,material="",payload?:unknown)=>call<T>("contacts."+op,{id:me,material,payload})
 const connected=(id:string)=>stationView().peers.some(p=>p.node===id&&p.chatEpoch)
 const hint=(msg:string)=>{el("status").textContent=msg}
 function list(){
   const q=query.trim().toLowerCase()
   picks=mode==="lookup"?(preview?[preview]:[]):(view?.cards??[]).filter(c=>(c.name+" "+c.invite.inviter.node).toLowerCase().includes(q))
   const empty=q?"没有匹配的用户":view?.status==="ready"?"还没有公开的名片":view?.status==="offline"?"灯塔暂时离线":view?"暂时无法获取在线名片":"正在查询灯塔…"
   el("rows").innerHTML=picks.map((c,i)=>{
     const id=c.invite.inviter.node
     const known=connected(id)
     const alias=contactName(me,id)
     return `<div class="person">${face(alias||c.name)}<div><b>${esc(alias||c.name)}</b><small>${alias&&alias!==c.name?esc(c.name)+" · ":""}${esc(id.slice(-6))} · ${known?"已联系":mode==="lookup"?"有效至 "+esc(expire(c)):"在线"}</small></div>
       <button type="button" data-person="${known?"chat":"add"}" data-index="${i}" class="${known?"":"primary"}">${known?"发消息":"添加"}</button></div>`
   }).join("") || (mode==="lookup"? "" : `<div class="peopleEmpty">${icon("people")}<b>${empty}</b>
     ${view?'<small>可以直接使用对方发来的联系码。</small><button data-person="lookup">输入联系码</button>':""}</div>`)
 }
 function render(){
   const ready=view?.status==="ready"
   const mine=view?.public, saved=view?.private
   const looking=mode==="lookup"
   dialog.innerHTML=`<header><div>${icon("people")}<h2>添加联系人</h2></div><button data-person="close" aria-label="关闭">${icon("close")}</button></header>
   <div class="peopleGrid"><aside>
     <h3>我的名片</h3><div class="myName">${face(name)}<input id="people-name" aria-label="对外显示名称" placeholder="对外显示名称" value="${esc(name)}" ${mine?"readonly":""}></div>
     <div class="visibility"><b>同灯塔可见</b><button type="button" role="switch" aria-label="同灯塔可见" aria-checked="${!!mine}" data-person="${mine?"hide":"show"}" ${!ready&&!mine?"disabled":""}></button></div>
     <p>${mine?ready?"已公开至 "+esc(expire(mine))+"。关闭或退出客户端后停止展示。":"恢复连接后会重新展示。你可以随时关闭。":ready?"开启后，灯塔上的用户可看到名称并直接添加你。不会加入你的子网。":!view?"正在连接…":view.status==="offline"?"恢复灯塔连接后再试。":"在线发现需要 0.6.0 灯塔。仍可使用联系码。"}</p>
     <div class="private"><h3>我的联系码</h3>
     ${saved?`<small>${esc(saved.card.name)} · 至 ${esc(expire(saved.card))}</small>
       <div id="people-qr"></div><input aria-label="我的联系码" id="people-key" readonly value="${esc(saved.code)}">
       <div><button data-person="copy">${icon("copy")} 复制</button><button data-person="revoke">撤销</button></div>`:
       `<p>只发给想联系的人，24 小时内可重复使用。</p><button data-person="code">${icon("plus")} 生成联系码</button>`}
     </div></aside>
   <section><nav><button data-person="discover" aria-pressed="${!looking}">发现用户</button><button data-person="lookup" aria-pressed="${looking}">用联系码添加</button>
    ${looking?"":'<button data-person="refresh">刷新</button>'}</nav>
     ${looking?`<div class="peopleLookup"><input id="people-invite" aria-label="对方的联系码" autocomplete="off" value="${esc(code)}" placeholder="粘贴 CT1- 联系码"><button class="primary" data-person="check">查找</button></div>
     <div class="peopleImport"><button data-person="scan">${icon("attach")} 导入二维码</button><input id="people-file" type="file" hidden accept="image/png,image/jpeg,image/webp"><button data-person="legacy">旧版邀请与回执</button></div>`:
     `<label>${icon("search")}<input id="people-search" type="search" placeholder="搜索名称或设备 ID" aria-label="搜索用户" value="${esc(query)}"></label>`}
     <div id="people-rows"></div>
   </section></div>
   <footer id="people-status" role="status">${looking?"添加后可发消息、传文件或发起委托。":"仅显示同一灯塔上主动公开名片的用户。"}</footer>`
   if(saved){
      const qr=qrcode(0,"M")
      qr.addData(saved.code,"Byte");qr.make()
      const n=qr.getModuleCount()
      const canvas=document.createElement("canvas")
      canvas.height=canvas.width=4*(n+8)
      canvas.setAttribute("aria-label","联系码二维码")
      const g=canvas.getContext("2d")!
      g.fillStyle="white";g.fillRect(0,0,canvas.width,canvas.height);g.fillStyle="black"
      for(let row=0;row<n;row++)for(let col=0;col<n;col++)if(qr.isDark(row,col))g.fillRect(4*(4+col),4*(4+row),4,4)
      el("qr").append(canvas)
   }
   list()
 }
 async function execute(op:string,index=0,seq=sequence){
    const current=()=>seq===sequence && dialog.open && me===stationView().device?.node
    if(op==="legacy"){dialog.close();legacy();return}
    if(op==="scan"){input("file").click();return}
    if(op==="discover"||op==="lookup"){
       mode=op;render();input(op==="lookup"?"invite":"search").focus()
       if(op==="lookup")return
       op="list"
    }
    if(op==="copy"){
       try{await navigator.clipboard.writeText(view!.private!.code);if(current())hint("联系码已复制")}
       catch{if(current()){input("key").select();hint("按 Ctrl+C 复制联系码")}}
       return
    }
    if(op==="check"){
       preview=undefined;list()
       const text=code.trim()
       if(!text||text.startsWith("LH1-")||text.startsWith("NET1-")){hint("请使用对方的 CT1- 联系码。灯塔码和子网码用于设备入网。");return}
       hint("正在查找…")
       const card=await req<Card>("lookup",text)
       if(!current()||text!==code.trim())return
       preview=card
       list();hint("确认名称和设备 ID 后添加。")
       return
    }
    if(op==="add"||op==="chat"){
       const c=picks[index]
       if(!c)return
       const id=c.invite.inviter.node
       if(op==="add"){
          hint("正在建立联系…")
          const result=await req<true|{queued?:boolean}>("add","",c)
          if(!current())return
          if(!contactName(me,id))renameContact(me,id,c.name)
          refreshStation()
          if(result!==true){
             hint(result.queued?"联系信息已保存。对方上线后自动回传回执。":"未能回传，请在旧版邀请与回执中完成配对。")
             return
          }
          await refreshContacts()
       }
       if(!current())return
       if(!connected(id)){hint("已添加，正在同步联系人。");return}
       dialog.close()
       await chat(id)
       return
    }
    if((op==="show"||op==="code")&&!name.trim()){input("name").focus();hint("请先填写对外显示名称。");return}
    hint(op==="revoke"?"正在撤销…":"正在连接灯塔…")
    const next=await req<Board>(op==="refresh"?"list":op,name.trim())
    if(!current())return
    view=next
    name=next.public?.name||name||next.private?.card.name||""
    render()
    if(op==="show"&&!next.public)hint("未能公开名片，请检查灯塔连接或版本。")
    if(op==="hide")hint(next.status==="ready"?"名片已隐藏，已有联系人不受影响。":"已停止接受添加，灯塔尚未确认下架。")
    if(op==="revoke")hint("已撤销联系码，已有联系人不受影响。")
 }
 async function run(op:string,index?:number){
    if(op==="close"){dialog.close();return}
    if(busy)return
    busy=true
    const seq=sequence
    dialog.setAttribute("aria-busy","true")
    try{await execute(op,index,seq)}catch{
       if(seq===sequence&&dialog.open)hint(op==="check"?"查找失败。请核对联系码、有效期和灯塔。":op==="add"?"未能建立联系，请刷新并核对对方名片。":"操作未完成，请检查灯塔连接后重试。")
    }finally{if(seq===sequence){busy=false;dialog.removeAttribute("aria-busy")}}
 }
 dialog.onclick=e=>{
    const b=(e.target as HTMLElement).closest<HTMLElement>("[data-person]")
    if(b)void run(b.dataset.person!,Number(b.dataset.index||0))
 }
 dialog.oninput=e=>{
    const field=e.target as HTMLInputElement
    if(field.id==="people-search"){query=field.value;list()}
    if(field.id==="people-name")name=field.value
    if(field.id==="people-invite"){code=field.value;preview=undefined;list()}
 }
 dialog.onkeydown=e=>{
    if(e.key==="Enter"&&!e.isComposing&&(e.target as HTMLElement).id==="people-invite"){e.preventDefault();void run("check")}
 }
 dialog.onchange=async e=>{
   const field=e.target as HTMLInputElement
   const file=field.files?.[0]
   if(!file||field.id!=="people-file")return
   const seq=sequence
   field.value=""
   try{
    const image=await createImageBitmap(file)
    const ratio=Math.min(1,1800/Math.max(image.width,image.height))
    const c=document.createElement("canvas")
    c.width=Math.round(image.width*ratio);c.height=Math.round(image.height*ratio)
    const ctx=c.getContext("2d")!
    ctx.drawImage(image,0,0,c.width,c.height);image.close()
    const qr=jsQR(ctx.getImageData(0,0,c.width,c.height).data,c.width,c.height)
    if(seq!==sequence||!dialog.open||mode!=="lookup")return
    if(!qr?.data.startsWith("CT1-"))throw Error()
    code=input("invite").value=qr.data
    await run("check")
   }catch{if(seq===sequence)hint("没有识别到联系码，请选择清晰的二维码图片。")}
 }
 dialog.onclose=()=>{sequence++;busy=false;view=preview=undefined;picks=[];dialog.replaceChildren()}
 function open(){
    const device=stationView().device
    if(!device?.networkSetup){legacy();return}
    me=device.node;mode="discover";name=device.resources.displayName||"";code=query="";sequence++
    render()
    dialog.showModal()
    void run("list")
 }
 document.addEventListener("openpeople",open)
 return open
}
