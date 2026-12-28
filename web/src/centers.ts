import { ask } from "./confirm"
import { extension, openExtension, type ExtensionKey } from "./extensions"
import type { State } from "./app"
import { icon } from "./art"
import { call, chooseLeader, deviceLabel, esc, peerState, probeName, probeStatus, refreshStation, showStation, stationView, type Profile, type Share } from "./station"
import { avatar, button as btn, bytes, when } from "./ui"

const pages = {
  devices: ["设备中心", "pc", ["设备档案","外设","设备互通"],"设备与资源"],
  abilities: ["能力中心","interlink",["模型与用量","MCP","Skill","工具目录"],"工具与模型"],
  memory: ["记忆中心","pool",["群体记忆","版本树","暂存与偏好"],"上下文与经验"],
} as const
export type Center = keyof typeof pages
export const isCenter = (s:string): s is Center => Object.hasOwn(pages,s)
export const centerName = (s:string) => isCenter(s) ? pages[s][0] : ""
export const centerLinks = () => Object.entries(pages).map(([key,[name,glyph]])=>
  btn("center",key,icon(glyph)+name,"centerLink")).join("")

type SkillList = {reloadable:boolean; items:{id:string; version?:number; disabled?:boolean; revision?:string; description?:string; delegated?:boolean; builtin?:boolean}[]}
type Service = {id:string;version?:number;mode?:string;delegated?:string[]; online:boolean; paused:boolean; available?:string[]; pending?:string[]}
type Tool = {provider:string; name:string; version:number; online:boolean; kind:string; viewOnly:boolean}
type Revision = {id:string; parents:string[] | null; stage:string; at:number; bytes:number}
type Sample = {value:number|null; observedAt?:string}
const pretty = (n:number) => n.toLocaleString("zh-CN")
const meta = (label:string,value:string) => `<div><dt>${label}</dt><dd>${esc(value)}</dd></div>`
const title = (label:string,action="") => `<div class="hubLine"><strong>${esc(label)}</strong>${action}</div>`
const note = (text:string) => `<p class="hubNote">${esc(text)}</p>`
const empty = (glyph:string,heading:string,text:string) =>
  `<div class="hubEmpty">${icon(glyph)}<strong>${esc(heading)}</strong>${note(text)}</div>`
const tokens = (items:readonly string[]) =>
  `<div class="hubTags">${items.map(k=>`<span>${esc(k)}</span>`).join("")}</div>`
const action = (op:string,value:string,text:string,glyph="") =>
  btn(op,value,(glyph?icon(glyph):"")+esc(text),"hubAction")
const kindName: Record<Share["kind"],string> = {
  file:"文件", screen:"屏幕预览", task:"任务", profile:"能力档案", plan:"联合计划",
  swarm:"蜂群协作", sinan:"司南进度", intro:"设备介绍",
}
const figure = (page:Center) => {
  const strokes = Array.from({length:16},(_,i)=>{
    const k=i/15
    if (page==="devices") return `<path d="M5 ${31+i*2.3} 69 ${7+i*2.3} 133 ${31+i*2.3} 69 ${55+i*2.3} Z" opacity="${.25+.5*k}"/>`
    if (page==="abilities") return `<ellipse cx="69" cy="49" rx="57" ry="22" transform="rotate(${-38+i*5} 69 49)"/>`
    return `<ellipse cx="${38+i*4.1}" cy="48" rx="28" ry="${22+17*Math.sin(k*Math.PI)}" transform="rotate(-18 ${38+i*4.1} 48)"/>`
  }).join("")
  return `<svg class="hubArt" viewBox="0 0 138 96" aria-hidden="true" stroke="currentColor" stroke-width=".8" fill="none">${strokes}</svg>`
}
const selection = (id:string,chosen:boolean,mark:string,label:string,sub:string) =>
  `<button type="button" data-ui="hubSelect" data-value="${esc(id)}" class="hubChoice" aria-pressed="${chosen}">
  ${mark}<span><b>${esc(label)}</b><small>${esc(sub)}</small></span>${icon("right")}</button>`

