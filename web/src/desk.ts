import { summary,taskTitle } from "./presentation"
import { md } from "./markup"
import { icon } from "./art"
import { call, esc, refreshStation, showStation, stagePlan, stationView } from "./station"
import type { DeskNotice, Profile } from "./station"
import { avatar, baseName, button as btn, el, patch, when } from "./ui"

type Message = {
  id: string
  role: string
  text: string
  at: number
  runId?: string
  card?: { kind: string }
}
type FileRef = { id: string; path: string }
type Snapshot = {
  workspace: string
  messages: Message[] | null
  tasks: { Request: string; Goal: string; Status: string }[] | null
  timers: { ID: string; Goal: string; When: string; Next: number }[] | null
  deliveries: FileRef[] | null
  preferences: Record<string, string[]> | null
}
type Result = DeskNotice & { body: string; files?: FileRef[] }
type Draft = { text: string; run?: DeskNotice; steer?: string; key?: string; mode: string }
const select = (id: string) => el(id) as HTMLSelectElement
const files = (peer: string, list?: FileRef[] | null) =>
  (list ?? [])
    .map((f) =>
      btn(
        "deskFile",
        JSON.stringify([peer, f.id, baseName(f.path)]),
        icon("folder") + esc(baseName(f.path)),
        "",
        f.path,
      ),
    )
    .join("")

