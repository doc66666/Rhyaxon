import { beacons, icon } from "./art"
import { threads } from "./threads"
import MarkdownIt from "markdown-it"
type Card = {
  targets?: string[]
  kind: string
  scope?: string
  suggestion?: string
  choices?: { label: string; bytes: number }[]
}
type Timer = { id: string; goal: string; when: string; next: number }
type Msg = {
  updateFor?: string
  at: number
  card?: Card
  id: string
  role: string
  text: string
  pending?: boolean
  archived?: boolean
  images?: string[]
  revision?: string
  local?: boolean
  replyTo?: string
}
type Actor = {
  request: string
  inbox?: string[]
  applied?: number
  local?: boolean
  id: string
  status: string
  goal: string
  revision?: string
  approval?: { id: string; tool: string; reason: string; preview: string }
}
type State = {
  version: number
  provider: string
  model: string
  workspace: string
  day: string
  days: string[] | null
  timers: Timer[] | null
  preferences: Record<string, string[]>
  used: number
  limit: number
  messages: Msg[] | null
  axons: Actor[] | null
  usage: { calls: number; tokens: number }
}
type Draft = { text: string; images: string[] }
const md = new MarkdownIt({ html: false, breaks: true }).disable("image")
md.renderer.rules.link_open = (tokens, i, options, _env, renderer) => {
  tokens[i].attrSet("rel", "noreferrer noopener")
  tokens[i].attrSet("target", "_blank")
  return renderer.renderToken(tokens, i, options)
}
const $ = (id: string) => document.getElementById(id)!
const input = $("input") as HTMLTextAreaElement,
  picker = $("picker") as HTMLInputElement,
  send = $("send") as HTMLButtonElement,
  panel = $("panel") as HTMLDialogElement
const esc = (v: string) => md.utils.escapeHtml(v)
document.querySelectorAll("[data-mark]").forEach((el) => (el.innerHTML = beacons))
const signal = threads($("loom") as HTMLCanvasElement, $("motion"))
const button = (op: string, label: string, id = "", cls = "") =>
  `<button type="button" class="${cls}" data-act="${op}" data-id="${esc(id)}">${label}</button>`
document
  .querySelectorAll<HTMLElement>("[data-icon]")
  .forEach((el) => (el.innerHTML = icon(el.dataset.icon!)))
const active = (a: Actor) => !["completed", "failed", "cancelled"].includes(a.status)
const composing: Draft = { text: "", images: [] }
let state: State,
  online = false,
  busy = false,
  uploading = false,
  first = true,
  timer = 0
let view = "",
  ticket: { task: string; id: string } | undefined
let preview = { text: "", id: "", session: "" }
function draft() {
  return composing
}
function notify(e: unknown) {
  $("notice").textContent = e instanceof Error ? e.message : String(e)
  $("notice").hidden = false
  clearTimeout(timer)
  timer = window.setTimeout(() => ($("notice").hidden = true), 4200)
}
function controls() {
  send.disabled =
    !state ||
    busy ||
    uploading ||
    !online ||
    (!!target && !currentTask()) ||
    (!input.value.trim() && !draft().images.length)
  if (!state) return
  const x = state,
    n = x.axons?.filter(active).length ?? 0
  const waiting = x.messages?.some((m) => m.pending)
  const approvals = x.axons?.filter((a) => a.approval).length ?? 0
  $("connection").textContent = !online
    ? "重连中"
    : approvals
      ? `${approvals} 项待确认`
      : n
        ? `${n} 项工作中`
        : "本机在线"
  $("dot").classList.toggle("live", online)
  $("pending").textContent = uploading
    ? "正在处理图片…"
    : waiting && !preview.text
      ? "正在回复…"
      : ""
}
function thumbnails() {
  const images = draft().images
  $("images").hidden = !images.length
  $("images").innerHTML = images
    .map(
      (url, i) =>
        `<div class="thumbnail"><img alt="待发送图片" src="${url}"><button type="button" data-act="remove" data-id="${i}" aria-label="移除图片">${icon("close")}</button></div>`,
    )
    .join("")
  controls()
}
function follow() {
  const t = $("thread")
  return t.scrollHeight - t.clientHeight - t.scrollTop < 80
}
function scroll() {
  const t = $("thread")
  t.scrollTop = t.scrollHeight
}
function partial() {
  if (!state) return
  const bottom = follow()
  const show = preview.text && state.messages?.some((m) => m.id === preview.id && m.pending)
  $("partial").hidden = !show
  $("partial").textContent = show ? preview.text : ""
  if (bottom) scroll()
  controls()
}

