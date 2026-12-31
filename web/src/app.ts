import { taskTitle, actionTitle, summary, prose, userNotice } from "./presentation"
import { providerSection, mountProvider } from "./provider"
import { ask } from "./confirm"
import { createShell, studio } from "./shell"
import { setupCoop } from "./coop"
import { stationView, devicePage, setupStation, refreshStation, showStation } from "./station"
import { beacons, icon } from "./art"
import { mountBrand } from "./brand"
import { threads } from "./threads"
import { md } from "./markup"
import { baseName } from "./ui"
type Card = {
  schedule?: Pick<Timer,"goal"|"when"|"next"|"delay"|"every">
  targets?: string[]
  kind: string
  scope?: string
  suggestion?: string
  choices?: { key: string; label: string; bytes: number }[]
}
type Strength = {
  killed?: string[]
  survived?: string[]
  inconclusive?: string[]
  detectedBy?: Record<string, string>
  truncated?: boolean
}
type Verification = {
  strength?: Strength
  failedTests?: string[]
  before?: Strength
  build: string
  test: string
  tests?: string[]
  output?: string
  digest: string
  millis: number
}
type Criterion = {
  verifiedBy?: string[]
  id: string
  text: string
  status: string
  evidence?: string
  by?: string
}
type Blueprint = {
  modules: { name: string; purpose: string }[]
  cases: { name: string; kind: string; covers: string[]; expect: string }[]
  attempts: number
  suiteHash: string
}
type Receipt = {
  moduleChecks?: {
    module: string
    owner: string
    status: string
    checkedRound: number
    tests?: string[]
    failed?: string[]
    detail?: string
  }[]
  findings?: { key: string; owner?: string; state: string; detail?: string; first: number; hits: number }[]
  remainingRisks?: string[][]
  fallback?: string
  plan?: Blueprint
  baseline?: Verification
  commands?: {
    command: string
    exit: number
    log?: string
    stale?: boolean
    directory?: string
    sandbox?: boolean
    review?: boolean
    probe?: boolean
  }[]
  audit?: { worker: string; result?: string }
  members?: {
    worker: string
    step: string
    files?: string[]
    result?: string
    failed?: boolean
  }[]
  check?: Verification
  criteria?: Criterion[]
  worker: string
  step: string
  result: string
  revision: string
  at: number
  files?: string[]
  failed?: boolean
}
type Relay = {
  fallback?: string
  owner?: string
  acceptance?: {
    dir: string
    auto?: boolean
    progress?: string
    plan?: Blueprint
    latest?: Verification
    baseline?: Verification
  }
  round: number
  limit: number
  phase: string
  paused?: boolean
  reason?: string
  step?: string
  summary?: string
  history?: Receipt[]
}
type Timer = {
  id: string
  goal: string
  when: string
  next: number
  delay?: number
  every?: number
  relay?: Relay
}
type Msg = {
  failed?: boolean
  planId?:string
  planMode?:string
  planPhase?:string
  planStamp?:number
  planRecovered?:boolean
  webSearches?: number
  webReads?: number
  rounds?: Receipt[]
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
  relay?: string
  request: string
  pending?: boolean
  local?: boolean
  id: string
  status: string
  goal: string
  revision?: string
  approval?: { id: string; tool: string; reason: string; preview: string }
}
export type State = {
  deliveries?: { id: string; task: string; path: string; at: number }[] | null
  axonLimit?: number
  contextWindow?: {
    model: string
    source: "api" | "reference" | "service" | "unknown"
    capacity: number
    override: number
    inputBudget: number
  } | null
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
  tasks: Actor[] | null
  usage: {
    calls: number
    tokens: number
    cacheHit?: number
    webSearches?: number
    webReads?: number
    cacheMiss?: number
    summaries?: number
    fallbacks?: number
  }
}
type Draft = { text: string; images: string[] }
const $ = (id: string) => document.getElementById(id)!
const input = $("input") as HTMLTextAreaElement,
  picker = $("picker") as HTMLInputElement,
  send = $("send") as HTMLButtonElement,
  panel = $("panel") as HTMLDialogElement
const esc = (v: string) => md.utils.escapeHtml(v)
mountBrand(document.querySelector<HTMLButtonElement>(".brand")!)
const signal = threads($("loom") as HTMLCanvasElement, $("motion"))
const button = (op: string, label: string, id = "", cls = "") =>
  `<button type="button" class="${cls}" data-act="${op}" data-id="${esc(id)}">${label}</button>`
document
  .querySelectorAll<HTMLElement>("[data-icon]")
  .forEach((el) => (el.innerHTML = icon(el.dataset.icon!)))
const active = (a: Actor) => !["reserved", "completed", "failed", "cancelled"].includes(a.status)
// A long task owns one persistent row and composer target even when its
// executor is replaced, waiting for approval or between rounds.
function workItems(): Actor[] {
  const workers = state?.tasks?.filter(active) ?? []
  const result = workers.filter((a) => !a.relay)
  for (const t of state?.timers ?? []) {
    const r = t.relay
    if (!r) continue
    const members = workers.filter((v) => v.relay === t.id)
    const a =
      members.find((v) => v.approval) ??
      members.find((v) => v.status === "running") ??
      members[0]
    let status = a?.status ?? r.phase
    if (r.paused) status = "paused"
    else if (r.phase === "draining") status = "draining"
    else if (r.phase === "align" && !a?.approval) status = "align"
    else if (r.acceptance?.auto && (!r.acceptance.plan || r.acceptance.progress)) status = "design"
    result.push({
      ...a,
      id: t.id,
      request: t.id,
      relay: t.id,
      goal: taskTitle(t.goal),
      status,
    })
  }
  return result
}
const project = (id: string) => state?.timers?.find((t) => t.id === id && t.relay)
const timeOf = (ms: number) =>
  new Date(ms).toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  })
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
const execScope = $("execScope") as HTMLSelectElement
execScope.onchange = () => {
  showWorkOptions(false)
  controls()
}
const workMode = $("workMode"),
  workOptions = $("workOptions"),
  strictWork = $("strictWork") as HTMLInputElement,
  parallelWork = $("parallelWork") as HTMLInputElement
