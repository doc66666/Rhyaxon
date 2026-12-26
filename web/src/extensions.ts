import { ask } from "./confirm"
import { icon } from "./art"
import { esc } from "./station"

export type ExtensionKey = {kind:"mcp"|"skill";id:string;version:number}
type Tool = {name:string;description:string;definition:string;alias:string;capability:string;delegated:boolean}
type Spec = ExtensionKey & {
  body?:string;delegated?:boolean;shareDescription?:boolean;disabled?:boolean
  mode?:"npm"|"stdio"|"http";address?:string;dir?:string;args?:string[];tools?:Tool[]
}
type Result = {token:string;tools:Pick<Tool,"name"|"description"|"definition">[]}

export async function extension<T>(op:string,spec:Spec,token="",signal?:AbortSignal):Promise<T> {
  const r=await fetch("/api/extensions",{method:"POST",headers:{"Content-Type":"application/json","X-Rhyaxon-Settings":"extensions"},
    body:JSON.stringify({op,spec,token}),signal})
  if(!r.ok) throw Error((await r.text()).trim())
  return r.json()
}

const control=(op:string,label:string,glyph="",primary=false)=>`<button type="button" data-ext="${op}" class="${primary?"extPrimary":""}">${glyph?icon(glyph):""}${label}</button>`
const field=(id:string,label:string,value="",hint="",extra="")=>`<label class="extField">${label}<input id="${id}" value="${esc(value)}" placeholder="${esc(hint)}" autocomplete="off" spellcheck="false" ${extra}></label>`
const check=(id:string,text:string,yes=false)=>`<label class="extCheck"><input type="checkbox" id="${id}" ${yes?"checked":""}>${text}</label>`
const lineArt=`<svg class="extWave" aria-hidden="true" viewBox="0 0 108 48" fill="none" stroke="currentColor" stroke-width=".75">${Array.from({length:14},(_,i)=>`<path d="M1 ${15+i*1.5} C 29 ${-23+i*5},66 ${72-4*i},107 ${15+i*1.4}"/>`).join("")}</svg>`

function source(v:Spec){
  const modes=[["npm","npm 包"],["stdio","本机程序"],["http","HTTP 服务"]]
  const mode=v.mode||"npm"
  return `<div class="extModes">${modes.map(([k,t])=>`<button type="button" data-mode="${k}" aria-pressed="${k===mode}">${t}</button>`).join("")}</div>
    ${field("extId","服务标识",v.id,"例如 tide-tools",v.id?"readonly":"")}
    <div id="extSource"></div>
    <p class="extHint" id="extAdvice"></p>
    ${check("extTrust","我信任此来源，允许连接并读取工具清单")}`
}
function skill(v:Spec){
  return `<div class="extSkillHead">${field("extId","技能标识",v.id,"例如 tide-review",v.id?"readonly":"")}
    <input type="file" hidden id="extFile" accept=".md,text/markdown">${control("import","导入 SKILL.md","folder")}</div>
    <label class="extField">技能正文<textarea id="extBody" rows="9" spellcheck="false" placeholder="使用 Markdown 描述适用场景和执行方法。">${esc(v.body)}</textarea></label>
    <p class="extHint extSize"></p>
    <div class="extOptions">${check("extDelegated","允许在委托任务中使用",v.delegated)}
    ${check("extShare","同时向获授权设备展示技能摘要",v.shareDescription)}</div>
    <p class="extHint">只导入文字规则。每次委托仍需单独授权，安装不会自动共享。</p>`
}