// One lane per open parent, newest first. Only draw recorded Git edges.
// Stop at the edge of the loaded window instead of inventing missing ancestors.
function branches(rows:Revision[]) {
  const seen = new Set(rows.map(r=>r.id))
  const lanes: (string | undefined)[] = []
  let maxLane = 1
  const shapes = rows.map(r=>{
    const paths:string[]=[]
    const reserve=(id:string)=>{
      let lane=lanes.indexOf(id)
      if (lane<0) {
        lane=lanes.indexOf(undefined)
        if (lane<0) lane=lanes.length
        lanes[lane]=id
      }
      return lane
    }
    const lane=reserve(r.id)
    const x=(n:number)=>10+n*14
    lanes.forEach((id,i)=>{
      if (id && i!==lane) paths.push(`M${x(i)} 0V60`)
    })
    lanes[lane]=undefined
    for (const id of r.parents??[]) {
      if (!seen.has(id)) continue
      const dest=reserve(id)
      paths.push(`M${x(lane)} 30 C${x(lane)} 47 ${x(dest)} 42 ${x(dest)} 60`)
    }
    maxLane=Math.max(maxLane,lanes.length)
    return {lane,paths}
  })
  const incoming=new Set(rows.flatMap(r=>r.parents??[]))
  const w=maxLane*14+8
  return shapes.map(({lane,paths},i)=>{
    const x=10+lane*14
    if(incoming.has(rows[i].id)) paths.push(`M${x} 0V30`)
    return `<svg class="hubTree" aria-hidden="true" width="${Math.min(112,w)}" height="60" viewBox="0 0 ${w} 60" preserveAspectRatio="none">
      <path d="${paths.join("")}" fill="none" stroke="#68788a" stroke-width="1.35" vector-effect="non-scaling-stroke"/><circle cx="${x}" cy="30" r="4.5"/></svg>`
  })
}
const stageName = (r:Revision) => (r.parents?.length??0)>1 ? "合并上下文" :
  ({start:"开始工作","before-compact":"压缩前保存",compact:"上下文压缩",interrupted:"工作中断",local:"本机操作",scheduled:"已登记定时任务",end:"工作完成",failed:"执行失败",cancelled:"已取消"} as Record<string,string>)[r.stage] || "工作记录"

export class Centers {
  private page?: Center
  private section=0
  private selected=""
  private stamp=0
  private pending=false
  private warning=""
  private active=""
  private services:Service[]=[]
  private skills?:SkillList
  private catalog:Tool[]=[]
  private versions:Revision[]=[]
  private versionKey=-1
  private historyTimer?:number
  private serviceTimer?:number
  private samples=new Map<string,Sample>()
  constructor(private render:()=>void,private notify:(v:unknown)=>void) {}

  get shared() { return this.page==="memory" && this.section===0 }
  visit(page?:Center) {
    if(this.page===page) return
    this.page=page
    this.section=0
    this.selected=""
    this.samples.clear()
    this.reload()
  }
  private reload(background=false) {
    const seq=++this.stamp
    window.clearTimeout(this.historyTimer)
    window.clearTimeout(this.serviceTimer)
    this.historyTimer=undefined
    this.warning=""
    if(!background) {
      this.services=[]
      this.catalog=[]
      this.skills=undefined
      this.versions=[]
      this.versionKey=-1
    }
    this.pending=false
    if(!this.page) return
    const op=this.page==="abilities" ? ["","mcp.status","skills.list","capabilities"][this.section]
      : this.page==="memory" && this.section===1 ? "context.history" : ""
    if(!op) return
    this.pending=!background
    const load=op==="capabilities"?Promise.all([call<Tool[]>("capabilities"),call<Service[]>("mcp.status")])
      .then(([catalog,services])=>[...(catalog??[]),...(services??[]).flatMap(s=>(s.available??[]).map(tag=>({
        name:tag,provider:"MCP · "+s.id,version:s.version,kind:s.delegated?.includes(tag)?"子网可用":"本机调用",online:s.online,viewOnly:false
      })))]) : call(op)
    void load.then(data=>{
      if (seq!==this.stamp) return
      if(op==="mcp.status") this.services=(data as Service[])??[]
      if(op==="skills.list") this.skills=data as SkillList
      if(op==="capabilities") this.catalog=(data as Tool[])??[]
      if(op==="context.history") this.versions=(data as Revision[])??[]
    }).catch(()=>{
      if(seq===this.stamp) this.warning="读取失败，请检查本机服务后刷新。"
    }).finally(()=>{
      if(seq!==this.stamp) return
      this.pending=false
      if(op==="mcp.status"||op==="capabilities"){
        const update=()=>{
          if(seq!==this.stamp)return
          if(document.hidden||this.active||document.querySelector(".extEditor[open]")){
            this.serviceTimer=window.setTimeout(update,7000)
          }else this.reload(true)
        }
        this.serviceTimer=window.setTimeout(update,7000)
      }
      this.render()
    })
  }