const statuses: Record<string, string> = {
  paused: "已暂停",
  queued: "排队中",
  approval: "待确认",
  accepted: "等待恢复",
  running: "执行中",
}
let target = ""
let showHome = false
let transition: Animation | undefined
function layout() {
  const hasMessages = timeline.size > 0
  const start = !hasMessages || showHome
  const compose = $("compose")
  const animate =
    !first &&
    start === document.body.classList.contains("reading") &&
    !document.body.classList.contains("still") &&
    !matchMedia("(prefers-reduced-motion: reduce)").matches
  const before = animate ? compose.getBoundingClientRect() : null
  const position = animate ? $("loom").getBoundingClientRect() : null
  const brand = document.querySelector<HTMLButtonElement>(".brand")!
  brand.title = brand.ariaLabel = hasMessages ? (start ? "回到对话" : "回到起始页") : "潮生"
  $("back").hidden = !hasMessages || !start
  $("thread").hidden = start
  $("welcome").hidden = !start
  document.body.classList.toggle("reading", !start)
  const slot = start ? $("welcome") : $("mast")
  if ($("loom").parentElement !== slot) slot.prepend($("loom"))
  signal.dock(position, !start)
  placeholder()
  if (before) {
    transition?.cancel()
    const after = compose.getBoundingClientRect()
    const dy = before.top + before.height / 2 - after.top - after.height / 2
    transition = compose.animate(
      [
        { transform: `translateY(${dy}px) scaleX(${before.width / after.width})` },
        { transform: "none" },
      ],
      { duration: 390, easing: "cubic-bezier(.19,.85,.29,1)" },
    )
  }
}
function placeholder() {
  if (target) input.placeholder = "补充要求，或粘贴参考图片…"
  else if ($("welcome").hidden) input.placeholder = "给 Rhyax 发消息，或粘贴图片…"
  else {
    const hour = new Date().getHours()
    const greeting =
      hour < 5
        ? "夜深了"
        : hour < 11
          ? "早上好"
          : hour < 14
            ? "中午好"
            : hour < 18
              ? "下午好"
              : "晚上好"
    input.placeholder = greeting + "，想做些什么？"
  }
}
window.setInterval(placeholder, 60000)
let lastStrip = ""
const currentTask = () => state?.axons?.find((a) => a.request === target && active(a))
const iconButton = (op: string, name: string, label: string, id: string) =>
  `<button type="button" data-act="${op}" data-id="${esc(id)}" aria-label="${label}" title="${label}">${icon(name)}</button>`