function showWorkOptions(show: boolean) {
  workOptions.hidden = !show
  workMode.setAttribute("aria-expanded", String(show))
}
function setWorkMode(strict = false, parallel = false) {
  strictWork.checked = strict
  parallelWork.checked = parallel
  const label = [strict && "强约束", parallel && "并行"].filter(Boolean).join(" · ") || "简约"
  workMode.textContent = label
  workMode.title = "本次任务选项 · " + label
  workMode.classList.toggle("active", strict || parallel)
}
workMode.onclick = () => showWorkOptions(workOptions.hidden)
workOptions.onchange = () => setWorkMode(strictWork.checked, parallelWork.checked)
document.addEventListener("pointerdown", (e) => {
  const el = e.target as Node
  if (!workOptions.contains(el) && !workMode.contains(el)) showWorkOptions(false)
})
document.addEventListener("keydown", (e) => {
  if (!workOptions.hidden && e.key === "Escape") {
    showWorkOptions(false)
    workMode.focus()
  }
})
document.addEventListener("focusin", (e) => {
  if (e.target !== workMode && !workOptions.contains(e.target as Node)) showWorkOptions(false)
})
function notify(e: unknown) {
  $("notice").textContent = e instanceof Error ? userNotice(e) : prose(String(e))
  $("notice").hidden = false
  clearTimeout(timer)
  timer = window.setTimeout(() => ($("notice").hidden = true), 4200)
}
type PendingFile = { file: File; path?: string; root?: string }
const documents = $("documents") as HTMLInputElement
const pendingFiles: PendingFile[] = []
const recentFiles = new Map<string, File>()
let recentRoot = ""
async function uploadDocuments(root: string) {
  const paths: string[] = []
  for (const d of pendingFiles) {
    if (d.path && d.root !== root) throw Error("工作目录已变化，请移除后重新添加附件")
    if (!d.path) {
      const q = new URLSearchParams({ root, name: d.file.name })
      const res = await fetch("/api/attachments?" + q, {
        method: "POST",
        headers: { "Content-Type": "application/octet-stream" },
        body: d.file,
      })
      if (!res.ok) throw Error(await res.text())
      d.path = (await res.json()).path as string
      d.root = root
    }
    if (recentRoot !== root) {
      recentFiles.clear()
      recentRoot = root
    }
    recentFiles.set(d.path, d.file)
    while (recentFiles.size > 64) recentFiles.delete(recentFiles.keys().next().value!)
    paths.push(d.path)
  }
  return paths
}
function addFiles(files: File[]) {
  if (!files.length || busy || uploading) return
  if (files.some((f) => f.size > 64 * 1024 * 1024)) return notify("单个文件最大 64 MiB")
  pendingFiles.push(...files.map((file) => ({ file })))
  thumbnails()
}
function attachAll(files: File[]) {
  const photo = (f: File) => ["image/png", "image/jpeg", "image/gif", "image/webp"].includes(f.type)
  addFiles(files.filter((f) => !photo(f)))
  void attach(files.filter(photo))
}
documents.onchange = () => {
  addFiles(Array.from(documents.files ?? []))
  documents.value = ""
}

function controls() {
  workMode.hidden = !!target || execScope.value !== "device"
  execScope.disabled = busy || !!target || !$("localQuote").hidden
  strictWork.disabled = parallelWork.disabled = busy
  if (target || busy) showWorkOptions(false)
  send.disabled =
    !state ||
    busy ||
    uploading ||
    !online ||
    (!!target && !currentTask()) ||
    (!input.value.trim() && !draft().images.length && !pendingFiles.length)
  if (!state) return
  const noModel=state.model?.includes("本机无模型") ?? false
  $("modelHint").hidden=$("firstModel").hidden=!noModel
  $("startActions").hidden=!(noModel || !timeline.size)
  const x = state,
    n = workItems().length
  const waiting = x.messages?.filter((m) => m.pending).length ?? 0
  const approvals = x.tasks?.filter((a) => a.approval).length ?? 0
  $("connection").textContent = !online
    ? "重连中"
    : approvals
      ? `${approvals} 项待确认`
      : n
        ? `${n} 项任务`
        : "本机在线"
  $("dot").classList.toggle("live", online)
  $("pending").textContent = uploading
    ? "正在处理图片…"
    : waiting > 1
      ? `${waiting - 1} 条排队中`
      : waiting && !preview.text
        ? "正在回复…"
        : ""
}
function thumbnails() {
  const images = draft().images
  $("images").hidden = !images.length && !pendingFiles.length
  $("images").innerHTML = images
    .map(
      (url, i) =>
        `<div class="thumbnail"><img alt="待发送图片" src="${url}"><button type="button" data-act="remove" data-id="${i}" aria-label="移除图片">${icon("close")}</button></div>`,
    )
    .join("")
  $("images").insertAdjacentHTML(
    "beforeend",
    pendingFiles
      .map(
        (d, i) =>
          `<div class="docChip">${button("docView", icon("file") + esc(d.file.name), String(i))}${button("docRemove", icon("close"), String(i))}</div>`,
      )
      .join(""),
  )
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
  $("partial").textContent = show ? prose(summary(preview.text)) : ""
  if (bottom) scroll()
  controls()
}

const statuses: Record<string, string> = {
  align: "核对要求",
  design: "设计与复核用例",
  review: "检查进展",
  verify: "编译与测试",
  ready: "等待派发",
  waiting: "等待下轮",
  paused: "已暂停",
  queued: "排队中",
  approval: "待确认",
  accepted: "等待恢复",
  running: "执行中",
  draining: "正在关闭并行处理",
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
  const before = animate && !$("local").hidden ? compose.getBoundingClientRect() : null
  const brand = document.querySelector<HTMLButtonElement>(".brand")!
  brand.title = brand.ariaLabel = hasMessages ? (start ? "回到对话" : "回到起始页") : "潮生"
  $("back").hidden = !hasMessages || !start
  $("thread").hidden = start
  $("welcome").hidden = !start
  document.body.classList.toggle("reading", !start)
  const slot = start ? $("welcome") : $("mast")
  if ($("loom").parentElement !== slot) slot.prepend($("loom"))
  signal.dock(!start)
  placeholder()
  if (before) {
    transition?.cancel()
    const after = compose.getBoundingClientRect()
    const dy = before.top + before.height / 2 - after.top - after.height / 2
    transition = compose.animate(
      [
        {
          transform: `translateY(${dy}px) scaleX(${before.width / after.width})`,
        },
        { transform: "none" },
      ],
      { duration: 390, easing: "cubic-bezier(.19,.85,.29,1)" },
    )
  }
}
function placeholder() {
  if (target) input.placeholder = "补充要求，或粘贴参考图片…"
  else if ($("welcome").hidden) input.placeholder = "发消息给本机，或拖入文件…"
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
    const now = new Date()
    $("hello").textContent = greeting
    $("today").textContent = now.toLocaleDateString("zh-CN", {month:"long",day:"numeric"})+"　"+now.toLocaleDateString("zh-CN",{weekday:"long"})
    input.placeholder = "想做些什么？"
  }
}
window.setInterval(placeholder, 60000)
let lastStrip = ""
const currentTask = () => workItems().find((a) => a.request === target)
const iconButton = (op: string, name: string, label: string, id: string) =>
  `<button type="button" data-act="${op}" data-id="${esc(id)}" aria-label="${label}" title="${label}">${icon(name)}</button>`
