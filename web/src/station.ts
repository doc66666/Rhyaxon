import { taskTitle, prose, summary, identity, userNotice } from "./presentation"
import { showReport, type Review } from "./lab-review"
import { pairing } from "./pairing"
import { ask } from "./confirm"
import { icon } from "./art"
import { drawTaskMap, type TaskMap } from "./task-map"

type Step = { stepId: string; attemptId: string; state: string }
type Mark = { author: string; stepId: string; kind: string; text: string; at: number }
type Flow = {
  taskId: string
  phase: string
  round: number
  revision: number
  planVersion: number
  steps: Step[]
  workers: Record<string, string>
  links: Record<string, string[]>
  marks?: Mark[]
  updated: number
}
type Probe = {
  kind?: string
  unit?: string
  sample?: string
  ref: string
  source: string
  online: boolean
  busy: boolean
  checkedAt: number
  lastValidAt?: number
  viewOnly: boolean
}
type Sample = { sample_id?: string; value: number | null; source: string; observedAt?: string }
type Preview = { id: string; recipient: string; csv: string; sha256: string; until: string }
type Profile = {
  capabilityIds?: string[]
  displayName?: string
  role?: string
  description?: string
  profileVersion?: number
  material?: string
  peerReads?: boolean
  devices?: Probe[]
  node: string
  subject: string
  fingerprint: string
  cpu: number
  slots: number
  tools: string[]
  tags?: string[]
  arch: string
  os: string
  files?: unknown[]
}
type Peer = { chatEpoch?: string; chatVersion?: number; nodeVersion?: number; incoming?: number; readCount?:number; subject?: string; node: string; online: boolean; route: string; observedAt?: number; connected?: boolean; tier?: string; shares?: Share[] }
type Share = {
  project?: boolean
  boundTask?: string
  id: string
  kind: "task" | "screen" | "file" | "profile" | "plan" | "swarm" | "sinan" | "intro"
  task: string
  peer: string
  guide?: boolean
  expires: string
  profile?: Profile
  artifact?: { bytes: number; sha256: string }
}
export type DeskNotice = { source: string; id: string; timer: string; title: string; at: number; read?: boolean; failed?: boolean }
type GPUDevice = { uuid:string; index:number; name:string; total:number; free:number; busy:number }
type VectorStatus = { enabled:boolean; gpu:boolean; supported:boolean; selected?:string; installing?:boolean; free?:number; batch?:number; device?:string; providers:number; indexed:number; pending:number; total:number; info?:string }
export type DeskIndex = { knowledge?: Omit<import("./partners").Knowledge,"adoptedBy">[]; experience?:string[]; vectors?:VectorStatus; node: string; peers: { node: string; name?: string; online: boolean; allowed: boolean; labReview?: boolean; chat?:boolean; routes?:boolean; hints?:string[]; embedding?:boolean; slots: number }[] | null; choice: { node:string; version:number }; notices: DeskNotice[] | null }
type Plan = {
  paused?: boolean
  parent?: string
  home?: string
  former?: string
  term?: number
  creator?: string
  coordinator?: string
  generation?: number
  previous?: string
  assignments?: Record<string,{version:number;name:string;role:string}>
  swarm?: boolean
  editable?: boolean
  pendingStep?: string
  takeovers?: { step: string; from: string; to: string; revision: number; at: number; reason?: string; returned?: number }[]
  resumable?: boolean
  awaitingAccess?: boolean
  project?: boolean
  folder?: string
  checks?: string[]
  revision?: number
  round?: number
  required?: Record<string, number>
  applied?: Record<string, number>
  changes?: { revision: number; text: string; affected: string[]; author?: string; origin?: string }[]
  targets?: Record<string, string>
  id: string
  goal: string
  phase: string
  updated: number
  answer: string
  steps: { id: string; node: string; check: string; depends: string[] | null }[] | null
  partial?: Record<string, string>
  state: Record<string, string>
  events: string[] | null
}
type Device = {
  desk?: DeskIndex
  managed?: boolean
  plans?: Plan[] | null
  guides?: { collection: string; current: string }
  resources: Profile
  node: string
  enabled: boolean
  shares: Share[]
  flows: Flow[] | null
}
type View = { flow: Flow; peer: string; share?: Share; plan?: Plan }
const el = (id: string) => document.getElementById(id)!
const box = (id: string) => el(id) as HTMLTextAreaElement
const sel = (id: string) => el(id) as HTMLSelectElement
const dlg = () => el("station") as HTMLDialogElement
const label: Record<string, string> = {
  intro: "允许介绍",
  planning: "正在分工",
  blocked: "遇到阻碍",
  recovering: "查询回执",
  stale: "等待同步",
  uncertain: "待核对",
  running: "执行中",
  working: "协作中",
  ready: "就绪",
  review: "复核",
  verify: "编译与测试",
  queued: "排队",
  waiting: "等待",
  approval: "待确认",
  completed: "已完成",
  paused: "已暂停",
  failed: "未完成",
  cancelled: "已取消",
  accepted: "恢复中",
  conflict: "协调中",
  plan: "规划",
  sinan: "司南任务",
  report: "汇总",
  ruling: "确认要求",
  implementation: "交付",
  task: "执行",
  dispatch: "准备",
  result: "交付结果",
  contract: "接口",
  tests: "测试",
  screen: "屏幕",
  profile: "能力档案",
  file: "文件",
}
const title = (s: string) => (Object.hasOwn(label, s) ? label[s] : s)
const stepTitle = (s: string, i: number) =>
  s.startsWith("member/") ? "工作项 " + (i + 1) : s.startsWith("module/") ? taskTitle(s.slice(7),"工作项 "+(i+1)) : taskTitle(title(s),"工作项 "+(i+1))
const esc = (s: unknown) =>
  String(s ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll('"', "&quot;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
const note = (s: string) => {
  el("stationStatus").textContent = userNotice(s)
}
async function json<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}
const call = <T = unknown>(op: string, data: object = {}) =>
  json<T>("/api/station", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ op, ...data }),
  })
const upload = (path: string, data: Blob) =>
  json<Share>("/api/station/" + path, {
    method: "POST",
    body: data,
    headers: { "Content-Type": "application/octet-stream" },
  })
function on(id: string, fn: () => unknown) {
  el(id).onclick = () => {
    void Promise.resolve()
      .then(fn)
      .catch((err) => note(err.message))
  }
}
let device: Device,
  remote: View[] = [],
  peers: Peer[] = [],
  chatMirrors: Peer[] = [],
  offers: { peer: string; share: Share }[] = []
let current = "",
  selected = "",
  sig = "",
  pinned: View | undefined
let lastPoll = 0
let snapshotStale = false
let polling = false,
  refreshing = false,
  pending = false,
  epoch = 0
const key = (v: View) => JSON.stringify([v.peer, v.flow.taskId])
const all = (): View[] => [...(device?.flows ?? []).map((flow) => ({ flow, peer: "" })), ...planViews(), ...remote]
const active = () => all().find((v) => key(v) === current)
const stamp = (ms: number) => new Date(ms).toLocaleTimeString("zh-CN", { hour12: false })
function replace(id: string, html: string) {
  if (el(id).dataset.last === html) return
  el(id).innerHTML = html
  el(id).dataset.last = html
}
function options(id: string, values: string[]) {
  const x = sel(id),
    prev = x.value
  replace(id, values.map((v) => `<option value="${esc(v)}">${esc(id==="shareFlow" ? taskTitle(device.plans?.find(p=>p.id===v)?.goal || v,"任务 "+(values.indexOf(v)+1)) : deviceLabel(v))}</option>`).join(""))
  if (values.includes(prev)) x.value = prev
}
export function phaseIcon(state: string) {
  const symbol =
    state === "completed"
      ? "check"
      : state === "paused"
        ? "pause"
        : state === "failed" || state === "cancelled"
          ? "close"
          : ""
  return `<i class="phase" data-phase="${esc(state)}" aria-hidden="true">${symbol ? icon(symbol) : ""}</i>`
}
// Swarm step suffixes come from the runtime ledger. A resume can be a
// single-device continuation as well as a join after parallel work.
function stepName(v: View, i: number) {
  const id = v.flow.steps[i].stepId
  if (!v.plan?.swarm) return stepTitle(id,i)
  if (id === "1") return "首台接单"
  if (id.endsWith(".h")) return "接力处理"
  if (id.endsWith(".r")) return v.flow.links[id]?.length > 1 ? "汇合处理" : "接续处理"
  return "协助处理"
}
const deviceLabel = (node:string) => {
  if (node === device?.node) return device.resources.displayName || "本机"
  const name = device?.desk?.peers?.find(p=>p.node===node)?.name
  if (name) return name
  const id = node.split("/").pop()!
  return /^d-[a-f0-9]{32}$/.test(id) ? "设备 "+id.slice(-6) : id
}
export const flowMode = (v: View) =>
  (v.plan?.parent ? "跨子网分支 · " : "") + (v.plan?.swarm ? "蜂群" : v.plan ? "司南计划" : v.peer ? "共享任务" : "本机任务")
