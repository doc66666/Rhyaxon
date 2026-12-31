import { receivedFile, receivedName } from "./received-file"
import { taskTitle, prose, summary, identity, userNotice } from "./presentation"
import { showReport, type Review } from "./lab-review"
import { pairing } from "./pairing"
import { ask } from "./confirm"
import { icon } from "./art"
import { architecture } from "./presentation"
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
  unlimited?: boolean
  queueable?: boolean
  tools: string[]
  tags?: string[]
  arch: string
  os: string
  files?: unknown[]
}
export type MapRow = {id:string; name?:string; links?:{to:string;route:string}[]; hops?:number; age?:number}
type Peer = { lastHelper?:string;viaAt?:number; sample?:{directMs:number;relayMs:number;preferRelay:boolean;at:number}; directFamily?:string; punchAttempts?:number; punchTimeouts?:number; displayName?:string; legacy?:boolean; mapId?:string; chatEpoch?: string; chatVersion?: number; nodeVersion?: number; incoming?: number; readCount?:number; subject?: string; node: string; online: boolean; route: string; observedAt?: number; connected?: boolean; tier?: string; shares?: Share[] }
type Share = {
  fileName?: string
  project?: boolean
  automatic?: boolean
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
type VectorStatus = { enabled:boolean; gpu:boolean; sharing:boolean; supported:boolean; selected?:string; installing?:boolean; free?:number; batch?:number; device?:string; providers:number; indexed:number; pending:number; total:number; info?:string }
export type DeskIndex = { methods?: import("./work-methods").Method[]; knowledge?: Omit<import("./partners").Knowledge,"adoptedBy">[]; experience?:string[]; vectors?:VectorStatus; node: string; peers: { node: string; name?: string; window?:string; online: boolean; allowed: boolean; executable?: boolean; labReview?: boolean; chat?:boolean; routes?:boolean; hints?:string[]; embedding?:boolean; slots: number }[] | null; choice: { node:string; version:number }; notices: DeskNotice[] | null }
type Plan = {
  detailDigest?: string
  localMissing?: Record<string,boolean>
  unavailable?: Record<string,string>
  deliveries?: Record<string,{kind:string;folder?:string;files?:string[];digest?:string;checks?:string[]}>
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
  changes?: { revision: number; text: string; affected?: string[] | null; action?: string; author?: string; origin?: string }[]
  targets?: Record<string, string>
  id: string
  goal: string
  phase: string
  updated: number
  answer: string
  steps: { id: string; node: string; check: string; delivery?: string; depends: string[] | null }[] | null
  partial?: Record<string, string>
  state: Record<string, string>
  events: string[] | null
}
type Device = {
  pendingReceipt?: boolean
  desk?: DeskIndex
  managed?: boolean
  networkSetup?: boolean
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
  receiving: "正在接收成果",
  blocked: "遇到阻碍",
  recovering: "查询回执",
  stale: "等待同步",
  uncertain: "等待执行回执",
  running: "执行中",
  working: "协作中",
  ready: "就绪",
  review: "复核",
  verify: "编译与测试",
  queued: "排队",
  waiting: "等待",
  approval: "待确认",
  syncingDetail: "正在同步完整记录",
  syncingFiles: "正在同步交付文件",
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
  const target=el("stationStatus")
  target.textContent = userNotice(s)
  if(s==="引导已交给当前任务" || s==="已记录")window.setTimeout(()=>{if(target.textContent===s)target.textContent=""},3500)
}
async function json<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if(res.status===409 && res.headers.get("X-Rhyaxon-Setup")==="required") location.replace("/setup")
  if (!res.ok) throw new Error(await res.text())
  return res.json()
}
const call = <T = unknown>(op: string, data: object = {}, signal?:AbortSignal) =>
  json<T>("/api/station", {
    signal,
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
  subnetRows: MapRow[] = [],
  chatMirrors: Peer[] = [],
  offers: { peer: string; share: Share }[] = []
let current = "",
  selected = "",
  sig = "",
  pinned: View | undefined
let lastPoll = 0
let snapshotStale = false
let ongoing:Promise<void>|undefined
let refreshing = false,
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
  return swarmStepName(id, v.flow.links[id]?.length ?? 0)
}
export function swarmStepName(id:string, dependencies:number) {
  if (id === "1") return "首台接单"
  if (id.endsWith(".h")) return "接力处理"
  if (id.endsWith(".r")) return dependencies > 1 ? "汇合处理" : "接续处理"
  return "协助处理"
}
// Names are presentation only. Keep the full node key for routing and selections.
export function deviceLabel(node: string) {
  if (node === device?.node) return device.resources.displayName || "本机"
  const p = peers.find(p=>p.node===node)
  const shared = p?.shares?.find(s => s.profile?.displayName && s.peer === device?.node && !s.boundTask && Date.parse(s.expires) > Date.now())
  const name = p?.displayName || shared?.profile?.displayName || device?.desk?.peers?.find(p=>p.node===node)?.name
  const id = node.split("/").pop() || node
  if (!name) return /^d-[a-f0-9]{32}$/.test(id) ? "未命名设备 · " + id.slice(-6) : id
  const duplicate = peers.some(x=>x.node!==node && x.displayName===name) ||
    device?.desk?.peers?.some(x=>x.node!==node && x.name===name) || device?.resources.displayName===name
  return duplicate ? name + " · " + id.slice(-6) : name
}
export const flowMode = (v: View) =>
  (v.plan?.parent ? "跨子网分支 · " : "") + (v.plan?.swarm ? "蜂群" : v.plan?.project ? "工程协作" : v.plan ? "司南计划" : v.peer ? "共享任务" : "本机任务")
function syncing(p?:Plan) {
  if (p?.detailDigest) return "syncingDetail"
  if (p?.phase === "receiving") return "syncingFiles"
  if (p?.phase === "completed" && p.creator && p.creator === device?.node &&
      Object.entries(p.deliveries ?? {}).some(([id,d]) => d.digest && !d.folder && p.unavailable?.[id] !== d.digest && !p.localMissing?.[id] && p.applied?.[id] === p.required?.[id])) return "syncingFiles"
  return ""
}
const deliveryName = (kind?:string) => {
  switch(kind) {
    case "answer": return "答复"
    case "files": return "文件交付"
    case "verify": return "执行验收"
    case "action": return "实际操作"
    case "swarm": return "蜂群工作"
    default: return ""
  }
}
export const flowPhase = (v: View) => {
  const pending = syncing(v.plan)
  if (pending) return pending
  if (snapshotStale && !["completed","failed","cancelled","blocked"].includes(v.flow.phase)) return "stale"
  return v.plan?.paused ? "paused" : v.flow.phase
}
let localStatus: (id:string)=>string|undefined = ()=>undefined
export function flowControls(v:View) {
  if(v.peer || v.plan?.parent || snapshotStale) return ""
  const p=v.plan, status=p?.phase ?? localStatus(v.flow.taskId)
  const active=p ? ["planning","running","review"].includes(p.phase) : !!status
  if(!active && !p?.resumable) return ""
  const control=(op:string,label:string)=>p
    ? `<button type="button" data-plan-control="${op}" data-id="${esc(p.id)}">${label}</button>`
    : `<button type="button" data-act="${op}" data-id="${esc(v.flow.taskId)}">${label}</button>`
  return '<span class="flowControls">'+(p?.paused || status==="paused" || !active ? control("resume","继续") : control("pause","暂停"))+(active?control(p?"stop":"cancel","终止"):"")+"</span>"
}
export function taskMap(v: View): TaskMap {
  const {flow:f,plan} = v
  const phase = flowPhase(v)
  const stopped = ["syncingDetail","syncingFiles","completed","paused","blocked","cancelled","failed","recovering","uncertain","stale"].includes(phase)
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
  const next = JSON.stringify([current, selected, f.revision, v.share?.id, s.attemptId, v.plan?.editable, v.plan?.pendingStep, v.plan?.detailDigest, v.plan?.deliveries?.[selected], v.plan?.localMissing?.[selected], v.plan?.unavailable?.[selected], v.plan?.partial?.[selected], flowPhase(v),flowControls(v),f.steps])
  if (next === sig) return
  sig = next
  el("flowTitle").textContent =
    `${taskTitle(f.taskId)} · ${title(f.phase)}　 第 ${f.round} 轮　版本 ${f.planVersion}.${f.revision}`
  const map = taskMap(v)
  drawTaskMap(el("diagram"),map,chooseStep,selected)
  const point = map.points[f.steps.indexOf(s)]
  el("selection").textContent = point.name + " · " + point.status
  const plan = v.plan
  const canEdit = !!plan?.editable && !syncing(plan) && (!v.peer || !!v.share?.guide)
  const live = !!s.attemptId && s.state === "running"
  const canRedo = !plan?.swarm && (plan?.phase === "blocked" ? s.state === "failed" && plan.resumable : s.state === "queued" || s.state === "completed")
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
  el("guide").hidden = plan ? !(canEdit && (live || canRedo)) : !v.peer && !localStatus(f.taskId)
  box("note").hidden = !!plan && el("guide").hidden && !canExtend
  el("guide").textContent = !plan ? "发送引导" : live ? "补充给当前步骤" : s.state === "failed" ? "补充并继续" : s.state === "queued" ? "修改待执行要求" : "重做此步和下游"
  box("note").placeholder = plan?.swarm ? "补充给正在工作的设备" : plan ? "写下本环节的新要求，司南会同步相关下游" : "记录判断，或把补充要求交给当前任务"
  if (plan) {
    const step = plan.steps?.find((x) => x.id === selected)
    const deps = step?.depends || []
    const downstream = (plan.steps || []).filter((x) => x.depends?.includes(selected))
    const result = plan.partial?.[selected]
    const proof=plan.deliveries?.[selected]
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
      syncing(plan) ? info("交接",title(syncing(plan))) : "",
      step?.delivery ? info("交付方式",deliveryName(step.delivery)) : "",
      proof?.files?.length ? info("文件",proof.files.join(" · ")) : "",
      proof?.digest && plan.unavailable?.[selected] === proof.digest ? info("来源","交付源文件已移除，保留历史记录") : "",
      plan.localMissing?.[selected] ? info("本机文件","文件已移除或不完整，保留交付记录") : proof?.folder ? info("本机目录",proof.folder) : "",
      proof?.digest ? info("文件包 SHA-256",proof.digest) : "",
      ...(proof?.checks??[]).map(log=>`<p><small>执行记录　</small>${esc(log)}</p>`),
      result ? info(s.state === "completed" ? "本步交付" : "上轮交付", result) : "",
      downstream.length ? info("交给", downstream.map((x) => taskTitle(x.id,"后续步骤") + " · " + deviceLabel(x.node) + "（" + title(plan.state[x.id]) + "）").join("、")) : "",
      ...(plan.changes || []).filter((c) => c.affected?.includes(selected)).map((c) => info(`v${c.revision} · ${c.author ? deviceLabel(c.author) : "补充"}`, c.text)),
      plan.pendingStep ? info("等待接续", taskTitle(plan.pendingStep,"当前步骤") + "，先核对已接单的工作") :
        v.peer && !v.share?.guide ? info("只读", "此设备没有修改权限") :
        !canEdit ? info("当前进度", title(f.phase) + "，暂不可修改") : "",
    ].join("")
  }
  el("flowTitle").insertAdjacentHTML("beforeend",flowControls(v))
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
      const action = kind === "continue" ? "continue" : s.state === "running" && s.attemptId ? "guide" : "redo"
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
let capture: { id: string; stream: MediaStream;peer:string;request:string } | undefined
async function binary(path: string, data: Blob) {
  return upload(path, data)
}
let ready: {peer:string;stream:MediaStream;until:number}|undefined
let starting=false
const watchingWindows=new Map<string,string>()
function ownWindowPeer(peer:string){
  return device?.desk?.peers?.find(p=>p.node===peer&&p.allowed)
}
export function windowState(peer:string){
  if(watchingWindows.has(peer))return frames.has(peer)?"停止查看":"取消查看请求"
  if(!ownWindowPeer(peer)||offers.some(o=>o.peer===peer&&o.share.kind==="screen"))return ""
  return "查看对方窗口"
}
export async function toggleWindow(peer:string){
  const prior=watchingWindows.get(peer)
  if(prior) {
    await call("desk.windowStop",{peer,id:prior})
    watchingWindows.delete(peer)
    frames.delete(peer)
    offers=offers.filter(o=>o.peer!==peer||o.share.kind!=="screen")
  }else{
    if(!ownWindowPeer(peer)?.online)throw Error("这台设备当前不在线")
    const id=crypto.randomUUID()
    await call("desk.window",{peer,id})
    watchingWindows.set(peer,id)
    note("")
  }
  windowUI()
  refreshStation()
  void poll()
}
function windowUI(){
  const peer=sel("recipient").value,own=ownWindowPeer(peer)
  const pending=device?.desk?.peers?.filter(p=>p.allowed&&p.window&&p.window!==capture?.request)??[]
  const btn=el("viewWindow") as HTMLButtonElement
  btn.hidden=!windowState(peer)
  btn.textContent=windowState(peer)
  btn.disabled=!own?.online&&!watchingWindows.has(peer)
  el("windowAccess").hidden=!own&&!ready&&!pending.length
  el("readyWindow").textContent=ready?"停止授权":"选择可供查看的窗口"
  ;(el("readyWindow") as HTMLButtonElement).disabled=!ready&&(!own||!!capture)
  el("windowStatus").textContent=watchingWindows.has(peer)?frames.has(peer)?"正在查看 · 只读":"等待对方选择窗口或连接画面":ready?"已为 "+deviceLabel(ready.peer)+" 准备窗口，最长 24 小时":""
  el("windowNotice").hidden=!pending.length
  el("windowNotice").textContent=pending.length?deviceLabel(pending[0].node)+" 请求查看窗口":""
  el("screenStop").hidden=!capture&&!ready
  el("screenStop").textContent=capture?"停止共享 · "+deviceLabel(capture.peer):ready?"停止授权 · "+deviceLabel(ready.peer):"停止共享"
  el("shareScreen").textContent=capture?"停止共享":"共享本机窗口"
  ;(el("shareScreen") as HTMLButtonElement).disabled=!!ready&&!capture
  replace("windowRequests",pending.map(p=>`<div class="row">${esc(deviceLabel(p.node))} 请求查看本机窗口 <button data-accept-window="${esc(p.node)}">选择窗口并共享</button><button data-deny-window="${esc(p.node)}">拒绝</button></div>`).join(""))
  const img=frames.get(peer)
  const host=el("windowPreview")
  if(!img)host.replaceChildren()
  else {
    const pic=host.querySelector("img")??new Image()
    const src="data:image/jpeg;base64,"+img
    if(pic.src!==src)pic.src=src
    if(!pic.isConnected){pic.alt="远端窗口只读预览";host.replaceChildren(pic)}
  }
}
function stop(keepReady=false) {
  const old=capture
  if(old?.request){const p=ownWindowPeer(old.peer);if(p?.window===old.request)delete p.window}
  capture=undefined
  if(!keepReady||old?.stream!==ready?.stream)old?.stream.getTracks().forEach(t=>t.stop())
  if(!keepReady){
    ready?.stream.getTracks().forEach(t=>t.stop())
    ready=undefined
  }
  if(old){
    void call("revoke",{id:old.id}).catch(()=>note("画面已停止发送，请核对共享状态"))
    if(old.request)void call("desk.windowDeny",{peer:old.peer,id:old.request}).catch(()=>{})
  }
  windowUI()
  refreshStation()
}
async function syncWindows(){
  if(ready&&(!ready.stream.active||!ownWindowPeer(ready.peer)||Date.now()>ready.until))stop()
  if(capture?.request&&ownWindowPeer(capture.peer)?.window!==capture.request)stop(true)
  if(!starting&&!capture&&ready){
    const id=ownWindowPeer(ready.peer)?.window
    if(id)await startScreen(ready.peer,id,ready.stream).catch(e=>{stop();note(e.message)})
  }
  windowUI()
}
let checkingWindows=false
async function checkWindows(){
  if(checkingWindows)return
  checkingWindows=true
  try{
    for(const [peer,id] of watchingWindows){
      try{
        const state=await call<string>("desk.windowStatus",{peer,id})
        if(state==="closed"&&watchingWindows.get(peer)===id){
          watchingWindows.delete(peer);frames.delete(peer);note(deviceLabel(peer)+" 已结束查看")
        }
      }catch{frames.delete(peer);if(!ownWindowPeer(peer))watchingWindows.delete(peer)}
    }
    windowUI()
  }finally{checkingWindows=false}
}
async function startScreen(peer=sel("recipient").value,request="",existing?:MediaStream) {
  if (capture) {if(!request)stop();return}
  if(starting)return
  if (!peer || !navigator.mediaDevices?.getDisplayMedia)
    throw new Error("请使用支持窗口共享的桌面浏览器并选择接收设备")
  starting=true
  let selected:MediaStream|undefined
  try {
    const stream=selected=existing??await navigator.mediaDevices.getDisplayMedia({video:true,audio:false})
    const video = document.createElement("video")
    video.muted = true
    video.srcObject = stream
    await video.play()
    const share = await call<Share>(request?"desk.windowAllow":"screen", { peer,id:request })
    if(!stream.active||existing&&ready?.stream!==existing) {
      await call("revoke",{id:share.id})
      return
    }
    capture = { id: share.id, stream,peer,request }
    windowUI()
    stream.getVideoTracks()[0].onended = ()=>stop()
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
          stop(!!request && stream===ready?.stream)
          note(request?"对方已停止查看或连接中断":"共享已停止，请重新选择窗口")
        }
      }
    }
    void frame()
    refreshStation()
  } catch (err) {
    selected?.getTracks().forEach((t) => t.stop())
    throw err
  }finally{starting=false}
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
  if (binding !== probeBinding) {
    el("probeValue").textContent = ""
    probeBinding = binding
    clearPreview()
  }
  el("labTransfer").hidden = !!labPeer || !review?.task || !!review.pending || !sel("recipient").value
  el("toggleProbe").textContent = d ? "移除模拟探头" : "启用模拟温度探头"
  el("toggleProbe").hidden = d?.sample === "gpu-core"
  if (!d || probeStatus(d) === "离线或状态过期") el("probeValue").textContent = ""
  for (const id of ["checkProbe", "readProbe"]) el(id).hidden = !d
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
function clearPreview() {
  preview = undefined
  el("labPreview").hidden = true
  el("labCSV").textContent = ""
}
let labPeer = "", labEpoch = 0, labBusy = false
const deviceSections:Record<string,string>={"pair":"连接设备","myCard":"设备档案","scanDetails":"本机资源","deskSettings":"我的设备","routeSettings":"能力发现","vectorSettings":"语义检索","labPanel":"外设与报告","sharing":"窗口与进度","accessBoard":"共享记录"}
let selectedPage="pair"
export function devicePage(id=selectedPage) {
  const buttons=el("deviceMenu").querySelectorAll<HTMLButtonElement>("button")
  for(const b of buttons)b.hidden=el(b.dataset.page!).hidden
  if(!deviceSections[id]||el(id).hidden) id=Object.keys(deviceSections).find(k=>!el(k).hidden) || "scanDetails"
  if (id!==selectedPage) el("deviceBoard").querySelector<HTMLElement>(".deviceContent")!.scrollTop=0
  selectedPage=id
  for(const b of buttons){
    const page=el(b.dataset.page!),active=page.id===id
    b.setAttribute("aria-pressed",String(active))
    if(page.classList.contains("currentPage")===active)continue
    page.classList.toggle("currentPage",active)
    page.dispatchEvent(new Event("toggle"))
  }
}
const labOpen = () => dlg().open && selectedPage==="labPanel" && !el("deviceBoard").hidden
function labSources() {
  const peers = device?.desk?.peers?.filter(p=>p.allowed) ?? []
  el("labSourceRow").hidden = !peers.length
  const name = (peer:string) => (peer === labPeer && review?.sourceName) || deviceLabel(peer)
  replace("labSource", '<option value="">本机</option>' + peers.map(p => `<option value="${esc(p.node)}">${esc(name(p.node))}</option>`).join(""))
  if (labPeer && !peers.some(p=>p.node===labPeer)) {
    resetLab("")
    el("labMessage").textContent = "设备连接已变化，正在刷新报告。"
  }
  sel("labSource").value = labPeer
  el("labGrants").hidden = !!labPeer || !review?.task || !peers.length
  replace("labGrants", "<small>仅共享这份报告，可随时撤回。重启后需重新授权。</small>" + peers.map(p=>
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
        : "请刷新报告，检查最新版本和设备连接。") : userNotice(String(error))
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
    if(selectedPage==="labPanel") devicePage("pair")
  })
  setInterval(()=>{
    if (labOpen() && !document.hidden && review && (labPeer || review.pending || device?.desk?.peers?.some(p=>p.labReview)))
      void update("status",{},true)
  },5000)
  el("labGrants").onclick=async e=>{
    const b=(e.target as Element).closest<HTMLButtonElement>("[data-review-grant]")
    if(!b||!review?.task||labPeer)return
    const enable=b.dataset.enable==="true", peer=b.dataset.reviewGrant!, task=review.task
    if(enable && !await ask("允许“"+deviceLabel(peer)+"”查看、录入并确认这份报告的更正？"))return
    if (labPeer || review?.task!==task) return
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
    if (d && !await ask("移除此探头？依赖此探头的任务将无法再读取测点。")) return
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
    note("已共享两行复核片段，可在共享列表中撤回。")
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
    p.os + "/" + architecture(p.arch),
    p.cpu + " 线程",
    p.unlimited ? "Axon 并行不限" : p.queueable ? "忙碌，可排队" : p.slots + " 个空闲任务位",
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
    p.os + " / " + architecture(p.arch), p.cpu + " 线程", p.unlimited ? "Axon 并行不限" : p.queueable ? "忙碌，可排队" : p.slots + " 个空闲任务位",
    p.material ? "已登记资料 " + p.material : "暂无登记资料",
    ...(p.devices?.length ? p.devices.map(d => (d.sample || d.source) + " · " + probeStatus(d)) : ["暂无登记外设"]), "扫描于 " + stamp(current.checked),
  ].join("　")
  el("cardTools").innerHTML = (current.found ?? []).map(name =>
    `<label><input type="checkbox" value="${esc(name)}" ${tools.includes(name) ? "checked" : ""}>${esc(name)}</label>`
  ).join("") || "未检测到可用工具"
  el("cardStatus").textContent = saved
    ? "档案 v" + d.version + " 已保存。已有分工不变，新任务使用此版本。"
    : scan ? "已重新扫描。确认后保存修改。" : "可多次修改，确认前不会对外发布草稿。"
  card = current
  cardEditor().disabled = false
}
function bindCard() {
  el("myCard").addEventListener("input", () => { editingCard = true; dismissProposal() })
  on("suggestCard", suggestCard)
  on("dismissProposal", dismissProposal)
  el("myCard").addEventListener("toggle", () => {
    if (selectedPage==="myCard")
      void loadCard().catch(err => note(err.message))
  })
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
const deskName = (n:string) => n===device?.node ? "本机" : deviceLabel(n)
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
  replace("routePermissions",list.map(p=>`<div class="row"><span>${esc(deskName(p.node))} · ${esc(p.routes ? p.hints?.join("、") || "本端已开启，暂无可用经验" : "未共享")}</span></div>`).join("") || "<p>先添加自己的设备</p>")
  const v = d.vectors
  if(v) {
    const summary = v.providers ? `${v.indexed && !v.pending ? "语义检索" : "基础检索"} · ${v.providers} 台 GPU 可用` : "基础检索"
    const progress = v.enabled ? (v.total ? `已索引 ${v.indexed}/${v.total}` + (v.pending ? ` · 待补 ${v.pending}` : "") : "暂无可索引的任务成果，完成后会自动建立索引") : ""
    const card=v.device ? `${v.device} · 空闲 ${v.free} MiB` : ""
    el("embeddingInfo").textContent = [summary,card,progress,v.info].filter(Boolean).join(" · ")
    el("gpuLocal").hidden=!v.supported
    const gpu=sel("gpuDevice")
    if(gpu.dataset.saved!==(v.selected||"auto")){
      gpu.dataset.saved=v.selected||"auto"
      if(v.selected&&v.selected!=="auto"&&!Array.from(gpu.options).some(o=>o.value===v.selected))
        gpu.add(new Option("已指定显卡 · "+v.selected.slice(-6),v.selected))
      gpu.value=gpu.dataset.saved
    }
    gpu.disabled=!!v.installing
    el("applyGPU").hidden=!v.gpu||gpu.value===gpu.dataset.saved
    el("gpuScan").toggleAttribute("disabled",!!v.installing)
    el("gpuSetup").hidden=v.gpu
    el("gpuSetup").textContent=v.installing?"取消准备":"准备编码环境"
    el("gpuToggle").toggleAttribute("disabled",!!v.installing)
    el("gpuToggle").setAttribute("aria-checked",String(v.gpu))
    el("gpuShare").setAttribute("aria-checked",String(!!v.sharing))
    el("gpuHealth").textContent=v.installing?"正在准备编码环境":v.device?"显卡已就绪":v.gpu?(v.info?v.info:"正在检查显卡和编码环境"):"已停用，启用前可检测显卡或准备环境"
  }
  replace("deskPermissions",list.map(p=>{
    const name = deskName(p.node), code = p.node.slice(-6)
    const suffix = name.endsWith(code) ? "" : `<small>${esc(code)}</small>`
    return `<div class="row"><b>${esc(name)}</b>${suffix}<span class="spacer"></span><small>${p.online ? "在线" : "暂离"}</small></div>`
  }).join(""))
  const options = [device.node,...list.filter(p=>p.allowed&&p.executable).map(p=>p.node)]
  const leader=sel("leader")
  const version=device.node+"/"+d.choice.version
  const selected=leader.dataset.version===version && leader.value ? leader.value : d.choice.node
  const entries=options.map(n=>`<option value="${esc(n)}">${esc(deskName(n))}</option>`)
  if(selected && !options.includes(selected)) entries.push(`<option disabled value="${esc(selected)}">${esc(deskName(selected))} · 暂不可用</option>`)
  replace("leader",entries.join(""))
  leader.dataset.version=version
  leader.value=selected
  const candidate=list.filter(p=>p.allowed&&p.executable&&p.online&&p.slots>0).sort((a,b)=>b.slots-a.slots)[0]
  el("leaderHint").textContent = "当前司南 · " + deskName(d.choice.node) + "　更换只影响新计划，已有任务仍由原设备负责。" + (candidate && candidate.node!==d.choice.node ? " 可选空闲设备 · "+deskName(candidate.node) : "")
}
// All plan starts go through the composer. The existing coordinator chooses
// workers from the subnet, and the station selects the first swarm holder unless explicitly specified.
export async function submitPlan(goal: string, mode: string, id: string, preferred = "") {
  if (!device?.enabled || !["plan", "project", "swarm"].includes(mode))
    throw Error("请先连接子网")
  const payload: { goal: string; discover: boolean; project?: boolean; backup?: string;
    swarm?: boolean; peers?: string[]; entry?: string } = { goal, discover: true }
  if (mode === "project") {
    payload.project = true
    const backup = sel("projectBackup")
    if (backup.value && backup.dataset.owner === device.node && device.desk?.choice.node === device.node) {
      if (backup.value !== device.node && !device.desk.peers?.some(p => p.node === backup.value && p.allowed && p.executable))
        throw Error("所选工程备份设备暂不可用，请等待设备恢复或重新选择")
      payload.backup = backup.value
    }
  }
  if (mode === "swarm") {
    payload.swarm = true
    if (preferred) Object.assign(payload, { peers: [preferred], entry: preferred })
  }
  const result = await call<string>("plan", { id, payload })
  refreshStation()
  return result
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
  el("planBoard").hidden = !device.plans?.length
  const backup = sel("projectBackup")
  const local = device.managed && device.desk?.choice.node === device.node
  const prior = local && backup.dataset.owner === device.node ? backup.value : ""
  const backups = device.desk?.peers?.filter(x=>x.allowed && x.executable && x.node!==device.node) ?? []
  // Keep an explicit choice across transient directory gaps. A disabled
  // placeholder records intent, never permission to submit to that peer.
  const pending = prior && prior !== device.node && !backups.some(x=>x.node===prior)
  const choices = [
    '<option value="">自动选择备用设备</option>',
    `<option value="${esc(device.node)}">仅保存在本机</option>`,
    ...backups.map(x=>`<option value="${esc(x.node)}">${esc(deskName(x.node))}</option>`),
    pending ? `<option value="${esc(prior)}" disabled>${esc(deskName(prior))} · 暂不可用</option>` : ""
  ]
  replace("projectBackup", choices.join(""))
  backup.dataset.owner = local ? device.node : ""
  backup.value = prior
  el("backupRow").hidden = !local || (!backups.length && !prior)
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
        const pending = syncing(p)
        return `<article data-plan="${esc(p.id)}"><div class="row"><strong>${pending ? title(pending) : waiting ? "等待设备就绪" : esc(title(p.phase))} · ${p.swarm ? "蜂群" : p.project ? "工程" : "司南计划"} v${Number(p.revision || 1)}</strong>${p.parent ? `<button data-co="job" data-id="${esc(p.parent)}">协作详情</button>` : active ? `${p.paused ? `<button data-resume="${esc(p.id)}">继续</button>` : `<button data-pause="${esc(p.id)}">暂停</button>`}<button data-stop="${esc(p.id)}">终止</button>` : p.resumable ? `<button data-resume="${esc(p.id)}">${waiting ? "继续" : "核对并继续"}</button>` : ""}</div>
      <small>${p.swarm ? "发起设备" : "司南"} · ${esc(deskName(p.coordinator || device.node))}　${p.creator ? "来自 "+esc(deskName(p.creator)) : ""}${p.former ? "　接管自 "+esc(deskName(p.former)) : ""}</small>${!pending && p.coordinator && p.coordinator!==device.node ? `<button data-full="${esc(p.id)}">查看完整结果</button>${transferable ? `<button data-handoff="${esc(p.id)}">${p.project ? "接管工程" : "交给当前司南"}</button>` : ""}` : ""}<p>${esc(p.goal)}</p>${(p.changes ?? []).map((c) => `<p>v${Number(c.revision)} · ${esc(c.text)}<br><small>同步范围　${esc(c.affected?.join("、") || (c.action === "delivery" ? "仅最终汇总" : "未指定步骤"))}</small></p>`).join("")}${planSteps(p)}
      ${(p.checks ?? []).map((log, i) => `<details><summary>第 ${i + 1} 轮集成 · ${esc(log.split("\n")[0])}</summary><pre>${esc(log)}</pre></details>`).join("")}
      <small>${(p.events ?? []).map(esc).join("　/　")}</small><p>${p.detailDigest ? "" : esc(prose(p.answer||""))}</p></article>`
      })
      .join(""),
  )
}
function devices() {
  if (!device) return
  deskSettings()
  drawPlans()
  el("hostName").textContent = device.resources.displayName || identity(device.node)
  el("myCard").hidden = !device.enabled
  el("firstCard").hidden = el("firstPair").hidden = !device.enabled
  el("returnReceipt").hidden = !device.pendingReceipt
  el("networkPanel").hidden = !device.networkSetup
  el("pairActions").hidden = !!device.networkSetup && el("externalPair").getAttribute("aria-expanded")!=="true"
  el("inviteOwn").hidden = !!device.networkSetup || !device.managed || !!currentInvite
  el("firstPair").textContent = device.pendingReceipt ? "回执待送达" : "连接设备"
  if (!device.networkSetup && !el("pairHint").textContent && device.managed && !device.pendingReceipt)
    el("pairHint").textContent = "添加设备会加入你的子网。其他用户可通过联系人私聊与协作。"
  el("invite").textContent = device.managed ? "邀请其他用户" : "创建邀请"
  el("myCardTitle").textContent = "本机身份与能力 · " + (device.resources.profileVersion ? "v" + device.resources.profileVersion : "待确认")
  if (device.enabled && !openingCard && (location.hash === "#my-device" || (device.managed && !device.resources.profileVersion))) {
    openingCard = true
    if (location.hash === "#my-device") history.replaceState(null, "", location.pathname)
    showStation("devices")
    ;devicePage("myCard")
  }
  el("connectHint").textContent = device.enabled
    ? "自己的设备配对后即可协作。其他用户的任务在聊天中确认，窗口预览只读。"
    : "本机独立运行。启动网络节点后可配对其他设备。"
  el("pair").hidden = !device.enabled
  el("localResources").textContent = describe(device.resources)
  replace(
    "peers",
    peers
      .map(
        (p) =>
          `<button class="peer" data-peer="${esc(p.node)}" data-online="${p.online}" title="${esc(deviceLabel(p.node))} · 仅刷新这台设备">${esc(deviceLabel(p.node))} · ${peerState(p)}${p.observedAt ? " · " + stamp(p.observedAt) : ""}</button>`,
      )
      .join(""),
  )
  options(
    "recipient",
    peers.map((p) => p.node),
  )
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
  renderGrantStatus()
  el("sharing").hidden = !peers.length&&!ready&&!capture
  windowUI()
  devicePage()
  el("shareProgress").hidden = !sel("shareFlow").options.length
  replace(
    "grants",
    device.shares
      .map(
        (v) =>
          `<div class="row">${v.kind === "task" ? "任务 " + esc(taskTitle(v.task)) : v.kind === "plan" || v.kind === "swarm" ? (v.kind === "swarm" ? "蜂群协作" : v.project ? "工程协作" : "文本协作") + (v.boundTask ? " · 已使用" : "") : title(v.kind)}${v.profile?.profileVersion ? " · 档案 v" + Number(v.profile.profileVersion) : ""} → ${esc(deviceLabel(v.peer))}${v.profile?.devices?.length ? (v.kind === "plan" || v.kind === "swarm" ? " · 可读取测点" : " · 仅查看探头状态") : ""}${v.profile?.material ? " · " + esc(v.profile.material) : ""}${v.profile?.peerReads ? " · 可直取" : ""} · 至 ${stamp(Date.parse(v.expires))}<button class="revokeGrant">撤回</button>${(v.profile?.devices ?? []).map((d) => `<button data-withdraw="${esc(v.id)}" data-ref="${esc(d.ref)}">撤回测点 ${esc(d.sample)}</button>`).join("")}</div>`,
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
          `<div class="row">${esc(receivedName(s.fileName)||"共享文件")} · 来自 ${esc(deviceLabel(peer))} · ${Number(s.artifact!.bytes)} 字节<button>接收并保存</button></div>`,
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
            const incoming = await receiveFile(files[i].peer, files[i].share)
            const file = await receivedFile(incoming, "rhyaxon-" + files[i].share.artifact!.sha256.slice(0, 12),false,files[i].share.fileName)
            const url = URL.createObjectURL(file),
              a = document.createElement("a")
            a.href = url
            a.download = file.name
            a.click()
            setTimeout(() => URL.revokeObjectURL(url), 30000)
            note("文件已校验，已请求保存 " + file.name + "，可在下载记录中查看")
          } catch (e) {
            note(String(e))
          } finally {
            btn.disabled = false
          }
        }),
    )
}
export const peerState = (p: Peer) =>
  p.online && p.route === "relay" ? (p.connected ? "灯塔中继" : "中继待验证") :
  p.online && p.route === "direct" ? (p.connected ? "已直连" : "直连待验证") :
  p.route === "unknown" ? "正在确认连接" : p.route === "stale" ? "等待设备回应" : p.online ? "待验证" : "暂不可达"

