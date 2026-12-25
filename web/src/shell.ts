import { mapCanvas } from "./map-canvas"
import { createDesk } from "./desk"
import { topology, mapState, subnetKey } from "./topology"
import type { State } from "./app"
import { icon, windowStack } from "./art"
import {
  call,
  connectWorkspace,
  esc,
  flowKey,
  graph,
  offerFile,
  phaseIcon,
  openFlow,
  receiveFile,
  revokeShare,
  showStation,
  stationView,
  peerState,
  refreshPeer,
  title,
} from "./station"
import type { Peer, Profile, View } from "./station"
import { collaboration } from "./partners"
import type { Entry } from "./partners"
import { avatar, baseName, button as btn, bytes, el, empty, nickname, patch, when } from "./ui"
import { Studio, saveFile } from "./studio"
import { coopCards } from "./coop"

type Room = { kind: "local" } | { kind: "nodes" | "direct" | "device"; peer: string }
const tabs = [
  ["tasks", "graph", "任务流程"],
  ["network", "nodes", "网络拓扑"],
  ["memory", "pool", "群体记忆"],
  ["inbox", "bell", "待处理"],
  ["results", "folder", "任务成果"],
  ["transfers", "transfer", "文件传输"],
]
const item = (name: string, sub: string) =>
  `<span class="caption"><b>${esc(name)}</b><small>${esc(sub)}</small></span>`
const live = (ok: boolean) => `<i class="alive ${ok ? "online" : ""}"></i>`
const note = (s: string) => `<p class="subtle">${esc(s)}</p>`
const tag = (name: string) => `<span class="portrait">${esc(Array.from(name)[0] || "人")}</span>`
const line = `<span class="spacer"></span>`
const row = (op: string, key: string, name: string, sub: string, glyph = "right") =>
  btn(op, key, item(name, sub) + icon(glyph), "listing")