export const flowPhase = (v: View) => {
  if (snapshotStale && !["completed","failed","cancelled","blocked"].includes(v.flow.phase)) return "stale"
  return v.plan?.paused ? "paused" : v.flow.phase
}
export function taskMap(v: View): TaskMap {
  const {flow:f,plan} = v
  const phase = flowPhase(v)
  const stopped = ["completed","paused","blocked","cancelled","failed","recovering","uncertain","stale"].includes(phase)
  return {
    id:key(v),
    empty: plan?.swarm && phase==="running" ? "等待首台设备接单" : title(phase),
    points:f.steps.map((step,i) => {
      const id = step.stepId
      // Single-device flows have internal worker IDs, not device identities.
      const node = plan && typeof f.workers[id]==="string" ? f.workers[id] : v.peer || device?.node
      const actor = plan?.assignments?.[id]?.name || (node ? deviceLabel(node) : "待分配")
      const active = ["running","working","verify","review"].includes(step.state)
      const state = active ? stopped ? (phase==="completed" ? "waiting" : phase) : "running" : step.state
      const changed = plan?.takeovers?.some(t=>t.step===id)
      const rework = (plan?.applied?.[id] || 0)>0 && (plan?.required?.[id] || 1) > (plan?.applied?.[id] || 0)
      const status = state==="running" && rework ? "返工中" :
        state==="running" && changed ? "已接手" : title(active && stopped ? state : step.state)
      return {
        id, name:stepName(v,i), deps:f.links[id] ?? [], identity:node || id, actor, state, status,
        reassigned:changed, flagged:!!f.marks?.some(m=>m.stepId===id),
      }
    })
  }
}
async function chooseStep(id: string) {
  if (id === selected) return
  if (box("note").value && !await ask("切换步骤并清空未发送的批注？")) return
  selected = id
  box("note").value = ""
  pinned = undefined
  sig = ""
  draw()
}
function draw() {
  const views = all()
  if (!active() && !pinned) {
    current = views[0] ? key(views[0]) : ""
    selected = ""
  }
  replace(
    "flowList",
    views
      .map(
        (v) =>
          `<button aria-pressed="${key(v) === current}"><b>${esc(deviceLabel(v.peer || v.plan?.coordinator || device.node))} / ${esc(v.plan?.goal || taskTitle(v.flow.taskId))}</b><small>${esc(flowMode(v))} · ${esc(title(flowPhase(v)))} · ${stamp(v.flow.updated)}</small></button>`,
      )
      .join("") || "<p>暂无任务</p>",
  )
  el("flowList")
    .querySelectorAll("button")
    .forEach(
      (btn, i) =>
        (btn.onclick = async () => {
          if (current === key(views[i])) return
          if (box("note").value && !await ask("切换任务并清空未发送的批注？")) return
          current = key(views[i])
          selected = ""
          pinned = undefined
          box("note").value = ""
          draw()
        }),
    )
  const v = active()
  el("annotation").hidden = !v
  if (!v) {
    el("diagram").replaceChildren()
    sig = ""
    el("flowTitle").textContent = pinned
      ? "连接已断开，草稿仍保留"
      : "从对话发起工作后，在这里观察进度和补充要求。"
    return
  }
  const f = v.flow
  const s =
    f.steps.find((s) => s.stepId === selected) ??
    f.steps.find((s) => s.state === "running") ??
    f.steps[0]
  if (!s) {
    sig = ""
    el("diagram").replaceChildren()
    el("annotation").hidden = true
    el("flowTitle").textContent = [v.plan?.goal || taskTitle(f.taskId), title(f.phase)].join(" · ")
    return
  }
  selected = s.stepId
  const next = JSON.stringify([current, selected, f.revision, v.share?.id, s.attemptId, v.plan?.editable, v.plan?.pendingStep, flowPhase(v),f.steps])
  if (next === sig) return
  sig = next
  el("flowTitle").textContent =
    `${taskTitle(f.taskId)} · ${title(f.phase)}　 第 ${f.round} 轮　版本 ${f.planVersion}.${f.revision}`
  const map = taskMap(v)
  drawTaskMap(el("diagram"),map,chooseStep,selected)
  const point = map.points[f.steps.indexOf(s)]
  el("selection").textContent = point.name + " · " + point.status
  const plan = v.plan
  const canEdit = !!plan?.editable && (!v.peer || !!v.share?.guide)
  const live = !!s.attemptId && s.state === "running"
  const canRedo = !plan?.swarm && (s.state === "queued" || s.state === "completed")
  el("handoff").hidden = !plan
  el("pin").hidden = el("saveNote").hidden = !!plan
  const canExtend =
    canEdit &&
    !plan?.swarm &&
    (f.phase === "completed" ||
      (!plan?.project &&
        f.phase === "running" &&
        ["queued", "running", "recovering", "completed"].includes(s.state)))
  el("extendStep").hidden = !canExtend
  el("guide").hidden = !!plan && !(canEdit && (live || canRedo))
  box("note").hidden = el("guide").hidden && !canExtend
  el("guide").textContent = !plan ? "发送引导" : live ? "补充给当前步骤" : s.state === "queued" ? "修改待执行要求" : "从这里重做"
  box("note").placeholder = plan?.swarm ? "补充给正在工作的设备" : plan ? "写下本环节的新要求，司南会同步相关下游" : "记录判断，或把补充要求交给当前任务"
  if (plan) {
    const step = plan.steps?.find((x) => x.id === selected)
    const deps = step?.depends || []
    const downstream = (plan.steps || []).filter((x) => x.depends?.includes(selected))
    const result = plan.partial?.[selected]
    const info = (label: string, text: string) => `<p><small>${esc(label)}　</small>${esc(summary(text))}</p>`
    el("flowTitle").textContent = `${flowMode(v)} · ${plan.goal} · ${deviceLabel(v.peer || plan.coordinator || device.node)} · 第 ${f.round} 轮 · v${f.planVersion} · ${title(flowPhase(v))}`
    el("handoff").innerHTML = [
      info("执行设备", step?.node ? deviceLabel(step.node) : "待定"),
      ...(plan.takeovers ?? [])
        .filter((change) => change.step === selected)
        .flatMap((change) => [
          info("司南改派", `${deviceLabel(change.from)} → ${deviceLabel(change.to)} · v${change.revision} · ${stamp(change.at)}`),
          change.reason ? info("分工依据", change.reason) : "",
          change.returned ? info("重连核对", `${deviceLabel(change.from)} · ${stamp(change.returned)} 已重连，原执行权已失效`) : "",
        ]),
      info("需求版本", `目标 v${plan.required?.[selected] ?? 1} · ${plan.applied?.[selected] ? "已交付 v" + plan.applied[selected] : title(s.state)}`),
      info("初始分工", step?.check || ""),
      ...deps.map((id) => info("来自 " + taskTitle(id,"前序步骤"), plan.partial?.[id] || title(plan.state[id]))),
      result ? info(s.state === "completed" ? "本步交付" : "上轮交付", result) : "",
      downstream.length ? info("交给", downstream.map((x) => taskTitle(x.id,"后续步骤") + " · " + deviceLabel(x.node) + "（" + title(plan.state[x.id]) + "）").join("、")) : "",
      ...(plan.changes || []).filter((c) => c.affected.includes(selected)).map((c) => info(`v${c.revision} · ${c.author ? identity(c.author) : "补充"}`, c.text)),
      plan.pendingStep ? info("等待接续", taskTitle(plan.pendingStep,"当前步骤") + "，先核对已接单的工作") :
        v.peer && !v.share?.guide ? info("只读", "此设备没有修改权限") :
        !canEdit ? info("当前进度", title(f.phase) + "，暂不可修改") : "",
    ].join("")
  }
  el("marks").innerHTML = (f.marks ?? [])
    .filter((m) => m.stepId === selected)
    .map(
      (m) =>
        `<p><small>${esc(m.author.startsWith("peer/") ? deviceLabel(m.author.slice(5)) : identity(m.author))} · ${stamp(m.at)} · ${m.kind === "guide" ? "引导" : m.kind === "mark" ? "标记" : "批注"}</small><br>${esc(m.text)}</p>`,
    )
    .join("")
  ;(el("guide") as HTMLButtonElement).disabled =
    plan ? !canEdit : !!(v.peer && !v.share?.guide) || ["completed", "failed", "cancelled"].includes(f.phase)
}
let sending = false
async function annotate(kind: string) {
  if (sending) return
  const v = active(),
    body = box("note").value.trim() || (kind === "mark" ? "需关注" : "")
  if (!v || !body) throw new Error("请填写内容并核对当前任务")
  const f = v.flow,
    s = f.steps.find((s) => s.stepId === selected)
  if (!s) throw new Error("该步骤已变化")
  if (
    pinned &&
    ((v.plan ? pinned.plan?.revision !== v.plan.revision || pinned.plan?.targets?.[selected] !== v.plan.targets?.[selected] || pinned.plan?.state[selected] !== s.state : pinned.flow.revision !== f.revision) || pinned.share?.id !== v.share?.id || key(v) !== key(pinned))
  ) {
    pinned = v
    throw new Error("任务状态已变化，请核对后重新提交")
  }
  sending = true
  try {
    if (v.plan) {
      if (!v.plan.editable || (v.peer && !v.share?.guide)) throw new Error("当前没有修改权限")
      const action = kind === "continue" ? "continue" : s.attemptId ? "guide" : "redo"
      if (action === "redo" && s.state === "completed" && !await ask("重新执行「" + selected + "」和依赖它的步骤？其他分支的交付会保留。")) return
      await call("editPlan", {
        id: v.plan.id,
        peer: v.peer,
        share: v.share,
        payload: {
          id: crypto.randomUUID(),
          step: selected,
          revision: f.planVersion,
          kind: action,
          attempt: action === "guide" ? s.attemptId : undefined,
          text: body,
        },
      })
      if (current === key(v) && selected === s.stepId && box("note").value.trim() === body) {
        box("note").value = ""
        pinned = undefined
      }
      note("司南已收到修改要求")
      refreshStation()
      if (v.peer) void poll()
      return
    }
    await call("annotate", {
      peer: v.peer,
      share: v.share,
      intent: {
        taskId: f.taskId,
        stepId: s.stepId,
        attemptId: s.attemptId,
        planVersion: f.planVersion,
        expectedRevision: f.revision,
        kind,
        operationId: crypto.randomUUID(),
        data: body,
      },
    })
    box("note").value = ""
    pinned = undefined
    note(kind === "guide" ? "引导已交给当前任务" : "已记录")
    refreshStation()
  } finally {
    sending = false
  }
}
let capture: { id: string; stream: MediaStream } | undefined
async function binary(path: string, data: Blob) {
  return upload(path, data)
}
function stop() {
  const old = capture
  capture = undefined
  old?.stream.getTracks().forEach((t) => t.stop())
  el("screenStop").hidden = true
  el("shareScreen").textContent = "共享窗口"
  if (old) void call("revoke", { id: old.id }).catch(() => note("画面已停止发送，请核对共享状态"))
  refreshStation()
}
async function startScreen() {
  if (capture) {
    stop()
    return
  }
  const peer = sel("recipient").value
  if (!peer || !navigator.mediaDevices?.getDisplayMedia)
    throw new Error("请使用支持窗口共享的桌面浏览器并选择接收设备")
  const stream = await navigator.mediaDevices.getDisplayMedia({ video: true, audio: false })
  try {
    const video = document.createElement("video")
    video.muted = true
    video.srcObject = stream
    await video.play()
    const share = await call<Share>("screen", { peer })
    capture = { id: share.id, stream }
    el("screenStop").hidden = false
    el("shareScreen").textContent = "停止共享"
    stream.getVideoTracks()[0].onended = stop
    const canvas = document.createElement("canvas"),
      ctx = canvas.getContext("2d")!
    async function frame() {
      if (capture?.id !== share.id) return
      if (!stream.active || Date.parse(share.expires) < Date.now()) {
        stop()
        return
      }
      const start=performance.now()
      try {
        let blob:Blob|null=null
        for(const [width,quality] of [[1440,.8],[1152,.67],[896,.5],[640,.42]]) {
          const ratio = Math.min(width / video.videoWidth, width*.75 / video.videoHeight, 1)
          canvas.width = video.videoWidth * ratio
          canvas.height = video.videoHeight * ratio
          ctx.drawImage(video, 0, 0, canvas.width, canvas.height)
          blob=await new Promise<Blob | null>(ok=>canvas.toBlob(ok,"image/jpeg",quality))
          if(blob && blob.size<=192*1024)break
        }
        if(!blob || blob.size>192*1024)throw Error("无法生成共享预览")
        if (capture?.id !== share.id) return
        await binary("frame?id=" + encodeURIComponent(share.id), blob)
        setTimeout(frame, Math.max(300,(document.hidden ? 2200 : 1000) - (performance.now()-start)))
      } catch {
        if (capture?.id === share.id) {
          stop()
          note("共享已停止，请重新选择窗口")
        }
      }
    }
    void frame()
    refreshStation()
  } catch (err) {
    stream.getTracks().forEach((t) => t.stop())
    throw err
  }
}
export const probeStatus = (d: Probe) => {
  const age = Date.now() - d.checkedAt
  return !d.online || !Number.isFinite(age) || age < -5000 || age > 45000 ? "离线或状态过期" : d.busy ? "忙碌" : "在线"
}
export const probeName = (d: Probe) =>
  d.sample === "gpu-core" ? "显卡核心温度 · NVIDIA"
    : d.source === "simulated" ? (d.sample ?? "lab07.S3") + " · 模拟温度"
    : d.sample || d.kind || d.source || "外设"
const selectedProbe = () => {
  const point = sel("probePoint").value
  const alias = point === "gpu-core" ? point : "lab07." + point
  return device?.resources?.devices?.find((d) => (d.sample ?? "lab07.S3") === alias)
}
const shareGuide = () => el("includeGuide") as HTMLInputElement
const shareDirect = () => el("includeDirect") as HTMLInputElement
const optIn = () => el("includeProbe") as HTMLInputElement
let probeBinding = "",
  review: Review | undefined,
  preview: Preview | undefined