  async handle(op:string,value:string) {
    if(op==="hubSelect") {
      this.selected=value
      this.render()
      return
    }
    if(op==="hubSection") {
      if(this.section===Number(value)) return
      this.section=Number(value)
      this.selected=""
      this.reload()
      this.render()
      return
    }
    if(op==="hubReload") {
      if(this.active) return
      const sync=this.shared && stationView().device?.managed
      if(sync) {
        this.active="methods"
        this.render()
        try { await call("methods.refresh") }
        catch { this.notify("有设备未能同步，请检查连接后重试。") }
        finally { this.active="" }
      }
      refreshStation()
      this.reload()
      this.render()
      return
    }
    if(op==="hubOpen") {
      showStation("devices")
      const detail=document.getElementById(value)
      if(detail instanceof HTMLDetailsElement) {
        detail.open=true
        requestAnimationFrame(()=>detail.scrollIntoView({block:"start"}))
      }
      return
    }
    if (this.active) return
    if(op==="hubInstall"||op==="hubEdit"){
      const key:ExtensionKey=op==="hubEdit"?JSON.parse(value):{kind:value==="skill"?"skill":"mcp",id:"",version:0}
      const page=this.stamp
      return openExtension(key,id=>{
        if(page===this.stamp){this.selected=id;this.reload();this.render()}
        this.notify("已保存配置，暂停的扩展需手动启用。")
      })
    }
    const device=stationView().device
    const stamp=this.stamp
    this.active=value||op
    this.render()
    try {
      if(op==="hubRemove"||op==="hubToggle"){
        const key=JSON.parse(value) as ExtensionKey
        if(op==="hubRemove"&&!await ask(`卸载 ${key.id}？本机配置和已安装的副本会被删除，原始文件及其他扩展会保留。`))return
        await extension(op==="hubRemove"?"remove":"toggle",key)
        if(stamp===this.stamp)this.reload()
        this.notify(op==="hubRemove"?"已卸载。":"可用状态已更新。")
      } else if (op==="hubLeader" && device?.desk) {
        if (!await ask("设为默认司南？只影响后续新任务，已有任务保留原司南。")) return
        await chooseLeader(value,device)
        this.notify("默认司南已更新，已有任务保持不变。")
      } else if(op==="hubSample") {
        const sample=await call<Sample>("probe.sample",{id:value})
        if(stamp===this.stamp) this.samples.set(value,sample)
      } else if(op==="hubCheck") {
        await call("probe.check",{id:value})
      } else if(op==="hubSkills") {
        await call("skills.reload")
        if(stamp===this.stamp) this.reload()
        this.notify("已重新读取本机技能清单。")
      } else if(op==="hubService") {
        const [id,mode]=JSON.parse(value) as [string,string]
        if (!["pause","resume","refresh"].includes(mode)) return
        if(mode==="pause" && !await ask("暂停此服务后，依赖它的任务可能暂时无法调用工具。继续吗？")) return
        const statuses=await call<Service[]>("mcp."+mode,{id})
        if(stamp===this.stamp) this.services=statuses??[]
      }
    } finally {
      this.active=""
      refreshStation()
      this.render()
    }
  }

