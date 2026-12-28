import { icon } from "./art"
import { ask } from "./confirm"
import type { Knowledge } from "./partners"
import { call, esc, refreshStation, stationView, type DeskIndex } from "./station"
import { button, when } from "./ui"

// The directory contains titles and scope only. Bodies never enter the graph,
// browser storage, or rendered background panels.
export type Method = {
  id:string
  source:string
  title:string
  tags:string[]
  version:string
  expiresAt:number
  adopted:boolean
  sharedWith?:string[]
  adoptedBy?:string[]
  uses?:number
}

const key = (m:Method) => JSON.stringify([m.source,m.id,m.version])
const live = (d:DeskIndex) => (d.methods??[]).filter(m=>m.expiresAt>Date.now())
const current = () => {
  const {device,snapshotStale}=stationView()
  if(!snapshotStale && device?.managed) return device.desk
}
const label=(d:DeskIndex,id:string) => id===d.node ? "本机" :
  d.peers?.find(p=>p.node===id)?.name || "设备 "+id.slice(-6)
const chips=(tags:string[])=>`<div class="methodTags">${tags.map(t=>`<span>${esc(t)}</span>`).join("")}</div>`
const adopters=(m:Method,d:DeskIndex)=>m.source===d.node ? [...new Set(m.adoptedBy??[])] : m.adopted ? [d.node] : []

export function methodRecords(d:DeskIndex):Knowledge[] {
  // A selected recipient is not necessarily an adopter. Don't draw the edge
  // until there's a receipt or a confirmed local adoption.
  return live(d).map(m=>({
    id:"method/"+key(m), method:key(m), summary:m.title, source:m.source,
    expiresAt:m.expiresAt, adoptedBy:adopters(m,d),
  }))
}

export class WorkMethods {
  private dialog?:HTMLDialogElement
  private valid?:()=>boolean
  constructor(private notify:(message:string)=>void) {}

  view(d:DeskIndex) {
    const records=live(d)
    const body=records.map(m=>{
      const own=m.source===d.node
      const status=own ? `已分享 · ${adopters(m,d).length} 台已采用` : m.adopted ? "本机已采用" : "待查看"
      const origin=own ? "本机" : label(d,m.source)
      return button("methodView",key(m),`<span><b>${esc(m.title)}</b><small>${esc(origin)} · ${esc(m.tags.join(" / "))}</small></span>
        <small>${status}</small>${icon("right")}`,"methodRow")
    }).join("")
    return `<section class="methodShelf" aria-label="工作方法">
      <div class="hubLine"><strong>工作方法${records.length?`　<small>${records.length}</small>`:""}</strong>
        ${button("methodNew","",icon("plus")+"分享方法","hubAction")}</div>
      ${body?`<div class="methodRows">${body}</div>`:`<p class="hubNote">把常用做法分享给自己的其他设备。对方查看并采用后，处理相关任务时会参考它。</p>`}
    </section>`
  }

  // The regular station refresh also invalidates previews. Never keep a
  // previously authorized body visible after a version or pairing change.
  sync() {
    if(this.dialog?.open && this.valid && !this.valid()) {
      // A transient local refresh error must not discard an unsent draft.
      if(stationView().snapshotStale && this.dialog.querySelector("#methodBody")) return
      this.dialog.close()
      if(!this.dialog.hasAttribute("aria-busy")) this.notify("方法或设备已更新，请重新查看。")
    }
  }