function renderProbe() {
  const picker = sel("probePoint")
  const gpu = device?.resources?.devices?.find((d) => d.sample === "gpu-core")
  const option = picker.querySelector('option[value="gpu-core"]')
  if (gpu && !option) picker.add(new Option(probeName(gpu), "gpu-core"))
  if (!gpu) option?.remove()
  const d = selectedProbe()
  const binding = JSON.stringify([d?.ref, sel("recipient").value])
  const material = device?.resources?.material
  el("guideOpt").hidden = !material
  if (el("materialName").textContent !== (material ?? "")) shareGuide().checked = false
  el("materialName").textContent = material ?? ""
  if (binding !== probeBinding) {
    shareGuide().checked = false
    shareDirect().checked = false
    optIn().checked = false
    el("probeValue").textContent = ""
    probeBinding = binding
    clearPreview()
  }
  el("labTransfer").hidden = !!labPeer || !review?.task || !!review.pending || !sel("recipient").value
  el("toggleProbe").textContent = d ? "移除模拟探头" : "启用模拟温度探头"
  el("toggleProbe").hidden = d?.sample === "gpu-core"
  el("probeLabel").textContent = d ? probeName(d) : ""
  if (!d || probeStatus(d) === "离线或状态过期") el("probeValue").textContent = ""
  for (const id of ["checkProbe", "readProbe", "probeOpt"]) el(id).hidden = !d
  ;(el("readProbe") as HTMLButtonElement).disabled = !d || probeStatus(d) !== "在线"
  ;(el("useProbe") as HTMLButtonElement).disabled =
    !d || probeStatus(d) !== "在线" || sel("probePoint").value !== "S3"
  el("probeInfo").textContent = d
    ? probeName(d) +
      " · " +
      probeStatus(d) +
      " · 检查于 " +
      stamp(d.checkedAt) +
      (d.lastValidAt ? " · 最近有效读取 " + stamp(d.lastValidAt) : " · 暂无有效读数")
    : "尚未启用，可手动录入补测值。"
}
function probeScope(peer: string) {
  const d = selectedProbe()
  return d && optIn().checked && probeBinding === JSON.stringify([d.ref, peer]) ? [d.ref] : []
}
function clearPreview() {
  preview = undefined
  el("labPreview").hidden = true
  el("labCSV").textContent = ""
}
let labPeer = "", labEpoch = 0, labBusy = false
const labOpen = () => dlg().open && (el("labPanel") as HTMLDetailsElement).open && !el("deviceBoard").hidden
function labSources() {
  const peers = device?.desk?.peers?.filter(p=>p.allowed) ?? []
  el("labSourceRow").hidden = !peers.length
  const name = (peer:string) => (peer === labPeer && review?.sourceName) || deviceLabel(peer)
  replace("labSource", '<option value="">本机</option>' + peers.map(p => `<option value="${esc(p.node)}">${esc(name(p.node))}</option>`).join(""))
  if (labPeer && !peers.some(p=>p.node===labPeer)) {
    resetLab("")
    el("labMessage").textContent = "工作台授权已失效，已清除上次查看的内容。"
  }
  sel("labSource").value = labPeer
  el("labGrants").hidden = !!labPeer || !review?.task || !peers.length
  replace("labGrants", "<small>本次运行期间，单独允许自己的设备查看并更正这份报告。</small>" + peers.map(p=>
    `<div class="row"><span>${esc(deviceLabel(p.node))}</span><button data-review-grant="${esc(p.node)}" data-enable="${!p.labReview}">${p.labReview?"撤回接续":"允许接续"}</button></div>`).join(""))
}
function resetLab(peer: string) {
  labEpoch++
  labBusy = false
  labPeer = peer
  review = undefined
  clearPreview()
  ;(el("manualSample") as HTMLInputElement).value = ""
  el("labMessage").textContent = ""
  el("labLocal").hidden = el("useProbe").hidden = !!peer
  for (const id of ["labEvidence","reviewStart","reviewChoice","reviseSample","labTransfer","labGrants"]) el(id).hidden = true
  for (const id of ["labRows","labBasis","reportSummary","labRule","labRecord","labCompare","proposalText"]) el(id).replaceChildren()
}
function renderReview(v: Review) {
  if (v.digest !== review?.digest || v.pending || v.rejections !== review?.rejections) clearPreview()
  review = v
  el("labMessage").textContent = ""
  showReport(v,labPeer ? v.sourceName || deviceLabel(labPeer) : "")
  labSources()
  renderProbe()
}
function bindLab() {
  const update = async (op: string, data: {payload?:{base?:string;ref?:string;value?:number}; id?:string} = {}, background = false) => {
    if (background && labBusy) return
    const peer = labPeer, seq = ++labEpoch
    labBusy = true
    if (!background && !review) el("labMessage").textContent = "正在读取报告…"
    try {
      const v = peer
        ? await call<Review & {unchanged?:boolean}>("desk.lab",{peer,payload:{action:op,version:review?.version,...data.payload}})
        : await call<Review & {unchanged?:boolean}>("lab07."+op,data)
      if (seq !== labEpoch || v.unchanged) return
      if (!background || JSON.stringify(v)!==JSON.stringify(review)) renderReview(v)
      if (op!=="status") refreshStation()
    } catch (error) {
      if (seq!==labEpoch) return
      resetLab(peer)
      el("labMessage").textContent = peer ? (op==="status"
        ? "暂时无法读取。请确认设备在线，双方已开启工作台，并在原设备上允许接续。"
        : "操作未核实。请刷新报告，核对最新版本和接续授权。") : userNotice(String(error))
    } finally {
      if (seq===labEpoch) labBusy=false
    }
  }
  const choose = () => {
    resetLab(sel("labSource").value)
    void update("status")
  }
  sel("labSource").onchange = choose
  el("labPanel").addEventListener("toggle", () => {
    if (labOpen()) choose()
    else resetLab(labPeer)
  })
  dlg().addEventListener("close", () => {
    if (labPeer) { resetLab(""); sel("labSource").value="" }
    ;(el("labPanel") as HTMLDetailsElement).open=false
  })
  setInterval(()=>{
    if (labOpen() && !document.hidden && review && (labPeer || review.pending || device?.desk?.peers?.some(p=>p.labReview)))
      void update("status",{},true)
  },5000)
  el("labGrants").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-review-grant]")
    if(!b)return
    const enable=b.dataset.enable==="true", peer=b.dataset.reviewGrant!
    if(enable && !await ask("允许“"+deviceLabel(peer)+"”查看、录入并确认这份报告的更正？重启原设备后需重新授权。"))return
    try {
      await call(enable?"desk.labAllow":"desk.labRevoke",{peer})
      refreshStation()
      if (!labPeer && labOpen()) {
        await update("status")
        if (review && !labPeer) el("labMessage").textContent = enable ? "已允许接续这份报告。" : "已撤回接续授权。"
      }
    } catch { note("授权未更新，请核对两端工作台权限。") }
  }
  sel("probePoint").addEventListener("change", renderProbe)
  sel("recipient").addEventListener("change", renderProbe)
  on("toggleProbe", async () => {
    const d = selectedProbe()
    if (d && !await ask("移除此探头？原有授权将无法再读取该探头。")) return
    await call(d ? "probe.remove" : "probe.register", { id: d?.ref ?? sel("probePoint").value })
    refreshStation()
  })
  on("checkProbe", async () => {
    try {
      await call("probe.check", { id: selectedProbe()?.ref })
    } finally {
      refreshStation()
    }
  })
  on("readProbe", async () => {
    const id = selectedProbe()?.ref
    el("probeValue").textContent = ""
    try {
      const x = await call<Sample>("probe.sample", { id })
      if (id && id === selectedProbe()?.ref)
        el("probeValue").textContent =
          (x.observedAt ? "显卡核心温度 · " + stamp(Date.parse(x.observedAt)) : "模拟读数 · " + x.sample_id) +
          " · " + (x.value == null ? "缺测" : x.value + " °C")
    } finally {
      refreshStation()
    }
  })
  on("previewLab", async () => {
    clearPreview()
    const recipient = sel("recipient").value
    const base = review?.digest
    const p = await call<Preview>("lab07.preview", { payload: { base, recipient } })
    if (labPeer || p.recipient !== sel("recipient").value || review?.digest !== base || review?.pending) return
    preview = p
    el("labTarget").textContent = "发送给 " + deviceLabel(p.recipient) + " · 预览有效至 " + stamp(Date.parse(p.until))
    el("labCSV").textContent = p.csv
    el("labPreview").hidden = false
  })
  on("sendLab", async () => {
    if (!preview || sel("recipient").value !== preview.recipient) return
    const id = preview.id
    clearPreview()
    await call("lab07.share", { id })
    note("已共享两行复核片段，可在授权列表中撤回。")
    refreshStation()
  })
  on("reviewStart", () => update("start"))
  on("reviewRefresh", () => update("status"))
  on("useProbe", () =>
    update("sample", { payload: { base: review?.digest, ref: selectedProbe()?.ref } }),
  )
  on("useManual", async () => {
    const input = el("manualSample") as HTMLInputElement
    if (!Number.isFinite(input.valueAsNumber)) throw new Error("请填写补测温度")
    const source = labPeer
    await update("manual", { payload: { base: review?.digest, value: input.valueAsNumber } })
    if (source === labPeer && review?.pending) input.value = ""
  })
  on("confirmSample", () => update("confirm", { id: review?.pending?.id }))
  on("rejectSample", () => update("reject", { id: review?.pending?.id }))
}
function describe(p: Profile) {
  return [
    p.displayName, p.role, p.description, p.profileVersion ? "档案 v" + p.profileVersion : "",
    identity(p.node),
    p.os + "/" + p.arch,
    p.cpu + " 线程",
    p.slots + " 个空闲任务位",
    p.tools?.join(" · "),
    p.tags?.join(" · "),
    p.capabilityIds?.length ? p.capabilityIds.length+" 项标准能力" : "",
    p.devices
      ?.map(
        (d) =>
          probeName(d) + " · " + probeStatus(d) + (d.viewOnly ? " · 仅查看" : ""),
      )
      .join("，"),
    p.files?.length ? p.files.length + " 份文件" : "",
  ]
    .filter(Boolean)
    .join("　")
}
const tagsOf = (id: string) =>
  box(id)
    .value.trim()
    .toLowerCase()
    .split(/[,，、\s]+/)
    .filter(Boolean)