  view(state:State,shared:()=>string) {
    const page=this.page!
    const [name,,tabs,subtitle]=pages[page]
    if (page==="memory" && this.section===1 && this.versionKey!==state.version) {
      if (this.versionKey>=0 && this.historyTimer===undefined) {
        // A running task emits many state changes. Coalesce them without unmounting the log.
        this.historyTimer=window.setTimeout(()=>this.reload(true),3500)
      }
      this.versionKey=state.version
    }
    const head=`<div class="hubHeader"><div><h2>${name}</h2><p>${esc(stationView().device?.resources.displayName||"本机")}　/　${subtitle}</p></div>${figure(page)}</div>
      <div class="hubTabs">${tabs.map((label,i)=>`<button type="button" aria-pressed="${i===this.section}" data-ui="hubSection" data-value="${i}">${label}</button>`).join("")}
      <span class="spacer"></span>${btn("hubReload","",icon("sync"),"hubReload","刷新")}</div>`
    const body=this.pending && !this.versions.length ? note("正在读取本机记录…") : this.warning ? note(this.warning)
      : page==="devices" ? this.devices()
      : page==="abilities" ? this.abilities(state)
      : this.shared ? shared() : this.section===1 ? this.history(state) : this.personal(state)
    return `<section class="hub" data-center="${page}" aria-busy="${!!this.active}">${head}${body}</section>`
  }

  private devices() {
    const {device:d,peers,offers,snapshotStale}=stationView()
    if(!d || snapshotStale) return empty("sync","设备状态暂不可用","重新同步后可查看设备。")
    const desk=d.managed?d.desk:undefined
    const own=desk?.peers??[]
    const phone=`<a class="hubAction hubPhone" href="/mobile" target="_blank" rel="noreferrer">${icon("phone")}连接手机</a>`
    const incoming=offers.filter(o=>Date.parse(o.share.expires)>Date.now() && !o.share.boundTask)
    const choices=new Set([d.node,...own.map(p=>p.node),...peers.map(p=>p.node)])
    const resolve=(id:string) => {
      const here=id===d.node
      const p=peers.find(item=>item.node===id)
      const access=own.find(item=>item.node===id)
      const profile=here ? d.resources : incoming.find(o=>o.peer===id && o.share.profile)?.share.profile
      const name=deviceLabel(id)
      const external=p?.subject && p.subject!==d.resources.subject && !access
      const status=here ? "本机" : p ? peerState(p) : access?.online ? "在线" : "未确认在线"
      return {name,id,here,profile,access,status:external?"跨子网 · "+status:status,online:here||!!(p?.connected||p?.online||access?.online)}
    }
    if(this.section===1) {
      const devices=d.resources.devices??[]
      const probes=devices.map(p=>{
        const reading=this.samples.get(p.ref)
        const sample=reading ? (reading.value == null ? "缺测" : reading.value+" "+(p.unit||"")) : ""
        const canRead=probeStatus(p)==="在线"
        return `<article class="hubSensor">${icon(p.sample==="gpu-core"?"gpu":"thermometer")}<div><b>${esc(probeName(p))}</b>
        <small>${esc(probeStatus(p))}　·　${p.viewOnly?"仅查看":"子网可用"}${p.checkedAt?"　·　检查于 "+when(p.checkedAt):""}</small></div>
        <div><b>${this.active===p.ref?"读取中…":esc(sample)}</b>${reading?.observedAt?`<small>${when(Date.parse(reading.observedAt))}</small>`:""}</div>
        <div class="hubButtons">${action("hubCheck",p.ref,"检查") + (canRead?action("hubSample",p.ref,"读取","pulse"):"")}</div></article>`
      }).join("")
      const vectors=desk?.vectors
      return title("本机外设 · "+devices.length,action("lab","","外设管理","settings"))+
        (probes||empty("plug","暂无登记外设","接入设备后，可在这里检查连接或读取当前值。"))+
        (vectors ? `<section>${title("语义检索",action("hubOpen","vectorSettings","GPU 共享","gpu"))}
          <dl class="hubValues">${meta("可用 GPU 节点",String(vectors.providers))+meta("已建立索引",vectors.indexed+" / "+vectors.total)+meta("待处理",String(vectors.pending))}</dl>
          ${note(vectors.info || (vectors.providers?"可用节点按需提供向量编码。":"当前使用基础检索。"))}</section>` : "")
    }
    if (this.section===2) {
      const shares=(d.shares??[]).filter(s=>Date.parse(s.expires)>Date.now())
      const grants=shares.map(g=>`<div class="hubLine grantLine"><span>${esc(resolve(g.peer).name)} · ${esc(kindName[g.kind]||g.kind)}
        <small>${when(Date.parse(g.expires))} 到期</small></span>${action("revoke",g.id,"撤回")}</div>`).join("")
      return `<section>${title("我的设备",desk?action("deskManage","","管理工作台","settings"):"")}
      ${own.map(p=>`<div class="hubLine grantLine"><span>${esc(resolve(p.node).name)}<small>${p.online?"在线":"暂离"}</small></span>${tokens([p.slots?"可接单":"暂无空闲任务位","自动同步"])}</div>`).join("") || note("添加自己的设备后，工作台与消息将自动同步。")}
      <div class="hubButtons">${desk?action("routes","","能力发现")+action("hubOpen","deskSettings","默认司南")+action("hubOpen","vectorSettings","GPU 服务"):""}${action("pair","","配对设备","plus")}${phone}</div></section>
      <section>${title("正在共享 · "+shares.length,action("rights","","共享资源","transfer"))}${grants||note("暂无共享内容。")}</section>`
    }
    const all=Array.from(choices,resolve)
    const current=all.find(p=>p.id===this.selected)??all[0]
    const {here,profile:p,access,id}=current
    const leader=desk?.choice.node
    const list=all.map(n=>selection(n.id,n.id===id,avatar(n.id,n.online),n.name,
      [n.status,n.id===leader?"司南":n.profile?.role||(!n.here&&!n.access?"协作设备":"")].filter(Boolean).join(" · "))).join("")
    const buttons= (here ? (d.enabled?action("hubOpen","myCard","编辑档案","pref"):"") :
      (access?.allowed ? action("desk",id,"进入工作台","chat") : "")+
      (peers.some(p=>p.node===id)?action("nodes",id,"查看交接","sync"):""))+
      (desk && leader!==id && (here||access?.allowed && current.online) ? action("hubLeader",id,"设为司南","target"):"")
    return `<div class="hubSplit"><div class="hubList">${title("设备 · "+all.length,action("pair","","配对","plus"))}${list}</div>
    <article class="hubFocus"><div class="hubDevice">${avatar(id,current.online,true)}<div><h3>${esc(current.name)}</h3>
      <small>${esc([current.status,current.name.endsWith(id.slice(-6))?"":id.slice(-6),id===leader?"默认司南":"",p?.role].filter(Boolean).join("　·　"))}</small></div></div>
      ${p?this.profile(p):note("尚未收到这台设备的有效资源档案。")}
      <div class="hubButtons">${buttons}${here?phone:""}</div>
      ${desk?note("更换司南只影响新任务。进行中的任务继续由原司南负责。"):""}</article></div>`
  }

