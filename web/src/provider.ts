type Profile = {base:string;name:string;worker:string;effort:string;protocol:string}
type Status = {config:Profile;source:string;saved:boolean;canSave:boolean;message:string}
const presets:Record<string,Profile>={
  DeepSeek:{base:"https://api.deepseek.com",name:"deepseek-flash",worker:"",effort:"high",protocol:"chat"},
  OpenAI:{base:"https://api.openai.com/v1",name:"gpt-6.2-sol",worker:"",effort:"high",protocol:"responses"},
  custom:{base:"",name:"",worker:"",effort:"high",protocol:"chat"},
}
export const providerSection=`<section data-section="provider" hidden>
  <b>模型与 API</b>
  <small id="modelSource">正在读取本机配置…</small>
  <form id="providerForm" autocomplete="off">
    <fieldset disabled>
    <label>模型服务<select name="provider"><option>DeepSeek</option><option>OpenAI</option><option value="custom">自定义兼容服务</option></select></label>
    <label>接口类型<select name="protocol"><option value="chat">Chat Completions</option><option value="responses">Responses</option></select></label>
    <label class="wide">API 根地址<input type="url" name="base" required spellcheck="false" placeholder="https://example.com/v1"></label>
    <label>模型名称<input name="name" required spellcheck="false" placeholder="填写服务商的模型 ID"></label>
    <label>思考强度<select name="effort"><option value="low">低</option><option value="high">高</option><option value="max">最高</option></select></label>
    <label class="wide">API 密钥<input name="key" type="password" spellcheck="false" autocomplete="new-password" placeholder="请重新输入密钥，本机服务可留空"></label>
    <label class="wide">后台任务模型（可选）<input name="worker" spellcheck="false" placeholder="默认使用相同模型"></label>
    <label class="wide remember" hidden><input type="checkbox" name="save">使用 Windows 当前账户加密保存</label>
    <small class="wide">密钥只发送至上面指定的服务，不随子网同步。连接检查只读取模型目录。思考强度仅在模型支持时生效。</small>
    <div class="wide buttons"><button class="primary" type="submit">应用配置</button><button type="button" data-model="check">检查连接</button><button type="button" data-model="clear">清除配置</button></div>
    </fieldset>
    <small id="modelFeedback" role="status" aria-live="polite"></small>
  </form>
</section>`
async function request(data:object):Promise<Status>{
  const r=await fetch("/api/local-model",{method:"POST",headers:{"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},body:JSON.stringify(data)})
  if(!r.ok)throw Error(r.status===404?"此实例未启用本机模型设置，请检查客户端版本或网关模式。":(await r.text()).trim())
  return r.json()
}
export async function mountProvider(panel:HTMLElement,confirm:(prompt:string)=>Promise<boolean>){
  const form=panel.querySelector<HTMLFormElement>("#providerForm")!
  if(!form || form.dataset.ready)return
  form.dataset.ready="1"
  const group=form.querySelector("fieldset")!,feedback=form.querySelector<HTMLElement>("#modelFeedback")!
  const field=(key:string)=>form.elements.namedItem(key) as HTMLInputElement
  let saved=false
  const report=(s:Status)=>{
    saved=s.saved
    panel.querySelector("#modelSource")!.textContent=s.source+(s.config.name?" · "+s.config.name:"")
    field("save").checked=s.saved
    field("save").parentElement!.hidden=!s.canSave
    feedback.textContent=s.message
  }
  function fill(config:Profile){
    for(const [k,v] of Object.entries(config))if(k!=="key"&&field(k))field(k).value=v||(k==="effort"?"high":"")
    field("key").value=""
    field("base").readOnly=field("provider").value!=="custom"
  }
  try{
    const s=await request({action:"status"})
    if(!form.isConnected)return
    report(s)
    const id=s.config.base?Object.keys(presets).find(k=>presets[k].base===s.config.base)||"custom":"DeepSeek"
    field("provider").value=id
    fill(s.config.name?s.config:presets[id])
    group.disabled=false
  }catch(e){panel.querySelector("#modelSource")!.textContent=String(e);delete form.dataset.ready;return}
  field("provider").onchange=()=>{fill(presets[field("provider").value]);feedback.textContent=""}
  field("base").oninput=()=>{field("key").value="";feedback.textContent=""}
  async function act(action:string){
    if(group.disabled || action!=="clear"&&!form.reportValidity())return
    const save=field("save").checked
    if(action==="clear"&&!await confirm("清除设置中保存的模型和密钥，并暂停本机推理？不会断开设备连接。"))return
    if(action==="apply"&&saved&&!save&&!await confirm("改为仅本次使用，并删除本机保存的加密配置？"))return
    const data:Record<string,string>={}
    if(action!=="clear")for(const k of ["base","protocol","name","effort","worker","key"])data[k]=field(k).value
    group.disabled=true
    feedback.textContent=action==="check"?"正在检查服务…":"正在更新本机配置…"
    try {
      const s=await request({action,...data,save})
      if(!form.isConnected)return
      if(action==="check")feedback.textContent=s.message
      else{
        report(s)
        field("key").value=""
        if(action==="clear"){field("provider").value="DeepSeek";fill(presets.DeepSeek)}
      }
    }catch(e){feedback.textContent=String(e)}finally{group.disabled=false}
  }
  form.onsubmit=e=>{e.preventDefault();e.stopPropagation();void act("apply")}
  form.querySelectorAll<HTMLButtonElement>("[data-model]").forEach(b=>b.onclick=()=>void act(b.dataset.model!))
}