export async function refreshPeer(peer: string) {
  if (!peer) return
  try {
    await call("refreshPeer", { peer })
  } finally {
    await poll()
  }
}

let currentInvite="", ownInviteData="", expiresAt=0
function clearInvite(message:string){
  const id=currentInvite
  currentInvite=ownInviteData=""
  el("inviteOwn").hidden = !!device.networkSetup || !device.managed
  el("invite").hidden=false
  if(box("pairData").value.includes(id)){
    box("pairData").value=""
    box("pairData").dispatchEvent(new Event("input"))
  }
  el("cancelInvite").hidden=true
  el("pairHint").textContent=message
}
// Keep names and the last map during a local interruption. Stale data must
// never authorize remote operations or keep a live screen preview visible.
const waitingForNetwork="正在重新确认设备，已保留上次看到的成员"
function markNetworkStale(){
  if(capture?.request)stop()
  el("screens").replaceChildren()
  remote = []
  offers = []
  frames.clear()
  peers = peers.map(p=>({...p,online:false,connected:false,route:"stale",shares:[]}))
  subnetRows = subnetRows.map(r=>({...r,links:r.links?.map(e=>({...e,route:"pending"}))}))
  chatMirrors = []
  devices()
  draw()
  note(waitingForNetwork)
}
export async function refreshContacts(){
  if(ongoing) await ongoing
  await poll()
}
function poll(){
  return ongoing??=readPeers().finally(()=>{ongoing=undefined})
}
async function readPeers() {
  if (!device?.enabled || document.hidden&&!ready&&!capture&&!watchingWindows.size) return
  lastPoll = Date.now()
  const gen = epoch
  const signal = AbortSignal.timeout(12000)
  let received = false
  try {
    if(currentInvite){
      const id=currentInvite
      void call<boolean>("invitePending",{id},signal).then(pending=>{
        if(id===currentInvite && !pending)clearInvite(Date.now()>=expiresAt?"邀请已过期，请重新添加":"邀请已结束，请在设备列表核对新设备")
      }).catch(()=>{})
    }
    const { peers: list, mirrors,transfers:wire,topology } = await call<{ peers: Peer[]; mirrors?: Peer[];transfers?:WireTransfer[];topology?:MapRow[] }>("network",{id:"visible"},signal)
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
                  const p = await call<Plan>("planGraph", { peer, share },signal)
                  if (p.id === share.task && p.steps?.length) views.push(planView(p, peer, share))
                } else if (share.kind === "task") {
                  const flow = await call<Flow>("flow", { peer, share },signal)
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
                  const data = await call<string>("preview", { peer, share },signal)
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
    subnetRows = topology ?? []
    chatMirrors = mirrors ?? []
    wireTransfers=wire ?? []
    offers = items.sort((a, b) => a.share.id.localeCompare(b.share.id))
    remote = views.sort((a, b) => key(a).localeCompare(key(b)))
    received = true
    if(el("stationStatus").textContent===waitingForNetwork)note("设备信息已更新")
    devices()
    draw()
    el("screens").replaceChildren(
      ...screens.map(({ peer, data }) => {
        const fig = document.createElement("figure"),
          img = document.createElement("img"),
          cap = document.createElement("figcaption")
        img.src = "data:image/jpeg;base64," + data
        img.alt = deviceLabel(peer)
        cap.textContent = deviceLabel(peer) + " · 只读预览"
        fig.append(img, cap)
        return fig
      }),
    )
  } catch (error) {
    if (gen !== epoch) return
    if (received) {
      console.warn("工作台视图更新失败", error)
      note("部分视图暂时无法显示，已保留连接信息")
      return
    }
    markNetworkStale()
  } finally {
    refreshWorkspace()
  }
}
export async function chooseLeader(peer:string, current:Device) {
  if (!peer || !current.desk) throw new Error("请先连接设备。")
  if (peer !== current.node) await call("desk.offers",{peer})
  await call("desk.choose",{peer,afterSeq:current.desk.choice.version})
  refreshStation()
}