function taskRow(a: Actor) {
  const paused = a.status === "paused"
  const pending = (a.inbox?.length ?? 0) > (a.applied ?? 0)
  const status = pending
    ? paused
      ? "暂停 · 补充已排队"
      : "补充已排队"
    : (statuses[a.status] ?? "工作中")
  return `<div class="task" data-state="${esc(a.status)}">
 <span class="taskState">${icon(paused ? "pause" : a.approval ? "shield" : "pulse")}${esc(status)}</span>
 <span class="taskTitle" title="${esc(a.goal)}">${esc(a.goal)}</span>
 <div class="actions">${!a.local ? button("steer", icon("steer") + "补充", a.request, "guide") : ""}
 ${a.approval ? button("approval", "查看", a.approval.id) : iconButton(paused ? "resume" : "pause", paused ? "play" : "pause", paused ? "恢复任务" : "暂停任务", a.request)}
 ${iconButton("cancel", "stop", "停止任务", a.request)}</div></div>`
}
function tasks() {
  const workers = (state.axons ?? []).filter(active)
  const strip = $("work")
  const html = workers
    .filter((a) => a.request !== target)
    .map(taskRow)
    .join("")
  strip.hidden = !html
  if (html !== lastStrip) {
    strip.innerHTML = html
    lastStrip = html
  }
  const running = workers.filter((a) => a.status === "running").length
  const pending = !!state.messages?.some((m) => m.pending)
  document.body.classList.toggle("working", running > 0 || pending)
  signal.update(running, pending)
  const a = currentTask(),
    box = $("target")
  box.hidden = !target
  if (target)
    box.innerHTML = `${icon("steer")}<span>${a ? (a.status === "paused" ? "补充给已暂停的任务 · " : "补充给 · ") + esc(a.goal) : "任务已结束，草稿已保留。关闭标签后可独立发送。"}</span>${iconButton("untarget", "close", "取消定向补充", "")}`
  placeholder()
  $("modelName").textContent = state.model.replace(
    /^deepseek-(.+)$/i,
    (_, name: string) => "DeepSeek " + name.replace(/^[a-z]/, (ch) => ch.toUpperCase()),
  )
  send.title = send.ariaLabel = target ? "发送补充" : "发送"
  $("folderName").textContent = state.workspace?.split(/[\\/]/).filter(Boolean).pop() || "工作目录"
  $("root").title = state.workspace
}
function choose(id: string) {
  panel.close()
  target = id
  tasks()
  controls()
  input.focus()
}
function routeCard(m: Msg) {
  const items = (m.card?.targets ?? [])
    .map((id) => state.axons?.find((a) => a.request === id && active(a)))
    .filter((a): a is Actor => !!a)
  return `<div class="inlineCard routes" data-kind="route">${items.map((a) => button("route", icon("steer") + `<span>${esc(a.goal)}</span>`, m.id + "|" + a.request)).join("")}
 <div class="actions">${button("route", "作为新任务", m.id + "|new") + button("route", "取消", m.id + "|dismiss")}</div></div>`
}

// Keep older bubbles (and their image decoders, selections and inline drafts)
// mounted while task state and streamed previews change.
const timeline = new Map<string, { node: HTMLElement; key: string }>()
function renderMessages(msgs: Msg[]) {
  const host = $("messages")
  const ids = new Set(msgs.map((m) => m.id))
  for (const [id, ref] of timeline)
    if (!ids.has(id)) {
      ref.node.remove()
      timeline.delete(id)
    }
  let previous = ""
  for (const m of msgs) {
    const d = localDate(m.at)
    const day = d === previous ? "" : state.day === d ? "今天" : d
    previous = d
    const key =
      day +
      "|" +
      (m.updateFor ?? "") +
      "|" +
      (m.card?.kind === "route"
        ? state.axons
            ?.filter(active)
            .map((a) => a.request)
            .join(",")
        : "")
    let entry = timeline.get(m.id)
    if (entry?.key === key) continue
    const node = entry?.node ?? document.createElement("article")
    const divider = day ? `<div class="dateline"><span>${esc(day)}</span></div>` : ""
    const photos = m.images
      ?.map((id) =>
        button(
          "photo",
          `<img loading="lazy" src="/api/images/${encodeURIComponent(id)}" alt="消息图片">`,
          id,
        ),
      )
      .join("")
    const when = new Date(m.at).toLocaleTimeString("zh-CN", {
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    })
    if (m.role === "user") {
      node.innerHTML =
        divider +
        `<div class="message mine">${photos ? `<div class="photos">${photos}</div>` : ""}<div class="bubble" title="${when}">${m.updateFor ? `<span class="guided">${icon("steer")}补充</span>` : ""}${esc(m.text)}</div></div>`
    } else {
      const text = m.local ? `<pre>${esc(m.text)}</pre>` : md.render(m.text)
      node.innerHTML =
        divider +
        `<div class="message reply"><div class="sender">${beacons}<b>Rhyax</b><time>${when}</time>${m.text ? iconButton("copy", "copy", "复制回复", m.id) : ""}</div><div class="md">${text}</div>${inlineCard(m)}</div>`
    }
    if (!entry) host.append(node)
    timeline.set(m.id, { node, key })
  }
}
function render() {
  const msgs = (state.messages ?? []).filter((m) => !m.archived)
  const bottom = first || follow()
  if (msgs.some((m) => !timeline.has(m.id))) showHome = false
  renderMessages(msgs)
  tasks()
  const approvals = (state.axons ?? []).filter((a) => a.approval)
  $("approvals").hidden = !approvals.length
  $("approvals").innerHTML = approvals
    .map((a) =>
      button(
        "approval",
        icon("shield") + "确认操作 · " + esc(a.approval!.tool) + icon("arrow"),
        a.approval!.id,
      ),
    )
    .join("")
  if (ticket && !approvals.some((a) => a.approval!.id === ticket?.id)) panel.close()
  layout()
  first = false
  partial()
  if (bottom) scroll()
  if (panel.open && view === "activity") activity()
}