function taskRow(a: Actor) {
  const timer = a.relay ? project(a.relay) : undefined
  const projectState = timer?.relay
  const paused = a.status === "paused"
  const pending = a.pending
  const status = pending
    ? paused
      ? "暂停 · 补充已排队"
      : "补充已排队"
    : (statuses[a.status] ?? "工作中")
  const label =
    timer && projectState
      ? `${projectState.limit ? projectState.round + "/" + projectState.limit : "第 " + projectState.round + " 轮"} · ${a.status === "waiting" ? "下轮 " + timeOf(timer.next) : status}`
      : status
  return `<div class="task" data-state="${esc(a.status)}">
 <span class="taskState">${icon(paused ? "pause" : a.approval ? "shield" : timer ? "clock" : "pulse")}${esc(label)}</span>
 ${timer ? button("relay", esc(taskTitle(a.goal)), timer.id, "taskTitle relayTitle") : `<span class="taskTitle" title="${esc(taskTitle(a.goal))}">${esc(taskTitle(a.goal))}</span>`}
 <div class="actions">${!a.local ? button("steer", icon("steer") + "补充", a.request, "guide") : ""}
 ${a.approval ? button("approval", "查看", a.approval.id) : iconButton(paused ? "resume" : "pause", paused ? "play" : "pause", paused ? "恢复任务" : "暂停任务", a.request)}
 ${iconButton("cancel", "stop", "停止任务", a.request)}</div></div>`
}
function tasks() {
  const workers = workItems()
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
  const running = workers.filter((a) =>
    ["running", "review", "verify", "design"].includes(a.status),
  ).length
  const pending = !!state.messages?.some((m) => m.pending)
  document.body.classList.toggle("working", running > 0 || pending)
  signal.update(running, pending)
  const a = currentTask(),
    box = $("target")
  box.hidden = !target
  if (target)
    box.innerHTML = `${icon("steer")}<span>${a ? (a.status === "paused" ? "补充给已暂停的任务 · " : "补充给 · ") + esc(taskTitle(a.goal)) : "任务已结束，草稿已保留。关闭标签后可独立发送。"}</span>${iconButton("untarget", "close", "取消定向补充", "")}`
  placeholder()
  $("modelName").textContent = state.model.includes("本机无模型") ? "仅联网" : state.model.replace(
    /^deepseek-(.+)$/i,
    (_, name: string) => "DeepSeek " + name.replace(/^[a-z]/, (ch) => ch.toUpperCase()),
  )
  send.title = send.ariaLabel = target ? "发送补充" : "发送"
  $("folderName").textContent = state.workspace?.split(/[\\/]/).filter(Boolean).pop() || "工作目录"
  $("root").title = state.workspace
}
function choose(id: string) {
  panel.close()
  if (id) { setWorkMode(); execScope.value = "device" }
  target = id
  tasks()
  controls()
  input.focus()
}
function routeCard(m: Msg) {
  const items = (m.card?.targets ?? [])
    .map((id) => workItems().find((a) => a.request === id))
    .filter((a): a is Actor => !!a)
  return `<div class="inlineCard routes" data-kind="route">${items.map((a) => button("route", icon("steer") + `<span>${esc(taskTitle(a.goal))}</span>`, m.id + "|" + a.request)).join("")}
 <div class="actions">${button("route", "作为新任务", m.id + "|new") + button("route", "取消", m.id + "|dismiss")}</div></div>`
}