export function createDesk(
  label: (peer: string) => string,
  enter: (peer: string) => void,
  update: () => void,
  notify: (err: unknown) => void,
) {
  const input = el("deskText") as HTMLTextAreaElement
  const dialog = el("runResult") as HTMLDialogElement
  const status = el("deskStatus")
  const drafts = new Map<string, Draft>()
  const index = () => stationView().device?.desk
  const self = () => index()?.node || "local"
  let current = "",
    token = "",
    busy = false,
    next = 0,
    loading = "",
    view: Snapshot | undefined,
    resources: Profile | undefined
  let generation = 0
  const draft = (id: string) => {
    if (!drafts.has(id)) drafts.set(id, { text: "", mode: "device" })
    return drafts.get(id)!
  }
  const canUse = (n: string) => n === self() || !!index()?.peers?.some((p) => p.node === n && p.allowed)
  const quote = (n: string) => {
    if (!n) return
    const d = draft(n)
    const key = n === self() ? "localQuote" : "deskQuote"
    const title = d.run ? when(d.run.at) + " · " + d.run.title : d.steer ? "补充正在处理的工作" : ""
    el(key).hidden = !title
    patch(
      key,
      title
        ? `<span>${icon("clock")} ${esc(title)}</span>${btn("unquote", n, icon("close"), "", "取消引用")}`
        : "",
    )
    const mode = select(n === self() ? "execScope" : "deskMode")
    if (title) mode.value = "device"
    mode.disabled = !!title
  }
  function navigate(n: string, run?: DeskNotice) {
    if (!canUse(n)) throw Error("请先在两台设备上开启工作台")
    if (run) {
      Object.assign(draft(n), { run, steer: undefined, key: undefined, mode: "device" })
    }
    enter(n === self() ? "" : n)
    quote(n)
    if (n === self()) el("input").focus()
    else input.focus()
  }
  function messages(n: string) {
    const html = (view?.messages ?? [])
      .map((m) => {
        const user = m.role === "user"
        const controls =
          m.card?.kind === "timer"
            ? btn("deskConfirm", m.id, "确认创建") + btn("deskDecline", m.id, "取消")
            : m.runId && !user
              ? btn("deskResult", JSON.stringify([n, m.runId]), "查看结果")
              : ""
        return `<article class="deskMessage ${user ? "fromMe" : ""}"><small>${esc(user ? "你" : label(n))}　${when(m.at)}</small>${user ? `<p>${esc(m.text)}</p>` : `<div class="md">${md.render(summary(m.text))}</div>`}${controls}</article>`
      })
      .join("")
    const thread = el("deskThread")
    const bottom = thread.scrollHeight - thread.scrollTop - thread.clientHeight < 72
    if (patch("deskThread", html || '<p class="subtle">可以在这台设备上开始工作。</p>') && bottom)
      thread.scrollTop = thread.scrollHeight
    patch(
      "deskJobs",
      (view?.tasks ?? [])
        .map((t) => btn("deskSteer", t.Request, icon("steer") + esc(t.Goal.slice(0, 45)) + " · 补充"))
        .join(""),
    )
  }
  async function read(n: string) {
    const stamp = String(++generation)
    loading = stamp
    try {
      const data = await call<{ view?: Snapshot; token: string; resources: Profile }>("desk.view", {
        peer: n,
        id: token,
      })
      if (loading !== stamp || current !== n || !canUse(n)) return
      resources = data.resources
      if (data.view) {
        view = data.view
        token = data.token
        messages(n)
      }
      status.textContent = "仅在 " + label(n) + " 执行"
      next = Date.now() + 3000
      update()
    } catch {
      if (loading !== stamp) return
      view = resources = undefined
      token = ""
      patch("deskThread", '<p class="subtle">暂时无法连接，请核对双方工作台授权和网络。草稿已保留。</p>')
      patch("deskJobs", "")
      status.textContent = "未连接"
      next = Date.now() + 8000
      update()
    } finally {
      if (loading === stamp) loading = ""
    }
  }
  function show(n: string) {
    el("deskRoom").hidden = !n
    if (current !== n) {
      current = n
      next = 0
      token = loading = ""
      view = resources = undefined
      input.value = n ? draft(n).text : ""
      select("deskMode").value = n ? draft(n).mode : "device"
      status.textContent = ""
      patch("deskThread", '<p class="subtle">正在连接设备…</p>')
      patch("deskJobs", "")
    }
    if (!n) return
    quote(n)
    if (!loading && canUse(n) && Date.now() >= next && !document.hidden) void read(n)
  }
  function sidebar() {
    if (!current || !view || !resources) return '<p class="subtle">等待设备同步</p>'
    const r = resources
    const prefs = Object.values(view.preferences ?? {})
      .flat()
      .filter(Boolean)
    return (
      `<div class="railLabel">${icon("clock")}定时任务</div>` +
      ((view.timers ?? [])
        .map((t) => `<p>${esc(taskTitle(t.Goal))}<br><small>${when(t.Next)} · ${esc(t.When)}</small></p>`)
        .join("") || '<p class="subtle">暂无定时任务</p>') +
      `<div class="railLabel">${icon("pc")}设备资源</div><p>${esc(r.displayName || label(current))} · ${esc(r.os)} / ${esc(r.arch)}<br>${r.cpu} 核 · 空闲 ${r.slots}<br>${esc((r.tags ?? []).join(" · "))}</p>
      <details><summary>工作区和偏好</summary><p>${esc(view.workspace || "未指定工作目录")}</p><p>${esc(prefs.join(" · ") || "暂无偏好")}</p><p>${esc((r.tools ?? []).join(" · "))}</p></details>
      <div class="railLabel">${icon("folder")}最近交付</div>${files(current, view.deliveries) || '<p class="subtle">暂无文件</p>'}`
    )
  }
  function notices(unread: boolean) {
    return (index()?.notices ?? [])
      .filter((r) => !unread || !r.read)
      .map((r) =>
        btn(
          "deskResult",
          JSON.stringify([r.source, r.id]),
          icon("clock") +
            `<span class="caption"><b>${esc(r.title)}</b><small>${esc(label(r.source))} · ${when(r.at)} · ${r.failed ? "未完成" : "已完成"}${r.read ? "" : " · 未读"}</small></span>` +
            icon("right"),
          "deskNotice",
          "查看结果 · " + r.title,
        ),
      )
      .join("")
  }
  async function act(op: string, id: string) {
    switch (op) {
      case "desk":
        navigate(id)
        break
      case "deskManage":
        showStation("devices")
        ;(el("deskSettings") as HTMLDetailsElement).open = true
        el("deskSettings").scrollIntoView({ block: "center" })
        break
      case "deskResult": {
        const [peer, run] = JSON.parse(id)
        const result = await call<Result>("desk.result", { peer, id: run })
        el("runBody").innerHTML =
          `<div class="row"><small>${esc(label(peer))} · ${when(result.at)} · ${result.failed ? "未完成" : "已完成"}</small><span class="spacer"></span>${btn("deskClose", "", icon("close"), "", "关闭")}</div>
        <h3>${esc(result.title)}</h3><div class="md">${md.render(summary(result.body))}</div>${files(peer, result.files)}
        <div class="row">${btn("deskEnter", peer, "进入设备")}${btn("deskQuote", id, "引用并继续")}</div>`
        if (!dialog.open) dialog.showModal()
        refreshStation()
        break
      }
      case "deskClose":
        dialog.close()
        break
      case "deskEnter":
        dialog.close()
        navigate(id)
        break
      case "deskQuote": {
        const [peer, run] = JSON.parse(id)
        const r = index()?.notices?.find((v) => v.source === peer && v.id === run)
        if (!r) throw Error("结果已不可用，请刷新通知")
        dialog.close()
        navigate(peer, r)
        break
      }
      case "unquote":
      case "deskSteer": {
        const n = op === "unquote" ? id : current
        Object.assign(draft(n), {
          run: undefined,
          steer: op === "deskSteer" ? id : undefined,
          key: undefined,
          mode: "device",
        })
        quote(n)
        if (current === n) input.focus()
        break
      }
      case "deskConfirm":
      case "deskDecline": {
        const n = current
        if (!n) return
        await call("desk.send", {
          peer: n,
          payload: {
            key: crypto.randomUUID(),
            timerCard: id,
            text: op === "deskConfirm" ? "可以" : "取消",
          },
        })
        if (current === n) void read(n)
        break
      }
      case "deskFile": {
        const [peer, key, name] = JSON.parse(id)
        const raw = await call<string>("desk.file", { peer, id: key })
        const a = document.createElement("a")
        a.href = URL.createObjectURL(new Blob([Uint8Array.from(atob(raw), (c) => c.charCodeAt(0))]))
        a.download = name
        a.click()
        setTimeout(() => URL.revokeObjectURL(a.href), 30000)
        break
      }
    }
  }
  input.oninput = () => {
    if (current) {
      draft(current).text = input.value
      draft(current).key = undefined
    }
  }
  select("deskMode").onchange = () => {
    if (current) draft(current).mode = select("deskMode").value
  }
  input.onkeydown = (e) => {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
      e.preventDefault()
      ;(el("deskCompose") as HTMLFormElement).requestSubmit()
    }
  }
  el("deskCompose").onsubmit = async (e) => {
    e.preventDefault()
    const n = current,
      text = input.value.trim()
    if (!text || !n || busy) return
    const d = draft(n)
    if (d.mode !== "device") {
      await stagePlan(text, d.mode)
      return
    }
    if (!view) {
      notify("设备未连接，消息尚未发送")
      return
    }
    busy = true
    const key = (d.key ??= crypto.randomUUID())
    try {
      await call("desk.send", { peer: n, payload: { key, text, run: d.run?.id, steer: d.steer } })
      if (d.key === key) {
        drafts.delete(n)
        if (current === n) {
          input.value = ""
          quote(n)
        }
      }
      if (current === n) void read(n)
    } catch (e) {
      notify(e)
    } finally {
      busy = false
    }
  }
  async function special(text: string, plain: boolean) {
    const n = self(),
      d = draft(n),
      mode = select("execScope")
    if (!d.run && mode.value === "device") return false
    if (!plain || !text.trim()) throw Error("引用或协作计划请单独发送文字需求")
    if (d.run) {
      if (d.text !== text) {
        d.text = text
        d.key = undefined
      }
      await call("desk.send", { payload: { key: (d.key ??= crypto.randomUUID()), run: d.run.id, text } })
      drafts.delete(n)
      quote(n)
    } else {
      if (!await stagePlan(text, mode.value)) throw Error("计划草稿已保留")
      mode.value = "device"
    }
    return true
  }
  return {
    show,
    sidebar,
    act,
    special,
    canUse,
    notices,
    channels: (active: string) => {
      const d = index()
      if (!d || !stationView().device?.managed) return ""
      return (
        (d.peers ?? [])
          .filter((p) => p.allowed)
          .map((p) =>
            btn(
              "desk",
              p.node,
              avatar(p.node, p.online) +
                `<span class="caption"><b>${esc(label(p.node))}</b><small>${p.online ? "在线" : "未确认在线"} · ${p.node === d.choice.node ? "司南" : "设备工作台"}</small></span>`,
              "channel" + (active === p.node ? " current" : ""),
            ),
          )
          .join("") + btn("deskManage", "", icon("settings") + "设备与司南", "connect")
      )
    },
  }
}