function open(title: string, body: string, mode: string) {
  view = mode
  panel.classList.toggle("photo", mode === "photo")
  $("heading").textContent = title
  $("body").innerHTML = body
  if (!panel.open) panel.showModal()
}

const roleNames: Record<string, string> = {
  front: "对话",
  timer: "定时执行",
  worker: "所有工作 Axon",
}
const mb = (n: number) => (n / 1048576).toFixed(2) + " MiB"
function inlineCard(m: Msg) {
  const c = m.card
  if (!c) return ""
  const kind = c.kind
  if (kind === "route") return routeCard(m)
  const items = (c.choices ?? [])
    .map(
      (v) =>
        `<li>${esc(v.label)} <small>${Math.max(1, Math.round(v.bytes / 1024))} KiB</small></li>`,
    )
    .join("")
  const scopes = Object.keys(roleNames).concat(
    (state.axons ?? []).map((a) => a.id).filter((id) => id !== "timer"),
  )
  const target =
    kind === "preference"
      ? `<select name="scope" aria-label="偏好适用对象">${scopes.map((id) => `<option value="${esc(id)}" ${id === c.scope ? "selected" : ""}>${esc(roleNames[id] ?? id)}</option>`).join("")}</select>`
      : ""
  const placeholders: Record<string, string> = {
    when: "例如，每天 09:00 提醒我看日报",
    timer: "输入「可以」确认创建",
    choose: "填写要清理的编号，如 1、3",
    preference: "输入希望记住的偏好",
  }
  const labels: Record<string, string> = {
    timer: "确认",
    when: "预览",
    choose: "清理所选",
    preference: "保存偏好",
  }
  const fields =
    kind === "cleanup"
      ? button("yes", "是", m.id, "primary")
      : `${target}<input name="response" required autocomplete="off" maxlength="${kind === "preference" ? 500 : 6000}" aria-label="${placeholders[kind]}" placeholder="${placeholders[kind]}" value="${esc(c.suggestion ?? "")}"><button class="${kind === "choose" ? "danger" : "primary"}">${labels[kind]}</button>`
  return `<div class="inlineCard" data-kind="${esc(kind)}">${items ? `<ol>${items}</ol>` : ""}<form class="inlineReply" data-message="${esc(m.id)}">${fields}${button("no", kind === "cleanup" ? "否" : "取消", m.id)}</form></div>`
}
function settings() {
  const schedules = (state.timers ?? [])
    .map(
      (t) =>
        `<div class="settingRow"><div>${esc(t.goal)}<br><small>${esc(t.when)} · 下次 ${new Date(t.next).toLocaleString("zh-CN", { hour12: false })}</small></div>${button("unschedule", "停止", t.id)}</div>`,
    )
    .join("")
  const prefs = Object.entries(state.preferences)
    .map(
      ([key, values]) =>
        `<div class="settingRow"><div>${esc(roleNames[key] ?? key)}<br><small>${values.map(esc).join("<br>")}</small></div>${button("forget", "移除", key)}</div>`,
    )
    .join("")
  const days = (state.days ?? [])
    .map((d) => button("recall", esc(d) + "　临时载入", d, "row"))
    .join("")
  open(
    "本机设置",
    `<div class="settings">
 <b>${icon("folder")}工作目录</b><form id="workform"><input aria-label="工作目录" name="path" required value="${esc(state.workspace)}"><button class="primary">应用</button></form>
 <small>新文件默认存入各自的 Axon 目录。切换目录会保留历史和定时任务。</small>
 <b>${icon("pool")}上下文池</b><small>已用 ${mb(state.used)} · 含工作版本、对话与暂存</small><progress max="${state.limit}" value="${state.used}"></progress>
 <form id="limitform"><label for="capacity">预算 MiB</label><input type="number" min="1" max="1048576" required name="limit" id="capacity" value="${state.limit / 1048576}"><button class="primary">更新</button></form>
 <small>每跨越 25% 提醒一次，达到 125% 可自动清理低频冷历史。降低预算也会触发此规则。</small>
 ${button("review", "查看清理建议")}
 <details><summary>暂存对话 · ${state.days?.length ?? 0} 天</summary>${days || "<small>三天前的对话会在每天零点转入这里。</small>"}</details>
 <b>${icon("clock")}定时任务</b>${schedules || "<small>还没有任务。试试说「每天 9 点提醒我查看日报」。</small>"}
 <b>${icon("pref")}偏好</b>${prefs || "<small>你确认过的习惯会按适用对象显示在这里。</small>"}
 </div>`,
    "settings",
  )
}
function localDate(at: number) {
  const d = new Date(at)
  return [
    d.getFullYear(),
    String(d.getMonth() + 1).padStart(2, "0"),
    String(d.getDate()).padStart(2, "0"),
  ].join("-")
}
function activity() {
  const x = state
  const tasks = (x.axons ?? []).filter(active).map(taskRow).join("")
  const revisions = (x.messages ?? [])
    .filter((m) => m.revision && !m.archived && !m.local)
    .slice(-8)
    .reverse()
    .map((m) => {
      const title = x.messages?.find((q) => q.id === m.replyTo)?.text ?? "从此版本继续"
      return button(
        "version",
        `<span>${esc(title)}</span><small>${esc(m.revision!.slice(0, 12))}</small>`,
        m.revision!,
        "row",
      )
    })
    .join("")
  open(
    "本机工作",
    `<div class="model">${icon("pulse")}<b>${esc(state.model)}</b></div><p>${esc(state.workspace)}</p><small>累计 · ${x.usage.calls} 次请求 · ${x.usage.tokens.toLocaleString()} tokens</small><p>${tasks ? "进行中的工作" : "没有进行中的工作"}</p>${tasks}${revisions ? `<details><summary>近期上下文版本</summary>${revisions}</details>` : ""}<small>云端模型会收到相关消息、图片和工具结果。覆盖、回收、运行命令等重要操作会单独确认。</small>`,
    "activity",
  )
}
let refreshing: Promise<void> | undefined
let dirty = false
function refresh() {
  dirty = true
  if (!refreshing) {
    refreshing = (async () => {
      while (dirty) {
        dirty = false
        const r = await fetch("/api/state")
        if (!r.ok) throw Error("无法获取本机状态")
        const data = (await r.json()) as State
        if (!state || state.version !== data.version) {
          state = data
          render()
        }
      }
    })().finally(() => {
      refreshing = undefined
    })
  }
  return refreshing
}
async function command(op: string, extra: object = {}) {
  const r = await fetch("/api/command", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ op, ...extra }),
  })
  if (!r.ok) throw Error(await r.text())
  await refresh()
}
async function action(act: string, id: string) {
  if (act === "close") {
    panel.close()
    return
  }
  if (!state) return
  if (act === "home" || act === "back") {
    showHome = act === "home" && timeline.size > 0 && !showHome
    layout()
    input.focus({ preventScroll: true })
    return
  }
  if (act === "copy") {
    const msg = state.messages?.find((m) => m.id === id)
    if (!msg) return
    await navigator.clipboard.writeText(msg.text)
    notify("已复制回复")
    return
  }
  if (act === "steer" || act === "untarget") {
    choose(id)
    return
  }
  if (act === "route") {
    const [target, request] = id.split("|")
    await command("route", { target, request })
    return
  }
  if (act === "example") {
    if (input.value.trim() || draft().images.length) {
      input.focus()
      return
    }
    input.value = id === "timer" ? "每天早上九点提醒我" : "查看当前工作目录"
    draft().text = input.value
    controls()
    input.focus()
    return
  }
  if (act === "settings") {
    settings()
    return
  }
  if (act === "yes" || act === "no") {
    await command("answer", {
      target: id,
      text: act === "yes" ? "是" : "否",
      confirm: act === "no" ? "decline" : "",
    })
    scroll()
    return
  }
  if (["review", "recall", "unschedule", "forget"].includes(act)) {
    if (
      (act === "unschedule" || act === "forget") &&
      !window.confirm(act === "forget" ? "移除这个对象的全部偏好？" : "停止后续定时执行？")
    )
      return
    await command(act, { target: id })
    if (act === "review" || act === "recall") {
      panel.close()
      scroll()
    } else settings()
    return
  }
  if (act === "activity") {
    activity()
    return
  }
  if (act === "upload") {
    if (!uploading && !busy) picker.click()
    return
  }
  if (act === "remove" && !busy && !uploading) {
    draft().images.splice(Number(id), 1)
    thumbnails()
    return
  }
  if (act === "photo") {
    open("图片", `<img src="/api/images/${encodeURIComponent(id)}" alt="消息图片">`, "photo")
    return
  }
  if (act === "version") {
    panel.close()
    input.value = `从版本 ${id.slice(0, 12)} 继续，${input.value}`
    draft().text = input.value
    controls()
    input.focus()
    return
  }
  if (act === "approval") {
    {
      const s = state
      const a = s.axons?.find((a) => a.approval?.id === id)
      if (!a?.approval) return
      ticket = { task: a.id, id }
      const item = a.approval
      open(
        "确认本次操作",
        `<p>${esc(a.goal)}</p><p>${esc(item.reason)}</p><small>${esc(state.workspace)} · ${esc(item.tool)}</small><pre>${esc(item.preview)}</pre><div class="actions">${button("reject", "拒绝并停止")}${button("approve", "仅同意这一次", "", "primary")}</div>`,
        "approval",
      )
      return
    }
  }
  if (ticket && (act === "approve" || act === "reject")) {
    const t = ticket
    ticket = undefined
    panel.close()
    await command(act, { target: t.task, confirm: t.id })
    return
  }
  if (["pause", "resume", "cancel"].includes(act)) {
    const a = state.axons?.find((a) => a.request === id && active(a))
    if (!a) throw Error("这项工作已结束")
    await command(act, { target: a.id, request: id })
  }
}
document.addEventListener("submit", (ev) => {
  const form = ev.target as HTMLFormElement
  if (form.id === "compose") return
  ev.preventDefault()
  const data = new FormData(form)
  const go = async () => {
    if (form.dataset.message) {
      await command("answer", {
        target: form.dataset.message,
        text: data.get("response") ?? "",
        scope: data.get("scope") ?? "",
      })
      scroll()
      return
    }
    if (form.id === "workform") {
      await command("workspace", { text: data.get("path") })
      panel.close()
      notify("工作目录已更新")
    }
    if (form.id === "limitform") {
      const mib = Number(data.get("limit"))
      if (
        state.used >= mib * 1048576 * 1.25 &&
        !window.confirm("当前用量已超过新预算的 125%，可能立即清理冷历史。确认调整？")
      )
        return
      await command("limit", { mib })
      panel.close()
      notify("容量预算已更新")
    }
  }
  go().catch((e) => {
    if (panel.open) panel.close()
    notify(e)
  })
})
async function convert(file: File) {
  if (
    !["image/png", "image/jpeg", "image/gif", "image/webp"].includes(file.type) ||
    file.size > 16 * 1024 * 1024
  )
    throw Error("请选择不超过 16 MiB 的 PNG、JPEG、GIF 或 WebP")
  const bitmap = await createImageBitmap(file)
  try {
    const scale = Math.min(1, 2048 / Math.max(bitmap.width, bitmap.height))
    const canvas = document.createElement("canvas")
    canvas.width = Math.max(1, Math.round(bitmap.width * scale))
    canvas.height = Math.max(1, Math.round(bitmap.height * scale))
    const ctx = canvas.getContext("2d")!
    ctx.fillStyle = "#fff"
    ctx.fillRect(0, 0, canvas.width, canvas.height)
    ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
    if (file.type === "image/png") {
      const png = canvas.toDataURL("image/png")
      if (png.length < 2300000) return png
    }
    return canvas.toDataURL("image/jpeg", 0.88)
  } finally {
    bitmap.close()
  }
}
async function attach(files: File[]) {
  if (!files.length || busy || uploading || !state) return
  const d = draft()
  uploading = true
  controls()
  try {
    if (d.images.length + files.length > 4) throw Error("一次最多添加四张图片")
    const next = [...d.images]
    for (const file of files) next.push(await convert(file))
    if (next.join("").length > 11180000) throw Error("处理后总大小超过 8 MiB，请分次发送")
    d.images = next
  } catch (e) {
    notify(e)
  } finally {
    uploading = false
    thumbnails()
    input.focus()
  }
}
document.addEventListener("paste", (ev) => {
  if (panel.open) return
  const files = Array.from(ev.clipboardData?.files ?? []).filter((f) => f.type.startsWith("image/"))
  if (files.length) {
    ev.preventDefault()
    void attach(files)
  }
})
document.addEventListener("dragover", (ev) => {
  ev.preventDefault()
  $("compose").classList.add("drag")
})
document.addEventListener("dragleave", () => $("compose").classList.remove("drag"))
document.addEventListener("drop", (ev) => {
  ev.preventDefault()
  $("compose").classList.remove("drag")
  if (!panel.open) void attach(Array.from(ev.dataTransfer?.files ?? []))
})
picker.onchange = () => {
  void attach(Array.from(picker.files ?? []))
  picker.value = ""
}
panel.onclose = () => {
  ticket = undefined
}
document.addEventListener("click", (ev) => {
  const btn = (ev.target as HTMLElement).closest<HTMLElement>("[data-act]")
  if (btn) void action(btn.dataset.act!, btn.dataset.id ?? "").catch(notify)
})
input.oninput = () => {
  draft().text = input.value
  controls()
}
input.onkeydown = (ev) => {
  if (ev.key === "Escape" && target) {
    choose("")
    return
  }
  if (ev.key === "Escape" && showHome) {
    showHome = false
    layout()
    return
  }
  if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
    ev.preventDefault()
    if (!send.disabled) ($("compose") as HTMLFormElement).requestSubmit()
  }
}
$("compose").onsubmit = async (ev) => {
  ev.preventDefault()
  if (send.disabled) return
  const d = draft(),
    text = input.value
  busy = true
  controls()
  try {
    const request = target
    await command(request ? "steer" : "chat", { text, images: d.images, request })
    if (request && request === target && input.value === text) {
      target = ""
      tasks()
    }
    d.images = []
    if (input.value === text) {
      d.text = ""
      input.value = ""
    }
    thumbnails()
    scroll()
    input.focus()
  } catch (e) {
    notify(e)
  } finally {
    busy = false
    controls()
  }
}
const events = new EventSource("/api/events")
events.onmessage = (ev) => {
  online = true
  controls()
  if (!state || state.version !== Number(ev.data)) refresh().catch(notify)
}
events.addEventListener("preview", (ev) => {
  preview = JSON.parse(ev.data)
  partial()
})
events.onerror = () => {
  online = false
  controls()
}
controls()