  private profile(p:Profile) {
    return `<dl class="hubValues">${meta("操作系统",[({windows:"Windows",linux:"Linux",darwin:"macOS",android:"Android"} as Record<string,string>)[p.os]||p.os,
        p.arch==="amd64"?"x64":p.arch].filter(Boolean).join(" / ")||"未提供")+
      meta("CPU 线程",String(p.cpu??"—"))+meta("可用任务位",String(p.slots??"—"))}</dl>
      ${p.description?note(p.description):""}
      ${p.tags?.length?title("能力标签")+tokens(p.tags):""}
      ${p.tools?.length?title("可用工具")+tokens(p.tools):""}
      ${p.devices?.length?title("已登记外设")+tokens(p.devices.map(probeName)):""}`
  }

  private abilities(s:State) {
    if (this.section===0) {
      const u=s.usage, hit=u.cacheHit??0,miss=u.cacheMiss??0,total=hit+miss
      const rate=total ? (hit*100/total).toFixed(1)+"%" : "—"
      const win=s.contextWindow
      const allowance=win?.inputBudget?pretty(win.inputBudget):"暂未上报"
      return `<div class="hubCompute"><section><div class="hubEngine">${icon("pulse")}<div><small>当前模型</small>
        <h3>${esc(s.model||"未配置")}</h3></div></div>
        <dl class="hubValues">${meta("累计请求",pretty(u.calls))+meta("累计 Token",pretty(u.tokens))+meta("上下文压缩",pretty(u.summaries??0))}</dl>
        ${title("上下文窗口",action("settings","general","调整窗口","settings"))}
        ${this.rows([["提供方",s.provider||"未指定"],["模型容量",win?.capacity?pretty(win.capacity):"未知"],["输入预算",allowance],["窗口设定",win?.override?pretty(win.override):"自动"]])}
        </section><section class="cachePanel">
        ${title("输入缓存")}<div class="cacheDial">
        <svg viewBox="0 0 180 180" aria-hidden="true"><circle cx="90" cy="90" r="78" stroke-dasharray="1 4" stroke-width="6"/>
        <circle cx="90" cy="90" r="66"/><circle class="cacheFill" cx="90" cy="90" r="66" pathLength="100" stroke-dasharray="${total?hit*100/total:0} 100" transform="rotate(-90 90 90)"/></svg>
        <div><b>${rate}</b><small>缓存命中率</small></div></div>
        ${total?this.rows([["命中输入",pretty(hit)],["未命中输入",pretty(miss)]]):note("模型尚未返回输入缓存统计。")}</section></div>`
    }
    if (this.section===1) {
      const m=this.services.find(v=>v.id===this.selected)??this.services[0]
      const header=title("服务 · "+this.services.length,action("hubInstall","mcp","安装服务","plus"))
      if(!m) return header+empty("plug","还没有配置 MCP 服务","可安装 npm 包，或连接本机程序、HTTP 服务。")
      const status=(v:Service)=>v.paused?"已暂停":v.online?"在线":"离线"
      const active=m.available??[],pending=m.pending??[]
      const key=JSON.stringify({kind:"mcp",id:m.id,version:m.version})
      const ctl=(op:string,label:string,glyph:string)=>m.version&&op!=="refresh"?action("hubToggle",key,label,glyph):action("hubService",JSON.stringify([m.id,op]),label,glyph)
      const names=(items:string[])=>tokens(items.map(k=>k.replace("mcp."+m.id+".","")))
      return `<div class="hubSplit"><section class="hubList">${header}
        ${this.services.map(v=>selection(v.id,v.id===m.id,icon("plug"),v.id,status(v)+" · "+(v.available?.length??0)+" 个工具")).join("")}</section>
        <article class="hubFocus">${title(m.id,`<small>${({npm:"npm 包",http:"HTTP 服务",stdio:"本机程序"} as Record<string,string>)[m.mode||""]||"启动清单"}</small>`)}
        <small>${status(m)}</small>
        <div class="hubButtons">${m.paused?ctl("resume","恢复","play"):ctl("refresh","重新发现","sync")+ctl("pause","暂停","pause")}
        ${m.version?action("hubEdit",key,"配置","settings")+action("hubRemove",key,"卸载"):""}</div>
        ${title("可用工具 · "+active.length)}${names(active)}
        ${m.delegated?.length?title("子网可用")+names(m.delegated):""}
        ${pending.length?title("尚不可用 · "+pending.length)+names(pending)+note("工具未加载或定义变化时暂不可用。"+(m.version?"可在配置中重新发现和确认。":"")):""}
        </article></div>`
    }
    if(this.section===2) {
      const skills=this.skills?.items??[]
      const buttons=action("hubInstall","skill","安装技能","plus")+(this.skills?.reloadable?action("hubSkills","","重载清单","sync"):"")
      return title("本机技能 · "+skills.length,`<div class="hubButtons">${buttons}</div>`)+skills.map(k=>{
        const key=JSON.stringify({kind:"skill",id:k.id,version:k.version})
        return `<article class="hubSkill">${icon("notebook")}<div><b>${k.builtin&&k.id==="lab07-review"?"实验 07 · 数据复核":esc(k.id)}</b>
          ${note(k.description||"未提供说明")}</div><small>${k.builtin?"内置":esc(k.revision)+" · "+(k.disabled?"已停用":k.delegated?"子网可用":"仅本机")+(k.version?"":" · 启动清单")}</small>
          ${k.version?`<div class="hubButtons">${action("hubEdit",key,"配置","settings")+action("hubToggle",key,k.disabled?"启用":"停用")+action("hubRemove",key,"卸载")}</div>`:""}</article>`
      }).join("")
    }

    return title("已登记工具 · "+this.catalog.length)+
      (this.catalog.map(k=>`<div class="hubSkill">${icon(k.viewOnly?"eye":"code")}<div><b>${esc(k.name)}</b>
        <small>${esc(k.provider)}　·　${k.version?"v"+esc(k.version)+"　·　":""}${esc(({read:"读取",write:"写入",control:"控制",export:"导出"} as Record<string,string>)[k.kind]||k.kind)}</small></div>
        <small>${k.online?"在线":"离线"}${k.viewOnly?" · 仅查看":""}</small></div>`).join("")||
        empty("code","工具目录为空","登记本机资料或接入硬件后，这里会显示对应工具。"))
  }

