const el = id => document.getElementById(id)
const enter = () => location.replace("/?setup=complete#my-device")
async function enroll(mode) {
  el("create").disabled = el("join").disabled = true
  try {
    let invitation
    if (mode === "join") {
      try { invitation = JSON.parse(el("invitation").value) }
      catch { throw Error("请粘贴完整邀请。") }
      const owner = invitation?.inviter?.subject
      if (!owner || invitation.joinerAudience !== "own-device") throw Error("请使用「添加我的设备」专用邀请。")
      if (!confirm("请在自己的邀请设备核对用户 ID 和设备 ID。\n" + owner + "\n" + invitation.inviter.node + "\n确认这两台设备都属于你？")) return
    }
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
    el("receipt").select()
    el("status").textContent = "本机设备 ID · " + result.node
  } catch(e) {
    el("status").textContent = e.message
  } finally {
    el("create").disabled = el("join").disabled = false
  }
}
el("create").onclick = () => enroll("create")
el("join").onclick = () => enroll("join")
el("copy").onclick = async () => {
  el("receipt").select()
  try {
    await navigator.clipboard.writeText(el("receipt").value)
    el("status").textContent = "回执已复制"
  } catch { el("status").textContent = "请手动复制选中的回执" }
}
el("enter").onclick = enter
