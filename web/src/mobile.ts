import qr from "qrcode-generator"

const $=(id:string)=>document.getElementById(id)!
const input=(id:string)=>$(id) as HTMLInputElement
const show=(id:string,display:boolean)=>$(id).hidden=!display
const text=(id:string,value:string)=>$(id).textContent=value
const time=(ms:number)=>new Date(ms).toLocaleTimeString("zh-CN",{hour:"2-digit",minute:"2-digit",second:"2-digit"})
const status=(label:string,error=false)=>{
  text("status",label)
  $("status").classList.toggle("error",error)
}
function element<K extends keyof HTMLElementTagNameMap>(tag:K,value="",cls=""){
  const node=document.createElement(tag)
  node.textContent=value
  node.className=cls
  return node
}
type Device={id:string,name:string,online:boolean}
type Devices=Record<string,Device>
type Grant={own?:boolean,studio?:boolean,id:string,name:string,devices:string[],write:boolean,until:number}
type Admin={url:string,disabled:boolean,setup:boolean,fingerprint:string,temporary:boolean,devices:Devices,phones:Grant[]|null,invite?:Grant,code?:string,gateway:boolean}
type Phone={name:string,write:boolean,until:number,devices:Devices,unavailable?:boolean,gateway:boolean,view?:{
 messages:{role:string,text:string,at:number,pending?:boolean}[]|null
 tasks:{kind:string,title:string,answer?:string,phase:string,done?:number,total?:number,updated?:number}[]|null
}}
const admin=location.pathname==="/mobile"
const key="rhyaxon-phone"
let token=admin?"":sessionStorage.getItem(key)||""
let seq=0
const picker=$("device") as HTMLSelectElement
function clear(){
  token=""
  ++seq
  sessionStorage.removeItem(key)
  polling=false
  drafts.clear()
  latest=""
  tab="dialog"
  picker.dataset.list=""
  for(const id of ["device","tasks","messages"])$(id).replaceChildren()
  input("text").value=""
  text("access","")
  status("请重新配对",true)
  show("desk",false)
  show("leave",false)
  show("content",false)
  show("join",true)
}
async function api<T>(action:string,body:object={}):Promise<T>{
  const headers:Record<string,string>={"Content-Type":"application/json"}
  const bearer=token
  if(bearer)headers.Authorization="Bearer "+bearer
  const controller=new AbortController()
  const timer=setTimeout(()=>controller.abort(),12500)
  try{
    const r=await fetch(admin?"/api/mobile-admin":"/api/mobile",{method:"POST",headers,body:JSON.stringify({action,...body}),signal:controller.signal,redirect:"error"})
    if(!r.ok){
      if(!admin&&r.status===401&&bearer===token)clear()
      throw Error((await r.text()).trim()||"连接已中断")
    }
    return await r.json() as T
  }finally{clearTimeout(timer)}
}
function fail(e:unknown){
  status(e instanceof TypeError||e instanceof DOMException?"连接中断，请检查网络后重试":String((e as Error).message||e),true)
}
function draw(url:string){
  const canvas=$("qr") as HTMLCanvasElement
  const code=qr(0,"M")
  // No code or credential is placed in a QR, browser URL, or redirect.
  code.addData(url,"Byte")
  code.make()
  const n=code.getModuleCount()
  canvas.height=canvas.width=(n+8)*6
  const ctx=canvas.getContext("2d")!
  ctx.fillStyle="#fff"
  ctx.fillRect(0,0,canvas.width,canvas.height)
  ctx.fillStyle="#000"
  for(let y=0;y<n;y++)for(let x=0;x<n;x++)if(code.isDark(y,x))ctx.fillRect((x+4)*6,(y+4)*6,6,6)
}
let currentTargets=""
async function manage(action="status",data:object={}){
  const id=++seq
  try{
    const d=await api<Admin>(action,data)
    if(id!==seq)return
    if(d.disabled||d.setup){
      show("off",true)
      show("admin",false)
      show("start",d.disabled)
      text("tip",d.disabled?"在同一局域网内连接手机。开启后可扫码配对。":"请先在电脑工作台创建或加入子网。")
      status("等待电脑准备")
      return
    }
    show("off",false)
    show("admin",true)
    if($("address").textContent!==d.url)draw(d.url)
    text("address",d.url)
    text("fingerprint",d.fingerprint.match(/.{1,2}/g)?.join(":")||"")
    text("tls",d.temporary?"这是临时自签证书。仅在可核实证书指纹的设备上使用。不匹配或无法核对时请停止，改用可信证书。":"使用已配置证书。若手机浏览器报告证书异常，请停止配对。")
    if(d.temporary&&!$("trust").dataset.seen){
      $("trust").dataset.seen="yes"
      ;($("trust") as HTMLDetailsElement).open=true
    }
    const targets=JSON.stringify(d.devices)
    if(currentTargets!==targets){
      const list=Object.values(d.devices)
      $("targets").replaceChildren(...list.map(v=>element("small",v.name+(v.online?" · 在线":" · 暂离"))))
      if(!list.length)$("targets").append(element("small","请先将电脑加入子网。"))
      currentTargets=targets
    }
    const deviceNames=(g:Grant)=>g.devices.map(v=>d.devices[v]?.name||"已撤权的设备").join("、")
    const grant=(g:Grant)=>g.own?g.name+" · 我的子网":g.name+(g.studio?" · 工作台":"")+" · "+(g.write?"可发送":"只读")+" · "+deviceNames(g)
    show("ticket",!!d.invite)
    show("invite",!d.invite)
    text("digits",d.code?.match(/.{4}/g)?.join(" ")||"")
    if(d.invite){
      text("owner",grant(d.invite))
      text("ends","可重复使用，有效至 "+new Date(d.invite.until*1000).toLocaleString("zh-CN",{hour12:false}))
    }
    const rows=(d.phones||[]).sort((a,b)=>a.until-b.until).map(g=>{
      const desc=element("div",grant(g))
      desc.append(element("small",g.own?"已配对":time(g.until*1000)+" 到期"))
      const revoke=element("button","撤销","plain")
      revoke.onclick=()=>void manage("revoke",{id:g.id})
      const row=element("div","","row")
      row.append(desc,revoke)
      return row
    })
    $("sessions").replaceChildren(...rows.length?rows:[element("small","还没有手机接入")])
    status(d.gateway?"仅转接已配对电脑，服务器不执行任务":"本机工作台")
  }catch(e){if(seq===id)fail(e)}
}
const drafts=new Map<string,{value:string,key:string}>()
let tab="dialog"
let latest=""
function switchTab(selected:string){
  tab=selected
  $("dialog").setAttribute("aria-pressed",String(tab==="dialog"))
  $("monitor").setAttribute("aria-pressed",String(tab==="monitor"))
  show("tasks",tab==="monitor")
  show("messages",tab==="dialog")
  show("send",tab==="dialog"&&$("desk").dataset.canSend==="true")
}
function display(v:NonNullable<Phone["view"]>){
  const signature=JSON.stringify(v)
  if(latest===signature)return
  const scroll=!latest||window.scrollY+window.innerHeight>=document.body.scrollHeight-120
  latest=signature
  const msgs=(v.messages||[]).map(m=>{
    const a=element("article","",m.role==="user"?"me":"")
    a.append(element("small",(m.role==="user"?"你":"潮生")+" · "+time(m.at)),element("p",m.text||"正在处理…"))
    return a
  })
  $("messages").replaceChildren(...msgs.length?msgs:[element("small","这台设备还没有对话")])
  const tasks=(v.tasks||[]).map(t=>{
    const r=element("article")
    const progress=t.total?" · "+(t.done||0)+"/"+t.total:""
    r.append(element("small",t.kind+" · "+t.phase+progress+(t.updated?" · "+time(t.updated):"")),element("h3",t.title))
    if(t.answer)r.append(element("p",t.answer))
    return r
  })
  $("tasks").replaceChildren(...tasks.length?tasks:[element("small","暂无任务，已完成的本机对话见左侧")])
  if(tab==="dialog"&&scroll)window.scrollTo(0,document.body.scrollHeight)
}
let polling=false
async function refresh(force=false){
  if(!token||polling&&!force)return
  const id=++seq
  polling=true
  const wanted=picker.value
  try{
    const d=await api<Phone>("status",{device:wanted})
    if(id!==seq)return
    show("join",false)
    show("desk",true)
    show("leave",true)
    $("desk").dataset.canSend=String(d.write)
    switchTab(tab)
    const options=Object.values(d.devices)
    const list=JSON.stringify(options)
    if(list!==picker.dataset.list){
      picker.dataset.list=list
      picker.replaceChildren(...options.map(o=>new Option(o.name+(o.online?"":" · 暂离"),o.id)))
      if(d.devices[wanted])picker.value=wanted
    }
    text("access",[d.gateway?"服务器转接至所选电脑":"",d.name,d.write?"可发送":"只读",d.until?time(d.until*1000)+" 到期":"已配对"].filter(Boolean).join(" · "))
    if(!options.length){
      show("content",false)
      $("tasks").replaceChildren()
      $("messages").replaceChildren()
      latest=""
      input("text").value=""
      drafts.clear()
      status("设备授权已失效，请在电脑上重新配对",true)
      return
    }
    if(wanted!==picker.value){
      show("content",false)
      input("text").value=""
      latest=""
      void refresh(true)
      return
    }
    if(!d.view||d.unavailable){
      show("content",false)
      status("设备未响应，请检查设备连接",true)
      return
    }
    show("content",true)
    display(d.view)
    status("已同步 · "+time(Date.now()))
  }catch(e){
    if(seq===id){show("content",false);fail(e)}
  }finally{if(id===seq)polling=false}
}
if(admin){
  $("start").onclick=()=>void manage("start")
  $("cancel").onclick=()=>void manage("cancel")
  $("invite").onsubmit=e=>{
    e.preventDefault()
    void manage("invite",{name:input("label").value||"我的手机",own:true})
  }
  void manage()
  setInterval(()=>{if(!document.hidden)void manage()},4000)
}else{
  $("pair").onsubmit=async e=>{
    e.preventDefault()
    const b=$("pair").querySelector("button")!
    b.disabled=true
    try{
      const x=await api<{token:string}>("pair",{code:input("pin").value.replaceAll(" ","")})
      input("pin").value=""
      token=x.token
      sessionStorage.setItem(key,token)
      void refresh(true)
    }catch(e){fail(e)}finally{b.disabled=false}
  }
  $("leave").onclick=async()=>{
    try{await api("logout")}catch{}finally{
      clear();status("已断开")
    }
  }
  $("dialog").onclick=()=>switchTab("dialog")
  $("monitor").onclick=()=>switchTab("monitor")
  $("sync").onclick=()=>void refresh(true)
  picker.onchange=()=>{
    input("text").value=drafts.get(picker.value)?.value||""
    latest=""
    show("content",false)
    status("正在切换设备…")
    void refresh(true)
  }
  $("send").onsubmit=async e=>{
    e.preventDefault()
    const value=input("text").value.trim(),target=picker.value
    if(!value||!target)return
    const b=$("send").querySelector("button")!
    if(b.disabled)return
    b.disabled=true
    const previous=drafts.get(target)
    const sendKey=previous?.value===value?previous.key:Array.from(crypto.getRandomValues(new Uint8Array(16)),i=>i.toString(16).padStart(2,"0")).join("")
    drafts.set(target,{value,key:sendKey})
    try{
      await api("send",{device:target,key:sendKey,text:value})
      drafts.delete(target)
      if(picker.value===target&&input("text").value.trim()===value)input("text").value=""
      void refresh(true)
    }catch(e){fail(e)}finally{b.disabled=false}
  }
  if(token)void refresh(true)
  else{show("join",true);status("等待配对")}
  setInterval(()=>{if(!document.hidden)void refresh()},4000)
  document.addEventListener("visibilitychange",()=>{
    if(document.hidden)show("content",false)
    else void refresh(true)
  })
}