export const studio = new Studio()
export function createShell(actions: {
  notify: (v: unknown) => void
  run: (op: string, id: string) => Promise<void>
  reveal: (id: string) => void
}) {
  const port = collaboration()
  const shell = el("shell")
  const handset = matchMedia("(max-width: 650px)")
  const sections = [
    ["network", "nodes", "设备"],
    ["chat", "chat", "对话"],
    ["tasks", "graph", "任务"],
    ["inbox", "bell", "通知"],
    ["more", "more", "更多"],
  ]
  const navigation = el("handNav")
  navigation.innerHTML = sections.map(([id, glyph, name]) =>
    btn("mobile", id, icon(glyph) + "<span>" + name + "</span>"),
  ).join("")
  function syncNavigation() {
    const page = shell.classList.contains("expanded") ? tab : "chat"
    const active = sections.some(([id]) => id === page) ? page : "more"
    for (const button of navigation.querySelectorAll("button")) {
      if (button.dataset.value === active) button.setAttribute("aria-current", "page")
      else button.removeAttribute("aria-current")
    }
  }
  function morePanel() {
    return '<div class="handMenu">' + [
      ["nav", "", "对话与联系人", "chat"],
      ["aside", "", "桌面与日程", "clock"],
      ["tab", "results", "任务成果", "folder"],
      ["tab", "transfers", "文件传输", "transfer"],
      ["tab", "memory", "群体记忆", "pool"],
      ["pair", "", "连接与授权", "lock"],
      ["settings", "", "本机设置", "settings"],
    ].map(([action, id, name, glyph]) =>
      btn(action, id, icon(glyph) + name + line + icon("right")),
    ).join("") + "</div>"
  }
  let state: State | undefined
  let scope = "own",
    room: Room = { kind: "local" },
    second = "",
    selected = "",
    tab = "tasks"
  let pinnedTask = false
  let dockTouched = false
  let map = mapState(),
    composingSearch = false,
    graphSig = "",
    lastRoom = ""
  let local: MediaStream | undefined,
    enlarged = "",
    busyDM = false
  let capabilities: string[] = []
  const drafts = new Map<string, string>()
  const screenDialog = el("bigScreen") as HTMLDialogElement
  const showPeer = () => (room.kind === "local" ? "" : room.peer)
  const localName = () => stationView().device?.node || "local"
  const fallbackName = (node: string) =>
    /^u-[a-f0-9]{32}\/d-[a-f0-9]{32}$/.test(node) ? "设备 " + node.slice(-6) : nickname(node)
  const label = (node: string) => {
    if (node === "local") return "本机"
    const name = node === localName() ? stationView().device?.resources.displayName :
      offers().find(o => o.peer === node && o.share.profile?.displayName && !o.share.boundTask)?.share.profile?.displayName
    return name || fallbackName(node)
  }
  const desk = createDesk(label,peer=>select(peer?{kind:"device",peer}:{kind:"local"}),render,actions.notify)
  const own = (p: Peer) => !!p.subject && p.subject === stationView().device?.resources.subject
  const available = (x: string) => stationView().peers.find((p) => p.node === x)
  const allowedPeers = (group: string) => {
    const { peers, device } = stationView()
    return peers.filter(p => (!!p.subject && p.subject === device?.resources.subject) === (group === "own"))
      .sort((a,b) => a.node.localeCompare(b.node))
  }
  const offers = () => stationView().offers.filter((x) => Date.parse(x.share.expires) > Date.now())
  const grants = () =>
    stationView().device?.shares.filter((s) => Date.parse(s.expires) > Date.now()) ?? []
  const views = () =>
    stationView().views.filter((v) => !v.share || Date.parse(v.share.expires) > Date.now())
  const nameFor = (v: View) => {
    if (v.plan) return v.plan.goal
    const id = v.flow.taskId
    return v.peer
      ? id
      : state?.timers?.find((t) => t.id === id)?.goal ||
          state?.tasks?.find((t) => t.request === id)?.goal ||
          state?.messages?.find((m) => m.id === id)?.text ||
          id
  }
  function channels() {
    const { device } = stationView(),
      ownGroup = scope === "own"
    const peers = allowedPeers(scope)
    const here = localName()
    const home = label(here)
    const names = new Map<string, string>()
    const jobs = new Map<string, number>()
    for (const {peer, share} of offers()) {
      if (!share.boundTask && share.profile?.displayName && !names.has(peer))
        names.set(peer, share.profile.displayName)
    }
    for (const {peer} of views()) jobs.set(peer, (jobs.get(peer) ?? 0) + 1)
    el("scope")
      .querySelectorAll<HTMLElement>("button")
      .forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.value === scope)))
    const self = btn(
      "local",
      "",
      avatar(localName()) + item("Rhyax", "与本机对话"),
      "channel" + (room.kind === "local" ? " current" : ""),
    )
    const list = peers
      .map((p) => {
        const n = p.node
        const busy = jobs.get(n)
        return btn(
          "nodes",
          n,
          avatar(n, p.online || p.connected === true) +
            `<span class="caption"><b>${esc(home)} ${icon("sync")} ${esc(names.get(n) || fallbackName(n))}</b><small>${live(p.online)}${p.online ? (busy ? busy + " 项共享任务" : peerState(p)) : peerState(p)}</small></span>`,
          "channel" +
            (room.kind === "nodes" && n === room.peer ? " current" : second === n ? " secondary" : ""),
          here + " ↔ " + n,
        )
      })
      .join("")
    const people = ownGroup ? "" : peers
      .map((p) =>
        btn(
          "direct",
          p.node,
          tag(p.subject || p.node) + item(p.subject || "已配对设备", p.node),
          "channel" + (room.kind === "direct" && room.peer === p.node ? " current" : ""),
          p.node,
        ),
      )
      .join("")
    patch(
      "channelsList",
      (ownGroup ? self+desk.channels(room.kind==="device"?room.peer:"") : `<div class="railLabel">联系人</div>` + people) +
        `<div class="railLabel">${ownGroup ? "节点对话" : "跨网节点"}${line}<small>${peers.length}</small></div>` +
        (list ||
          note(!device ? "正在获取设备…" : device.enabled ? "暂无已配对设备" : "当前为本机独立运行")) +
        btn("pair", "", icon("plus") + "连接与授权", "connect") +
        (device?.enabled ? btn("plans", "", icon("graph") + "司南计划", "connect") : ""),
    )
    patch(
      "identity",
      icon("pc") +
        item(label(localName()), device?.enabled ? "已连接子网" : "设备资源") +
        icon("right"),
    )
  }
  function entries(kind: "direct" | "nodes", peer: string) {
    return port.messages?.({ kind, peer }) ?? []
  }
  function exchanges(node: string) {
    const explicit = entries("nodes", node)
    const stream: Entry[] = [...explicit]
    // Only authenticated shared task annotations belong to this connection.
    // Internal scheduling events and other people's sessions never appear here.
    for (const v of views()) {
      if (
        v.peer !== node &&
        (v.peer ||
          !grants().some((g) => g.kind === "task" && g.peer === node && g.task === v.flow.taskId))
      )
        continue
      for (const m of v.flow.marks ?? []) {
        // Owners sign as their subject. The bridge attributes a delegated mark
        // to peer/<node>, even if both devices have the same subject.
        const self = v.peer ? "peer/" + localName() : stationView().device?.resources.subject
        const other = v.peer ? available(node)?.subject : "peer/" + node
        if (m.author !== self && m.author !== other) continue
        const mine = m.author === self
        const kind = m.kind === "guide" ? "引导" : m.kind === "mark" ? "标记" : "批注"
        stream.push({
          id: flowKey(v),
          at: m.at,
          from: label(mine ? localName() : node) + " · " + kind,
          mine,
          text: m.text || "标记了步骤",
          task: v.flow.taskId,
        })
      }
    }
    return stream.sort((a, b) => a.at - b.at)
  }
  function messages(kind: "direct" | "nodes", peer: string) {
    const list = kind === "nodes" ? exchanges(peer) : entries(kind, peer)
    return (
      list
        .map((m) => {
          const flow = views().find(
            (v) => v.flow.taskId === m.task && (flowKey(v) === m.id || v.peer === peer),
          )
          const ref = m.task
            ? flow
              ? btn("task", flowKey(flow), icon("graph") + esc(nameFor(flow)), "taskRef")
              : `<small>${esc(m.task)}</small>`
            : ""
          const files =
            m.attachments
              ?.map((f) =>
                btn(
                  "attachment",
                  JSON.stringify([kind, peer, f.id]),
                  icon("file") + esc(f.name) + " · " + bytes(f.bytes),
                  "sharedFile",
                ),
              )
              .join("") || ""
          return `<div class="exchange ${m.mine ? "sent" : ""}">${kind === "nodes" ? avatar(m.mine ? localName() : peer, m.mine || !!available(peer)?.online) : tag(m.from)}<div><small>${esc(m.from)}　${when(m.at)}</small><div class="bubble">${ref}${esc(m.text)}${files}</div></div></div>`
        })
        .join("") ||
      empty(
        kind === "nodes"
          ? "暂无可见交接。已授权的任务批注会显示在这里。"
          : port.messages
            ? "还没有消息"
            : "私聊服务尚未接入，可向这台设备共享文件。",
        kind === "nodes" ? "sync" : "people",
      )
    )
  }
  function conversations(): void {
    const id = showPeer(),
      ownRoom = room.kind === "local",
      pair = room.kind === "nodes",
      person = room.kind === "direct"
    const changed = lastRoom !== JSON.stringify([room, second])
    lastRoom = JSON.stringify([room, second])
    if (id && (!available(id)||room.kind==="device"&&!desk.canUse(id))) {
      room = { kind: "local" }
      second = ""
      lastRoom = ""
      return conversationsLocal()
    }
    desk.show(room.kind==="device"?id:"")
    el("local").hidden = !ownRoom
    el("channelsView").hidden = !pair
    el("privateRoom").hidden = !person
    const split =
      pair && stationView().peers.length > 1
        ? btn("split", "", icon("view") + (second ? "单窗" : "分屏"))
        : ""
    const caption = ownRoom
      ? "本机对话"
      : room.kind==="device" ? label(id)
      : pair && !second
        ? label(localName()) + "   ↔   " + label(id)
        : pair
          ? "节点对话"
          : available(id)?.subject || id
    patch(
      "roomHead",
      `<strong>${esc(caption)}</strong>${ownRoom ? "" : `<small>${pair ? icon("eye") + "只读" : room.kind==="device"?"设备工作台":"私聊 · " + esc(id)}</small>`}${line}${split}${btn("preview", "", icon("windows") + "预览", "", "打开本地文件预览")}`,
    )
    if (pair) {
      const target = el("channelsView")
      target.classList.toggle("split", !!second)
      const ids = [id, second].filter(Boolean).sort()
      const old = new Map(
        Array.from(target.querySelectorAll<HTMLElement>(".scrollChat"), (b) => [
          b.dataset.node,
          b.scrollTop,
        ]),
      )
      if (
        patch(
          "channelsView",
          ids
            .map(
              (n) =>
                `<section>${btn("focus", n, esc(label(localName())) + icon("sync") + esc(label(n)) + line + live(!!available(n)?.online), "pairHead" + (n === id ? " focused" : ""))}<div class="scrollChat" data-node="${esc(n)}">${messages("nodes", n)}</div></section>`,
            )
            .join(""),
        )
      )
        target
          .querySelectorAll<HTMLElement>(".scrollChat")
          .forEach((b) => (b.scrollTop = old.get(b.dataset.node) ?? b.scrollHeight))
    } else patch("channelsView", "")
    if (person) {
      if (changed) {
        el("privateRoom").innerHTML =
          `<div id="privateMessages" class="scrollChat"></div><div class="directComposer"><textarea aria-label="私聊消息" rows="2" placeholder="${port.send ? "发送私聊消息" : "文字私聊尚未接入"}" ${port.send ? "" : "disabled"}></textarea><div class="row">${btn("offer", id, icon("attach") + "共享图片、视频或文件")}${line}${port.send ? btn("sendDM", id, icon("send") + "发送") : ""}</div></div>`
        const input = el("privateRoom").querySelector("textarea")!
        input.value = drafts.get(id) || ""
        input.oninput = () => drafts.set(id, input.value)
      }
      if (patch("privateMessages", messages("direct", id) + coopCards(id)))
        el("privateMessages").scrollTop = el("privateMessages").scrollHeight
    } else el("privateRoom").replaceChildren()
  }
  function conversationsLocal(): void {
    scope = "own"
    channels()
    conversations()
  }
  function screenData(n: string) {
    if (n === localName()) return local || stationView().capture
    if (!offers().some((o) => o.peer === n && o.share.kind === "screen")) return
    return stationView().frames.get(n)
  }
  function frame(host: HTMLElement, n: string) {
    const data = screenData(n)
    if (!data) {
      host.replaceChildren()
      return
    }
    if (typeof data === "string") {
      const img = host.querySelector("img") ?? document.createElement("img")
      const src = "data:image/jpeg;base64," + data
      if (img.src !== src) img.src = src
      img.alt = n
      if (!img.isConnected) host.replaceChildren(img)
    } else {
      const v = host.querySelector("video") ?? document.createElement("video")
      v.muted = v.autoplay = v.playsInline = true
      if (!v.isConnected) host.replaceChildren(v)
      if (v.srcObject !== data) v.srcObject = data
    }
  }
  function sharedSchedule(peer: string) {
    const list = port.schedules?.(peer)
    const heading = `<div class="railLabel">${icon("clock")}定时任务</div>`
    if (!list) return heading + note("对方未共享日程。")
    return (
      heading +
      (list
        .map((t) => {
          const flow = t.task && views().find((v) => v.peer === peer && v.flow.taskId === t.task)
          const next = t.paused ? "已暂停" : when(t.next)
          return flow
            ? row("task", flowKey(flow), t.title, next, "clock")
            : `<div class="listing">${item(t.title, next)}</div>`
        })
        .join("") || note("暂无共享的定时任务。"))
    )
  }
  function inspector() {
    const n = showPeer(),
      localRoom = !n,
      ids = localRoom ? [localName()] : room.kind==="device"?[n]:[localName(), n]
    const grantsHere = offers().filter((o) => o.peer === n)
    const direct = room.kind === "direct"
    patch(
      "screenTitle",
      icon(direct ? "people" : "pc") +
        (localRoom ? "本机桌面" : direct ? "协作方" : "桌面预览") +
        line +
        btn("dismiss", "", icon("close"), "mobileNav", "关闭侧栏"),
    )
    const screen = (id: string) => {
      const self = id === localName()
      const body = screenData(id)
        ? btn(
            "enlarge",
            id,
            `<span data-frame="${esc(id)}"></span>${icon("expand")}`,
            "monitor",
            "放大 " + id,
          )
        : self
          ? btn("startLocal", "", windowStack + "<span>选择窗口预览</span>", "monitor chooseScreen")
          : empty("对方未共享桌面", "lock")
      const meta =
        localRoom && !local && !screenData(id)
          ? ""
          : `<div class="railName">${esc(label(id))}${line}${self && local ? btn("stopLocal", "", "停止预览") : "<small>仅查看</small>"}</div>`
      return meta + body
    }
    patch(
      "monitors",
      direct
        ? `<div class="contact">${tag(available(n)?.subject || n)}${item(available(n)?.subject || n, n)}</div>`
        : ids.map(screen).join(""),
    )
    el("monitors")
      .querySelectorAll<HTMLElement>("[data-frame]")
      .forEach((h) => frame(h, h.dataset.frame!))
    if (screenDialog.open) {
      if (!screenData(enlarged)) screenDialog.close()
      else frame(screenDialog.querySelector("div")!, enlarged)
    }
    const timers = [...(state?.timers ?? [])].sort((a, b) => a.next - b.next)
    patch(
      "schedule",
      localRoom
        ? `<div class="railLabel">${icon("clock")}定时任务${line}${btn("timers", "", icon("right"), "", "管理定时任务")}</div>` +
            (timers
              .map((t) =>
                row(
                  t.relay ? "relay" : "timers",
                  t.id,
                  t.goal,
                  t.relay?.paused ? "已暂停" : when(t.next) + " · " + t.when,
                  "clock",
                ),
              )
              .join("") || btn("timer", "", icon("plus") + "新建提醒", "createTimer"))
        : room.kind==="device"?desk.sidebar()
        : (direct ? "" : sharedSchedule(n)) +
            `<div class="railLabel">${icon("lock")}授权范围</div>` +
            (grantsHere
              .map((g) =>
                row(
                  (g.share.kind === "task" || g.share.kind === "sinan")
                    ? "task"
                    : g.share.kind === "profile"
                      ? "resource"
                      : g.share.kind === "screen"
                        ? "enlarge"
                        : g.share.kind === "plan"
                          ? "plans"
                          : "transfers",
                  (g.share.kind === "task" || g.share.kind === "sinan") ? JSON.stringify([g.peer, g.share.task]) : g.peer,
                  g.share.kind === "plan" ? (g.share.project ? "工程授权" : "计划授权") : title(g.share.kind),
                  when(Date.parse(g.share.expires)) + " 到期",
                ),
              )
              .join("") || note("暂无对方共享的内容")),
    )
    patch(
      "quickLinks",
      localRoom
        ? btn("lab", "", icon("pc") + "本机外设与实验" + line + icon("right")) +
          btn("results", "", icon("folder") + "任务成果" + line + icon("right")) +
            btn("transfers", "", icon("transfer") + "文件与传输" + line + icon("right"))
        : btn("rights", n, icon("lock") + "管理授权") + btn("profile", n, icon("pc") + "设备资源"),
    )
  }

  function taskPanel() {
    const list = views().sort((a, b) => b.flow.updated - a.flow.updated)
    const chosen = (pinnedTask && list.find((v) => flowKey(v) === selected)) || list[0]
    if (!chosen) {
      pinnedTask = false
      graphSig = ""
      return empty("发起任务后，这里会显示实时步骤与进度。", "graph")
    }
    selected = flowKey(chosen)
    const f = chosen.flow
    const rows = list
      .map((v) =>
        btn(
          "task",
          flowKey(v),
          phaseIcon(v.flow.phase) +
            item(nameFor(v), title(v.flow.phase) + " · " + label(v.peer || v.plan?.coordinator || localName()) + (v.plan ? " · " + v.plan.id.slice(-5) : "")),
          "listing" + (flowKey(v) === selected ? " chosen" : ""),
        ),
      )
      .join("")
    return `<div class="boards"><div class="taskRail">${rows}</div><div class="mapBody"><div class="mapLabel"><b>${esc(nameFor(chosen))}</b><small>${chosen.plan ? (chosen.plan.swarm ? "蜂群 · " : "司南 · ")+esc(label(chosen.plan.coordinator || chosen.peer || localName()))+" · "+ esc(title(f.phase)) : "第 " + f.round + " 轮"}</small>${line}${btn("details", selected, (chosen.plan ? "查看交接与修改" : "详情与批注") + icon("right"))}</div><div id="miniGraph"></div></div></div>`
  }
  function network() {
    const peers = allowedPeers(map.scope)
    const profiles = new Map<string, Profile>()
    for (const { peer, share } of offers()) {
      if (share.kind === "profile" && !share.boundTask && share.profile && !profiles.has(peer))
        profiles.set(peer, share.profile)
    }
    return topology({
      device: stationView().device,
      ownCount: 1 + allowedPeers("own").length,
      navigation: map,
      peers, profiles,
      localName: label(localName()),
      canUse: desk.canUse,
    })
  }

  function filterMap(event: Event) {
    const field = event.target
    if (!(field instanceof HTMLInputElement) || field.id !== "mapSearch" || composingSearch) return
    if (map.query === field.value) return
    map.query = field.value
    map.page = 0
    map.node = ""
    dock()
  }
  const body = el("dockBody")
  const canvas = mapCanvas(body)
  body.addEventListener("compositionstart", e => {
    if ((e.target as HTMLElement).id === "mapSearch") composingSearch = true
  })
  body.addEventListener("compositionend", e => {
    composingSearch = false
    filterMap(e)
  })
  body.addEventListener("input", filterMap)
  function pending(history = false) {
    const items = state?.messages?.filter((m) => m.card) ?? []
    const jobs = state?.tasks?.filter((x) => x.approval) ?? []
    const failed = views().filter((v) => ["paused", "failed", "conflict"].includes(v.flow.phase))
    return (
      desk.notices(!history) + jobs
        .map((x) => row("approval", x.approval!.id, x.goal, "待确认 · " + x.approval!.tool, "shield"))
        .join("") +
      items.map((x) => row("message", x.id, x.text, "需要回复 · " + when(x.at), "bell")).join("") +
      failed.map((v) => row("details", flowKey(v), nameFor(v), title(v.flow.phase), "pulse")).join("")
    )
  }
  function results() {
    const list = [...(state?.deliveries ?? [])].reverse()
    const messages = state?.messages ?? []
    const recorded = messages.filter((m) => m.rounds?.length)
    const active = state?.timers?.filter((t) => t.relay?.history?.length) ?? []
    const files = list
      .map((v) => {
        const flow = views().find((f) => !f.peer && f.flow.taskId === v.task)
        return row(
          "output",
          v.id,
          baseName(v.path),
          (flow ? nameFor(flow) : v.task) + " · " + when(v.at),
          "web",
        )
      })
      .join("")
    const rounds =
      recorded
        .reverse()
        .map((m) =>
          row(
            "receipts",
            m.id,
            m.text || "任务记录",
            m.rounds!.length + " 轮 · " + when(m.at),
            "graph",
          ),
        )
        .join("") + active.map((t) => row("relay", t.id, t.goal, "查看历轮结果", "graph")).join("")
    return `<div class="sheet"><div class="railLabel">已记录文件与交付记录${line}${btn("preview", "", icon("folder") + "打开本地成果")}</div>${files + rounds || empty("暂无交付记录。命令生成的文件可从本地打开。", "folder")}</div>`
  }
  function transfers() {
    const records = stationView().transfers
    const outgoing = new Map(records.filter((r) => r.grant).map((r) => [r.grant, r.name]))
    const uploads = grants().filter((g) => g.kind === "file")
    const download = offers().filter((g) => g.share.kind === "file" && g.share.artifact)
    const log = records
      .map(
        (r) =>
          `<div class="lineItem">${item(r.name, r.peer + " · " + when(r.at))}${line}<small>${esc(r.status)}</small></div>`,
      )
      .join("")
    const content =
      download
        .map(({ peer, share }) => {
          const k = JSON.stringify([peer, share.id])
          return `<div class="lineItem">${item("来自 " + peer, bytes(share.artifact!.bytes) + " · " + when(Date.parse(share.expires)) + " 到期")}${line}${btn("receive", k, "接收并预览")}${btn("save", k, "保存")}${port.resume ? btn("resume", k, "续传") : ""}</div>`
        })
        .join("") +
      uploads
        .map(
          (g) =>
            `<div class="lineItem">${item((outgoing.get(g.id) || "文件") + " → " + g.peer, bytes(g.artifact?.bytes ?? 0) + " · " + when(Date.parse(g.expires)) + " 到期")}${line}${btn("revoke", g.id, "撤回")}</div>`,
        )
        .join("")
    return `<div class="sheet"><div class="railLabel">当前授权与本次传输${line}${btn("rights", showPeer(), icon("sync") + "发送文件")}${btn("preview", "", icon("file") + "本地预览")}</div>${content + log || empty("暂无传输。配对后可向指定设备共享文件。", "file")}</div>`
  }
  function memory() {
    const list = port.memory?.() ?? []
    const guide = capabilities.includes("learning.search")
    const source = stationView().device?.guides
    const desk = stationView().device?.managed && stationView().device?.desk
    return `<div class="sheet"><div class="railLabel">群体记忆${line}${btn("settings", "", icon("settings") + "管理本机偏好与历史")}</div>
    ${desk ? `<div class="lineItem">${item("能力发现 · 最近七天", "本机 · " + (desk.experience?.join("、") || "尚无记录"))}${btn("routes", "", "管理共享")}</div>${(desk.peers ?? []).filter(p=>p.hints?.length).map(p=>`<div class="lineItem">${item(p.name || "设备 " + p.node.slice(-6),p.hints!.join("、"))}</div>`).join("")}` : ""}
    ${list.map((k) => `<div class="lineItem">${item(k.summary, "来源 " + k.source + " · 采用 " + k.adoptedBy.join("、") + " · 上次使用 " + when(k.lastUsed) + (k.expiresAt ? " · 到期 " + when(k.expiresAt) : ""))}${port.forget ? btn("forgetMemory", k.id, "移除") : ""}</div>`).join("") || note("本机偏好和历史记录不会自动公开。")}
    ${state ? `<div class="memoryLocal"><span>仅本机</span><small id="memoryUsage"></small>${btn("review", "", "查看清理建议")}</div>` : ""}
    ${guide ? `<div class="row guideQuery"><input id="guideCollection" value="${esc(source?.collection)}" aria-label="资料集" placeholder="资料集"><input id="guideVersion" value="${esc(source?.current)}" aria-label="版本" placeholder="版本"><input id="guideText" aria-label="检索内容" placeholder="查找本机资料">${btn("search", "", "检索资料")}</div><div id="citations"></div>` : ""}</div>`
  }
  function dock() {
    const waiting = pending()
    if (!dockTouched) shell.classList.toggle("collapsed", handset.matches || !views().length)
    const folded = shell.classList.contains("collapsed")
    const mapOpen = !folded && tab === "network"
    shell.classList.toggle("mapOpen", mapOpen)
    if (mapOpen) shell.classList.add("expanded")
    const fold = el("dock").querySelector<HTMLButtonElement>('[data-ui="collapse"]')!
    fold.ariaExpanded = String(!folded)
    fold.title = fold.ariaLabel = folded ? "打开全局面板" : "收起全局面板"
    el("alerts").classList.toggle("unread", !!waiting)
    navigation.querySelector('[data-value="inbox"]')!.classList.toggle("unread", !!waiting)
    syncNavigation()
    const heading = sections.find(([id]) => id === tab)?.[2] ?? tabs.find(([id]) => id === tab)?.[2]
    el("handTitle").textContent = heading || ""
    patch(
      "dockTabs",
      tabs
        .map(([id, glyph, name]) =>
          btn(
            "tab",
            id,
            icon(glyph) +
              "<span>" +
              name +
              "</span><small>" +
              ({
                tasks: "流程",
                network: "网络",
                memory: "记忆",
                inbox: "待办",
                results: "成果",
                transfers: "文件",
              }[id] || name) +
              "</small>",
            "tab" +
              (!folded && tab === id ? " chosen" : "") +
              (id === "inbox" && waiting ? " unread" : ""),
            name,
          ),
        )
        .join(""),
    )
    if (folded || (mapOpen && composingSearch)) return
    const html =
      tab === "more"
        ? morePanel()
        : tab === "tasks"
        ? taskPanel()
        : tab === "network"
          ? network()
          : tab === "memory"
            ? memory()
            : tab === "inbox"
              ? `<div class="sheet">${(handset.matches ? pending(true) : waiting) || empty(handset.matches ? "暂无通知" : "暂无待处理事项", "check")}</div>`
              : tab === "results"
                ? desk.notices(false)+results()
                : transfers()
    const focus = document.activeElement
    const search = mapOpen && focus instanceof HTMLInputElement && focus.id === "mapSearch" ? focus : null
    const caret = search?.selectionStart ?? 0
    const previous = mapOpen ? el("dockBody").querySelector<HTMLDetailsElement>(".netInfo[open]") : null
    const lastIndex = mapOpen ? body.querySelector<HTMLElement>(".netIndex") : null
    const scrollTop = lastIndex?.parentElement?.dataset.page === String(map.page) && !search ? lastIndex.scrollTop : 0
    if (patch("dockBody", html)) {
      canvas.sync()
      if (scrollTop) {
        const list = body.querySelector<HTMLElement>(".netIndex")
        if (list) list.scrollTop = scrollTop
      }
      const details = el("dockBody").querySelector<HTMLDetailsElement>(".netInfo")
      if (previous && details && previous.dataset.node === details.dataset.node) details.open = true
      graphSig = ""
      if (search) {
        const field = el("mapSearch") as HTMLInputElement | null
        field?.focus({ preventScroll: true })
        field?.setSelectionRange(caret, caret)
      }
      if (mapOpen && focus instanceof HTMLButtonElement && focus.closest(".netMap")) {
        const next = Array.from(el("dockBody").querySelectorAll<HTMLButtonElement>("button"))
          .find(b => b.dataset.ui === focus.dataset.ui && b.dataset.value === focus.dataset.value)
        next?.focus({ preventScroll: true })
      }
    }
    if (tab === "memory" && state)
      el("memoryUsage").textContent =
        `历史记录 ${bytes(state.used)} / ${bytes(state.limit)} · 暂存 ${state.days?.length ?? 0} 天`
    const v = views().find((v) => flowKey(v) === selected)
    if (tab === "tasks" && v && el("miniGraph")) {
      const next = JSON.stringify([selected, v.flow.revision, v.flow.updated])
      if (next !== graphSig) {
        graphSig = next
        graph(v.flow, el("miniGraph"), (step) => openFlow(selected, step))
      }
    }
  }
  function chooseTab(id: string) {
    dockTouched = true
    if (tab === "network" && id !== tab && !handset.matches) shell.classList.remove("expanded")
    tab = id
    shell.classList.remove("collapsed")
    if (handset.matches || innerHeight <= 550) shell.classList.add("expanded")
    dismiss()
    dock()
  }
  function returnToChat() {
    shell.classList.remove("expanded")
    if (handset.matches || tab === "network") {
      shell.classList.add("collapsed")
      shell.classList.remove("mapOpen")
    }
    // A later resize or incoming task may reopen the automatic progress dock.
    // Only an explicit visit to the device map should cover the conversation.
    if (tab === "network") tab = "tasks"
    syncNavigation()
  }
  handset.addEventListener("change", () => {
    if (tab === "more") tab = "tasks"
    if (tab === "network" && shell.classList.contains("mapOpen")) {
      dismiss()
      dock()
      return
    }
    dismiss()
    returnToChat()
    dockTouched = false
    dock()
  })
  function dismiss() {
    shell.removeAttribute("data-drawer")
    el("veil").hidden = true
  }
  function select(next: Room) {
    if (studio.visible && !studio.close()) return
    if (next.kind !== "local" && !available(next.peer)) return
    room = next
    second = ""
    if (next.kind !== "local") scope = own(available(next.peer)!) ? "own" : "people"
    returnToChat()
    dismiss()
    render()
    if (next.kind === "local") el("thread").scrollTop = el("thread").scrollHeight
  }
  function render() {
    if (!state) return
    if (second && !available(second)) second = ""
    channels()
    conversations()
    inspector()
    dock()
  }
  document.addEventListener("cooprefresh",()=>{if(room.kind==="direct")conversations()})
  async function offer(peer: string) {
    if (!available(peer)) throw Error("请先配对这台设备")
    const input = document.createElement("input")
    input.type = "file"
    input.onchange = async () => {
      const f = input.files?.[0]
      if (!f || !confirm("向 " + peer + " 共享 " + f.name + "（" + bytes(f.size) + "）15 分钟？"))
        return
      try {
        if (!available(peer)?.online) await refreshPeer(peer)
        await offerFile(peer, f)
        actions.notify("文件已共享，可在文件传输中撤回")
      } catch (e) {
        actions.notify(e)
      }
    }
    input.click()
  }
  async function receive(key: string, save: boolean) {
    const [peer, id] = JSON.parse(key)
    const g = offers().find((o) => o.peer === peer && o.share.id === id && o.share.kind === "file")
    if (!g?.share.artifact) throw Error("文件授权已失效")
    const blob = await receiveFile(peer, g.share)
    const f = await receivedFile(blob, g.share.artifact.sha256.slice(0, 10))
    if (save) saveFile(f)
    else {
      returnToChat()
      await studio.open(f, room.kind !== "nodes")
    }
  }

  async function act(op: string, id: string) {
    if(op.startsWith("desk")||op==="unquote")return desk.act(op,id)
    switch (op) {
      case "mobile":
        dismiss()
        if (id === "chat") {
          if (studio.visible && !studio.close()) return
          returnToChat()
          dock()
        } else {
          chooseTab(id)
        }
        return
      case "aside":
      case "nav":
        if (op === "aside" && !matchMedia("(max-width: 1000px)").matches) {
          shell.classList.toggle("hideSide")
          return
        }
        if (shell.dataset.drawer === op) return dismiss()
        shell.dataset.drawer = op
        el("veil").hidden = false
        return
      case "dismiss":
        return dismiss()
      case "scope":
        scope = id
        channels()
        return
      case "local":
        select({ kind: "local" })
        return
      case "nodes":
        if (second && room.kind === "nodes" && available(id) && !studio.visible) {
          if (id === second) second = room.peer
          room = { kind: "nodes", peer: id }
          dismiss()
          render()
          return
        }
        select({ kind: "nodes", peer: id })
        return
      case "direct":
        select({ kind: op, peer: id })
        return
      case "focus":
        if (id !== showPeer() && available(id)) {
          second = showPeer()
          room = { kind: "nodes", peer: id }
          scope = own(available(id)!) ? "own" : "people"
        }
        render()
        return
      case "split":
        second = second ? "" : stationView().peers.find((p) => p.node !== showPeer())?.node || ""
        render()
        return
      case "tab":
        chooseTab(id)
        return
      case "inbox":
      case "results":
      case "transfers":
        chooseTab(op)
        return
      case "collapse":
        dockTouched = true
        shell.classList.remove("expanded")
        shell.classList.toggle("collapsed")
        dock()
        return
      case "expand":
        dockTouched = true
        shell.classList.remove("collapsed")
        shell.classList.toggle("expanded")
        dock()
        return
      case "resource": {
        const peer = available(id)
        if (!peer) return
        map = own(peer) ? mapState("own", "", id) : mapState("people", subnetKey(peer), id)
        void refreshPeer(id).catch(actions.notify)
        chooseTab("network")
        canvas.locate(id)
        return
      }
      case "map":
      case "subnet":
        map = op === "map" ? mapState(id) : mapState("people", id)
        dock()
        return
      case "layout":
        map.layout = id === "index" ? "index" : "detail"
        map.node = ""
        map.page = 0
        dock()
        return
      case "clearMap":
        map.query = ""
        dock()
        return
      case "mapPage":
        map.page = (map.page + (id === "next" ? 1 : -1) + map.pages) % map.pages
        map.node = ""
        dock()
        return
      case "taskView":
        chooseTab("tasks")
        return
      case "leaveMap":
        dismiss()
        returnToChat()
        dock()
        return
      case "locate":
      case "node":
      case "gear": {
        if (op === "locate") map.layout = "detail"
        map.node = id
        dock()
        if (op === "locate") canvas.locate(id)
        if (op === "gear") {
          const details = body.querySelector<HTMLDetailsElement>(".netInfo")
          if (details && details.dataset.node === (id || localName())) {
            details.open = true
            details.scrollIntoView({ block: "nearest" })
          }
        }
        return
      }
      case "task":
        pinnedTask = true
        selected = id
        chooseTab("tasks")
        return
      case "details":
        return openFlow(id)
      case "lab":
      case "profile":
      case "plans":
      case "pair":
      case "rights":
        dismiss()
        showStation(op === "rights" ? "files" : op, id)
        return
      case "timer":
        select({ kind: "local" })
        return actions.run("example", "timer")
      case "timers":
        dismiss()
        return actions.run("settings", "")
      case "routes":
        dismiss()
        return showStation("routes")
      case "settings":
      case "relay":
      case "approval":
      case "receipts":
        dismiss()
        return actions.run(op, id)
      case "review":
        select({ kind: "local" })
        return actions.run("review", "")
      case "message":
        select({ kind: "local" })
        actions.reveal(id)
        return
      case "startLocal": {
        if (!navigator.mediaDevices?.getDisplayMedia) throw Error("此浏览器不支持窗口预览")
        const stream = await navigator.mediaDevices.getDisplayMedia({ video: true, audio: false })
        local?.getTracks().forEach((t) => t.stop())
        local = stream
        stream.getVideoTracks()[0].onended = () => {
          if (local === stream) {
            local = undefined
            inspector()
          }
        }
        inspector()
        return
      }
      case "stopLocal":
        local?.getTracks().forEach((t) => t.stop())
        local = undefined
        inspector()
        return
      case "enlarge":
        if (!screenData(id)) throw Error("正在等待已授权的画面，请稍后再试")
        enlarged = id
        screenDialog.querySelector("strong")!.textContent = label(id)
        screenDialog.showModal()
        inspector()
        return
      case "exitScreen":
        screenDialog.close()
        return
      case "preview":
        el("inspectFiles").click()
        return
      case "output": {
        returnToChat()
        const item = state?.deliveries?.find((f) => f.id === id)
        if (!item) return
        const r = await fetch("/api/outputs/" + encodeURIComponent(id))
        if (!r.ok) throw Error(await r.text())
        await studio.open(new File([await r.blob()], baseName(item.path)))
        return
      }
      case "offer":
        return offer(id)
      case "receive":
      case "save":
        return receive(id, op === "save")
      case "revoke":
        await revokeShare(id)
        return
      case "resume": {
        const [peer, grant] = JSON.parse(id)
        return port.resume?.(peer, grant)
      }
      case "sendDM": {
        const text = drafts.get(id)?.trim()
        if (!text || busyDM || !port.send || showPeer() !== id) return
        busyDM = true
        try {
          await port.send(id, text, [])
          if (drafts.get(id)?.trim() === text) {
            drafts.delete(id)
            lastRoom = ""
          }
          render()
        } finally {
          busyDM = false
        }
        return
      }
      case "attachment": {
        const [kind, peer, key] = JSON.parse(id)
        if (!port.attachment) throw Error("暂未接入附件下载")
        const file = await port.attachment({ kind, peer }, key)
        await studio.open(file, kind === "direct")
        return
      }
      case "forgetMemory":
        if (port.forget && confirm("从本机移除这条记忆？")) await port.forget(id)
        dock()
        return
      case "search": {
        const get = (k: string) => (el(k) as HTMLInputElement).value.trim()
        const args = {
          collection: get("guideCollection"),
          current: get("guideVersion"),
          text: get("guideText"),
        }
        if (Object.values(args).some((v) => !v)) throw Error("请填写资料集、版本和检索内容")
        const result = el("citations")
        result.textContent = "正在检索…"
        try {
          const r = await call<{ result?: { sources?: { source: string; excerpt: string }[] } }>(
            "read",
            {
              payload: {
                provider: "learning",
                capability: "learning.search",
                version: 1,
                arguments: args,
              },
            },
          )
          result.innerHTML =
            r.result?.sources
              ?.map((c) => `<p><b>${esc(c.source)}</b>　${esc(c.excerpt)}</p>`)
              .join("") || "未找到相关资料"
        } catch (e) {
          result.textContent = "暂时无法检索，请检查资料集和版本。"
          throw e
        }
        return
      }
    }
  }
  const picker = el("inspectFiles") as HTMLInputElement
  picker.multiple = false
  picker.onchange = () => {
    const f = picker.files?.[0]
    picker.value = ""
    if (f) {
      returnToChat()
      void studio.open(f).catch(actions.notify)
    }
  }
  screenDialog.onclose = () => {
    enlarged = ""
    screenDialog.querySelector("div")!.replaceChildren()
  }
  document.addEventListener("click", (e) => {
    const target = e.target as HTMLElement
    const info = el("dockBody").querySelector<HTMLDetailsElement>(".netInfo[open]")
    if (info && !info.contains(target)) info.open = false
    const b = target.closest<HTMLElement>("[data-ui]")
    if (!b) return
    const op = b.dataset.ui!
    if (["receive", "save"].includes(op)) (b as HTMLButtonElement).disabled = true
    void act(op, b.dataset.value ?? "")
      .catch(actions.notify)
      .finally(() => {
        if (["receive", "save"].includes(op)) (b as HTMLButtonElement).disabled = false
      })
  })
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !document.querySelector("dialog[open]")) {
      if ((e.target as HTMLElement).id === "mapSearch") return
      const info = el("dockBody").querySelector<HTMLDetailsElement>(".netInfo[open]")
      if (info) {
        info.open = false
        return
      }
      dismiss()
      returnToChat()
    }
  })
  window.addEventListener("pagehide", () => {
    local?.getTracks().forEach((t) => t.stop())
    local = undefined
  })
  connectWorkspace(
    render,
    (n) => n === enlarged || ((room.kind === "nodes" || room.kind==="device") && n === room.peer && !studio.visible),
  )
  void call<{ name: string }[]>("capabilities")
    .then((list) => {
      capabilities = (list ?? []).map((c) => c.name)
      if (tab === "memory") dock()
    })
    .catch(() => {})
  port.subscribe?.(render)
  return {
    update(next: State) {
      state = next
      render()
    },
    local: () => room.kind === "local" && !shell.classList.contains("expanded") && !shell.dataset.drawer && !studio.visible && !document.querySelector("dialog[open]"),
    special: desk.special,
    goHome: () => select({ kind: "local" }),
  }
}

// The transport currently carries a digest and size, not a trusted filename.
// Identify common media locally and leave unknown formats as downloads.
async function receivedFile(blob: Blob, id: string) {
  const data = new Uint8Array(await blob.slice(0, 512).arrayBuffer())
  const h = String.fromCharCode(...data)
  let type = "application/octet-stream",
    ext = "bin"
  if (h.startsWith("\x89PNG")) {
    type = "image/png"
    ext = "png"
  } else if (h.startsWith("\xff\xd8\xff")) {
    type = "image/jpeg"
    ext = "jpg"
  } else if (h.startsWith("GIF8")) {
    type = "image/gif"
    ext = "gif"
  } else if (h.startsWith("RIFF") && h.slice(8, 12) === "WEBP") {
    type = "image/webp"
    ext = "webp"
  } else if (h.slice(4, 8) === "ftyp") {
    type = "video/mp4"
    ext = "mp4"
  } else if (h.startsWith("\x1a\x45\xdf\xa3")) {
    type = "video/webm"
    ext = "webm"
  } else if (/^\s*<(?:!doctype html|html|main|body)\b/i.test(h)) ext = "html"
  return new File([blob], "收件-" + id + "." + ext, { type })
}