type Card = {
  draft: {version:number; name:string; role:string; description:string; tags:string[]; tools:string[]}
  scan:string
  checked:number
  found:string[]
  resources:Profile
}
let card: Card | undefined
let editingCard = false
let profileTagsEdited = false
let openingCard = false
const selectedTools = () => Array.from(el("cardTools").querySelectorAll<HTMLInputElement>("input:checked"), item => item.value)
let cardRequest = 0
let savingCard = false
let proposalRevision = 0
function dismissProposal() {
  ++proposalRevision
  el("cardProposal").hidden = true
  if (el("cardStatus").dataset.proposal) {
    el("cardStatus").textContent = "已保留当前草稿。"
    delete el("cardStatus").dataset.proposal
  }
}
async function suggestCard() {
  const button = el("suggestCard") as HTMLButtonElement
  if (!card || button.disabled || !await ask("将把角色、分工说明和已登记的资料标识、外设摘要发给当前模型。没有专用资源时会提供系统配置和勾选的工具名。请先移除敏感内容。可能产生模型费用，继续吗？")) return
  dismissProposal()
  const revision = proposalRevision
  const status = el("cardStatus")
  status.dataset.proposal = "true"
  status.textContent = "正在生成建议，可以继续编辑。"
  button.disabled = true
  try {
    const payload = { scan: card.scan, version: card.draft.version, tools: selectedTools(),
      role: box("cardRole").value.trim(), description: box("cardDescription").value.trim() }
    const proposed = await call<Pick<Card["draft"], "role" | "description" | "tags">>("profile.suggest", { payload })
    if (revision !== proposalRevision) return
    el("cardProposalRole").textContent = proposed.role
    el("cardProposalText").textContent = proposed.description
    el("cardProposalTags").textContent = proposed.tags.join(" · ")
    el("cardProposal").hidden = false
    const existing = tagsOf("cardTags")
    const keepLabels = card.draft.version > 0 || existing.join(" ") !== (card.draft.tags ?? []).join(" ")
    const tags = [...new Set([...(keepLabels ? existing : []), ...proposed.tags])]
    status.textContent = keepLabels
      ? "填入草稿会替换角色和说明，保留已有标签并补充建议。请核对后再保存。"
      : "填入草稿会替换角色、说明和初始推荐标签。请核对后再保存。"
    el("applyProposal").onclick = () => {
      if (revision !== proposalRevision) return
      box("cardRole").value = proposed.role
      box("cardDescription").value = proposed.description
      box("cardTags").value = tags.join(" ")
      editingCard = true
      dismissProposal()
      status.textContent = "建议已填入，仍可修改。确认保存后生效。"
    }
  } catch (err) {
    if (revision === proposalRevision)
      status.textContent = "未生成建议，原稿已保留。" + (err instanceof Error ? err.message : "")
  } finally {
    button.disabled = false
  }
}
const cardEditor = () => el("cardEditor") as HTMLFieldSetElement
async function loadCard(scan = false, saved?: Card) {
  if (savingCard && !saved) return
  dismissProposal()
  const request = ++cardRequest
  const current = saved ?? await call<Card>(scan ? "profile.scan" : "profile.review")
  if (request !== cardRequest) return
  const previous = card
  const retain = !saved && editingCard && previous
  if (retain && previous.draft.version !== current.draft.version)
    throw Error("档案已在其他窗口更新。请先复制要保留的草稿，再还原最新版本。")
  const d = current.draft, p = current.resources
  const tools = retain ? selectedTools() : d.tools ?? []
  if (!retain) {
    box("cardName").value = d.name
    box("cardRole").value = d.role
    box("cardDescription").value = d.description
    box("cardTags").value = (d.tags ?? []).join(" ")
  }
  el("identityText").textContent = identity(p.node)
  el("cardFacts").textContent = [
    p.os + " / " + p.arch, p.cpu + " 线程", p.slots + " 个空闲任务位",
    p.material ? "已登记资料 " + p.material : "暂无登记资料",
    ...(p.devices?.length ? p.devices.map(d => (d.sample || d.source) + " · " + probeStatus(d)) : ["暂无登记外设"]), "扫描于 " + stamp(current.checked),
  ].join("　")
  el("cardTools").innerHTML = (current.found ?? []).map(name =>
    `<label><input type="checkbox" value="${esc(name)}" ${tools.includes(name) ? "checked" : ""}>${esc(name)}</label>`
  ).join("") || "未检测到可用工具"
  el("cardStatus").textContent = saved
    ? "档案 v" + d.version + " 已保存。已有分工和授权不变，新授权使用此版本。"
    : scan ? "已重新扫描。确认后保存修改。" : "可多次修改，确认前不会对外发布草稿。"
  card = current
  cardEditor().disabled = false
}
function bindCard() {
  el("myCard").addEventListener("input", () => { editingCard = true; dismissProposal() })
  on("suggestCard", suggestCard)
  on("dismissProposal", dismissProposal)
  el("profileTags").oninput = () => { profileTagsEdited = true }
  el("myCard").ontoggle = () => {
    if ((el("myCard") as HTMLDetailsElement).open)
      void loadCard().catch(err => note(err.message))
  }
  on("scanCard", async () => {
    cardEditor().disabled = true
    try { await loadCard(true) }
    finally { if (!savingCard) cardEditor().disabled = false }
  })
  on("resetCard", async () => { editingCard = false; await loadCard() })
  on("saveCard", async () => {
    if (!card) throw Error("请先读取本机档案")
    const draft = { version: card.draft.version, name: box("cardName").value.trim(), role: box("cardRole").value.trim(),
      description: box("cardDescription").value.trim(), tags: tagsOf("cardTags"), tools: selectedTools() }
    if (!draft.name || draft.tags.length > 24) throw Error("请填写设备名称，标签最多 24 个")
    dismissProposal()
    savingCard = true
    cardEditor().disabled = true
    ++cardRequest
    try {
      // Pairing in another window renews the scan. Reuse the new token only
      // when the identity, draft revision and offered tools are unchanged.
      const latest = await call<Card>("profile.review")
      if (latest.resources.fingerprint !== card.resources.fingerprint || latest.draft.version !== draft.version)
        throw Error("设备或档案版本已变化。请先复制草稿，再还原最新版本。")
      if (JSON.stringify(latest.found) !== JSON.stringify(card.found))
        throw Error("可用工具已变化。请重新扫描并确认，当前输入已保留。")
      const result = await call<Card>("profile.save", {payload:{draft, scan:latest.scan}})
      editingCard = false
      profileTagsEdited = false
      device.resources = result.resources
      await loadCard(false, result)
      refreshStation()
    } finally {
      savingCard = false
      cardEditor().disabled = false
    }
  })
}
function planViews(): View[] {
  return (device?.plans ?? []).map((plan) => planView(plan, ""))
}
function planView(plan: Plan, peer: string, share?: Share): View {
  const steps = plan.steps ?? []
  return {
    peer,
    share,
    plan,
    flow: {
      taskId: plan.id,
      phase: plan.phase,
      round: plan.round || 1,
      revision: plan.updated,
      planVersion: plan.revision || 1,
      updated: plan.updated,
      steps: steps.map((s) => ({
        stepId: s.id,
        attemptId: plan.targets?.[s.id] || "",
        state: plan.state[s.id] || "queued",
      })),
      workers: Object.fromEntries(steps.map((s) => [s.id, s.node])),
      links: Object.fromEntries(steps.map((s) => [s.id, s.depends ?? []])),
    },
  }
}
const deskName = (n:string) => n===device?.node ? "本机" : device?.desk?.peers?.find(x=>x.node===n)?.name || "设备 " + n.slice(-6)
let leaderOffers: typeof offers = [], offerOwner = "", nextOfferCheck = 0
function deskSettings(){
  const d = device.desk
  el("deskSettings").hidden = !device.managed || !d
  el("routeSettings").hidden = !device.managed || !d
  el("vectorSettings").hidden = !device.managed || !d?.vectors
  el("execScope").hidden = !device.enabled
  if(!d || !device.managed) return
  const list = d.peers ?? []
  el("routeSummary").textContent = d.experience?.join("、") || "本机还没有可分享的经验"
  ;(el("clearRoutes") as HTMLButtonElement).disabled = !d.experience?.length
  replace("routePermissions",list.map(p=>`<div class="row"><span>${esc(deskName(p.node))} · ${esc(p.routes ? p.hints?.join("、") || "本端已开启，暂无可用经验" : "未共享")}</span><button data-route-peer="${esc(p.node)}" data-enable="${!p.routes}">${p.routes ? "撤回共享" : "开启共享"}</button></div>`).join("") || "<p>先添加自己的设备</p>")
  const v = d.vectors
  if(v) {
    const summary = v.providers ? `${v.indexed && !v.pending ? "语义检索" : "基础检索"} · ${v.providers} 台 GPU 可用` : "基础检索"
    const progress = v.enabled ? `已索引 ${v.indexed}/${v.total}` + (v.pending ? ` · 待补 ${v.pending}` : "") : ""
    const card=v.device ? `${v.device} · 空闲 ${v.free} MiB · 每批最多 ${v.batch} 条` : ""
    el("embeddingInfo").textContent = [summary,card,progress,v.info].filter(Boolean).join(" · ")
    el("gpuLocal").hidden=!v.supported
    const gpu=sel("gpuDevice")
    if(gpu.dataset.saved!==(v.selected||"auto")){
      gpu.dataset.saved=v.selected||"auto"
      if(v.selected&&v.selected!=="auto"&&!Array.from(gpu.options).some(o=>o.value===v.selected))
        gpu.add(new Option("已指定显卡 · "+v.selected.slice(-6),v.selected))
      gpu.value=gpu.dataset.saved
    }
    gpu.disabled=v.gpu||!!v.installing
    el("gpuScan").toggleAttribute("disabled",!!v.installing)
    el("gpuSetup").toggleAttribute("disabled",v.gpu)
    el("gpuSetup").textContent=v.installing?"取消准备":"准备编码环境"
    el("gpuToggle").toggleAttribute("disabled",!!v.installing)
    el("gpuToggle").textContent = v.gpu ? "停用本机 GPU" : "启用本机 GPU"
    replace("vectorPermissions",list.map(p=>`<div class="row"><span>${esc(deskName(p.node))}</span><button data-vector-peer="${esc(p.node)}" data-enable="${!p.embedding}">${p.embedding ? "撤回共享" : "开启共享"}</button></div>`).join(""))
  }
  replace("deskPermissions",list.map(p=>`<div class="row"><span>${esc(deskName(p.node))} · ${p.online ? "在线" : "未确认在线"}</span><button data-desk-grant="${esc(p.node)}" data-enable="${!p.allowed}">${p.allowed ? "撤回工作台授权" : "开启工作台"}</button></div>`).join("") || "<p>先添加自己的设备</p>")
  replace("chatPermissions",list.map(p=>`<div class="row"><span>${esc(deskName(p.node))}</span><button data-chat-peer="${esc(p.node)}" data-enable="${!p.chat}">${p.chat ? "关闭私聊同步" : "开启私聊同步"}</button></div>`).join(""))
  const options = [device.node,...list.filter(p=>p.allowed).map(p=>p.node)]
  const leader=sel("leader"), prev=leader.value
  replace("leader",options.map(n=>`<option value="${esc(n)}">${esc(deskName(n))}</option>`).join(""))
  if(leader.dataset.version!==String(d.choice.version)||!options.includes(prev)){
    leader.value=d.choice.node
    leader.dataset.version=String(d.choice.version)
  } else leader.value=prev
  const candidate=list.filter(p=>p.allowed&&p.online&&p.slots>0).sort((a,b)=>b.slots-a.slots)[0]
  el("leaderHint").textContent = "当前司南 · " + deskName(d.choice.node) + "　更换只影响新计划，已有任务仍由原设备负责。" + (candidate && candidate.node!==d.choice.node ? " 可选空闲设备 · "+deskName(candidate.node) : "")
}
function issuerOffers(){
  const n=device.desk?.choice.node
  if(!n||n===device.node||swarmMode()) return offers
  if(offerOwner!==n){leaderOffers=[];offerOwner=n;nextOfferCheck=0}
  if(dlg().open && (el("planBoard") as HTMLDetailsElement).open && Date.now()>nextOfferCheck){
    nextOfferCheck=Date.now()+5000
    void call<typeof offers>("desk.offers",{peer:n}).then(rows=>{
      if(offerOwner===n){leaderOffers=rows??[];drawPlans()}
    }).catch(()=>{if(offerOwner===n){leaderOffers=[];note("司南暂不可用，请核对两端工作台授权与连接");drawPlans()}})
  }
  return leaderOffers
}
export async function stagePlan(goal:string,mode:string){
  const draft=box("planGoal")
  if(draft.value.trim()&&draft.value.trim()!==goal.trim()&&!await ask("替换未提交的计划草稿？"))return false
  draft.value=goal
  ;(el("planSwarm") as HTMLInputElement).checked=mode==="swarm"
  ;(el("planProject") as HTMLInputElement).checked=false
  ;(el("findByGoal") as HTMLInputElement).checked=mode==="plan"
  replace("planChoices","")
  showStation("plans")
  drawPlans()
  return true
}
const projectMode = () => (el("planProject") as HTMLInputElement).checked
const autoProject = () => projectMode() && (el("projectPool") as HTMLInputElement).checked
function projectEligible(peer: string, grant: Share) {
  return !!grant.profile?.tools?.some(x=>["python","node","go"].includes(x)) && (grant.profile?.subject === device.resources.subject || peers.some(p => p.node === peer && p.subject === device.resources.subject))
}
const swarmMode = () => (el("planSwarm") as HTMLInputElement).checked
const autoSwarm = () => swarmMode() && (el("swarmFind") as HTMLInputElement).checked
const autoText = () => !swarmMode() && !projectMode() && (el("findByGoal") as HTMLInputElement).checked
function chosenPeers() {
  return Array.from(
    el("planChoices").querySelectorAll<HTMLInputElement>("input:checked"),
    (i) => i.value,
  )
}
function syncSwarmEntry() {
  const peers = swarmMode() ? chosenPeers() : []
  const entry = sel("swarmEntry")
  const previous = entry.value
  replace(
    "swarmEntry",
    peers.map((id) => `<option value="${esc(id)}">${esc(id)}</option>`).join("") ||
      '<option value="">请先勾选设备</option>',
  )
  if (peers.includes(previous)) entry.value = previous
  entry.disabled = !peers.length
}
function planSteps(p: Plan) {
  return (p.steps ?? [])
    .map((s) => {
      const wanted = p.required?.[s.id] ?? 1
      const version = p.applied?.[s.id] === wanted ? "已交付" : "目标"
      const initial =
        wanted > 1
          ? `<details><summary>查看初始分工 · v1</summary><p>${esc(s.check)}</p></details>`
          : `<p>${esc(s.check)}</p>`
      const result =
        p.partial && Object.hasOwn(p.partial, s.id)
          ? `<details><summary>查看已交付内容</summary><p>${esc(prose(summary(p.partial[s.id])))}</p></details>`
          : ""
      const owner = p.assignments?.[s.id]
      const assigned = owner ? [owner.name, owner.role, "档案 v" + owner.version].filter(Boolean).join(" · ") : deviceLabel(s.node)
      return `<div class="row"><b title="${esc(deviceLabel(s.node))}">${esc(taskTitle(s.id,"工作步骤"))} · ${esc(assigned)} · ${esc(title(p.state[s.id] || "queued"))} · ${version} v${Number(wanted)}</b><button data-inspect="${esc(s.id)}">查看交接</button></div>${initial}${result}`
    })
    .join("")
}
function drawPlans() {
  el("planBoard").hidden = !device.enabled
  if (!device.enabled) return
  const swarm = swarmMode()
  el("swarmEntryRow").hidden = !swarm
  el("swarmFindOption").hidden = !swarm
  el("projectHint").hidden = !projectMode()
  el("poolOption").hidden = !projectMode()
  const remote = !!device.desk?.choice.node && device.desk.choice.node !== device.node
  const backups = device.desk?.peers?.filter(x=>x.allowed && x.node!==device.node) ?? []
  const backup = sel("projectBackup")
  const prior = backup.value
  replace("projectBackup", '<option value="">仅保存在本机</option>' + backups.map(x=>`<option value="${esc(x.node)}">${esc(deskName(x.node))}</option>`).join(""))
  if (backups.some(x=>x.node===prior)) backup.value = prior
  el("backupRow").hidden = !projectMode() || remote || !backups.length
  el("backupHint").hidden = !projectMode()
  el("backupHint").textContent = remote
    ? "本机保留工程进度，请保持在线。若司南离线，可在这里指定新司南接管。"
    : backups.length
      ? "选定备份设备后，请保持该设备在线。司南离线时，可从备份设备接管。"
      : "如需离线接管，请先与自己的另一台设备互相开启工作台。"
  el("findOption").hidden = swarm || projectMode()
  el("planChoices").hidden = autoText()
  el("planHint").textContent = autoSwarm()
    ? "首台设备可以独立完成。需要协作时，按能力查找本人已配对且单独授权蜂群的设备。"
    : swarm
    ? "请勾选同一用户下彼此配对、已单独授权的设备。首位设备按需咨询、委托或交接。仅支持文本、获准资料和授权测点。"
    : autoText()
    ? "直接写目标。先按能力查找，再核验同一用户下已配对设备的授权。邻居只收到查询标识。"
    : "选择已授权的设备。补充要求会同步到依赖该步骤的后续工作。"
  el("runPlan").textContent = swarm ? "启动蜂群" : "启动计划"
  el("planCost").textContent = swarm ? "由参与设备按需调用模型" : "会调用所选设备和本机的模型"
  const choices = el("planChoices")
  const checked = new Set(chosenPeers())
  el("planIssuer").textContent=swarm ? "从本机发起 · 设备按需接力" : "本次司南 · "+deskName(device.desk?.choice.node||device.node)
  const list = issuerOffers().filter(
    (o) =>
      o.share.kind === (swarm ? "swarm" : "plan") &&
      !!o.share.project === projectMode() &&
      !o.share.boundTask &&
      Date.parse(o.share.expires) > Date.now(),
  )
  replace(
    "planChoices",
    list
      .map(
        ({ peer, share }) =>
          `<label><input type="checkbox" value="${esc(peer)}"> ${esc(share.profile?.displayName || identity(peer))} <small>${esc([share.profile?.role, share.profile?.profileVersion ? "档案 v" + share.profile.profileVersion : "", share.profile?.displayName ? peer.slice(-6) : "", ...(share.profile?.tags ?? [])].filter(Boolean).join(" · "))} · ${share.profile?.slots ? "空闲 " + Number(share.profile.slots) : "忙碌"}${esc(share.profile?.devices?.map((d) => " · " + (d.sample ?? "lab07.S3") + " " + probeStatus(d) + (d.viewOnly ? "（仅查看）" : "")).join(""))}${share.profile?.material ? " · " + esc(share.profile.material) : ""}${share.profile?.peerReads ? " · 允许直取" : ""}</small></label>`,
      )
      .join("") ||
      "<small>暂无可选设备。请在协作设备的「能力档案与委托候选」中选择本机并授权相应类型的计划。</small>",
  )
  choices.querySelectorAll("input").forEach((i) => {
    i.disabled = autoProject()
    i.checked = autoProject()
      ? list.some(o => o.peer === i.value && projectEligible(o.peer, o.share))
      : checked.has(i.value)
  })
  syncSwarmEntry()
  const target = sel("planTarget")
  const prev = target.value
  const tasks = (device.plans ?? []).flatMap((p) =>
    (p.steps ?? [])
      .filter((s) => p.phase === "running" && p.state[s.id] === "running" && p.targets?.[s.id])
      .map(
        (s) =>
          `<option value="${esc(JSON.stringify([p.id, s.id, s.node, p.targets?.[s.id]]))}">${esc(p.goal.slice(0, 24))} · ${esc(s.id)} · ${esc(deviceLabel(s.node))}</option>`,
      ),
  )
  replace("planTarget", '<option value="">选择要补充的步骤</option>' + tasks.join(""))
  if (prev) target.value = prev
  el("planAdjust").hidden = !tasks.length && !box("planGuide").value
  replace(
    "planHistory",
    [...(device.plans ?? [])]
      .reverse()
      .map((p) => {
        const active = ["planning", "running", "review"].includes(p.phase)
        const transferable = !p.swarm && device.desk?.choice.node && device.desk.choice.node!==p.coordinator &&
          (p.project ? p.home===device.node && !!p.term && (p.phase==="running"||p.phase==="review"||p.phase==="blocked")
            : p.creator===device.node && (active || p.phase==="blocked"))
        const waiting = p.awaitingAccess && p.resumable
        const access = waiting ? '<button data-open-pair>前往配对</button>' : ""
        return `<article data-plan="${esc(p.id)}"><div class="row"><strong>${waiting ? "等待授权" : esc(title(p.phase))} · ${p.swarm ? "蜂群" : p.project ? "工程" : "文本"} v${Number(p.revision || 1)}</strong>${p.parent ? `<button data-co="job" data-id="${esc(p.parent)}">协作详情</button>` : active ? `${p.paused ? `<button data-resume="${esc(p.id)}">继续</button>` : `<button data-pause="${esc(p.id)}">暂停</button>`}<button data-stop="${esc(p.id)}">终止</button>` : p.resumable ? `${access}<button data-resume="${esc(p.id)}">${waiting ? "核验并继续" : "核对并继续"}</button>` : ""}</div>
      <small>${p.swarm ? "发起设备" : "司南"} · ${esc(deskName(p.coordinator || device.node))}　${p.creator ? "来自 "+esc(deskName(p.creator)) : ""}${p.former ? "　接管自 "+esc(deskName(p.former)) : ""}</small>${p.coordinator && p.coordinator!==device.node ? `<button data-full="${esc(p.id)}">查看完整结果</button>${transferable ? `<button data-handoff="${esc(p.id)}">${p.project ? "接管工程" : "交给当前司南"}</button>` : ""}` : ""}<p>${esc(p.goal)}</p>${(p.changes ?? []).map((c) => `<p>v${Number(c.revision)} · ${esc(c.text)}<br><small>同步范围　${esc(c.affected.join("、"))}</small></p>`).join("")}${planSteps(p)}
      ${(p.checks ?? []).map((log, i) => `<details><summary>第 ${i + 1} 轮集成 · ${esc(log.split("\n")[0])}</summary><pre>${esc(log)}</pre></details>`).join("")}
      <small>${(p.events ?? []).map(esc).join("　/　")}</small><p>${esc(prose(summary(p.answer||"")))}</p></article>`
      })
      .join(""),
  )
}
function peerLabel(p: Peer) {
  const shared = p.shares?.find(s => s.profile?.displayName && !s.boundTask && Date.parse(s.expires) > Date.now())
  if (shared?.profile?.displayName) return shared.profile.displayName + " · " + p.node.slice(-6)
  return /^u-[a-f0-9]{32}\/d-[a-f0-9]{32}$/.test(p.node) ? "设备 " + p.node.slice(-6) : p.node
}
function devices() {
  if (!device) return
  deskSettings()
  drawPlans()
  el("hostName").textContent = device.resources.displayName || identity(device.node)
  el("myCard").hidden = !device.enabled
  el("inviteOwn").hidden = !device.managed
  el("invite").textContent = device.managed ? "邀请其他用户" : "创建邀请"
  el("myCardTitle").textContent = "本机身份与能力 · " + (device.resources.profileVersion ? "v" + device.resources.profileVersion : "待确认")
  if (!profileTagsEdited && device.resources.profileVersion) box("profileTags").value = (device.resources.tags ?? []).join(" ")
  if (device.enabled && !openingCard && (location.hash === "#my-device" || (device.managed && !device.resources.profileVersion))) {
    openingCard = true
    if (location.hash === "#my-device") history.replaceState(null, "", location.pathname)
    showStation("devices")
    ;(el("myCard") as HTMLDetailsElement).open = true
  }
  el("connectHint").textContent = device.enabled
    ? "仅与已配对节点交换授权内容，窗口预览只读。"
    : "本机独立运行。启动网络节点后可配对其他设备。"
  el("pair").hidden = !device.enabled
  el("localResources").textContent = describe(device.resources)
  el("profileTools").hidden = !peers.length
  if(!peers.length)(el("extensionScope") as HTMLDetailsElement).open=false
  replace(
    "peers",
    peers
      .map(
        (p) =>
          `<button class="peer" data-peer="${esc(p.node)}" data-online="${p.online}" title="${esc(peerLabel(p))} · 仅刷新这台设备">${esc(peerLabel(p))} · ${peerState(p)}${p.observedAt ? " · " + stamp(p.observedAt) : ""}</button>`,
      )
      .join(""),
  )
  options(
    "recipient",
    peers.map((p) => p.node),
  )
  for (const item of Array.from(sel("recipient").options)) {
    const peer = peers.find(p => p.node === item.value)
    if (peer) { item.textContent = peerLabel(peer); item.title = peerLabel(peer) }
  }
  options(
    "shareFlow",
    [...(device.flows ?? []).map((f) => f.taskId), ...(device.plans ?? []).filter(p=>!p.coordinator || p.coordinator===device.node).map((p) => p.id)],
  )
  for (const entry of Array.from(sel("shareFlow").options)) {
    const p = device.plans?.find((p) => p.id === entry.value)
    if (p) {
      entry.value = p.id
      entry.textContent = "司南 · " + p.goal.slice(0, 42)
    }
  }
  labSources()
  renderProbe()
  el("sharing").hidden = !peers.length
  replace(
    "grants",
    device.shares
      .map(
        (v) =>
          `<div class="row">${v.kind === "task" ? "任务 " + esc(taskTitle(v.task)) : v.kind === "plan" || v.kind === "swarm" ? (v.kind === "swarm" ? "蜂群授权" : v.project ? "工程授权" : "计划授权") + (v.boundTask ? " · 已使用" : "") : title(v.kind)}${v.profile?.profileVersion ? " · 档案 v" + Number(v.profile.profileVersion) : ""} → ${esc(identity(v.peer))}${v.profile?.devices?.length ? (v.kind === "plan" || v.kind === "swarm" ? " · 可读取授权测点" : " · 仅查看探头状态") : ""}${v.profile?.material ? " · " + esc(v.profile.material) : ""}${v.profile?.peerReads ? " · 可直取" : ""} · 至 ${stamp(Date.parse(v.expires))}<button class="revokeGrant">撤回</button>${(v.profile?.devices ?? []).map((d) => `<button data-withdraw="${esc(v.id)}" data-ref="${esc(d.ref)}">撤回测点 ${esc(d.sample)}</button>`).join("")}</div>`,
      )
      .join(""),
  )
  el("grants")
    .querySelectorAll<HTMLButtonElement>("button[data-withdraw]")
    .forEach((btn) => {
      btn.onclick = () =>
        void call("probe.withdraw", { id: btn.dataset.withdraw, payload: { ref: btn.dataset.ref } })
          .then(refreshStation)
          .catch((e) => note(e.message))
    })
  el("grants")
    .querySelectorAll<HTMLButtonElement>("button.revokeGrant")
    .forEach(
      (btn, i) =>
        (btn.onclick = () => {
          const id = device.shares[i].id
          if (capture?.id === id) stop()
          else
            void call("revoke", { id })
              .then(refreshStation)
              .catch((e) => note(e.message))
        }),
    )
  const files = offers.filter((x) => x.share.kind === "file" && x.share.artifact)
  replace(
    "incoming",
    files
      .map(
        ({ peer, share: s }) =>
          `<div class="row">来自 ${esc(identity(peer))} · ${Number(s.artifact!.bytes)} 字节<button>接收并保存</button></div>`,
      )
      .join(""),
  )
  el("incoming")
    .querySelectorAll("button")
    .forEach(
      (btn, i) =>
        (btn.onclick = async () => {
          btn.disabled = true
          try {
            const url = URL.createObjectURL(await receiveFile(files[i].peer, files[i].share)),
              a = document.createElement("a")
            a.href = url
            a.download = "rhyaxon-" + files[i].share.artifact!.sha256.slice(0, 12) + ".bin"
            a.click()
            setTimeout(() => URL.revokeObjectURL(url), 30000)
            note("文件已校验并接收")
          } catch (e) {
            note(String(e))
          } finally {
            btn.disabled = false
          }
        }),
    )
}
export const peerState = (p: Peer) =>
  p.online && p.route === "relay" ? "经中继连接" :
  p.online && p.route === "direct" ? (p.connected ? "已直连" : "可直连") :
  p.route === "unknown" ? "待探测" : p.route === "stale" ? "观测已过期" : p.online ? "可连接" : "暂不可达"