export function refreshStation() {
  if (refreshing) {
    pending = true
    return
  }
  refreshing = true
  void json<Device>("/api/flows",{signal:AbortSignal.timeout(12000)})
    .then((data) => {
      snapshotStale = false
      const firstReady = data.enabled && (!device?.enabled || device.node!==data.node)
      device = data
      if (firstReady) document.dispatchEvent(new Event("cooprequest"))
      device.shares ??= []
      void syncWindows().catch(e=>note(e.message))
      devices()
      draw()
      refreshWorkspace()
      if (!peers.length && Date.now() - lastPoll > 1400) void poll()
    }, () => {
      epoch++
      snapshotStale = true
      markNetworkStale()
      refreshWorkspace()
    })
    .catch((err) => {
      console.warn("任务视图更新失败", err)
      note("部分任务暂时无法显示，正在重试")
      if (!peers.length && Date.now()-lastPoll>1400) void poll()
    })
    .finally(() => {
      refreshing = false
      if (pending) {
        pending = false
        refreshStation()
      }
    })
}
let renderGrantStatus = () => {}
export function setupStation(networkOnly: () => boolean, modelSettings: () => void, status:(id:string)=>string|undefined) {
  localStatus=status
  document.addEventListener("click", async e=>{
    const b=(e.target as HTMLElement).closest<HTMLButtonElement>("button[data-plan-control]")
    if(!b || b.disabled) return
    const action=b.dataset.planControl
    if(action==="stop" && !await ask("停止继续派发？已接单的设备可能仍在完成当前步骤。"))return
    b.disabled=true
    try {
      await call(action==="resume"?"resumePlan":action==="pause"?"pausePlan":"stopPlan",{id:b.dataset.id})
      await refreshStation()
    } catch(err){note(String(err))} finally {b.disabled=false}
  })
  renderGrantStatus = () => {
    if (!device?.resources) return
    const offline = networkOnly()
    const ready = offline ? "本机仅联网，启用模型后即可接单" : device.resources.slots > 0 ? "本机可接单" : device.resources.queueable ? "本机忙碌，新任务将排队" : "本机忙碌"
    el("grantStatus").textContent = ready + (device.managed ? " · 子网自动协作" : "")
    el("grantModel").hidden = !offline
  }
  el("probeRuntime").onclick = async () => {
    const status=el("workFeedback")
    status.textContent="正在检查工程工具与沙箱…"
    try { await call("project.check"); status.textContent = networkOnly() ? "工程环境已就绪，请启用模型。" : "工程环境已就绪。" }
    catch(e){ status.textContent=userNotice(e) }
  }
  sel("recipient").addEventListener("change", renderGrantStatus)
  el("grantModel").onclick = () => { dlg().close(); modelSettings() }
  const pairActions=el("pairActions") as HTMLFieldSetElement
  el("networkInvite").onclick=()=>location.assign("/setup")
  el("externalPair").onclick=()=>{
    if(device.networkSetup){dlg().close();document.dispatchEvent(new Event("openpeople"));return}
    pairActions.hidden=!pairActions.hidden
    el("externalPair").setAttribute("aria-expanded",String(!pairActions.hidden))
    if(!el("pairHint").textContent)el("pairHint").textContent="仅用于与其他用户协作，不会将对方加入你的子网。"
  }
  const pairField=box("pairData")
  const updatePair=pairing("pairData",false,{
    dropZone:pairActions,
    change(data,reading){
      const input=data as {inviter?:{node:string};accepter?:{node:string};joinerAudience?:string}
      const own=input?.joinerAudience==="own-device"
      const incoming=!input?.accepter && typeof input?.inviter?.node==="string"
      const receipt=!input?.inviter && typeof input?.accepter?.node==="string"
      el("accept").hidden=!incoming || own || input.inviter?.node===device.node
      el("complete").hidden=!receipt || input.accepter?.node===device.node
      el("resetPair").hidden=pairField.value===ownInviteData || reading
      pairField.hidden=!!pairField.value
      if (reading) el("pairHint").textContent=""
      else if (incoming && input.inviter?.node===device.node && !own) el("pairHint").textContent="联系人邀请 · 24 小时内可重复使用"
      else if (incoming && own) el("pairHint").textContent="请在新设备首次启动时导入这份邀请。当前设备已经有子网。"
      else if (incoming || receipt) el("pairHint").textContent=(receipt?"收到回执 · ":"收到邀请 · ")+identity((input.accepter ?? input.inviter)!.node)
      else if(pairField.value && data!==undefined)el("pairHint").textContent="未识别到邀请或回执。请重新导入。"
      else if(!pairField.value)el("pairHint").textContent=currentInvite?"正在等待新设备加入。":""
      else if(pairField.value===ownInviteData)el("pairHint").textContent=identity(device.node)+" · 邀请可在 24 小时内重复使用。请私发给你的设备，入网时保持本机在线。"
      el("resetPair").textContent=currentInvite?"返回我的邀请":"清除"
    }
  })
  on("resetPair",()=>{pairField.value=ownInviteData;updatePair();if(!pairField.hidden)pairField.focus()})
  on("returnReceipt",async()=>{
    if(pairActions.disabled)return
    pairActions.disabled=true
    try{
      el("pairHint").textContent="正在连接原设备…"
      const reply=await call("enroll.receipt")
      pairField.value=reply?JSON.stringify(reply):""
      updatePair()
      el("pairHint").textContent=reply?"暂未送达。可以保存回执，在原设备「连接设备」导入。":"已连接原设备"
      refreshStation()
    }catch{
      el("pairHint").textContent="未能送回，请检查邀请是否有效，并确认原设备仍在运行。"
    }finally{pairActions.disabled=false}
  })
  bindCard()
  sel("gpuDevice").onchange=()=>{const gpu=sel("gpuDevice");el("applyGPU").hidden=!device.desk?.vectors?.gpu || gpu.value===gpu.dataset.saved}
  el("applyGPU").onclick=async()=>{
    const button=el("applyGPU") as HTMLButtonElement, gpu=sel("gpuDevice")
    if(button.disabled || gpu.value===gpu.dataset.saved)return
    const id=gpu.value
    button.disabled=true
    note("正在提交显卡选择…")
    try{
      await call("embedding.start",{id},AbortSignal.timeout(12000))
      if(el("stationStatus").textContent==="正在提交显卡选择…")note("")
      // The service validates the selected device asynchronously. gpuHealth
      // owns readiness and errors, never mark the device ready from this ACK.
      button.hidden=true
    }catch(err){note(String(err))}
    finally{button.disabled=false;refreshStation()}
  }
  el("gpuShare").onclick=async()=>{
    const v=device.desk?.vectors
    if(!v)return
    try{await call(v.sharing?"embedding.private":"embedding.share");refreshStation()}
    catch(err){note(String(err))}
  }
  el("gpuScan").onclick=async()=>{
    try {
      const cards=await call<GPUDevice[]>("embedding.devices")
      const gpu=sel("gpuDevice"),prev=gpu.value
      gpu.replaceChildren(new Option("自动选择显卡","auto"),...cards.map(c=>
        new Option(`#${c.index} ${c.name} · 显存 ${c.total} MiB`,c.uuid)))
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
  el("saveLeader").onclick=async()=>{
    const peer=sel("leader").value
    if(!peer||!device.desk)return
    if(sel("leader").selectedOptions[0]?.disabled){
      refreshStation()
      note("所选司南暂不可用，请稍后重试或选择其他设备")
      return
    }
    try{
      await chooseLeader(peer,device)
      note("已指定司南，仅对新计划生效")
    }catch(err){note(String(err))}
  }
  for(const [id,title] of Object.entries(deviceSections)){
    const b=document.createElement("button")
    b.dataset.page=id
    b.textContent=title
    b.setAttribute("aria-controls",id)
    b.onclick=()=>{devicePage(id);dlg().scrollTop=0;el("deviceBoard").scrollTop=0}
    el("deviceMenu").append(b)
  }
  const tab = (tasks: boolean) => {
    el("taskBoard").hidden = !tasks
    el("deviceBoard").hidden = tasks
    el("tasksTab").setAttribute("aria-pressed", String(tasks))
    el("devicesTab").setAttribute("aria-pressed", String(!tasks))
    if (tasks) el("screens").replaceChildren()
    else {devicePage();void poll()}
  }
  on("stationOpen", () => showStation("tasks"))
  on("closeStation", () => dlg().close())
  dlg().onclose = () => {
    el("screens").replaceChildren()
    pairField.value=ownInviteData
    updatePair()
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
  on("cancelInvite",async()=>{
    if(!currentInvite)return
    const id=currentInvite
    const cancelled=await call<boolean>("cancelInvite",{id})
    if(id===currentInvite)clearInvite(cancelled?"邀请已撤销":"邀请已结束")
  })
  for (const op of ["invite", "inviteOwn", "accept", "complete"])
    on(op, async () => {
      let payload
      if(!op.startsWith("invite")){
        try{payload=JSON.parse(box("pairData").value)}
        catch{throw Error("请粘贴完整配对码，或导入二维码图片")}
        if(!(op==="accept"?payload?.inviter:payload?.accepter)?.node)throw Error(op==="accept"?"请使用对方的邀请":"请使用配对方发回的回执")
      }
      const other = payload?.inviter ?? payload?.accepter
      if (payload && !(op==="accept" && device.networkSetup) && !await ask("请在对端核对用户与设备身份。\n" + identity(other.node) +
        (device.managed && other?.subject === device.resources.subject ? "\n仅在两台设备均属于你时确认。" : ""))) return
      if(pairActions.disabled || (op==="inviteOwn" && currentInvite))return
      pairActions.disabled=true
      let value
      try{
        if(op==="accept" && device.networkSetup){
          const reply=await call<true|{id:string;expiresAt:string}|{queued:true;receipt:unknown}>("acceptContact",{payload})
          if(reply===true){
            pairField.value=ownInviteData
            updatePair()
            el("pairHint").textContent="已建立联系，可在「用户网络」中对话和委托。"
            note("已建立联系")
            refreshStation()
            void poll()
            return
          }
          if("queued" in reply){
            pairField.value=JSON.stringify(reply.receipt)
            updatePair()
            el("pairHint").textContent="已保存联系信息，双方在线后自动重试。也可把回执发给使用旧版的联系人。"
            note("等待对方上线")
            refreshStation()
            return
          }
          value=reply
        }else value=await call<{id:string;expiresAt:string}>(op, { payload })
      }finally{pairActions.disabled=false}
      if(op==="inviteOwn" || op==="invite" && device.networkSetup){
        currentInvite=value.id
        expiresAt=Date.parse(value.expiresAt)
        el("cancelInvite").hidden=false
        el("inviteOwn").hidden=el("invite").hidden=true
        ownInviteData=JSON.stringify(value)
      }else if(op==="invite")el("pairHint").textContent="私发邀请给对方，收到回执后在这里导入。"
      else if(op==="accept")el("pairHint").textContent="请将回执发回邀请方，由对方完成配对。"
      box("pairData").value = op === "complete" ? ownInviteData : JSON.stringify(value)
      updatePair()
      if(op==="invite" && device.networkSetup)el("pairHint").textContent="私发给要联系的人，24 小时内可重复使用。对方接受后自动建立联系。"
      if(op==="accept" && device.networkSetup)el("pairHint").textContent="对方暂时无法接收，请将回执发回，或在对方上线后重新导入邀请。"
      if(op==="complete") el("pairHint").textContent="设备已配对"
      note(op === "complete" ? "设备已配对" : op === "inviteOwn" ? "请在新设备导入邀请，核对身份后加入" : "请复制给配对方")
      if (payload) {
        if (!device.resources.profileVersion && op === "complete") devicePage("myCard")
        if (selectedPage==="myCard") await loadCard()
        refreshStation()
      }
      void poll()
    })
  on("publishFlow", async () => {
    const peer = sel("recipient").value,
      task = sel("shareFlow").value,
      guide = !!device.desk?.peers?.some(p=>p.node===peer) || (!device.managed && peers.some(p=>p.node===peer && p.subject===device.resources.subject))
    if (!peer || !task) throw new Error("请先选择设备和任务")
    const plan = device.plans?.find((p) => p.id === task)
    if (!guide && !await ask("将此任务进度分享给所选联系人？")) return
    await call(plan ? "sharePlan" : "share", { peer, task, guide })
    refreshStation()
  })
  el("peers").addEventListener("click", (event) => {
    const peer = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-peer]")?.dataset.peer
    if (peer) void refreshPeer(peer).catch((e) => note(e.message))
  })
  el("planHistory").addEventListener("click", async (e) => {
    const button = (e.target as HTMLElement).closest<HTMLButtonElement>("button")
    const inspect = button?.dataset.inspect
    const plan = button?.closest<HTMLElement>("[data-plan]")?.dataset.plan
    if (inspect && plan) return openFlow(JSON.stringify(["", plan]), inspect)
    if(button?.dataset.handoff && plan && await ask(device.plans?.find(p=>p.id===plan)?.project
      ? "交给当前司南继续此工程？切换后原司南不能再派发或交付，已完成文件将从产出设备取回，成果保存在新司南工作区。"
      : "将停止原司南继续派发，由当前司南重新规划这项只读任务。无法核实安全交接时将保留原任务。")){
      void call("desk.takeover",{id:plan}).then(refreshStation).catch(err=>note(String(err)))
      return
    }
    if(button?.dataset.full && plan){
      // A verified local replica remains readable with the coordinator offline.
      const replica=device.plans?.find(p=>p.id===plan)
      const full=replica && replica.phase!=="receiving" && !("detailDigest" in replica)
        ? Promise.resolve(replica) : call<Plan>("desk.plan",{peer:replica?.coordinator,id:plan})
      void full.then(v=>{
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
  on("screenStop", ()=>stop())
  on("shareScreen", ()=>startScreen())
  on("windowNotice",()=>showStation("files",device.desk?.peers?.find(p=>p.window&&p.window!==capture?.request)?.node))
  on("viewWindow",()=>toggleWindow(sel("recipient").value))
  sel("recipient").addEventListener("change",windowUI)
  on("readyWindow",async()=>{
    if(ready){stop();return}
    const peer=sel("recipient").value
    if(!ownWindowPeer(peer)||capture||starting)return
    const stream=await navigator.mediaDevices.getDisplayMedia({video:true,audio:false})
    if(!ownWindowPeer(peer)||capture||starting||ready){stream.getTracks().forEach(t=>t.stop());return}
    ready={peer,stream,until:Date.now()+86400000}
    stream.getVideoTracks()[0].onended=()=>stop()
    await syncWindows()
  })
  el("windowRequests").onclick=ev=>{
    const b=(ev.target as HTMLElement).closest("button")
    if(!b)return
    const peer=b.dataset.acceptWindow||b.dataset.denyWindow||"",id=ownWindowPeer(peer)?.window
    if(!id)return
    if(b.dataset.denyWindow)void call("desk.windowDeny",{peer,id}).then(refreshStation).catch(e=>note(e.message))
    else if(!capture&&!ready)void startScreen(peer,id).catch(e=>note(e.message))
    else note("请先停止当前窗口共享或授权")
  }
  setInterval(()=>{if(watchingWindows.size)void checkWindows()},4500)
  window.addEventListener("pagehide", ()=>{
    for(const [peer,id] of watchingWindows)void fetch("/api/station",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({op:"desk.windowStop",peer,id}),keepalive:true}).catch(()=>{})
    watchingWindows.clear()
    stop()
  })
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      refreshStation()
      void poll()
    }
  })
  setInterval(() => {
    if (document.hidden&&!ready&&!capture&&!watchingWindows.size || device?.enabled===false) return
    // A first failed /api/flows read has no device yet. Keep retrying.
    const idle=device && !snapshotStale && !dlg().open && !currentInvite && !peers.length &&
      !device.flows?.length && !device.plans?.length && !device.desk?.peers?.length
    if(idle && Date.now()-lastPoll<5500)return
    void poll()
    refreshStation()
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
  subnetRows,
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
  section: "tasks" | "lab" | "devices" | "pair" | "files" | "routes",
  peer = "",
) {
  if (!dlg().open) dlg().showModal()
  el(section === "tasks" ? "tasksTab" : "devicesTab").click()
  if (section === "files" && !peers.length) section = "pair"
  if (peer && peers.some((p) => p.node === peer)) sel("recipient").value = peer
  windowUI()
  renderGrantStatus()
  renderProbe()
  const target = {
    tasks: "taskBoard",
    devices: "deviceBoard",
    routes: "routeSettings",
    lab: "labPanel",
    files: "sharing",
    pair: "pair",
  }[section]
  if (deviceSections[target]) devicePage(target)
  if(target==="pair" && device.networkSetup){
    el("externalPair").setAttribute("aria-expanded",String(peer==="legacy"))
    el("pairActions").hidden=peer!=="legacy"
    el("pairHint").textContent=peer==="legacy"?"仅用于兼容旧版配对文件、二维码或回执。":"添加设备会加入你的子网。其他用户可通过联系人私聊与协作。"
  }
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
    name: upload ? data.name : receivedName(data.fileName)||"共享文件",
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
      xhr.open("POST", upload ? "/api/station/file?peer=" + encodeURIComponent(peer) + "&name="+encodeURIComponent(receivedName(data.name)) : "/api/station")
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
        else reject(Error("文件传输失败，请检查连接和文件状态"))
      }
      xhr.onerror = xhr.onabort = () => reject(Error("文件传输中断"))
      xhr.send(upload ? data : JSON.stringify({ op: "receive", peer, share: data }))
    })
    if (upload) entry.grant = (JSON.parse(await result.text()) as Share).id
    entry.status = upload ? "已开始共享" : "校验通过"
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
