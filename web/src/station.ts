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
type Profile = {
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
type Peer = { node: string; online: boolean; route: string }
type Share = {
  id: string
  kind: "task" | "screen" | "file" | "profile"
  task: string
  peer: string
  guide?: boolean
  expires: string
  artifact?: { bytes: number; sha256: string }
}
type Device = {
  resources: Profile
  node: string
  enabled: boolean
  shares: Share[]
  flows: Flow[] | null
}
type View = { flow: Flow; peer: string; share?: Share }
const el = (id: string) => document.getElementById(id)!
const box = (id: string) => el(id) as HTMLTextAreaElement
const sel = (id: string) => el(id) as HTMLSelectElement
const dlg = () => el("station") as HTMLDialogElement
const label: Record<string, string> = {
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
  s.startsWith("member/") ? "工作项 " + (i + 1) : s.startsWith("module/") ? s.slice(7) : title(s)
const esc = (s: unknown) =>
  String(s ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll('"', "&quot;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
const note = (s: string) => {
  el("stationStatus").textContent = s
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
  offers: { peer: string; share: Share }[] = []
let current = "",
  selected = "",
  sig = "",
  pinned: View | undefined
let polling = false,
  refreshing = false,
  pending = false,
  epoch = 0
const key = (v: View) => JSON.stringify([v.peer, v.flow.taskId])
const all = (): View[] => [...(device?.flows ?? []).map((flow) => ({ flow, peer: "" })), ...remote]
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
  replace(id, values.map((v) => `<option>${esc(v)}</option>`).join(""))
  if (values.includes(prev)) x.value = prev
}
// Each column represents a dependency depth. Keep back edges visible.
function graph(f: Flow) {
  const steps = f.steps.slice(0, 128)
  const positions = new Map<string, { x: number; y: number }>()
  const layers = new Map<string, number>(),
    rows: number[] = []
  for (let i = 0; i < steps.length; i++) {
    let changed = false
    for (const s of steps) {
      const deps = (f.links[s.stepId] ?? []).filter((d) => steps.some((t) => t.stepId === d))
      if (!layers.has(s.stepId) && deps.every((d) => layers.has(d))) {
        layers.set(s.stepId, Math.max(0, ...deps.map((d) => layers.get(d)! + 1)))
        changed = true
      }
    }
    if (!changed) break
  }
  for (const s of steps) {
    const d = layers.get(s.stepId) ?? 0
    positions.set(s.stepId, { x: 14 + d * 185, y: 15 + (rows[d] ?? 0) * 86 })
    rows[d] = (rows[d] ?? 0) + 1
  }
  const width = Math.max(1, rows.length) * 185,
    height = Math.max(1, ...rows.filter(Boolean)) * 86 + 16
  const edges = steps
    .flatMap((s) =>
      (f.links[s.stepId] ?? []).map((dep) => {
        const a = positions.get(dep),
          b = positions.get(s.stepId)!
        if (!a) return ""
        const x = a.x + 145,
          y = a.y + 31
        return `<path d="M${x} ${y} C${x + 24} ${y} ${b.x - 24} ${b.y + 31} ${b.x} ${b.y + 31}" marker-end="url(#flowArrow)"/>`
      }),
    )
    .join("")
  const nodes = steps
    .map((s, i) => {
      const marked = f.marks?.some((m) => m.stepId === s.stepId)
      return `<button data-step="${i}" aria-pressed="${s.stepId === selected}" class="step" data-state="${esc(s.state)}" title="${esc(stepTitle(s.stepId, i))}"><b>${marked ? "◆ " : ""}${esc(stepTitle(s.stepId, i))}</b><small>${esc(title(s.state))}</small></button>`
    })
    .join("")
  const root = el("diagram"),
    left = root.scrollLeft,
    top = root.scrollTop
  root.innerHTML = `<div class="graph"><svg width="${width}" height="${height}" aria-hidden="true"><defs><marker id="flowArrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M0 0L10 5L0 10" fill="#9ba6b8"/></marker></defs>${edges}</svg>${nodes}</div>`
  const canvas = root.querySelector<HTMLElement>(".graph")!
  canvas.style.width = width + "px"
  canvas.style.height = height + "px"
  root.querySelectorAll<HTMLElement>("[data-step]").forEach((btn, i) => {
    const pos = positions.get(steps[i].stepId)!
    btn.style.left = pos.x + "px"
    btn.style.top = pos.y + "px"
  })
  root.scrollLeft = left
  root.scrollTop = top
  root.querySelectorAll<HTMLElement>("[data-step]").forEach(
    (btn, i) =>
      (btn.onclick = () => {
        if (
          steps[i].stepId !== selected &&
          box("note").value &&
          !confirm("切换步骤并清空未发送的批注？")
        )
          return
        selected = steps[i].stepId
        box("note").value = ""
        pinned = undefined
        sig = ""
        draw()
      }),
  )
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
          `<button aria-pressed="${key(v) === current}"><b>${esc(v.peer || device.node)} / ${esc(v.flow.taskId)}</b><small>${esc(title(v.flow.phase))} · ${stamp(v.flow.updated)}</small></button>`,
      )
      .join("") || "<p>暂无任务</p>",
  )
  el("flowList")
    .querySelectorAll("button")
    .forEach(
      (btn, i) =>
        (btn.onclick = () => {
          if (box("note").value && !confirm("切换任务并清空未发送的批注？")) return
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
  if (!s) return
  selected = s.stepId
  const next = JSON.stringify([current, selected, f.revision, v.share?.id])
  if (next === sig) return
  sig = next
  el("flowTitle").textContent =
    `${f.taskId} · ${title(f.phase)}　 第 ${f.round} 轮　版本 ${f.planVersion}.${f.revision}`
  graph(f)
  el("selection").textContent = stepTitle(s.stepId, f.steps.indexOf(s)) + " · " + title(s.state)
  el("marks").innerHTML = (f.marks ?? [])
    .filter((m) => m.stepId === selected)
    .map(
      (m) =>
        `<p><small>${esc(m.author)} · ${stamp(m.at)} · ${m.kind === "guide" ? "引导" : m.kind === "mark" ? "标记" : "批注"}</small><br>${esc(m.text)}</p>`,
    )
    .join("")
  ;(el("guide") as HTMLButtonElement).disabled =
    !!(v.peer && !v.share?.guide) || ["completed", "failed", "cancelled"].includes(f.phase)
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
    (pinned.flow.revision !== f.revision ||
      pinned.share?.id !== v.share?.id ||
      key(v) !== key(pinned))
  ) {
    pinned = v
    throw new Error("任务状态已变化，请核对后重新提交")
  }
  sending = true
  try {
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
      const ratio = Math.min(960 / video.videoWidth, 720 / video.videoHeight, 1)
      canvas.width = video.videoWidth * ratio
      canvas.height = video.videoHeight * ratio
      ctx.drawImage(video, 0, 0, canvas.width, canvas.height)
      try {
        const blob = await new Promise<Blob | null>((ok) => canvas.toBlob(ok, "image/jpeg", 0.6))
        if (!blob || blob.size > 192 * 1024) throw new Error("帧过大")
        if (capture?.id !== share.id) return
        await binary("frame?id=" + encodeURIComponent(share.id), blob)
        setTimeout(frame, 1000)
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
function describe(p: Profile) {
  return [
    p.node,
    p.fingerprint,
    p.os + "/" + p.arch,
    p.cpu + " 线程",
    p.slots + " 空闲槽",
    p.tools.join(" · "),
    p.tags?.join(" · "),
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
function devices() {
  if (!device) return
  el("hostName").textContent = device.node
  el("connectHint").textContent = device.enabled
    ? "仅与已配对节点交换授权内容，窗口预览只读。"
    : "本机独立运行。使用启用 P2 的构建并指定 -node 后可配对。"
  el("pair").hidden = !device.enabled
  el("localResources").textContent = describe(device.resources)
  el("profileTools").hidden = !peers.length
  replace(
    "peers",
    peers
      .map(
        (p) =>
          `<span class="peer" data-online="${p.online}">${esc(p.node)} · ${p.online ? esc(p.route) : "离线"}</span>`,
      )
      .join(""),
  )
  options(
    "recipient",
    peers.map((p) => p.node),
  )
  options(
    "shareFlow",
    (device.flows ?? []).map((f) => f.taskId),
  )
  el("sharing").hidden = !peers.length
  replace(
    "grants",
    device.shares
      .map(
        (v) =>
          `<div class="row">${v.kind === "task" ? "任务 " + esc(v.task) : title(v.kind)} → ${esc(v.peer)} · 至 ${stamp(Date.parse(v.expires))}<button>撤回</button></div>`,
      )
      .join(""),
  )
  el("grants")
    .querySelectorAll("button")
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
          `<div class="row">来自 ${esc(peer)} · ${Number(s.artifact!.bytes)} 字节 <small>SHA256 ${esc(s.artifact!.sha256)}</small><button>接收并保存</button></div>`,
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
            const r = await fetch("/api/station", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ ...files[i], op: "receive" }),
            })
            if (!r.ok) throw new Error(await r.text())
            const url = URL.createObjectURL(await r.blob()),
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
async function poll() {
  if (!dlg().open || !device?.enabled || polling) return
  polling = true
  const gen = epoch
  try {
    const list = await call<Peer[]>("peers")
    const views: View[] = [],
      items: typeof offers = []
    const screens: { peer: string; data: string }[] = []
    await Promise.all(
      list
        .filter((p) => p.online)
        .map(async (p) => {
          const peer = p.node
          const shares = await call<Share[]>("list", { peer })
          await Promise.all(
            shares
              .slice(0, 64)
              .map(async (share) => {
                if (share.peer !== device.node || Date.parse(share.expires) <= Date.now()) return
                items.push({ peer, share })
                if (share.kind === "task") {
                  const flow = await call<Flow>("flow", { peer, share })
                  if (
                    flow.taskId === share.task &&
                    Array.isArray(flow.steps) &&
                    flow.steps.length &&
                    flow.workers &&
                    flow.links
                  )
                    views.push({ peer, share, flow })
                } else if (share.kind === "screen" && !el("deviceBoard").hidden) {
                  const data = await call<string>("preview", { peer, share })
                  if (typeof data === "string" && data.startsWith("/9j/"))
                    screens.push({ peer, data })
                }
              })
              .map((p) => p.catch(() => {})),
          )
        })
        .map((p) => p.catch(() => {})),
    )
    if (gen !== epoch) return
    peers = list
    offers = items
    remote = views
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
    peers = []
    devices()
    draw()
    note("连接中断，已清空远端视图")
  } finally {
    polling = false
  }
}
export function refreshStation() {
  if (!dlg()?.open) return
  if (refreshing) {
    pending = true
    return
  }
  refreshing = true
  void json<Device>("/api/flows")
    .then((data) => {
      device = data
      devices()
      draw()
      if (!peers.length) void poll()
    })
    .catch(() => note("同步失败"))
    .finally(() => {
      refreshing = false
      if (pending) {
        pending = false
        refreshStation()
      }
    })
}
export function setupStation() {
  const tab = (tasks: boolean) => {
    el("taskBoard").hidden = !tasks
    el("deviceBoard").hidden = tasks
    el("tasksTab").setAttribute("aria-pressed", String(tasks))
    el("devicesTab").setAttribute("aria-pressed", String(!tasks))
    if (tasks) el("screens").replaceChildren()
    else void poll()
  }
  on("stationOpen", () => {
    dlg().showModal()
    refreshStation()
    void poll()
  })
  on("closeStation", () => dlg().close())
  dlg().onclose = () => {
    epoch++
    el("matches").replaceChildren()
    remote = []
    peers = []
    offers = []
    el("screens").replaceChildren()
    box("pairData").value = ""
  }
  on("tasksTab", () => tab(true))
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
  for (const op of ["invite", "accept", "complete"])
    on(op, async () => {
      const payload = op === "invite" ? undefined : JSON.parse(box("pairData").value)
      if (payload && !confirm("请核对配对信息确实由目标设备提供，再继续。")) return
      const value = await call(op, { payload })
      box("pairData").value = op === "complete" ? "" : JSON.stringify(value)
      box("pairData").select()
      note(op === "complete" ? "设备已配对" : "请复制给配对方")
      void poll()
    })
  on("publishFlow", async () => {
    const peer = sel("recipient").value,
      task = sel("shareFlow").value,
      guide = (el("allowGuide") as HTMLInputElement).checked
    if (!peer || !task) throw new Error("请先选择设备和任务")
    if (
      !confirm(
        `向 ${peer} 共享 ${task} 的步骤和批注 15 分钟？${guide ? "对方可发送指令，影响本机任务。" : "对方只能标记和批注。"}`,
      )
    )
      return
    await call("share", { peer, task, guide })
    ;(el("allowGuide") as HTMLInputElement).checked = false
    refreshStation()
  })
  on("publishProfile", async () => {
    const peer = sel("recipient").value,
      tags = tagsOf("profileTags")
    if (
      !peer ||
      !confirm(
        "向 " + peer + " 共享此设备档案 15 分钟？\\n" + describe({ ...device.resources, tags }),
      )
    )
      return
    await call("profile", { peer, tags })
    note("已发布能力档案")
    refreshStation()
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
          note("已选择 " + p.node)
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
      const digest = Array.from(
        new Uint8Array(await crypto.subtle.digest("SHA-256", await f.arrayBuffer())),
        (v) => v.toString(16).padStart(2, "0"),
      ).join("")
      if (confirm(`向 ${peer} 共享 ${f.name}（${f.size} 字节）15 分钟？\nSHA256 ${digest}`)) {
        await binary("file?peer=" + encodeURIComponent(peer), f)
        refreshStation()
      }
    } catch (e) {
      note(String(e))
    }
  }
  setInterval(() => {
    if (dlg().open) {
      void poll()
      refreshStation()
    }
  }, 1500)
}