export async function refreshPeer(peer: string) {
  if (!peer) return
  try {
    await call("refreshPeer", { peer })
  } finally {
    await poll()
  }
}

async function poll() {
  if (!device?.enabled || polling || document.hidden) return
  polling = true
  lastPoll = Date.now()
  const gen = epoch
  try {
    const { peers: list, mirrors,transfers:wire } = await call<{ peers: Peer[]; mirrors?: Peer[];transfers?:WireTransfer[] }>("network")
    const views: View[] = [],
      items: typeof offers = []
    const screens: { peer: string; data: string }[] = []
    await Promise.all(
      (list ?? [])
        .filter((p) => p.online)
        .map(async (p) => {
          const peer = p.node
          const shares = p.shares ?? []
          await Promise.all(
            shares
              .slice(0, 64)
              .map(async (share) => {
                if (share.peer !== device.node || !(Date.parse(share.expires) > Date.now())) return
                items.push({ peer, share })
                if (share.kind === "sinan") {
                  const p = await call<Plan>("planGraph", { peer, share })
                  if (p.id === share.task && p.steps?.length) views.push(planView(p, peer, share))
                } else if (share.kind === "task") {
                  const flow = await call<Flow>("flow", { peer, share })
                  if (
                    flow.taskId === share.task &&
                    Array.isArray(flow.steps) &&
                    flow.steps.length &&
                    flow.workers &&
                    flow.links
                  )
                    views.push({ peer, share, flow })
                } else if (
                  share.kind === "screen" &&
                  ((dlg().open && !el("deviceBoard").hidden) || viewScreen(peer))
                ) {
                  const data = await call<string>("preview", { peer, share })
                  if (typeof data === "string" && data.startsWith("/9j/")) screens.push({ peer, data })
                }
              })
              .map((p) => p.catch(() => {})),
          )
        })
        .map((p) => p.catch(() => {})),
    )
    if (gen !== epoch) return
    frames = new Map(screens.map((s) => [s.peer, s.data]))
    peers = list ?? []
    chatMirrors = mirrors ?? []
    wireTransfers=wire ?? []
    offers = items.sort((a, b) => a.share.id.localeCompare(b.share.id))
    remote = views.sort((a, b) => key(a).localeCompare(key(b)))
    devices()
    draw()
    el("screens").replaceChildren(
      ...screens.map(({ peer, data }) => {
        const fig = document.createElement("figure"),
          img = document.createElement("img"),
          cap = document.createElement("figcaption")
        img.src = "data:image/jpeg;base64," + data
        img.alt = peer
        cap.textContent = peer + " · 只读预览"
        fig.append(img, cap)
        return fig
      }),
    )
  } catch {
    el("screens").replaceChildren()
    remote = []
    offers = []
    frames.clear()
    peers = []
    chatMirrors = []
    devices()
    draw()
    note("连接中断，已清空远端视图")
  } finally {
    polling = false
    refreshWorkspace()
  }
}
export async function chooseLeader(peer:string, current:Device) {
  if (!peer || !current.desk) throw new Error("请先确认设备和工作台授权。")
  if (peer !== current.node) await call("desk.offers",{peer})
  await call("desk.choose",{peer,afterSeq:current.desk.choice.version})
  replace("planChoices","")
  refreshStation()
}