// Keep older bubbles (and their image decoders, selections and inline drafts)
// mounted while task state and streamed previews change.
type OutputFile = NonNullable<State["deliveries"]>[number]
function resultFiles(files: OutputFile[]) {
  if (!files.length) return ""
  const rows = files.map(f=>{
    const name=baseName(f.path)
    return `<div><button type="button" data-ui="chatOutput" data-value="${esc(f.id)}" title="${esc(f.path)}">${icon("file")}<span>${esc(name)}</span></button><a download="${esc(name)}" href="/api/outputs/${encodeURIComponent(f.id)}" aria-label="保存 ${esc(name)}">保存</a></div>`
  }).join("")
  if (files.length === 1) return `<div class="chatResults">${rows}</div>`
  const key = files[0].id
  const open = expandedDeliveries.has(key)
  return `<div class="chatResults"><button type="button" data-files-toggle="${esc(key)}" aria-expanded="${open}">${icon("file")}${files.length} 个本机文件<span>${open ? "收起" : "展开"}</span></button>${rows}</div>`
}
const expandedDeliveries = new Set<string>()
document.addEventListener("click", e => {
  const toggle = (e.target as Element)?.closest<HTMLButtonElement>("[data-files-toggle]")
  if (!toggle) return
  const key = toggle.dataset.filesToggle!
  const open = toggle.getAttribute("aria-expanded") !== "true"
  if (open) expandedDeliveries.add(key)
  else expandedDeliveries.delete(key)
  toggle.setAttribute("aria-expanded", String(open))
  toggle.querySelector("span")!.textContent = open ? "收起" : "展开"
})
// The runtime supplies the identities of this task's verified files. A model
// path is never itself a download URL or authorization to open a local file.
function replyMarkup(text:string, files:OutputFile[]) {
  if (!files.length) return md.render(text)
  const norm=(s:string)=>s.replaceAll("\\","/").replace(/^file:\/\/\/?/i,"").replace(/^\.\/|^\//,"")
  const root=norm(state.workspace || "").replace(/\/$/,"")
  const paths=new Map<string, OutputFile>()
  for(const f of files){
    paths.set(norm(f.path),f)
    paths.set(root+"/"+norm(f.path),f)
  }
  const linked=text.replace(/\[([^\]\n]+)\]\(([^)\n]+)\)/g,(all,label:string,path:string)=>{
    let raw=path
    try { raw=decodeURIComponent(path) } catch {}
    const f=paths.get(norm(raw))
    return f ? `[${label}](/api/outputs/${encodeURIComponent(f.id)})` : all
  })
  return md.render(linked)
}
const timeline = new Map<string, { node: HTMLElement; key: string }>()
function renderMessages(msgs: Msg[]) {
  const host = $("messages")
  const ids = new Set(msgs.map((m) => m.id))
  for (const [id, ref] of timeline)
    if (!ids.has(id)) {
      ref.node.remove()
      timeline.delete(id)
    }
  const byTask = new Map<string, OutputFile[]>()
  for (const file of state.deliveries ?? []) {
    const group = byTask.get(file.task) ?? []
    group.push(file)
    byTask.set(file.task,group)
  }
  let previous = ""
  for (const m of msgs) {
    const files = m.role==="assistant" && !m.failed && !m.pending && !m.card && !m.archived
      ? byTask.get(m.planId || m.replyTo || "") ?? [] : []
    const d = localDate(m.at)
    const day = d === previous ? "" : state.day === d ? "今天" : d
    previous = d
    const key =
      (m.role === "user" ? state.workspace : files.map(f=>f.id).join(",")) +
      day +
      "|" +
      (m.updateFor ?? "") + (m.planPhase??"") + (m.planStamp??"") + (m.planId?m.text:"") +
      "|" +
      (m.card?.kind === "route"
        ? workItems()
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
    const phase:Record<string,string>={receiving:"正在接收成果",syncing:"正在同步",planning:"规划中",running:"执行中",queued:"排队中",review:"核对中",blocked:"受阻",paused:"已暂停",completed:"已完成",cancelled:"已取消",failed:"未完成"}
    const planLabel=m.planId?`<span class="guided">${esc(m.planMode??"协作")} · ${esc(phase[m.planPhase??""]??"已提交")}${m.planRecovered?" · 已恢复":""}</span>`:""
    if (m.role === "user") {
      const display = m.text
        .split("\n")
        .map((part) => {
          const file = recentRoot === state.workspace ? recentFiles.get(part) : undefined
          return file
            ? button("recentFile", icon("file") + esc(file.name), part, "sharedFile")
            : esc(part)
        })
        .join("\n")
      node.innerHTML =
        divider +
        `<div class="message mine">${photos ? `<div class="photos">${photos}</div>` : ""}<div class="bubble" title="${when}">${planLabel}${m.updateFor ? `<span class="guided">${icon("steer")}补充</span>` : ""}${display}</div><time>${when}</time></div>`
    } else {
      const text = m.local ? `<pre>${esc(m.text)}</pre>` : replyMarkup(prose(summary(m.text)), files)
      const rounds = m.rounds?.length
        ? button("receipts", `查看 ${m.rounds.length} 轮工作记录`, m.id, "receiptLink")
        : ""
      node.innerHTML =
        divider +
        `<div class="message reply"><div class="sender">${beacons}<b>Rhyax</b>${m.planId && m.failed && !["blocked","cancelled","failed"].includes(m.planPhase??"")?"<small>上次受阻记录 · 任务已恢复</small>":""}<time>${when}</time>${m.webSearches || m.webReads ? `<small title="服务商报告的联网调用次数">${[m.webSearches && "搜索 "+Number(m.webSearches)+" 次",m.webReads && "网页读取 "+Number(m.webReads)+" 次"].filter(Boolean).join(" · ")}</small>` : ""}${m.text ? iconButton("copy", "copy", "复制回复", m.id) : ""}</div>${m.card?.schedule && m.card.kind==="timer" ? "" : `<div class="md">${text}</div>`}${resultFiles(files)}${rounds}${inlineCard(m)}</div>`
    }
    if(files.length) {
      for(const a of node.querySelectorAll<HTMLAnchorElement>(".md a[href]")){
        const file=files.find(f=>a.getAttribute("href")==="/api/outputs/"+encodeURIComponent(f.id))
        if(file){ a.download=baseName(file.path); a.removeAttribute("target") }
      }
    }
    if(m.planId)node.dataset.plan=m.planId
    node.dataset.msg = m.id
    if (!entry) {
      host.append(node)
      // Animate only a new, visible turn. A display:none tab replays CSS
      // animations when the transcript becomes visible again.
      if (!first && m === msgs.at(-1) && !document.body.classList.contains("still") &&
          matchMedia("(prefers-reduced-motion: no-preference)").matches && host.getClientRects().length) {
        node.animate([{ opacity: .82, transform: "translateY(3px)" }, { opacity: 1, transform: "none" }], { duration: 150, easing: "ease-out" })
      }
    }
    timeline.set(m.id, { node, key })
  }
}
function render() {
  const msgs = (state.messages ?? []).filter((m) => !m.archived)
  const bottom = first || follow()
  if (msgs.some((m) => !timeline.has(m.id))) showHome = false
  shell.update(state)
  renderMessages(msgs)
  tasks()
  const approvals = (state.tasks ?? []).filter((a) => a.approval)
  $("approvals").hidden = !approvals.length
  $("approvals").innerHTML = approvals
    .map((a) =>
      button(
        "approval",
        icon("shield") + "确认操作 · " + esc(actionTitle(a.approval!.tool)) + icon("arrow"),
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
  if (panel.open && view === "relay") relayDetails(detailID)
  // Update the clock section without replacing drafts in the settings forms.
  if (panel.open && view === "settings") {
    const schedules = $("schedules")
    const next = scheduleRows()
    if (schedules.innerHTML !== next) schedules.innerHTML = next
  }
}

function open(title: string, body: string, mode: string) {
  const retain = panel.open && mode === "relay" && view === "relay"
  const expanded = retain && panel.querySelector<HTMLDetailsElement>("details.blueprint[open]")
  const offset = $("body").scrollTop
  view = mode
  panel.classList.toggle("photo", mode === "photo")
  $("heading").textContent = title
  $("body").innerHTML = body
  if (expanded) panel.querySelector("details.blueprint")?.setAttribute("open", "")
  if (retain) $("body").scrollTop = offset
  if (!panel.open) panel.showModal()
}

const roleNames: Record<string, string> = {
  front: "对话",
  timer: "定时执行",
  worker: "所有任务",
  coordination: "本机协作规划",
}
function preferenceName(key: string) {
  const task = state.tasks?.find((a) => a.id === key)
  return roleNames[key] ?? (task?.goal ? "相关工作 · " + task.goal.slice(0, 36) : "相关工作")
}
const mb = (n: number) => (n / 1048576).toFixed(2) + " MiB"
function inlineCard(m: Msg) {
  const c = m.card
  if (!c) return ""
  const kind = c.kind
  if (kind === "route") return routeCard(m)
  if(kind==="removeSchedule"){
    const options=c.choices??[]
    const rows=options.map(v=>`<label><input type="radio" required name="response" value="${esc(v.key)}" ${options.length===1?"checked":""}><span>${esc(v.label)}</span></label>`).join("")
    return `<div class="inlineCard" data-kind="removeSchedule"><form class="inlineReply removal" data-message="${esc(m.id)}">
      <div class="removalList">${rows}</div><div class="draftActions"><button type="submit" class="danger">确认移除</button>${button("no","取消",m.id)}</div></form></div>`
  }
  if (c.schedule) return scheduleCard(m.id, c.schedule, kind === "timer")
  const items = (c.choices ?? [])
    .map(
      (v,i) =>
        `<li><label><input type="checkbox" name="choice" value="${i+1}"> ${esc(v.label)} <small>${Math.max(1, Math.round(v.bytes / 1024))} KiB</small></label></li>`,
    )
    .join("")
  const scopes = Object.keys(roleNames).concat(
    (state.tasks ?? []).map((a) => a.id).filter((id) => id !== "timer"),
  )
  if (c.scope && !scopes.includes(c.scope)) scopes.push(c.scope)
  const target =
    kind === "preference"
      ? `<select name="scope" aria-label="偏好适用对象">${scopes.map((id) => `<option value="${esc(id)}" ${id === c.scope ? "selected" : ""}>${esc(preferenceName(id))}</option>`).join("")}</select>`
      : ""
  const placeholders: Record<string, string> = {
    when: "告诉我想做什么，时间可以稍后再定",
    preference: "输入希望记住的偏好",
  }
  const labels: Record<string, string> = {
    timer: "确认",
    when: "预览",
    choose: "清理所选",
    preference: "保存偏好",
  }
  const fields =
    kind === "timer" ? button("yes","确认",m.id,"primary") :
    kind === "choose" ? '<button class="danger">清理所选</button>' :
    kind === "cleanup"
      ? button("yes", "是", m.id, "primary")
      : `${target}<input name="response" required autocomplete="off" maxlength="${kind === "preference" ? 500 : 6000}" aria-label="${placeholders[kind]}" placeholder="${placeholders[kind]}" value="${esc(c.suggestion ?? "")}"><button class="${kind === "choose" ? "danger" : "primary"}">${labels[kind]}</button>`
  return `<div class="inlineCard" data-kind="${esc(kind)}"><form class="inlineReply" data-message="${esc(m.id)}">${items ? `<ul>${items}</ul>` : ""}${fields}${button("no", kind === "cleanup" ? "否" : "取消", m.id)}</form></div>`
}
function scheduleCard(id:string,d:NonNullable<Card["schedule"]>,ready:boolean) {
  const date = new Date(d.next || Date.now()+3600000)
  const value = date.toLocaleTimeString("zh-CN",{hour12:false,hour:"2-digit",minute:"2-digit"})
  const presets = ["每天","今天","明天","后天","指定日期","延时一次","每隔","每周一","每周二","每周三","每周四","每周五","每周六","每周日"]
  const duration=d.delay || d.every || 0
  const unit=duration && duration%3600000===0?"小时":duration && duration%60000!==0?"秒":"分钟"
  const count=duration?duration/({小时:3600000,分钟:60000,秒:1000}[unit]):1
  const dateValue=[date.getFullYear(),...([date.getMonth()+1,date.getDate()].map(x=>String(x).padStart(2,"0")))].join("-")
  const freq = d.every?"每隔":d.delay?"延时一次":/^\d{4}-\d\d-\d\d/.test(d.when)?"指定日期":presets.find(p=>d.when.startsWith(p)) || (d.when ? "保留原时间" : "每天")
  const relative=freq==="延时一次" || freq==="每隔"
  const goal=d.goal.split("\n附件已存入本机工作目录\n")[0]
  if(freq==="保留原时间") presets.unshift(freq)
  const label=ready ? "定时任务草稿" : "补充日程"
  const show=ready ? `<div class="draftPreview"><strong>${esc(goal)}</strong>${goal!==d.goal?"<span>附有原始文件</span>":""}<span>${esc(d.when)} · 待确认</span><span>${relative?"从确认时开始计时":"首次执行 · "+new Date(d.next).toLocaleString("zh-CN",{hour12:false})+"（本机时间）"}</span>
    <div class="draftActions">${button("yes","确认",id,"primary")}${button("changeTime","修改",id)}${button("no","取消",id)}</div></div>` : ""
  return `<div class="inlineCard scheduleCard" data-kind="${ready?"timer":"when"}"><div class="draftLabel">${icon("clock")}${label}</div>
    <form class="inlineReply" data-schedule="${esc(id)}">${show}
    <div class="draftEditor" ${ready?"hidden":""}>
      <input aria-label="任务内容" name="goal" required maxlength="131072" placeholder="到时需要做什么？" value="${esc(goal)}">
      <div class="draftActions"><select aria-label="重复频率" name="period">${presets.map(p=>`<option value="${p}" ${p===freq?"selected":""}>${p==="保留原时间"?esc(d.when):p}</option>`).join("")}</select>
      <input type="date" aria-label="执行日期" name="date" value="${dateValue}" ${freq==="指定日期"?"":"hidden disabled"} required>
      <input type="time" aria-label="执行时刻" name="clock" value="${value}" ${relative || freq==="保留原时间"?"hidden disabled":""} required>
      <input type="number" min="1" step="1" name="duration" aria-label="间隔数值" value="${count}" ${relative?"":"hidden disabled"} required>
      <select aria-label="间隔单位" name="unit" ${relative?"":"hidden disabled"}>${["秒","分钟","小时"].map(x=>`<option ${x===unit?"selected":""}>${x}</option>`).join("")}</select></div>
      <div class="draftActions"><button class="primary">预览</button>${button("no","取消",id)}</div>
    </div></form></div>`
}
document.addEventListener("change",ev=>{
  const s=ev.target
  if(s instanceof HTMLSelectElement && s.name==="period" && s.form?.dataset.schedule) {
    const relative=s.value==="延时一次"||s.value==="每隔"
    for(const [name,shown] of Object.entries({date:s.value==="指定日期",clock:!relative&&s.value!=="保留原时间",duration:relative,unit:relative})){
      const field=s.form.elements.namedItem(name) as HTMLInputElement|HTMLSelectElement
      field.disabled=field.hidden=!shown
    }
  }
})
function scheduleRows() {
  return (
    (state.timers ?? [])
      .map((t) =>
        t.relay
          ? `<div class="settingRow"><div>${esc(t.goal)}<br><small>持续推进 · ${t.relay.round}${t.relay.limit ? "/" + t.relay.limit : ""} 轮</small></div>${button("relay", "查看", t.id)}</div>`
          : `<div class="settingRow"><div>${esc(t.goal)}<br><small>${esc(t.when)} · 下次 ${new Date(t.next).toLocaleString("zh-CN", { hour12: false })}</small></div>${button("unschedule", "停止", t.id)}</div>`,
      )
      .join("") || "<small>还没有任务。试试说「每天 9 点提醒我查看日报」。</small>"
  )
}
function contextWindowForm() {
  const w = state.contextWindow
  if (!w) return ""
  const format = (n: number) => n.toLocaleString("zh-CN")
  const source = w.source === "reference" ? "官方参考" : w.source === "service" ? "服务实际限制" : "服务商返回"
  const available = w.capacity ? `${source} ${format(w.capacity)} Token` : "服务商未提供总容量"
  const hint = w.inputBudget
    ? `简约任务可用输入最多 ${format(w.inputBudget)} Token。发送前按需整理历史。`
    : "可手动指定窗口。留空时仅在服务明确提示超限后自动整理历史。"
  return `<b>${icon("pulse")}任务上下文</b>
 <small>${esc(w.model)} · ${available}</small>
 <form id="contextform"><label for="contextTokens">总窗口</label>
 <input type="number" id="contextTokens" name="contextTokens" min="1024" step="1" ${w.capacity ? `max="${w.capacity}"` : ""} placeholder="自动" value="${w.override || ""}" aria-describedby="windowHint">
 <button class="primary">应用</button></form>
 <small id="windowHint">${hint}留空恢复自动，下一次启动任务时生效。更长的上下文可能增加用量和等待时间。</small>`
}
const settingsPages = [
  ["general", "settings", "工作空间"],
  ["provider", "pulse", "模型与 API"],
  ["timers", "clock", "定时任务"],
  ["history", "pool", "历史记录"],
  ["preferences", "pref", "个人偏好"],
]
function selectSettings(page: string) {
  if (page === "provider") void mountProvider(panel, ask)
  const current = settingsPages.some(([id]) => id === page) ? page : "general"
  panel.querySelectorAll<HTMLElement>("[data-section]").forEach((p) => {
    p.hidden = p.dataset.section !== current
  })
  panel.querySelectorAll<HTMLButtonElement>('[data-act="settingTab"]').forEach((b) => {
    b.setAttribute("aria-pressed", String(b.dataset.id === current))
  })
}
import { desktopFiles as nativeWindow } from "./studio"
nativeWindow()?.addEventListener?.("message",({data})=>{
  if(data?.type!=="workspace-picked" || typeof data.path!=="string" || !data.path)return
  const field=document.querySelector<HTMLInputElement>("dialog[open] #workform input")
  if(field){field.value=data.path;field.focus();field.setSelectionRange(field.value.length,field.value.length);return}
  if(data.path!==state.workspace)void command("workspace",{text:data.path}).then(()=>notify("工作目录已更新")).catch(notify)
})
function settings(page = "general") {
  const prefs = Object.entries(state.preferences)
    .map(
      ([key, values]) =>
        `<div class="settingRow"><div>${esc(preferenceName(key))}<br><small>${values.map(esc).join("<br>")}</small></div>${button("forget", "移除", key)}</div>`,
    )
    .join("")
  const days = (state.days ?? [])
    .map((d) => button("recall", esc(d) + "　临时载入", d, "row"))
    .join("")
  open(
    "本机设置",
    `<div class="settings">
 <nav aria-label="本机设置">${settingsPages.map(([id,glyph,title]) => button("settingTab",icon(glyph)+title,id)).join("")}</nav>
 ${providerSection}
 <section data-section="general">
 ${button("settingTab",icon("pulse")+"模型与 API · "+esc(state.model),"provider","row")}
 ${stationView().device?.networkSetup ? button("desktopNetwork",icon("nodes")+"灯塔与子网","network","row") : ""}
 <b>${icon("folder")}工作目录</b><form id="workform"><input aria-label="工作目录" name="path" required value="${esc(state.workspace)}">${nativeWindow()?'<button type="button" data-act="chooseWorkspace">浏览…</button>':""}<button class="primary">应用</button></form>
 <small>新文件默认存入工作目录下的任务文件夹。切换目录会保留历史并暂停原目录的持续任务。</small>
 <b><label for="axonLimit">Axon 并行数量</label></b>
 <form id="axonform"><input id="axonLimit" name="axonLimit" type="number" inputmode="numeric" min="1" step="1" placeholder="不限" value="${state.axonLimit || ""}"><button type="button" data-act="unlimitAxon">不限</button><button class="primary">应用</button></form>
 <small>本机任务、司南和蜂群共用。留空不限，满载时自动排队。调低后已运行的任务继续，前台对话不占名额。</small>
 ${contextWindowForm()}
 </section>
 <section data-section="history" hidden>
 <b>${icon("pool")}历史记录</b><small>已用 ${mb(state.used)} · 含工作版本、对话与暂存</small><progress max="${state.limit}" value="${state.used}"></progress>
 <form id="limitform"><label for="capacity">容量上限（MiB）</label><input type="number" min="1" max="1048576" required name="limit" id="capacity" value="${state.limit / 1048576}"><button class="primary">更新</button></form>
 <small>用量每增加上限的 25% 提醒一次。超过上限的 125% 时会自动清理很少使用的旧记录。降低容量上限也会触发清理。</small>
 ${button("review", "查看清理建议")}
 <details><summary>暂存对话 · ${state.days?.length ?? 0} 天</summary>${days || "<small>三天前的对话会在每天零点转入这里。</small>"}</details>
 </section>
 <section data-section="timers" hidden>
 <b>${icon("clock")}定时任务</b><div id="schedules">${scheduleRows()}</div>
 <div class="scheduleActions">${button("example", icon("plus") + "新建提醒", "timer")}${button("example", icon("sync") + "创建持续任务", "relay")}</div>
 <small>在对话中填写时间和目标。持续任务会定期核对进度，完成后自动停止。</small>
 </section>
 <section data-section="preferences" hidden>
 <b>${icon("pref")}偏好</b>${prefs || "<small>你确认过的习惯会按适用对象显示在这里。</small>"}
 </section>
 </div>`,
    "settings",
  )
  selectSettings(page)
}
function localDate(at: number) {
  const d = new Date(at)
  return [
    d.getFullYear(),
    String(d.getMonth() + 1).padStart(2, "0"),
    String(d.getDate()).padStart(2, "0"),
  ].join("-")
}
let detailID = ""
function unresolved(s?: Strength) {
  return !!(s?.survived?.length || s?.inconclusive?.length)
}
function challenges(s?: Strength, before = false) {
  if (!s) return ""
  const groups = [
    ["检出", s.killed],
    ["未检出", s.survived],
    ["结果不明", s.inconclusive],
  ] as const
  const counted = groups.reduce((n, [, items]) => n + (items?.length ?? 0), 0)
  const label = before ? "独立补测前" : "反例检查"
  if (!counted) return `<small>${label} · 未匹配可自动检查的变异规则</small>`
  const summary = groups.map(([name, items]) => `${name} ${items?.length ?? 0}`).join(" · ")
  return `<details><summary>${label} · ${summary}</summary>
    <small>在独立副本中每次只改一处，使用同一套冻结测试。${s.truncated ? "本轮只检查前 8 个候选。" : ""}</small>
    <ol>${groups.map(([name, items]) => items?.map((item) => `<li><b>${name}</b> ${esc(item)}${s.detectedBy?.[item] ? `<small>${esc(s.detectedBy[item])}</small>` : ``}</li>`).join("") ?? "").join("")}</ol></details>`
}
function verification(v?: Verification, criteria?: Criterion[], title = "本轮实测") {
  if (!v) return ""
  const tests: Record<string, string> = {
    pass: "测试通过",
    fail: "测试失败",
    missing: "缺少测试",
    pending: "测试未运行",
    "compile-fail": "测试编译失败",
  }
  const status: Record<string, string> = {
    pass: "已满足",
    missing: "待补齐",
    superseded: "已替代",
  }
  const result = v.build === "pass" && v.test === "pass" && !unresolved(v.strength)
  const rows = (criteria ?? [])
    .map(
      (c) =>
        `<li><b>${c.id.startsWith("U") ? "补充" : "原始"} 需求 · ${status[c.status] ?? "待核对"}</b> ${esc(c.text)}${c.evidence ? `<small>${esc(c.evidence)}</small>` : ""}${c.verifiedBy?.length ? `<small>实测依据 · ${esc(c.verifiedBy.join("、"))}</small>` : ""}</li>`,
    )
    .join("")
  return `<details class="verification" data-ok="${result}"><summary>${esc(title)} · 编译${v.build === "pass" ? "通过" : "失败"} · ${tests[v.test] ?? "待检查"}${v.tests?.length ? `（通过 ${v.tests.length} 项）` : ""}</summary>
    <small>编译与测试用时 ${(v.millis / 1000).toFixed(2)} 秒</small>
    ${v.failedTests?.length ? `<small>失败用例 · ${esc(v.failedTests.join("、"))}</small>` : ""}
    ${challenges(v.before, true)}${challenges(v.strength)}
    ${rows ? `<ol>${rows}</ol>` : ""}${v.output ? `<pre>${esc(v.output)}</pre>` : ""}</details>`
}
function blueprint(plan?: Blueprint, check?: Verification) {
  if (!plan) return ""
  const kinds: Record<string, string> = {
    normal: "正常",
    boundary: "边界",
    invalid: "异常",
    integration: "跨模块",
  }
  const passed = new Set(check?.tests ?? [])
  const count = plan.cases.filter((c) => passed.has(c.name)).length
  return `<details class="verification blueprint" data-ok="${count === plan.cases.length && check?.test === "pass" && !unresolved(check.strength)}"><summary>自主验收 · ${plan.modules.length} 个模块 · ${plan.cases.length} 项用例${check ? " · 通过 " + count + " 项" : ""}${unresolved(check?.strength) ? " · 反例待核实" : ""}</summary>
  <small>第 ${plan.attempts} 次设计通过复核</small>
  ${plan.modules.map((m) => `<p><code>${esc(m.name)}</code> · ${esc(m.purpose)}</p>`).join("")}
  <ol>${plan.cases.map((c) => `<li><b>${esc(kinds[c.kind] ?? c.kind)} · ${esc(c.covers.join(" / "))}${passed.has(c.name) ? " · 已通过" : ""}</b><small>${esc(c.name)}</small>${esc(c.expect)}</li>`).join("")}</ol></details>`
}
function fallbackNotice(reason?: string) {
  return reason
    ? `<p role="status"><strong>已关闭并行处理</strong><br>命令将直接在本机运行，执行前需确认。</p>`
    : ""
}
function recoveryDetails(h: Receipt, round: number) {
  const modules = h.moduleChecks ?? []
  if (!modules.length) return ""
  const labels: Record<string, string> = {
    pass: "通过", fail: "断言失败", missing: "缺少自测", build: "构建失败",
    "compile-fail": "测试编译失败", pending: "待运行",
    new: "首次发现", persisting: "仍未解决", regressed: "修复后复发", resolved: "已解决", unverified: "待复验",
  }
  const passed = modules.filter((m) => m.status === "pass").length
  const rows = modules.map((m) => {
    const reused = m.checkedRound > 0 && m.checkedRound < round
    const source = reused ? `复用第 ${m.checkedRound} 轮` : m.checkedRound ? "本轮执行" : ""
    return `<li><b>${esc(m.module)} · ${esc(labels[m.status] ?? m.status)}</b>
      <small>${source}${m.tests?.length ? ` · 通过 ${m.tests.length} 项` : ""}</small>
      ${m.failed?.length ? `<small>失败用例 · ${esc(m.failed.join("、"))}</small>` : ""}
      ${m.detail ? `<pre>${esc(m.detail)}</pre>` : ""}</li>`
  })
  const issues = (h.findings ?? []).map((f) =>
    `<li><b>${esc(labels[f.state] ?? f.state)} · ${esc(f.key)}</b>
       <small>首见于第 ${Number(f.first)} 轮 · 共 ${Number(f.hits)} 轮</small>
       ${f.detail ? `<pre>${esc(f.detail)}</pre>` : ""}</li>`)
  const risks = (h.remainingRisks ?? []).map((r, i) =>
    `<small>第 ${i + 1} 次专项补测前 · 待核实 ${r.length} 项</small>`)
  return `<details class="verification" data-ok="${passed === modules.length}"><summary>模块自测 · ${passed}/${modules.length} 通过</summary><ol>${rows.join("")}</ol></details>
    ${issues.length || risks.length ? `<details class="verification" data-ok="${h.check?.test === "pass" && passed === modules.length && !unresolved(h.check?.strength)}"><summary>跨轮诊断</summary>${risks.join("")}<ol>${issues.join("")}</ol></details>` : ""}`
}
function receipts(history: Receipt[]) {
  return (
    blueprint(
      history
        .slice()
        .reverse()
        .find((h) => h.plan)?.plan,
      history.at(-1)?.check,
    ) +
    fallbackNotice(history.at(-1)?.fallback) +
    history
      .slice()
      .reverse()
      .map(
        (h, i) =>
          `<section class="round"><small>第 ${history.length - i} 轮 · ${esc(new Date(h.at).toLocaleString("zh-CN", { hour12: false }))}${h.failed ? " · 未完成" : ""}</small><p>${esc(h.step)}</p>
        ${h.members?.map((c) => `<details><summary>相关工作 · ${c.failed ? "待修正" : c.result ? "已交付" : "执行中"}</summary><p>${esc(c.step)}</p><p>${esc(c.result ?? "")}</p>${c.files?.length ? `<div class="receiptFiles">${c.files.map((f) => `<code>${esc(f)}</code>`).join("")}</div>` : ""}</details>`).join("") ?? ""}
        ${h.audit ? `<p>独立分析<br>${esc(h.audit.result ?? "分析中")}</p>` : ""}
        ${verification(h.check, h.criteria)}
        ${recoveryDetails(h, history.length - i)}
        ${verification(h.baseline, undefined, "初始实测")}
        ${(h.commands ?? []).map((c) => `<details class="verification" data-ok="${c.exit === 0 && !c.stale}"><summary>${c.sandbox ? esc((c.probe ? "探测" : c.review ? "验收" : "调试") + " · " + (c.directory ?? "") + " · ") : ""}${esc(c.command)} · exit ${c.exit}${c.stale ? " · 待重验" : ""}</summary><pre>${esc(c.log ?? "")}</pre></details>`).join("")}
        ${h.files?.length ? `<div class="receiptFiles"><small>已写入的文件</small>${h.files.map((path) => `<code>${esc(path)}</code>`).join("")}</div>` : ""}
        <div class="md">${md.render(h.result)}</div>${h.revision ? button("version", "从此版本继续", h.revision) : ""}</section>`,
      )
      .join("")
  )
}
function relayDetails(id: string) {
  const t = project(id),
    r = t?.relay
  if (!t || !r) {
    panel.close()
    return
  }
  detailID = id
  const a = workItems().find((a) => a.id === id)!
  const history = receipts(r.history ?? [])
  const next =
    a.status === "waiting"
      ? ` · 下次 ${new Date(t.next).toLocaleString("zh-CN", { hour12: false })}`
      : ""
  const buttons =
    button("steer", "补充要求", t.id) +
    (a.approval
      ? button("approval", "查看待确认操作", a.approval.id, "primary")
      : button(r.paused ? "resume" : "pause", r.paused ? "恢复" : "暂停", id)) +
    (a.status === "waiting" ? button("advance", "立即继续", id, "primary") : "") +
    button("cancel", "停止", id, "danger")
  open(
    "持续推进",
    `<div class="relay"><small>${esc(t.when)} · ${esc(statuses[a.status] ?? a.status)}${next}</small><p>${esc(t.goal)}</p>
  ${r.limit && r.limit <= 48 ? `<div class="roundBar" aria-label="已进行 ${r.round} 轮，最多 ${r.limit} 轮">${Array.from({ length: r.limit }, (_, i) => `<i class="${i < r.round ? "used" : ""}"></i>`).join("")}</div>` : ""}
  <small>已进行 ${r.round}${r.limit ? " / " + r.limit : ""} 轮</small>
  ${r.history?.at(-1)?.fallback ? "" : fallbackNotice(r.fallback)}
  ${r.acceptance ? `<p>验收目录 · <code>${esc(r.acceptance.dir)}</code></p>${r.history?.length ? "" : verification(r.acceptance.baseline, undefined, "初始实测")}` : ""}
  ${r.history?.length ? "" : blueprint(r.acceptance?.plan)}
  ${r.acceptance?.progress ? `<p role="status">${esc(r.acceptance.progress.split(" · 正在修正")[0])}</p>` : ""}
  ${r.reason ? `<p role="status">${esc(r.reason)}</p>` : ""}
  ${r.summary ? `<p>${esc(r.summary)}</p>` : ""}
  ${r.step ? `<p>${r.phase === "working" ? "当前" : "下一步"} · ${esc(r.step)}</p>` : ""}
  <div class="actions">${buttons}</div>${history}</div>`,
    "relay",
  )
}
function cacheMetrics(u: State["usage"]) {
  const hit = u.cacheHit ?? 0
  const total = hit + (u.cacheMiss ?? 0)
  const rate = total ? "已上报输入缓存命中 " + ((hit * 100) / total).toFixed(1) + "%" : "暂无输入缓存明细"
  const web = [u.webSearches ? `搜索 ${u.webSearches} 次` : "",u.webReads ? `网页读取 ${u.webReads} 次` : ""].filter(Boolean)
  return web.length ? rate+" · 已上报"+web.join("、") : rate
}
function activity() {
  const x = state
  const tasks = workItems().map(taskRow).join("")
  const revisions = (x.messages ?? [])
    .filter((m) => m.revision && !m.archived && !m.local)
    .slice(-8)
    .reverse()
    .map((m) => {
      const title = x.messages?.find((q) => q.id === m.replyTo)?.text ?? "从此版本继续"
      return button(
        "version",
        `<span>${esc(title)}</span><small>${esc(new Date(m.at).toLocaleString("zh-CN"))}</small>`,
        m.revision!,
        "row",
      )
    })
    .join("")
  open(
    "本机工作",
    `<div class="model">${icon("pulse")}<b>${esc(state.model)}</b>${button("settings","模型与 API","provider")}</div><p>${esc(state.workspace)}</p><small>累计 · ${x.usage.calls} 次请求 · ${x.usage.tokens.toLocaleString()} tokens</small><br><small>${cacheMetrics(x.usage)}</small><p>${tasks ? "进行中的工作" : "没有进行中的工作"}</p>${tasks}${revisions ? `<details><summary>近期工作记录</summary>${revisions}</details>` : ""}<small>云端模型会收到相关消息、图片和工具结果。本机文件读写自动执行，覆盖前保留备份。高风险命令另行确认。</small>`,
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
          refreshStation()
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
    if (!shell.local()) {
      shell.goHome()
      return
    }
    showHome = act === "home" && timeline.size > 0 && !showHome
    layout()
    input.focus({ preventScroll: true })
    return
  }
  if (act === "copy") {
    const msg = state.messages?.find((m) => m.id === id)
    if (!msg) return
    await navigator.clipboard.writeText(prose(summary(msg.text)))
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
    panel.close()
    if(id==="timer"){await command("newSchedule");scroll();return}
    if (input.value.trim() || draft().images.length) {
      if (id === "relay") notify("已保留输入内容，请先处理当前草稿。")
      input.focus()
      return
    }
    if (target) choose("")
    if (!["relay", "timer", "workspace"].includes(id)) return
    input.value = id === "relay"
      ? "每隔 10 分钟持续推进，最多 8 轮。目标是"
      : "查看当前工作目录"
    draft().text = input.value
    controls()
    input.focus()
    return
  }
  if (act === "settingTab") {
    selectSettings(id)
    return
  }
  if(act==="chooseWorkspace"){
    const bridge=nativeWindow()
    if(bridge)bridge.postMessage("choose-workspace:"+(document.querySelector<HTMLInputElement>("dialog[open] #workform input")?.value||state.workspace))
    else settings()
    return
  }
  if(act==="desktopNetwork"){location.assign("/setup");return}
  if (act === "settings") {
    settings(id)
    return
  }
  if (act==="changeTime") {
    const form=timeline.get(id)?.node.querySelector<HTMLFormElement>("form[data-schedule]")
    if(form){
      form.querySelector<HTMLElement>(".draftPreview")!.hidden=true
      form.querySelector<HTMLElement>(".draftEditor")!.hidden=false
      form.querySelector("input")?.focus()
    }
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
  if (act === "unlimitAxon") {
    const field = $("axonLimit") as HTMLInputElement
    field.value = ""
    field.focus()
    return
  }
  if (["review", "recall", "unschedule", "forget"].includes(act)) {
    if (
      (act === "unschedule" || act === "forget") &&
      !await ask(act === "forget" ? "移除这个对象的全部偏好？" : "停止后续定时执行？")
    )
      return
    await command(act, { target: id })
    if (act === "review" || act === "recall") {
      panel.close()
      scroll()
    } else if (act === "forget") settings("preferences")
    return
  }
  if (act === "activity") {
    activity()
    return
  }
  if (act === "receipts") {
    const rounds = state.messages?.find((m) => m.id === id)?.rounds
    if (rounds) open("工作记录", `<div class="relay">${receipts(rounds)}</div>`, "receipts")
    return
  }
  if (act === "relay") {
    relayDetails(id)
    return
  }
  if (act === "recentFile") {
    const file = recentFiles.get(id)
    if (!file || recentRoot !== state.workspace) throw Error("请选择工作目录中的原文件")
    await studio.open(file)
    return
  }
  if (act === "docRemove" && !busy) {
    pendingFiles.splice(Number(id), 1)
    thumbnails()
    return
  }
  if (act === "docView") {
    await studio.open(pendingFiles[Number(id)].file)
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
    if (target) choose("")
    input.value = `从版本 ${id.slice(0, 12)} 继续，${input.value}`
    draft().text = input.value
    controls()
    input.focus()
    return
  }
  if (act === "approval") {
    {
      const s = state
      const a = s.tasks?.find((a) => a.approval?.id === id)
      if (!a?.approval) return
      ticket = { task: a.id, id }
      const item = a.approval
      open(
        "确认本次操作",
        `<p>${esc(taskTitle(a.goal))}</p><p>${esc(prose(item.reason))}</p><small>${esc(state.workspace)}</small><pre>${esc(item.preview)}</pre><div class="actions">${button("reject", "拒绝并停止")}${button("approve", "仅同意这一次", "", "primary")}</div>`,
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
  if (["pause", "resume", "cancel", "advance"].includes(act)) {
    const a = workItems().find((a) => a.request === id)
    if (!a) throw Error("这项工作已结束")
    await command(act, { target: a.id, request: id })
  }
}
document.addEventListener("submit", (ev) => {
  const form = ev.target as HTMLFormElement
  if (form.id === "compose" || form.method === "dialog") return
  ev.preventDefault()
  const data = new FormData(form)
  const go = async () => {
    if(form.dataset.schedule) {
      const period=String(data.get("period"))
      const interval=String(data.get("duration"))+data.get("unit")
      const request=period==="延时一次"?interval+"后":period==="每隔"?"每隔"+interval:period==="保留原时间"?"":(period==="指定日期"?data.get("date"):period)+" "+data.get("clock")
      await command("editSchedule",{target:form.dataset.schedule,text:data.get("goal"),request})
      scroll()
      return
    }
    if (form.dataset.message) {
      await command("answer", {
        target: form.dataset.message,
        text: data.get("response") ?? data.getAll("choice").join(","),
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
    if (form.id === "axonform") {
      const axonLimit = Number(data.get("axonLimit"))
      if (!Number.isSafeInteger(axonLimit) || axonLimit < 0) throw Error("请输入正整数，留空表示不限")
      await command("axonLimit", { axonLimit })
      panel.close()
      notify(axonLimit ? `Axon 并行数量已设为 ${axonLimit}` : "Axon 并行数量不限")
      return
    }
    if (form.id === "contextform") {
      const contextTokens = Number(data.get("contextTokens"))
      if (!Number.isSafeInteger(contextTokens)) throw Error("请填写有效的整数")
      await command("contextWindow", { contextTokens })
      panel.close()
      notify(contextTokens ? "上下文窗口已更新" : "已恢复自动选择上下文窗口")
      return
    }
    if (form.id === "limitform") {
      const mib = Number(data.get("limit"))
      if (
        state.used >= mib * 1048576 * 1.25 &&
        !await ask("当前用量已超过新上限的 125%，可能立即清理很少使用的旧记录。确认调整？")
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
  if (!shell.local() || document.querySelector("dialog[open]")) return
  const files = Array.from(ev.clipboardData?.files ?? [])
  if (files.length) {
    ev.preventDefault()
    attachAll(files)
  }
})
document.addEventListener("dragover", (ev) => {
  ev.preventDefault()
  if (shell.local() && !document.querySelector("dialog[open]")) $("compose").classList.add("drag")
})
document.addEventListener("dragleave", () => $("compose").classList.remove("drag"))
document.addEventListener("drop", (ev) => {
  ev.preventDefault()
  $("compose").classList.remove("drag")
  if (shell.local() && !document.querySelector("dialog[open]")) attachAll(Array.from(ev.dataTransfer?.files ?? []))
})
picker.onchange = () => {
  void attach(Array.from(picker.files ?? []))
  picker.value = ""
}
$("firstPair").onclick=()=>showStation("pair")
$("firstCard").onclick=()=>{
  showStation("devices")
  devicePage("myCard")
}
setupStation(() => state?.model?.includes("本机无模型") ?? false, () => settings("provider"), id=>workItems().find(a=>a.request===id)?.status)
setupCoop(studio)
const shell = createShell({
  notify,
  run: action,
  reveal(id) {
    showHome = false
    layout()
    const node = timeline.get(id)?.node
    node?.scrollIntoView({ block: "center" })
    node?.querySelector<HTMLInputElement>("input")?.focus({ preventScroll: true })
  },
})
document.querySelector<HTMLButtonElement>('[data-ui="attach"]')!.onclick = () => {
  if (!busy && !uploading) documents.click()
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
    const root = state.workspace
    if(await shell.special(text,!request&&!pendingFiles.length&&!d.images.length)){
      if(input.value===text){d.text="";input.value=""}
      setWorkMode()
      await refresh()
      return
    }
    if(!request && state.model?.includes("本机无模型")){
      settings("provider")
      notify("消息和附件已保留，设置模型后可继续发送。")
      return
    }
    const paths = await uploadDocuments(root)
    await command(request ? "steer" : "chat", {
      text: paths.length
        ? [text, "附件已存入本机工作目录", ...paths].filter(Boolean).join("\n")
        : text,
      ...(paths.length && { attachmentRoot: root }),
      images: d.images,
      request,
      ...(!request && { work: { strict: strictWork.checked, parallel: parallelWork.checked } }),
    })
    setWorkMode()
    if (request && request === target && input.value === text) {
      target = ""
      tasks()
    }
    d.images = []
    pendingFiles.length = 0
    if (input.value === text) {
      d.text = ""
      input.value = ""
    }
    thumbnails()
    scroll()
    if (shell.local()) input.focus()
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
events.addEventListener("invitation", () => document.dispatchEvent(new Event("coopinvitation")))
events.addEventListener("open", () => document.dispatchEvent(new Event("cooprequest")))
events.addEventListener("preview", (ev) => {
  preview = JSON.parse(ev.data)
  partial()
})
events.onerror = () => {
  online = false
  controls()
}
controls()