  open(id?:string) {
    if(this.dialog?.open) return
    const desk=current()
    const method=desk && live(desk).find(m=>key(m)===id)
    if(!desk || (id && !method)) throw Error("方法尚未同步或已失效，请刷新。")
    const own=method?.source===desk.node
    const dialog=this.dialog=document.createElement("dialog")
    const valid=this.valid=()=>{
      const d=current()
      return dialog.open && d?.node===desk.node && (!method || live(d).some(m=>key(m)===id && m.adopted===method.adopted))
    }
    dialog.className="extEditor methodEditor"
    dialog.setAttribute("aria-labelledby","methodTitle")
    dialog.innerHTML=`<header class="extTop">${icon("bookmark")}<h2 id="methodTitle">${method?"工作方法":"分享工作方法"}</h2>
      <span class="spacer"></span><button type="button" data-method-close aria-label="关闭">${icon("close")}</button></header>
      <div class="extMain"></div>
      <div class="extFoot"><span role="status"></span><button type="button" class="extPrimary" disabled></button></div>`
    const get=<T extends HTMLElement=HTMLElement>(selector:string)=>dialog.querySelector<T>(selector)!
    const body=get(".extMain"),status=get("[role=status]"),submit=get<HTMLButtonElement>(".extPrimary")
    const close=get<HTMLButtonElement>("[data-method-close]")
    const warn=(message:string)=>{
      status.classList.add("extError")
      status.textContent=message
    }
    let saving=false
    const save=async (op:string,args:object,success:string)=>{
      if(saving) return
      if(!valid()) return warn("设备状态已更新，请重新核对。")
      saving=true
      dialog.setAttribute("aria-busy","true")
      submit.disabled=close.disabled=true
      status.classList.remove("extError")
      status.textContent="正在保存…"
      try {
        await call("methods."+op,args)
        dialog.close()
        this.notify(success)
        refreshStation()
      } catch {
        warn(op==="publish"?"分享失败，请检查内容和设备配对。":"操作失败，请刷新并确认来源设备仍可用。")
        submit.disabled=close.disabled=false
      } finally { saving=false; dialog.removeAttribute("aria-busy") }
    }
    const dismiss=async ()=>{
      if(saving) return
      const dirty=!method && Array.from(dialog.querySelectorAll<HTMLInputElement>("input,textarea"))
        .some(f=>f.type==="checkbox"?f.checked:f.value.trim())
      if(!dirty || await ask("放弃还没分享的工作方法？","放弃")) dialog.close()
    }
    dialog.oncancel=e=>{ e.preventDefault();void dismiss() }
    close.onclick=dismiss
    dialog.onclose=()=>{
      if(this.dialog===dialog) { this.dialog=undefined; this.valid=undefined }
      dialog.remove()
    }

    if(method) {
      const peers=(ids:string[])=>ids.map(p=>label(desk,p)).join("、")||"暂无"
      const drop=own||method.adopted
      const args={peer:method.source,id:method.id,payload:{version:method.version}}
      body.innerHTML=`<small>${esc(label(desk,method.source))} · ${when(method.expiresAt)} 到期</small>
        <h3>${esc(method.title)}</h3>${chips(method.tags)}
        <p class="methodBody" aria-live="polite">正在读取方法…</p>
        ${own?`<dl><dt>共享范围</dt><dd>${esc(peers(method.sharedWith??[]))}</dd>
          <dt>已采用</dt><dd>${esc(peers(adopters(method,desk)))}</dd></dl>`:
          `<small>${method.adopted?`本机已采用 · 已参考 ${method.uses??0} 次`:"采用后，本机处理相关的新对话和工作时，会把做法提供给所用模型参考。"}<br>有效期内可离线使用，重新连接收到撤销后停用。</small>`}`
      submit.textContent=own?"撤回分享":drop?"停止采用":"在本机采用"
      submit.disabled=!drop
      submit.classList.toggle("methodStop",drop)
      status.textContent=own?"撤回后，其他设备同步时会停用。":drop?"仅停止本机使用。":"请先核对内容。"
      submit.onclick=async()=>{
        if(drop && !await ask(own?"撤回这条方法？接收设备下次同步时将停止使用。":"本机以后不再参考这条方法？",submit.textContent!)) return
        await save(drop?"forget":"adopt",args,own?"已撤回方法":drop?"已停止采用":"本机已采用这条方法")
      }
      document.body.append(dialog)
      dialog.showModal()
      const content=get(".methodBody")
      void call<{body:string}>("methods.preview",args).then(result=>{
        if(!valid()) return
        if(!result?.body) throw Error()
        content.textContent=result.body
        if(!drop) submit.disabled=false
      }).catch(()=>{
        if(valid()) content.textContent="暂时无法读取正文。请检查来源设备是否在线，或刷新共享列表。"
      })
      return
    }

    const peers=desk.peers??[]
    const recipients=peers.map(p=>`<label class="extCheck"><input type="checkbox" name="methodPeer" value="${esc(p.node)}">
      <span>${esc(label(desk,p.node))}</span><small>${p.online?"在线":"未确认在线"}</small></label>`).join("")
    body.innerHTML=`<label class="extField">主题<input id="methodName" type="text" autocomplete="off" placeholder="例如，实验报告复核"></label>
      <label class="extField">关键词<small>　1–6 个，用逗号分开</small><input id="methodTags" type="text" autocomplete="off" placeholder="实验，复核，报告"></label>
      <div class="methodTools"><label for="methodBody">做法</label><button type="button" data-pref>${icon("pref")}从偏好选填</button></div>
      <div class="methodPrefs" hidden></div>
      <label class="extField"><textarea rows="4" id="methodBody" placeholder="例如，先给出结论，再列出对应的原始读数和来源。"></textarea></label>
      <fieldset><legend>分享给我的设备</legend>${recipients||`<small>请先在设备中心配对自己的其他设备。</small>`}</fieldset>
      <p class="extHint">只向所选设备分享这里填写的内容，不附带对话。启用 GPU 共享时，子网设备可收到主题、关键词和检索请求，不会收到方法正文。</p>`
    const name=get<HTMLInputElement>("#methodName"),tags=get<HTMLInputElement>("#methodTags")
    const content=get<HTMLTextAreaElement>("#methodBody"),prefs=get(".methodPrefs"),picker=get<HTMLButtonElement>("[data-pref]")
    const input=()=>Array.from(dialog.querySelectorAll<HTMLInputElement>("[name=methodPeer]:checked")).map(el=>el.value)
    const count=()=>{
      if(saving)return
      const total=input().length
      status.classList.remove("extError")
      status.textContent=`已选 ${total} 台 · 7 天有效 · ${[...content.value].length}/500 字`
      submit.disabled=total===0
    }
    picker.onclick=async()=>{
      if(prefs.childElementCount){prefs.hidden=!prefs.hidden;return}
      picker.disabled=true
      try {
        const values=await call<string[]>("methods.preferences")
        if(!valid()) return
        prefs.hidden=false
        prefs.replaceChildren()
        if(!values?.length) prefs.textContent="本机还没有已确认的偏好。"
        for(const text of values??[]){
          const item=document.createElement("button")
          item.type="button"
          item.textContent=text
          item.onclick=async()=>{
            if(content.value.trim() && !await ask("用这条偏好替换当前填写的做法？","替换")) return
            content.value=text
            prefs.hidden=true
            content.focus()
            count()
          }
          prefs.append(item)
        }
      } catch { warn("暂时无法读取本机偏好。") }
      finally { picker.disabled=false }
    }
    dialog.oninput=count
    submit.textContent="确认分享"
    submit.onclick=async()=>{
      const title=name.value.trim(),body=content.value.trim(),peers=input()
      const tokens=[...new Set(tags.value.split(/[,，、;；\n]/).map(t=>t.trim()).filter(Boolean))]
      if(!title || [...title].length>50){name.focus();return warn("请输入 1–50 字的主题。")}
      if(!tokens.length || tokens.length>6 || tokens.some(t=>[...t].length>24)){tags.focus();return warn("请填写 1–6 个关键词，每个不超过 24 字。")}
      if(!body || [...body].length>500){content.focus();return warn("请填写 1–500 字的做法。")}
      if(peers.length>32) return warn("每条工作方法最多分享给 32 台设备。")
      if(!peers.length || peers.some(id=>!current()?.peers?.some(p=>p.node===id))) return warn("请重新核对已配对设备。")
      await save("publish",{payload:{title,body,tags:tokens,peers}},"工作方法已分享")
    }
    count()
    document.body.append(dialog)
    dialog.showModal()
    name.focus()
  }
}