export function refreshStation() {
  if (refreshing) {
    pending = true
    return
  }
  refreshing = true
  void json<Device>("/api/flows")
    .then((data) => {
      snapshotStale = false
      device = data
      device.shares ??= []
      devices()
      draw()
      refreshWorkspace()
      if (!peers.length && Date.now() - lastPoll > 1400) void poll()
    })
    .catch(() => {
      epoch++
      peers = []
      chatMirrors = []
      offers = []
      remote = []
      frames.clear()
      snapshotStale = true
      note("同步失败")
      draw()
      refreshWorkspace()
    })
    .finally(() => {
      refreshing = false
      if (pending) {
        pending = false
        refreshStation()
      }
    })
}
export function setupStation() {
  const updatePair=pairing("pairData")
  bindCard()
  el("gpuScan").onclick=async()=>{
    try {
      const cards=await call<GPUDevice[]>("embedding.devices")
      const gpu=sel("gpuDevice"),prev=gpu.value
      gpu.replaceChildren(new Option("自动选择显卡","auto"),...cards.map(c=>
        new Option(`#${c.index} ${c.name} · 空闲 ${c.free}/${c.total} MiB · 负载 ${c.busy}%`,c.uuid)))
      if(prev!=="auto"&&!cards.some(c=>c.uuid===prev))gpu.add(new Option("已指定显卡暂不可用",prev))
      gpu.value=prev
      note(`检测到 ${cards.length} 张 NVIDIA 显卡`)
    }catch(err){note(String(err))}
  }
  el("gpuSetup").onclick=async()=>{
    const v=device.desk?.vectors
    if(!v||v.gpu)return
    if(!v.installing&&!await ask("检查并从 GitHub 和 Hugging Face 下载缺少的 CUDA 运行库、编码器和模型，最多约 1.5 GB。不会更改系统驱动或开启共享。"))return
    try{await call(v.installing?"embedding.cancel":"embedding.setup");refreshStation()}
    catch(err){note(String(err))}
  }
  el("gpuToggle").onclick=async()=>{
    const v=device.desk?.vectors
    if(!v)return
    try{await call(v.gpu?"embedding.stop":"embedding.start",v.gpu?{}:{id:sel("gpuDevice").value});refreshStation()}
    catch(err){note(String(err))}
  }
  el("clearRoutes").onclick=async()=>{
    if(!await ask("清除本机积累的能力发现经验？其他设备在同步后会移除这些提示。"))return
    try{await call("routes.clear");refreshStation();note("已清除本机经验")}catch(err){note(String(err))}
  }
  el("routePermissions").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-route-peer]")
    if(!b)return
    const enable=b.dataset.enable==="true",peer=b.dataset.routePeer
    if(enable&&!await ask("与这台自有设备共享最近七天找到的能力名称和时间？双方开启后生效。"))return
    try{await call(enable?"routes.allow":"routes.revoke",{peer});refreshStation();note(enable?"本端已开启，请确认对端也已开启":"已撤回共享")}catch(err){note(String(err))}
  }
  el("vectorPermissions").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-vector-peer]")
    if(!b)return
    const enable=b.dataset.enable==="true",peer=b.dataset.vectorPeer
    if(enable&&!await ask("允许与这台自有设备互用 GPU 编码？双方都开启后，编码设备会收到截短、经脱敏处理的查询、标题和标签，可能仍含个人信息。"))return
    try{await call(enable?"embedding.allow":"embedding.revoke",{peer});refreshStation();note(enable?"已授权，请确认对端也已开启":"已撤回共享")}
    catch(err){note(String(err))}
  }
  el("chatPermissions").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-chat-peer]")
    if(!b)return
    const enable=b.dataset.enable==="true",peer=b.dataset.chatPeer
    if(enable&&!await ask("与这台自有设备同步私聊历史、后续消息和附件，并允许相互转发私聊？双方都需开启。"))return
    try{
      await call(enable?"desk.chatAllow":"desk.chatRevoke",{peer})
      refreshStation()
      note(enable?"本机已开启私聊同步，请确认对端也已开启":"已关闭私聊同步")
    }catch(err){note(String(err))}
  }
  el("deskPermissions").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-desk-grant]")
    if(!b)return
    const enable=b.dataset.enable==="true",peer=b.dataset.deskGrant
    if(enable&&!await ask("允许这台同用户设备查看本机对话、结果、资源与偏好，并在本机发起和管理任务？双方都需要开启。"))return
    try{await call(enable?"desk.allow":"desk.revoke",{peer});refreshStation();note(enable?"本机已授权，请确认对端也已开启":"已撤回设备工作台授权")}
    catch(err){note(String(err))}
  }
  el("saveLeader").onclick=async()=>{
    const peer=sel("leader").value
    if(!peer||!device.desk)return
    try{
      await chooseLeader(peer,device)
      note("已指定司南，仅对新计划生效")
    }catch(err){note(String(err))}
  }
  const tab = (tasks: boolean) => {
    el("taskBoard").hidden = !tasks
    el("deviceBoard").hidden = tasks
    el("tasksTab").setAttribute("aria-pressed", String(tasks))
    el("devicesTab").setAttribute("aria-pressed", String(!tasks))
    if (tasks) el("screens").replaceChildren()
    else void poll()
  }
  on("stationOpen", () => showStation("tasks"))
  on("closeStation", () => dlg().close())
  dlg().onclose = () => {
    el("matches").replaceChildren()
    el("screens").replaceChildren()
    box("pairData").value = ""
  }
  on("tasksTab", () => tab(true))
  bindLab()
  on("devicesTab", () => tab(false))
  on("checkRuntime", async () => {
    await json("/api/command", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ op: "inspect" }),
    })
    dlg().close()
  })
  box("note").oninput = () => {
    if (!box("note").value) pinned = undefined
    else pinned ??= active()
  }
  on("pin", () => annotate("mark"))
  on("saveNote", () => annotate("note"))
  on("guide", () => annotate("guide"))
  on("extendStep", () => annotate("continue"))
  for (const op of ["invite", "inviteOwn", "accept", "complete"])
    on(op, async () => {
      let payload
      if(!op.startsWith("invite")){
        try{payload=JSON.parse(box("pairData").value)}
        catch{throw Error("请粘贴完整配对码，或导入二维码图片")}
        if(!(op==="accept"?payload?.inviter:payload?.accepter)?.node)throw Error(op==="accept"?"请使用对方的邀请":"请使用配对方发回的回执")
      }
      const other = payload?.inviter ?? payload?.accepter
      if (payload && !await ask("请在对端核对用户与设备身份。\n" + identity(other.node) +
        (device.managed && other?.subject === device.resources.subject ? "\n仅在两台设备均属于你时确认。" : ""))) return
      const value = await call(op, { payload })
      box("pairData").value = op === "complete" ? "" : JSON.stringify(value)
      updatePair()
      note(op === "complete" ? "设备已配对" : op === "inviteOwn" ? "请在自己的新设备上选择「加入已有子网」并粘贴邀请" : "请复制给配对方")
      if (payload) {
        if (!device.resources.profileVersion && op === "complete") (el("myCard") as HTMLDetailsElement).open = true
        if ((el("myCard") as HTMLDetailsElement).open) await loadCard()
        refreshStation()
      }
      void poll()
    })
  on("publishFlow", async () => {
    const peer = sel("recipient").value,
      task = sel("shareFlow").value,
      guide = (el("allowGuide") as HTMLInputElement).checked
    if (!peer || !task) throw new Error("请先选择设备和任务")
    const plan = device.plans?.find((p) => p.id === task)
    if (
      !await ask(
        plan ? `向 ${deviceLabel(peer)} 共享「${plan.goal.slice(0, 50)}」的目标、分工、修改记录和交接摘要 15 分钟？${guide ? "对方可触发修改、重做和续做，会使用模型额度。" : "对方只能查看。"}` : `向 ${deviceLabel(peer)} 共享 ${taskTitle(task)} 的步骤和批注 15 分钟？${guide ? "对方可发送指令，影响本机任务。" : "对方只能标记和批注。"}`,
      )
    )
      return
    await call(plan ? "sharePlan" : "share", { peer, task, guide })
    ;(el("allowGuide") as HTMLInputElement).checked = false
    refreshStation()
  })
  el("peers").addEventListener("click", (event) => {
    const peer = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-peer]")?.dataset.peer
    if (peer) void refreshPeer(peer).catch((e) => note(e.message))
  })
  let discoveryTimer = 0
  on("discover", async () => {
    const tags = tagsOf("discoverTags")
    if (!tags.length || tags.length > 8) throw Error("请输入 1 至 8 个能力标签")
    const kind = swarmMode() ? "swarm" : projectMode() ? "project" : "plan"
    const result = await call<{status: string; hints: {node: string; status: string; expires: number}[]}>("discover", {payload: {tags, kind, limit: 3}})
    const status: Record<string,string> = {
      ready: "已授权", needs_pairing: "需独立配对", needs_grant: "需单独授权",
      expired: "查询已过期", denied: "未获介绍许可", unreachable: "暂不可达", not_found: "当前范围未找到",
    }
    clearTimeout(discoveryTimer)
    const output = el("discoveryStatus")
    output.textContent = result.hints.map(h => deviceLabel(h.node) + " · " + status[h.status]).join("　") || status[result.status]
    if (result.hints.length) discoveryTimer = window.setTimeout(() => {
      output.textContent = "本次观测已过期，可重新查找"
    }, Math.min(30000, ...result.hints.map(h => h.expires - Date.now())))
    await poll()
  })
  on("allowIntro", async () => {
    const peer = sel("recipient").value, tags = tagsOf("profileTags")
    if (!peer || !tags.length || tags.length > 8) throw Error("请选择设备并填写 1 至 8 个标签")
    if (!await ask("允许 " + identity(peer) + " 在同一用户子网内按以下标签介绍本机 15 分钟？仅披露设备名和匹配结果，不授予执行权限。\\n" + tags.join(" · "))) return
    await call("allowIntro", {peer, tags})
    refreshStation()
  })
  on("publishProfile", async () => {
    const peer = sel("recipient").value,
      tags = tagsOf("profileTags")
    if (
      !peer ||
      !await ask(
        "向 " +
          peer +
          " 共享此设备档案 15 分钟？" +
          (probeScope(peer).length ? "附带所选测点状态，仅可查看。" : "不包含外设。") +
          "\n" +
          describe({ ...device.resources, devices: undefined, tags }),
      )
    )
      return
    await call("profile", { peer, tags, devices: probeScope(peer) })
    optIn().checked = false
    note("已发布能力档案")
    refreshStation()
  })
  const extensionScope=el("extensionScope") as HTMLDetailsElement
  const clearExtensionGrant=()=>{
    extensionScope.open=false
    el("extensionGrants").replaceChildren()
  }
  sel("recipient").addEventListener("change",clearExtensionGrant)
  dlg().addEventListener("close",clearExtensionGrant)
  extensionScope.ontoggle=async()=>{
    const list=el("extensionGrants")
    list.replaceChildren()
    if(!extensionScope.open)return
    list.textContent="正在读取本机可授权项…"
    try {
      const tags=await call<string[]>("extensions.options")
      if(extensionScope.open) list.innerHTML=tags.map(tag=>`<label><input type="checkbox" value="${esc(tag)}">${esc(tag)}</label>`).join("")||"暂无可授权项，请先在能力中心配置。"
    }catch{list.textContent="读取失败，请重新展开。"}
  }
  function executionTags(){
    const basic=tagsOf("profileTags").filter(t=>!t.startsWith("skill.")&&!t.startsWith("mcp."))
    const selected=extensionScope.open?Array.from(extensionScope.querySelectorAll<HTMLInputElement>("input:checked"),v=>v.value):[]
    if(basic.length+selected.length>24)throw Error("能力标签与附加授权合计最多 24 项。")
    return basic.concat(selected)
  }
  on("allowPlan", async () => {
    const material = shareGuide().checked ? device.resources.material : undefined
    const peerReads = shareDirect().checked
    const peer = sel("recipient").value,
      tags = executionTags()
    if (
      !peer ||
      !await ask(
        `允许 ${identity(peer)} 在 15 分钟内发起一次文本计划？\n将替换待用的计划授权，已接单的档案仍可使用。撤权请单独操作。${probeScope(peer).length ? "允许本次计划采集「" + probeName(selectedProbe()!) + "」读数并转给参与设备及模型。" : "不包含外设。"}${material ? "允许检索 " + material + " 的现行讲义并将摘录提交模型。" : ""}${peerReads ? "允许同一计划内已配对节点直取步骤结果。" : ""}将共享本机档案和能力标签。最多接收 16 项分工、补充或返工，可能产生模型费用。本机保留本次任务记录，只开放勾选的扩展，不共享私有历史。\n${describe({ ...device.resources, devices: undefined, tags })}`,
      )
    )
      return
    await call("allowPlan", { peer, tags, devices: probeScope(peer), material, peerReads })
    shareGuide().checked = shareDirect().checked = false
    clearExtensionGrant()
    optIn().checked = false
    refreshStation()
    note("已允许这台设备发起一次计划")
  })

  on("allowSwarm", async () => {
    const peer = sel("recipient").value
    if (!peer) throw Error("请先选择发起设备")
    const tags = executionTags()
    const devices = probeScope(peer)
    const material = shareGuide().checked ? device.resources.material : undefined
    const scope = [
      devices.length ? "允许读取「" + probeName(selectedProbe()!) + "」。" : "",
      material ? `允许检索 ${material} 并传递摘录。` : "",
    ].join("")
    if (!await ask(
      `允许 ${identity(peer)} 在 15 分钟内发起一次蜂群协作？将替换待用的蜂群授权。已接单的档案仍可使用，撤权请单独操作。\n${scope}参与设备及其模型可看到本机身份、能力标签与已授权资源信息。已配对设备可按需直接获取本次任务的结果。最多 16 步，可能产生模型费用。\n${describe({ ...device.resources, devices: undefined, material, tags })}`,
    )) return
    await call("allowSwarm", { peer, tags, devices, material })
    shareGuide().checked = shareDirect().checked = optIn().checked = false
    refreshStation()
    note("已允许一次蜂群协作")
  })

  el("planChoices").addEventListener("change", syncSwarmEntry)
  el("findByGoal").addEventListener("change", drawPlans)
  el("swarmFind").addEventListener("change", drawPlans)
  el("projectPool").addEventListener("change", () => {
    replace("planChoices", "")
    drawPlans()
  })
  for (const [id, other] of [["planProject", "planSwarm"], ["planSwarm", "planProject"]]) {
    el(id).addEventListener("change", () => {
      if ((el(id) as HTMLInputElement).checked) (el(other) as HTMLInputElement).checked = false
      ;(el("projectPool") as HTMLInputElement).checked = false
      ;(el("findByGoal") as HTMLInputElement).checked = false
      ;(el("swarmFind") as HTMLInputElement).checked = false
      replace("planChoices", "")
      drawPlans()
    })
  }
  on("allowProject", async () => {
    const peer = sel("recipient").value,
      tags = executionTags()
    if (
      !peer ||
      !await ask(
        `允许 ${identity(peer)} 在 15 分钟内发起一次工程计划？\n将替换待用的计划授权，已接单的档案仍可使用。分享本机档案，接收源码并在沙箱中运行已授权的 Python、Go 或 Node.js。本机模型可读取本项目需求与依赖。产出交回对方，已配对的下游设备可按需直取。最多 16 项分工、补充或返工，可能产生模型费用。\n${describe({ ...device.resources, devices:undefined,tags })}`,
      )
    )
      return
    await call("allowProject", { peer, tags })
    clearExtensionGrant()
    refreshStation()
    note("已授权一次工程协作")
  })
  let planKey="", previousSubmission=""
  on("runPlan", async () => {
    const byGoal = autoText()
    const checked = byGoal ? [] : chosenPeers()
    const goal = box("planGoal").value.trim()
    const discover = autoProject() || byGoal || autoSwarm()
    if (autoProject() && !checked.length) throw Error("当前没有可用的本用户工程授权")
    if (discover && checked.length > 16) throw Error("超过单次计划的 16 台设备范围，请手动勾选")
    if (!goal) throw Error("请填写计划目标")
    if (!byGoal && !checked.length) throw Error("请勾选参与设备或启用按需查找")
    const project = projectMode()
    const backup = project && !el("backupRow").hidden ? sel("projectBackup").value : ""
    const recovery = project && device.desk?.choice.node && device.desk.choice.node!==device.node ? device.node : backup
    const swarm = swarmMode()
    const entry = swarm ? sel("swarmEntry").value : undefined
    if (swarm && (!entry || !checked.includes(entry))) throw Error("请选择首位接单设备")
    if (autoSwarm() && checked.length !== 1) throw Error("按需查找时只需勾选首台设备")
    if (
      !await ask(
        (byGoal
          ? "允许司南从目标提取能力，向同一用户的邻居查询并向匹配的已授权设备派发任务？本机及参与设备的模型可能处理任务内容和相关结果，可能产生费用。"
          : autoSwarm()
          ? "允许首台设备按需查找本人已配对、已授权蜂群协作的设备？邻居只收到能力标识。参与设备及其模型可接收相关任务和结果，可能产生费用。\n首台设备　"
          : swarm
          ? `交给 ${entry} 先处理？以下设备可按需咨询、委托和交接。相关任务内容、结果和授权资源摘要可传给参与设备及其模型。发起端保留回执，可能产生模型费用。\n`
          : project
          ? "允许在沙箱运行交付代码，并让以下设备及其模型读取本项目原始需求、相关补充和依赖文件？已配对设备优先直传，司南保留交付副本。\n"
          : "允许向以下设备分发任务内容和相关结果？\n") + checked.join("、") + (recovery ? "\n"+deskName(recovery)+"将保存需求、进度、回执编号和文件摘要，派发和交付时须保持在线。" : ""),
      )
    )
      return
    const button = el("runPlan") as HTMLButtonElement
    button.disabled = true
    try {
      const payload=byGoal ? { goal, discover } : { goal, peers: checked, project, discover, swarm, entry, ...(backup ? {backup} : {}) }
      const signature=JSON.stringify(payload)
      if(previousSubmission!==signature){planKey=crypto.randomUUID();previousSubmission=signature}
      await call("plan", { id:planKey,payload })
      previousSubmission=""
      if (box("planGoal").value.trim() === goal) box("planGoal").value = ""
      note(swarm ? "蜂群已启动，可以继续对话" : "计划已启动，可以继续对话")
      refreshStation()
    } finally {
      button.disabled = false
    }
  })
  on("sendPlanGuide", async () => {
    const target = sel("planTarget").value
    const text = box("planGuide").value.trim()
    if (!target || !text) throw Error("请选择正在执行的步骤并填写补充要求")
    const [id, task, peer, attempt] = JSON.parse(target)
    const button = el("sendPlanGuide") as HTMLButtonElement
    button.disabled = true
    try {
      await call("guidePlan", { id, task, peer, payload: { attempt, text } })
      if (box("planGuide").value.trim() === text) box("planGuide").value = ""
      note("补充已送达")
      refreshStation()
    } finally {
      button.disabled = false
    }
  })
  el("planHistory").addEventListener("click", async (e) => {
    const button = (e.target as HTMLElement).closest<HTMLButtonElement>("button")
    const inspect = button?.dataset.inspect
    const plan = button?.closest<HTMLElement>("[data-plan]")?.dataset.plan
    if (inspect && plan) return openFlow(JSON.stringify(["", plan]), inspect)
    if (button?.hasAttribute("data-open-pair")) return showStation("pair")
    if(button?.dataset.handoff && plan && await ask(device.plans?.find(p=>p.id===plan)?.project
      ? "交给当前司南继续此工程？请先在参与设备上授权新司南。切换后原司南不能再派发或交付，已完成文件将从产出设备取回，成果保存在新司南工作区。"
      : "将停止原司南继续派发，由当前司南重新规划这项只读任务。无法核实安全交接时将保留原任务。")){
      void call("desk.takeover",{id:plan}).then(refreshStation).catch(err=>note(String(err)))
      return
    }
    if(button?.dataset.full && plan){
      const peer=device.plans?.find(p=>p.id===plan)?.coordinator
      void call<Plan>("desk.plan",{peer,id:plan}).then(v=>{
        const pre=document.createElement("pre")
        pre.textContent=[v.goal,...Object.values(v.partial??{}),v.answer].join("\n\n")
        button.replaceWith(pre)
      }).catch(err=>note(String(err)))
      return
    }
    if (button?.dataset.pause) {
      void call("pausePlan", {id:button.dataset.pause}).then(refreshStation).catch(err=>note(String(err)))
      return
    }
    const resume = button?.dataset.resume
    if (button && resume) {
      button.disabled = true
      void call("resumePlan", { id: resume })
        .then(refreshStation)
        .catch((err) => note(String(err)))
        .finally(() => { button.disabled = false })
      return
    }
    const id = button?.dataset.stop
    if (id && await ask("停止继续派发？已接单的设备可能仍在完成当前步骤。")) {
      void call("stopPlan", { id })
        .then(refreshStation)
        .catch((err) => note(String(err)))
    }
  })
  on("matchNodes", async () => {
    const needs = {
      tags: tagsOf("needTags"),
      tools: tagsOf("needTools"),
      cpu: Number(box("needCPU").value),
      sha256: tagsOf("needFile"),
    }
    const found = await call<Profile[]>("match", { needs })
    const matches = el("matches")
    matches.textContent = found.length
      ? "选择接收节点（仍需单独授权）"
      : "暂无满足全部条件且有空闲槽的在线节点"
    for (const p of found) {
      const btn = document.createElement("button")
      btn.textContent = describe(p)
      btn.onclick = () => {
        if (peers.some((v) => v.node === p.node && v.online)) {
          sel("recipient").value = p.node
          note("已选择 " + (p.displayName||identity(p.node)))
        } else note("请重新筛选")
      }
      matches.append(btn)
    }
  })
  on("screenStop", stop)
  on("shareScreen", startScreen)
  window.addEventListener("pagehide", stop)
  on("shareFile", () => el("outgoing").click())
  const picker = el("outgoing") as HTMLInputElement
  picker.onchange = async () => {
    const f = picker.files?.[0]
    picker.value = ""
    if (!f) return
    const peer = sel("recipient").value
    if (f.size > 64 * 1024 * 1024) {
      note("单个文件最大 64 MiB")
      return
    }
    try {
      if (await ask(`向 ${deviceLabel(peer)} 共享 ${f.name}（${f.size} 字节）15 分钟？`)) {
        await offerFile(peer, f)
      }
    } catch (e) {
      note(String(e))
    }
  }
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      refreshStation()
      void poll()
    }
  })
  setInterval(() => {
    if (!document.hidden && device?.enabled) {
      void poll()
      refreshStation()
    }
  }, 1500)
}