  private rows(values:string[][]) {
    return `<dl class="hubRows">${values.map(([k,v])=>meta(k,v)).join("")}</dl>`
  }

  private history(s:State) {
    const rows=this.versions
    if(!rows.length) return empty("graph","还没有工作版本","开始、压缩或结束工作时，新的上下文版本会显示在这里。")
    const v=rows.find(r=>r.id===this.selected)??rows[0]
    const names=new Map<string,string>()
    const messages=s.messages??[]
    const questions=new Map(messages.filter(m=>m.role==="user"&&!m.archived&&!m.local).map(m=>[m.id,m.text]))
    for(const msg of messages) {
      if(!msg.revision||msg.local||msg.archived) continue
      const q=msg.replyTo&&questions.get(msg.replyTo)
      if(q) names.set(msg.revision,q.slice(0,52))
    }
    const visible=new Set(rows.map(r=>r.id))
    const tree=branches(rows)
    const version=(id:string)=>"版本 "+(rows.length-rows.findIndex(r=>r.id===id))
    const links=(ids:string[])=>ids.map(id=>visible.has(id)
      ? action("hubSelect",id,version(id))
      : "<small>更早版本</small>").join("")
    const children=rows.filter(r=>r.parents?.includes(v.id)).map(r=>r.id)
    const list=rows.map((r,i)=>`<button type="button" class="hubCommit" data-ui="hubSelect" data-value="${esc(r.id)}" aria-pressed="${r.id===v.id}">
      ${tree[i]}<span><b>${esc(names.get(r.id) || stageName(r))}</b><small>${esc(version(r.id))}　·　${when(r.at)}</small></span></button>`).join("")
    return `<div class="hubSplit versionGrid">
      <section class="hubList">${title("最近版本 · "+rows.length)}<div class="hubLog">${list}</div></section>
      <article class="hubFocus">${title(stageName(v),icon("graph"))}
      ${names.has(v.id)?note(names.get(v.id)!):""}
      ${this.rows([["当前选择",version(v.id)],["保存时间",new Date(v.at).toLocaleString("zh-CN",{hour12:false})],["版本大小",bytes(v.bytes)]])}
      ${v.parents?.length?title("来源版本")+`<div class="hubButtons">${links(v.parents)}</div>`:""}
      ${children.length?title("后续版本")+`<div class="hubButtons">${links(children)}</div>`:""}
      <div class="hubButtons">${action("continueVersion",v.id,"从此版本继续","steer")}</div>
      ${note("会将版本引用放入本机输入框。发送后从此处继续，原有记录保留。")}</article></div>`
  }

  private personal(s:State) {
    const prefs=Object.entries(s.preferences??{})
    const days=s.days??[]
    const names:Record<string,string>={front:"对话",worker:"所有任务",timer:"定时执行",coordination:"本机协作规划"}
    return `<div class="hubCompute"><section>
      ${title("历史记录",action("settings","history","调整容量","settings"))}
      <p class="hubVolume">${bytes(s.used)} <small>/ ${bytes(s.limit)}</small></p>
      <progress aria-label="已用空间" max="${Math.max(1,s.limit)}" value="${s.used}"></progress>
      ${title("暂存对话 · "+days.length+" 天",action("review","","清理建议"))}
      ${days.map(day=>`<div class="hubLine"><time>${esc(day)}</time>${action("recallDay",day,"临时载入","clock")}</div>`).join("")||note("三天前的记录会在每天零点转入暂存。")}
      </section><section>${title("个人偏好",action("settings","preferences","管理","pref"))}
      ${prefs.map(([k,lines])=>`<div class="hubPref"><small>${names[k]||"相关工作"}</small>${lines.map(note).join("")}</div>`).join("")||note("你确认过的习惯会按适用对象显示在这里。")}
      </section></div>`
  }
}
