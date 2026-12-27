import { pairing } from "./src/pairing"
import { identity } from "./src/presentation"
import { ask } from "./src/confirm"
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
pairing("invitation")
const receiptReady=pairing("receipt",true)
const enter = () => location.replace("/?setup=complete#my-device")
async function enroll(mode) {
  el("create").disabled = el("join").disabled = true
  try {
    let invitation
    if (mode === "join") {
      try { invitation = JSON.parse(el("invitation").value) }
      catch { throw Error("请导入邀请文件、二维码图片，或粘贴完整邀请。") }
      const owner = invitation?.inviter?.subject
      if (!owner || invitation.joinerAudience !== "own-device") throw Error("请使用「添加我的设备」专用邀请。")
      el("status").textContent = ""
      if (!await ask("请在自己的邀请设备核对用户与设备。\n" + identity(invitation.inviter.node) + "\n确认这两台设备都属于你？")) return
    }
    if (invitation) el("status").textContent = "正在连接原设备并送回回执…"
    const res = await fetch("/api/enroll", {
      method: "POST", headers: {"Content-Type":"application/json"},
      body: JSON.stringify({mode,invitation})
    })
    if (!res.ok) throw Error(await res.text())
    const result = await res.json()
    if (!result.acceptance) return enter()
    el("choices").hidden = true
    el("reply").hidden = false
    el("receipt").value = JSON.stringify(result.acceptance)
    receiptReady()
    el("status").textContent = "请在邀请设备完成配对"
  } catch(e) {
    el("status").textContent = e.message
  } finally {
    el("create").disabled = el("join").disabled = false
  }
}
el("create").onclick = () => enroll("create")
el("join").onclick = () => enroll("join")
el("enter").onclick = enter
