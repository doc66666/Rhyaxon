import { pairing } from "./src/pairing"
import { identity } from "./src/presentation"
import { mountBrand } from "./src/brand"

mountBrand(document.querySelector(".enrollment header"))

const el = id => document.getElementById(id)
if(window.chrome?.webview){
 const network=document.createElement("button")
 network.id="networkEntry"
 network.textContent="网络入口"
 network.onclick=()=>window.chrome.webview.postMessage("network")
 el("choices").append(network)
}
const actions = el("enrollActions")
const field = el("invitation")
const receiptReady = pairing("receipt",true)
const enter = () => location.replace("/")
let invitation, expiryTimer, retryTimer
function preview(data, reading) {
  clearTimeout(expiryTimer)
  invitation = undefined
  let message = ""
  if (field.value) {
    if (data?.accepter) message = "这是配对回执。请在原设备点「添加我的设备」，发送邀请文件。"
    else if (!data?.inviter?.subject || typeof data.inviter.node !== "string" || !data.signature || !Number.isFinite(Date.parse(data.expiresAt)))
      message = "邀请不完整，请导入原设备保存的邀请文件。"
    else if (data.joinerAudience !== "own-device")
      message = "这是协作邀请。要加入自己的子网，请在原设备点「添加我的设备」。"
    else if (Date.parse(data.expiresAt) <= Date.now()) message = "邀请已过期，请在原设备重新添加。"
    else {
      invitation = data
      el("sender").textContent = identity(data.inviter.node)
      el("expiry").textContent = "有效至 " + new Date(data.expiresAt).toLocaleString("zh-CN",{month:"long",day:"numeric",hour:"2-digit",minute:"2-digit"})
      expiryTimer = setTimeout(()=>preview(data,false), Math.min(86400000,Date.parse(data.expiresAt)-Date.now()+1))
    }
  }
  el("status").textContent = message
  el("preview").hidden = el("join").hidden = !invitation
  el("resetInvite").hidden = !field.value
  field.hidden = !!field.value
  el("create").disabled = reading || !!field.value
}
pairing("invitation",false,{inputOnly:true,dropZone:el("choices"),change:preview})
el("resetInvite").onclick=()=>{
  field.value=""
  field.dispatchEvent(new Event("input"))
  field.focus()
}
function showReceipt(acceptance) {
  clearTimeout(expiryTimer)
  el("choices").hidden = true
  el("reply").hidden = false
  el("receipt").value = JSON.stringify(acceptance)
  receiptReady()
  el("status").textContent = ""
  retryTimer = setTimeout(retry,4000)
}
async function retry() {
  clearTimeout(retryTimer)
  el("retryReceipt").disabled = true
  el("status").textContent = "正在连接原设备…"
  try {
    const res = await post("/api/station",{op:"enroll.receipt"})
    if (res.ok && await res.json() === null) return enter()
  } catch {}
  el("retryReceipt").disabled = false
  el("status").textContent = "暂未确认连接。请检查两台设备的网络，或将保存的回执发到原设备。"
}
const post = (url,data) => fetch(url,{
  method:"POST",headers:{"Content-Type":"application/json"},
  body:JSON.stringify(data),signal:AbortSignal.timeout(25000)
})
async function enroll(mode) {
  if (actions.disabled || (mode==="join" && !invitation)) return
  if (invitation && Date.parse(invitation.expiresAt)<=Date.now()) return preview(invitation,false)
  actions.disabled = true
  clearTimeout(expiryTimer)
  el("status").textContent = invitation ? "正在连接原设备…" : "正在识别本机资源…"
  try {
    const res = await post("/api/enroll",{mode,invitation})
    if (res.status===400) {
      const detail=(await res.text()).trim()
      el("status").textContent = invitation && /范围不匹配|参数或摘要无效|回执已变化/.test(detail)
        ? "请检查两台设备的时间，并从原设备重新导入完整邀请。"
        : detail || "暂时无法连接，请稍后重试。"
      return
    }
    if (!res.ok) throw Error()
    const result = await res.json()
    if (result.acceptance) return showReceipt(result.acceptance)
    return enter()
  } catch {
    // A lost HTTP reply is not a reason to create a second identity.
    try {
      const res=await fetch("/api/flows",{signal:AbortSignal.timeout(5000)})
      if (res.ok && (await res.json()).node) return enter()
    } catch {}
    el("status").textContent = "未收到本机回复，请稍后重试。"
  } finally {
    actions.disabled = false
  }
}
el("create").onclick = () => enroll("create")
el("join").onclick = () => enroll("join")
el("retryReceipt").onclick = retry
el("enter").onclick = enter
