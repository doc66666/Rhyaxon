type Profile = {base:string;name:string;worker:string;effort:string;protocol:string}
type Status = {config:Profile;webStatus?:string;keyRef?:string;source:string;saved:boolean;canSave:boolean;message:string}
export const presets:Record<string,Profile>={
  DeepSeek:{base:"https://api.deepseek.com",name:"deepseek-flash",worker:"",effort:"high",protocol:"chat"},
  OpenAI:{base:"https://api.openai.com/v1",name:"gpt-6.2-sol",worker:"",effort:"high",protocol:"responses"},
  custom:{base:"",name:"",worker:"",effort:"high",protocol:"chat"},
}
export const providerSection=`<section data-section="provider" hidden>
  <b>模型与 API</b>
  <small id="modelSource">正在读取本机配置…</small>
  <form id="providerForm" autocomplete="off">
    <fieldset disabled>
    <label class="wide">模型服务<select name="provider"><option>DeepSeek</option><option>OpenAI</option><option value="custom">自定义兼容服务</option></select></label>
    <small class="wide" id="providerTarget"></small>
    <label class="wide"><span>API 密钥<span id="providerKeyState" hidden> · 已配置</span></span><input name="key" type="password" spellcheck="false" autocomplete="new-password" placeholder="粘贴服务商提供的密钥"></label>
    <label class="wide remember" hidden><input type="checkbox" name="save">使用 Windows 当前账户加密保存</label>
    <details class="wide">
    <summary>模型与高级设置</summary>
    <div class="profileOptions">
    <label>接口类型<select name="protocol"><option value="chat">Chat Completions</option><option value="responses">Responses</option></select></label>
    <label class="wide">API 根地址<input type="url" name="base" required spellcheck="false" placeholder="https://example.com/v1"></label>
    <label>模型名称<input name="name" required spellcheck="false" placeholder="填写服务商的模型 ID"></label>
    <label>思考强度<select name="effort"><option value="low">低</option><option value="high">高</option><option value="max">最高</option></select></label>
    <label class="wide">后台任务模型（可选）<input name="worker" spellcheck="false" placeholder="默认使用相同模型"></label>
    </div></details>
    <small class="wide">密钥只发往所选服务，不随设备同步。检查连接只读取模型目录。</small>
    <div class="wide buttons"><button class="primary" type="submit">应用配置</button><button type="button" data-model="check">检查连接</button><button type="button" data-model="clear">清除配置</button></div>
    </fieldset>
    <small id="modelFeedback" role="status" aria-live="polite"></small>
  </form>
</section>`
function message(e:unknown){
  if(e instanceof TypeError || e instanceof DOMException)return "暂时无法确认本机模型状态，请稍后重试。"
  return e instanceof Error?e.message:"暂时无法读取模型设置"
}
async function request(data:object):Promise<Status>{
  const r=await fetch("/api/local-model",{signal:AbortSignal.timeout(20000),method:"POST",headers:{"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},body:JSON.stringify(data)})
  if(!r.ok)throw Error(r.status===404?"此实例未启用本机模型设置，请检查客户端版本或网关模式。":(await r.text()).trim())
  return r.json()
}
export async function mountProvider(panel:HTMLElement,confirm:(prompt:string)=>Promise<boolean>){
  const form=panel.querySelector<HTMLFormElement>("#providerForm")!
  if(!form || form.dataset.ready)return
  form.dataset.ready="1"
  const group=form.querySelector("fieldset")!,feedback=form.querySelector<HTMLElement>("#modelFeedback")!
  const field=(key:string)=>form.elements.namedItem(key) as HTMLInputElement
  const more=form.querySelector("details")!
  const target=form.querySelector("#providerTarget")!
  const key=field("key"),keyState=form.querySelector<HTMLElement>("#providerKeyState")!
  let active:Status,activeService:string
  function reusableKey(){
    const base=field("base").value.trim().replace(/\/+$/, "")
    return !key.value.trim() && activeService===field("provider").value && active.config.base===base ? active.keyRef : ""
  }
  function describe(){
    // The mask is a placeholder. Never store or submit a dummy password.
    keyState.hidden=!reusableKey()
    key.placeholder=!keyState.hidden?"••••••••　输入新密钥可更换":field("provider").value==="custom"?"本机服务可留空":"粘贴服务商提供的密钥"
    const base=field("base").value
    let host=""
    try {host=new URL(base).host} catch {}
    target.textContent=host ? [host,field("name").value.trim(),({low:"思考强度低",high:"思考强度高",max:"最高思考强度"} as Record<string,string>)[field("effort").value]].filter(Boolean).join(" · ") : "请在下方填写兼容服务的地址和模型名称"
  }
  const report=(s:Status)=>{
    active=s
    activeService=field("provider").value
    form.querySelector<HTMLButtonElement>('[data-model="clear"]')!.hidden=!s.config.name && !s.saved
    panel.querySelector("#modelSource")!.textContent=[s.source,s.config.name,s.webStatus].filter(Boolean).join(" · ")
    field("save").checked=s.saved
    field("save").parentElement!.hidden=!s.canSave
    feedback.textContent=s.message
  }
  function fill(config:Profile){
    for(const [k,v] of Object.entries(config))if(k!=="key"&&field(k))field(k).value=v||(k==="effort"?"high":"")
    key.value=""
    const custom=field("provider").value==="custom"
    field("base").readOnly=!custom
    more.open=custom
    describe()
  }
  try{
    const s=await request({action:"status"})
    if(!form.isConnected)return
    const id=s.config.base?Object.keys(presets).find(k=>presets[k].base===s.config.base)||"custom":"DeepSeek"
    field("provider").value=id
    report(s)
    fill(s.config.name?s.config:presets[id])
    group.disabled=false
  }catch(e){
    panel.querySelector("#modelSource")!.textContent=message(e)
    const retry=document.createElement("button")
    retry.type="button"
    retry.textContent="重新读取"
    retry.onclick=()=>{retry.remove();delete form.dataset.ready;void mountProvider(panel,confirm)}
    feedback.replaceChildren(retry)
    return
  }
  form.addEventListener("invalid",e=>{if(more.contains(e.target as Node))more.open=true},true)
  form.addEventListener("input",()=>{feedback.textContent="";describe()})
  field("provider").onchange=()=>{
    const service=field("provider").value
    fill(service===activeService && active.config.name ? active.config : presets[service])
    feedback.textContent=""
  }
  field("base").oninput=()=>{key.value=""}
  async function act(action:string){
    if(group.disabled || action!=="clear"&&!form.reportValidity())return
    const save=field("save").checked
    if(action==="clear"&&!await confirm("清除设置中保存的模型和密钥，并暂停本机推理？不会断开设备连接。"))return
    if(action==="apply"&&active.saved&&!save&&!await confirm("改为仅本次使用，并删除本机保存的加密配置？"))return
    const data:Record<string,string>={}
    if(action!=="clear"){
      for(const k of ["base","protocol","name","effort","worker"])data[k]=field(k).value
      const ref=reusableKey()
      if(ref)data.keyRef=ref
      else data.key=key.value
    }
    group.disabled=true
    feedback.textContent=action==="check"?"正在检查服务…":"正在更新本机配置…"
    try {
      const s=await request({action,...data,save})
      if(!form.isConnected)return
      if(action==="check")feedback.textContent=s.message
      else{
        report(s)
        key.value=""
        if(action==="clear"){field("provider").value="DeepSeek";fill(presets.DeepSeek)}
        else {
          more.open=false
          describe()
        }
      }
    }catch(e){feedback.textContent=message(e)}finally{group.disabled=false}
  }
  form.onsubmit=e=>{e.preventDefault();e.stopPropagation();void act("apply")}
  form.querySelectorAll<HTMLButtonElement>("[data-model]").forEach(b=>b.onclick=()=>void act(b.dataset.model!))
}