let refreshWorkspace: () => void = () => {}
let viewScreen: (peer: string) => boolean = () => false
let frames = new Map<string, string>()
export function connectWorkspace(change: () => void, watching: (peer: string) => boolean) {
  refreshWorkspace = change
  viewScreen = watching
  refreshStation()
}
type WireTransfer={peer:string;name:string;direction:string;status:string;at:number;bytes:number;total:number;rate:number}
let wireTransfers:WireTransfer[]=[]
type Transfer = { name: string; peer: string; at: number; status: string; grant?: string; incoming?:string }
const transfers: Transfer[] = []
export const stationView = () => ({
  device,
  snapshotStale,
  peers,
  chatMirrors,
  offers,
  frames,
  transfers,wireTransfers,
  views: all(),
  capture: capture?.stream,
})
export function showStation(
  section: "tasks" | "lab" | "devices" | "pair" | "files" | "profile" | "plans" | "routes",
  peer = "",
) {
  if (!dlg().open) dlg().showModal()
  el(section === "tasks" ? "tasksTab" : "devicesTab").click()
  if (peer && peers.some((p) => p.node === peer)) sel("recipient").value = peer
  renderProbe()
  const target = {
    tasks: "taskBoard",
    devices: "deviceBoard",
    routes: "routeSettings",
    profile: "profileTools",
    lab: "labPanel",
    plans: "planBoard",
    files: "sharing",
    pair: "pair",
  }[section]
  if (el(target) instanceof HTMLDetailsElement) (el(target) as HTMLDetailsElement).open = true
  requestAnimationFrame(() => {
    if (section === "devices" || section === "tasks") dlg().scrollTop = 0
    else el(target).scrollIntoView({ block: "nearest" })
  })
  refreshStation()
}
export async function openFlow(id: string, step = "") {
  const v = all().find((v) => key(v) === id)
  if (!v) return
  if (box("note").value && (current !== id || (step && step !== selected))) {
    if (!await ask("切换后将清空未发送的批注，继续吗？")) return
    box("note").value = ""
    pinned = undefined
  }
  if (current !== id || step) selected = step
  current = id
  sig = ""
  showStation("tasks")
  draw()
}
// The local HTTP leg reports bytes. An upload creates a grant, not proof that
// the other device downloaded it. The bridge verifies incoming bytes first.
async function transfer(peer: string, data: File | Share): Promise<Blob> {
  const upload = data instanceof File
  const entry: Transfer = {
    incoming: upload ? undefined : data.id,
    name: upload ? data.name : "共享文件",
    peer,
    at: Date.now(),
    status: upload ? "正在上传" : "正在接收与校验",
  }
  transfers.unshift(entry)
  if (transfers.length > 100) transfers.pop()
  refreshWorkspace()
  try {
    const result = await new Promise<Blob>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open("POST", upload ? "/api/station/file?peer=" + encodeURIComponent(peer) : "/api/station")
      xhr.setRequestHeader("Content-Type", upload ? "application/octet-stream" : "application/json")
      xhr.responseType = "blob"
      const progress = upload ? xhr.upload : xhr
      const size = upload ? data.size : data.artifact!.bytes
      progress.onprogress = (ev) => {
        if (!size || xhr.status >= 400) return
        const percent = Math.min(100, Math.floor((100 * ev.loaded) / size))
        const status = (upload ? "上传到本机 " : "本机接收 ") + percent + "%"
        if (entry.status !== status) {
          entry.status = status
          refreshWorkspace()
        }
      }
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) resolve(xhr.response)
        else reject(Error("文件传输失败，请检查连接与共享授权"))
      }
      xhr.onerror = xhr.onabort = () => reject(Error("文件传输中断"))
      xhr.send(upload ? data : JSON.stringify({ op: "receive", peer, share: data }))
    })
    if (upload) entry.grant = (JSON.parse(await result.text()) as Share).id
    entry.status = upload ? "已发出共享授权" : "校验通过"
    return result
  } catch (e) {
    entry.status = "未完成"
    throw e
  } finally {
    refreshWorkspace()
  }
}
export function receiveFile(peer: string, share: Share) {
  return transfer(peer, share)
}
export async function revokeShare(id: string) {
  if (capture?.id === id) stop()
  else await call("revoke", { id })
  refreshStation()
}
export async function offerFile(peer: string, file: File) {
  if (file.size > 64 * 1024 * 1024) throw new Error("单个文件最大 64 MiB")
  await transfer(peer, file)
  refreshStation()
}
export { key as flowKey, esc, call, title, stepTitle }
export type { Device, Peer, View, Share, Profile }