// Keep the form outside the periodically refreshed dock. Task and network
// updates cannot replace a half-written document or a selected local file.
export async function openExtension(key:ExtensionKey,saved:(id:string)=>void) {
  if(document.querySelector(".extEditor"))return
  const dialog=document.createElement("dialog")
  dialog.className="extEditor"
  dialog.setAttribute("aria-labelledby","extTitle")
  const isSkill=key.kind==="skill"
  const title=(key.id?"配置":"安装")+(isSkill?" Skill":" MCP 服务")
  dialog.innerHTML=`<div class="extTop">${icon(isSkill?"notebook":"plug")}<h2 id="extTitle">${title}</h2>${lineArt}<button type="button" data-ext="close" aria-label="关闭">${icon("close")}</button></div>
    <div class="extMain"><section id="extSetup">正在读取配置…</section><section id="extSelect" hidden></section></div>
    <div class="extFoot"><span role="status"></span><div id="extButtons"></div></div>`
  document.body.append(dialog)
  dialog.showModal()
  const get=<T extends HTMLElement=HTMLElement>(s:string)=>dialog.querySelector<T>(s)!
  const input=(id:string)=>get<HTMLInputElement>("#"+id)
  const status=get('[role=status]')
  const error=(e:unknown)=>{status.classList.add("extError");status.textContent=e instanceof Error?e.message:"操作失败"}
  const controller=new AbortController()
  let draft:Spec={...key},ticket="",mode="npm",available:Result["tools"]=[],waiting=false
  let initial=""
  const discard=()=>{
    if(ticket)void extension("discard",key,ticket).catch(()=>{})
    ticket=""
  }
  dialog.addEventListener("close",()=>{controller.abort();discard();dialog.remove()},{once:true})
  const snapshot=()=>JSON.stringify([mode,...Array.from(dialog.querySelectorAll<HTMLInputElement>("input:not([type=file]),textarea")).map(e=>e.type==="checkbox"?e.checked:e.value)])
  const close=async()=>{
    if(waiting&&!get('[data-ext="scan"]'))return
    if(!initial||snapshot()===initial||await ask("放弃本次配置？已安装的版本会保留。"))dialog.close()
  }
  dialog.oncancel=e=>{e.preventDefault();close()}
  const controls=(choose=false)=>{
    get("#extSetup").hidden=choose
    get("#extSelect").hidden=!choose
    get("#extButtons").innerHTML=choose?control("back","上一步")+control("save","确认安装","check",true):
      control("close","取消")+(isSkill?control("save",key.id?"保存新版本":"安装技能","check",true):control("scan","发现工具","right",true))
    get(".extMain").scrollTop=0
  }
  const size=()=>{
    const bytes=new TextEncoder().encode(input("extBody").value).length
    get(".extSize").textContent=`${bytes.toLocaleString()} / 16,384 字节　·　首行标题或 description 将用作摘要`
    input("extShare").disabled=!input("extDelegated").checked
    if(input("extShare").disabled)input("extShare").checked=false
  }
  const sources:Record<string,{address:string;dir:string;args:string}>={}
  const switchMode=(m:string)=>{
    if(dialog.querySelector("#extAddress"))sources[mode]={address:input("extAddress").value,dir:input("extDir")?.value,args:input("extArgs")?.value}
    mode=m
    const cfg=sources[m]||{}
    dialog.querySelectorAll<HTMLElement>("[data-mode]").forEach(el=>el.setAttribute("aria-pressed",String(el.dataset.mode===m)))
    const http=m==="http",npm=m==="npm"
    const label=http?"服务地址":npm?"包名与版本":"可执行文件的绝对路径"
    const hint=http?"https://example.com/mcp":npm?"@scope/package@1.2.3":"Node.js、Python 或服务程序"
    get("#extSource").innerHTML=`<label class="extField">${label}<textarea id="extAddress" rows="1" spellcheck="false" placeholder="${hint}">${esc(cfg.address)}</textarea></label>`+
      (m==="stdio"?field("extDir","工作目录",cfg.dir,"本机绝对路径"):"")+
      (http?"":`<label class="extField">启动参数　<small>每行一个参数，无需加引号</small><textarea id="extArgs" rows="3" placeholder="可选" spellcheck="false">${esc(cfg.args)}</textarea></label>`)
    get("#extAdvice").textContent=http?"支持 Streamable HTTP。请使用 HTTPS 或本机回环地址，不要填写令牌。":
      (npm?"将用本机 npm 下载指定版本并启动服务，跳过安装脚本。":"发现工具时将启动本机程序。")+"程序拥有本机用户权限，请核对来源，勿在参数中填写密钥。"
    input("extTrust").checked=false
    get("#extSource").oninput=()=>{input("extTrust").checked=false}
  }
  const setup=async()=>{
    if(key.id)draft=await extension<Spec>("edit",key,"",controller.signal)
    if(!dialog.open)return
    get("#extSetup").innerHTML=isSkill?skill(draft):source(draft)
    controls()
    if(isSkill){
      size()
      get("#extSetup").oninput=size
      input("extFile").onchange=async()=>{
        const file=input("extFile").files?.[0]
        if(!file)return
        input("extFile").value=""
        try{
          if(file.size>16384)throw Error("文件超过 16 KiB，请精简正文。")
          const body=new TextDecoder("utf-8",{fatal:true}).decode(await file.arrayBuffer())
          if(input("extBody").value&&!await ask("用导入的文件替换当前正文？"))return
          input("extBody").value=body
          if(!input("extId").value)input("extId").value=body.match(/^name:\s*([a-z][a-z0-9-]{0,22})\s*$/m)?.[1]||""
          status.textContent=""
          size()
        }catch(e){error(e)}
      }
    }else{
      if(draft.mode)sources[draft.mode]={address:draft.address||"",dir:draft.dir||"",args:(draft.args||[]).join("\n")}
      switchMode(draft.mode||"npm")
    }
    initial=snapshot()
  }
  function chooseTools(tools:Result["tools"]){
    available=tools
    const used=new Set<string>()
    const sameSource=draft.mode===mode && draft.address===input("extAddress").value.trim() &&
      (draft.dir||"")===(input("extDir")?.value.trim()||"") &&
      JSON.stringify(draft.args??[])===JSON.stringify(input("extArgs")?.value.split("\n").filter(Boolean)??[])
    const list=tools.map((tool,i)=>{
      const prior=draft.tools?.find(t=>t.name===tool.name)
      let alias=prior?.alias||tool.name.toLowerCase().replace(/[^a-z0-9_-]+/g,"-").replace(/^[^a-z]+/,"").slice(0,27)
      if(!alias||used.has(alias))alias="tool-"+(i+1)
      used.add(alias)
      const changed=prior&&(!sameSource||prior.definition!==tool.definition)
      return `<article class="extTool">${check("use"+i,esc(tool.name),!!prior&&!changed)}
        <p>${esc(tool.description||"该工具未提供说明。")}</p>
        ${changed?'<small>服务来源或工具定义有变化，请重新确认。</small>':""}
        <details><summary>调用名与委托权限</summary>
        <div class="extPair">${field("alias"+i,"调用名",alias)}${field("cap"+i,"能力标签（可选）",prior?.capability,"例如 time.convert")}</div>
        ${field("desc"+i,"用途",!changed&&prior?prior.description:tool.description||tool.name)}
        ${check("grant"+i,"允许在单独授权后委托",!changed&&prior?.delegated)}
        </details></article>`
    }).join("")
    get("#extSelect").innerHTML=`<div class="extFound"><b>${esc(input("extId").value)}</b><small>发现 ${tools.length} 个工具</small></div>
    <p class="extHint">勾选本机可以调用的工具。默认不向其他设备开放。</p>
    <input id="extSearch" type="search" aria-label="搜索工具" placeholder="按名称或用途筛选">
    ${list}`
    input("extSearch").oninput=()=>{
      const term=input("extSearch").value.toLowerCase().trim()
      dialog.querySelectorAll<HTMLElement>(".extTool").forEach((el,i)=>{
        el.hidden=!(tools[i].name+" "+tools[i].description).toLowerCase().includes(term)
      })
    }
    controls(true)
    get('[data-ext="save"]').textContent=key.id?"保存配置":"确认安装"
    get("#extSelect").onchange=count
  }
  function count(){
    status.classList.remove("extError")
    status.textContent="已选择 "+available.filter((_,i)=>input("use"+i).checked).length+" 项"
  }
  const run=async(op:string)=>{
    if(op==="close"){close();return}
    if(waiting)return
    status.textContent=""
    status.classList.remove("extError")
    if(op==="import"){input("extFile").click();return}
    if(op==="back"){discard();controls();return}
    const id=input("extId").value.trim()
    if(!(isSkill?/^[a-z][a-z0-9-]{0,22}$/:/^[a-z][a-z0-9_-]{0,26}$/).test(id)||id.includes("__"))
      throw Error(isSkill?"请用小写字母开头，可含数字和连字符，最多 23 位。":"请用小写字母开头，可含数字、连字符或下划线，最多 27 位。")
    let spec:Spec={...key,id}
    if(op==="scan"){
      if(!input("extAddress").value.trim()||mode==="stdio"&&!input("extDir").value.trim())throw Error("请补全来源信息。")
      if(!input("extTrust").checked)throw Error("请先确认服务来源可信。")
      spec={...spec,mode:mode as Spec["mode"],address:input("extAddress").value.trim(),dir:input("extDir")?.value.trim()||"",
        args:input("extArgs")?.value.split("\n").filter(Boolean)??[]}
    }else if(isSkill){
      spec={...spec,body:input("extBody").value,delegated:input("extDelegated").checked,shareDescription:input("extShare").checked}
      if(!spec.body?.trim())throw Error("请导入或填写技能正文。")
    }else{
      const tools:Tool[]=[]
      for(const [i,t] of available.entries()){
        if(!input("use"+i).checked)continue
        const alias=input("alias"+i).value.trim(),capability=input("cap"+i).value.trim(),description=input("desc"+i).value.trim()
        if(!/^[a-z][a-z0-9_-]{0,26}$/.test(alias)||tools.some(t=>t.alias===alias)||!description||[...description].length>200||
          capability&&!/^[a-z][a-z0-9_.-]{0,63}$/.test(capability)){
          throw Error(t.name+" 的调用名、标签或用途无效，请检查重名和长度。")
        }
        tools.push({...t,alias,capability,description,delegated:input("grant"+i).checked})
      }
      if(!tools.length)throw Error("请至少选择一个工具。")
      spec.tools=tools
    }
    waiting=true
    const disabled=Array.from(dialog.querySelectorAll<HTMLInputElement>("input:enabled,textarea:enabled,button:enabled:not([data-ext=close])"))
    disabled.forEach(el=>el.disabled=true)
    status.textContent=op==="scan"?(mode==="npm"?"正在下载并发现工具…":"正在连接服务…"):"正在保存…"
    try{
      if(op==="scan"){
        const result=await extension<Result>("scan",spec,"",controller.signal)
        ticket=result.token
        if(!dialog.open){discard();return}
        chooseTools(result.tools)
        count()
      }else{
        await extension("save",spec,ticket,controller.signal)
        ticket=""
        dialog.close()
        saved(id)
      }
    }catch(e){
      if(ticket){discard();controls()}
      throw e
    }finally{
      waiting=false
      disabled.forEach(el=>el.disabled=false)
    }
  }
  dialog.onclick=e=>{
    const b=(e.target as HTMLElement).closest("button")
    if(b?.dataset.mode&&!waiting&&b.dataset.mode!==mode)switchMode(b.dataset.mode)
    if(b?.dataset.ext)void run(b.dataset.ext).catch(error)
  }
  void setup().catch(error)
}
