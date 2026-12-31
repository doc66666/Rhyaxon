import {setupPeople} from "./people"
import {contactLabel} from "./contact"
import { receivedFile, receivedName } from "./received-file"
import { taskTitle, actionTitle, summary, prose } from "./presentation"
import { ask } from "./confirm"
import { Centers, centerLinks, centerName, isCenter } from "./centers"
import { MemoryFlow } from "./memory-flow"
import { WorkMethods } from "./work-methods"
import { mapCanvas } from "./map-canvas"
import { createDesk } from "./desk"
import { topology, mapState, subnetKey } from "./topology"
import type { State } from "./app"
import { icon, vignette, windowStack } from "./art"
import {
  call,
  connectWorkspace,
  esc,
  flowKey,
  flowMode,
  flowPhase, flowControls,
  taskMap,
  offerFile,
  phaseIcon,
  openFlow,
  deviceLabel,
  receiveFile,
  revokeShare,
  showStation,
  stationView,
  toggleWindow, windowState,
  peerState,
  refreshPeer,
  title,
} from "./station"
import type { Peer, Profile, View } from "./station"
import { chatPeers, contactKey, contactRoutes, collaboration } from "./partners"
import type { Entry, Knowledge } from "./partners"
import { avatar, baseName, button as btn, bytes, el, empty, nickname, patch, when } from "./ui"
import { Studio, saveFile, desktopFiles, outputAction, fileMenu } from "./studio"
import { coopCards, coopTasks, pendingInvites } from "./coop"
import { drawTaskMap } from "./task-map"

type Room = { kind: "local" } | { kind: "nodes" | "direct" | "device"; peer: string }
const tabs = [
  ["tasks", "graph", "任务流程"],
  ["network", "nodes", "网络拓扑"],
  ["results", "folder", "任务成果"],
  ["transfers", "transfer", "文件传输"],
]
const item = (name: string, sub: string) =>
  `<span class="caption"><b>${esc(name)}</b><small>${esc(sub)}</small></span>`
const live = (ok: boolean) => `<i class="alive ${ok ? "online" : ""}"></i>`
const note = (s: string) => `<p class="subtle">${esc(s)}</p>`
const tag = (name: string) => `<span class="portrait">${esc(Array.from(name)[0] || "人")}</span>`
const line = `<span class="spacer"></span>`
const vacant = (glyph: string, name: string, detail = "") =>
  `<div class="vacant">${vignette(glyph)}<strong>${esc(name)}</strong>${detail ? note(detail) : ""}</div>`
const sheetHead = (name: string, actions = "") =>
  `<div class="sheetHead"><h2>${name}</h2>${line}${actions}</div>`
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
  const centers = new Centers(dock,actions.notify)
  el("centerNav").innerHTML = centerLinks()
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
      ["tab", "devices", "设备中心", "pc"],
      ["tab", "abilities", "能力中心", "interlink"],
      ["tab", "memory", "记忆中心", "pool"],
      ["pair", "", "连接设备", "lock"],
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
  let map = mapState(),
    composingSearch = false,
    graphSig = "",
    lastRoom = ""
  let local: MediaStream | undefined,
    enlarged = ""
  let capabilities: string[] = []
  const drafts = new Map<string, {text:string; files:File[]; nonce:string; busy:boolean;quote?:string}>()
  const draft = (epoch:string) => {
    let value = drafts.get(epoch)
    if (!value) {
      value = {text:"",files:[],nonce:crypto.randomUUID(),busy:false}
      drafts.set(epoch,value)
    }
    return value
  }
  const unread = (p:Peer) => Math.max(0,(p.incoming ?? 0) - Math.max(p.readCount??0,Number(localStorage.getItem("chat.read."+p.chatEpoch) || 0)))
  const screenDialog = el("bigScreen") as HTMLDialogElement
  const showPeer = () => (room.kind === "local" ? "" : room.peer)
  const localName = () => stationView().device?.node || "local"
  const fallbackName = (node: string) =>
    /^u-[a-f0-9]{32}\/d-[a-f0-9]{32}$/.test(node) ? "设备 " + node.slice(-6) : nickname(node)
  const label = (node: string) => node === "local" ? "本机" : deviceLabel(node)
  const desk = createDesk(label,peer=>select(peer?{kind:"device",peer}:{kind:"local"}),render,actions.notify)
  const own = (p: Peer) => !!p.subject && p.subject === stationView().device?.resources.subject
  const available = (x: string) => stationView().peers.find((p) => p.node === x) ?? stationView().chatMirrors.find(p=>p.node===x)
  const personName = (p:Peer) => contactLabel(localName(),p.node) || (p.subject?.startsWith("u-") ? "用户 "+p.subject.slice(-6) : p.subject || "已配对用户")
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
    if (v.plan) return taskTitle(v.plan.goal)
    const id = v.flow.taskId
    return v.peer
      ? taskTitle(id)
      : state?.timers?.find((t) => t.id === id)?.goal ||
          state?.tasks?.find((t) => t.request === id)?.goal ||
          state?.messages?.find((m) => m.id === id)?.text ||
          taskTitle(id,"本机任务")
  }
  const addPerson=setupPeople(peer=>select({kind:"direct",peer}),()=>showStation("pair","legacy"))
  function channels() {
    const { device } = stationView(),
      ownGroup = scope === "own"
    const peers = allowedPeers(scope)
    const invites = pendingInvites()
    const pending = invites.size>0 || chatPeers().some(p=>unread(p)>0)
    el("scope").querySelector('[data-value="people"]')?.classList.toggle("newChat",pending)
    document.querySelector(".mobileNav")?.classList.toggle("newChat",pending)
    const here = localName()
    const managed = ownGroup && device?.managed && device.desk
    const jobs = new Map<string, number>()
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
        if (managed && desk.canUse(n)) {
          const viewing = room.kind === "nodes" && n === room.peer
          const active = viewing || room.kind === "device" && n === room.peer
          const state = [peerState(p), n === managed.choice.node ? "司南" : "", busy ? busy+" 项任务" : ""].filter(Boolean)
          const head = btn("desk", n, avatar(n, p.online || !!p.connected) + item(label(n), state.join(" · ")),
            "channel" + (active ? " current" : second === n ? " secondary" : ""), "进入工作台 · " + label(n))
          const link = btn("nodes", n, icon("sync"), "channelHandoff" + (viewing ? " active" : ""), "查看节点交接 · " + label(n))
          return `<div class="deviceChannel">${head}${link}</div>`
        }
        return btn(
          "nodes",
          n,
          avatar(n, p.online || p.connected === true) +
            `<span class="caption"><b>${esc(label(n))}</b><small>${live(p.online)}${p.online ? (busy ? busy + " 项共享任务" : peerState(p)) : peerState(p)}</small></span>`,
          "channel" +
            (room.kind === "nodes" && n === room.peer ? " current" : second === n ? " secondary" : ""),
          label(here) + " ↔ " + label(n),
        )
      })
      .join("")
    const contacts = new Map<string,Peer[]>()
    for (const p of chatPeers()) {
      const key=contactKey(p)
      const list=contacts.get(key)??[]
      list.push(p)
      contacts.set(key,list)
    }
    const people = ownGroup ? "" : Array.from(contacts.values()).map(group=>{
      const invitation=group.find(p=>p.route!=="synced" && invites.has(p.node))
      const p=invitation ?? group.find(p=>room.kind==="direct"&&p.node===room.peer) ?? group[0]
      const count=group.reduce((n,p)=>n+unread(p),0)
      const subtitle=invitation?"协作邀请 · 待回复":p.route==="synced"?"来自我的设备":group.length>1?group.filter(t=>t.online).length+" / "+group.length+" 台在线":peerState(p)+" · "+p.node.slice(-6)
      return btn("direct",p.node,tag(personName(p))+item(personName(p),subtitle)+
        (count?`<span class="dmUnread">${count}</span>`:""),
        "channel"+(room.kind==="direct"&&room.peer===p.node?" current":""),personName(p))
    }).join("")

    const peopleView=!!device?.networkSetup && !ownGroup
    patch(
      "channelsList",
      peopleView ? btn("people","",""+icon("plus")+"添加联系人","peopleAdd") +
        `<div class="railLabel">联系人${line}<small>${contacts.size}</small></div>` +
        (people||`<div class="peopleIntro">${icon("people")}<b>还没有联系人</b><p>在同一灯塔发现用户，或输入对方的联系码。</p></div>`) +
        `<button class="connect" data-co="profile">${icon("settings")}备注与委托权限</button>` :
      (ownGroup ? self : `<div class="railLabel">联系人</div>` + people) +
        (managed ? "" : `<div class="railLabel">${ownGroup ? "节点对话" : "跨网节点"}${line}<small>${peers.length}</small></div>`) +
        (list || note(!device ? "正在获取设备…" : device.enabled ? "暂无已配对设备" : "当前为本机独立运行")) +
        (managed ? btn("deskManage", "", icon("settings") + "设备与司南", "connect") : "") +
        btn("pair", "", icon("plus") + "连接设备", "connect"),
    )
    patch(
      "identity",
      icon("pc") +
        item(label(localName()), device?.enabled ? "已连接子网" : "设备资源") +
        icon("right"),
    )
  }
  function entries(kind: "direct" | "nodes", peer: string) {
    return port.history({kind,peer}).items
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
  let chatQuery="", searchSeq=0
  async function searchChat(peer:string, value:string) {
    const turn=++searchSeq
    chatQuery=value.toLocaleLowerCase().trim()
    conversations()
    if(!chatQuery)return
    const target={kind:"direct" as const,peer}
    const epoch=available(peer)?.chatEpoch
    // Page through local records only. Typing again or changing rooms cancels the scan.
    await new Promise(resolve=>setTimeout(resolve,200))
    while(turn===searchSeq && epoch && epoch===available(peer)?.chatEpoch){
      const h=port.history(target)
      if(h.error || !h.before)break
      if(h.loading)await new Promise(resolve=>setTimeout(resolve,50))
      else await port.older(target)
    }
  }
  function messages(kind: "direct" | "nodes", peer: string, cards: ReturnType<typeof coopCards>=[]) {
    const cardCount=cards.length
    const history = port.history({kind,peer})
    const list = kind === "nodes" ? exchanges(peer) : entries(kind, peer).filter(m=>!chatQuery ||
      [m.text,...(m.attachments??[]).map(f=>f.name)].some(s=>s.toLocaleLowerCase().includes(chatQuery)))
    const more = history.error || history.before ? btn("chatBefore",JSON.stringify({kind,peer}),history.error ? "加载失败 · 重试" : "查看更早的记录","chatBefore") : ""
    const groups: Entry[][] = []
    for (const m of list) {
      const group = groups.at(-1), last = group?.at(-1)
      if (kind==="nodes" && m.task && last && group && group.length<6 &&
          last.task===m.task && last.from===m.from && last.mine===m.mine &&
          (m.from===peer || m.from===localName()) && m.at-last.at<180_000)
        group.push(m)
      else groups.push([m])
    }
    const tasks = kind==="nodes" ? views() : []
    const jobs = kind==="nodes" ? coopTasks() : []
    const searchStatus=chatQuery&&kind==="direct" ? `<small class="dmMatches">${list.length + cardCount} 条匹配${history.before&&!history.error?" · 正在检索更早的记录":""}</small>` : ""
    const rows = groups.map((group) => {
          const m = group[0]
          const flow = tasks.find(
            v => v.flow.taskId === m.task && (flowKey(v) === m.id || v.peer === peer || !v.peer && v.plan),
          )
          const job = m.task && jobs.find(j => j.job === m.task)

          const ref = m.task
            ? flow || job
              ? btn("task", job ? job.id : flowKey(flow!), icon("graph") + esc(job ? job.goal : nameFor(flow!)), "taskRef")
              : `<small>${esc(taskTitle(m.task,"历史任务"))}</small>`
            : ""
          const status = m.state ? {sent:"已送达",out:"等待送达",failed:"未送达 · 请检查配对和版本"}[m.state] : ""

          const files =
            m.attachments
              ?.map((f) =>
                btn(
                  "attachment",
                  JSON.stringify([kind, peer, f.id, m.mine]),
                  icon("file") + esc(f.name) + " · " + bytes(f.bytes),
                  "sharedFile",
                ),
              )
              .join("") || ""
          const quoted=kind==="direct" && m.text.match(/^> ([^\r\n]+)\r?\n\r?\n([\s\S]*)$/)
          const content = quoted
            ? `<span class="chatText"><span class="quotedLine">${esc(quoted[1])}</span>${esc(quoted[2])}</span>`
            : group.length===1
            ? `<span class="chatText">${esc(kind==="nodes"?prose(m.text):m.text)}</span>`
            : `<ol class="chatEvents">${group.map(event=>
              `<li><time>${new Date(event.at).toTimeString().slice(0,8)}</time><span class="chatText">${esc(prose(event.text))}</span></li>`
            ).join("")}</ol>`
          const sender = kind==="direct" ? (m.mine ? "我" : personName(available(peer)!)) : (m.from===peer || m.from===localName()) ? label(m.from) : m.from
          const html = `<div class="exchange ${m.mine ? "sent" : ""}">${kind === "nodes" ? avatar(m.mine ? localName() : peer, m.mine || !!available(peer)?.online) : tag(sender)}<div><small>${esc(sender)}　${when(m.at)}${status ? `　<span data-delivery="${m.state}">${status}</span>` : ""}</small><div class="bubble">${ref}${content}${files}</div>${kind==="direct" ? `<div class="chatOps">${btn("dmQuote",JSON.stringify([m.id,m.mine]),"引用")}${m.state==="failed" && port.retry ? btn("dmRetry",m.id,"重新发送"):""}</div>` : ""}</div></div>`

          return {at:m.at,html}
        })
    // Preserve the message order around each accepted request. New invitations
    // stay reachable at the bottom even in a long private conversation.
    if (cards.length) rows.push(...cards)
    if (cards.length) rows.sort((a,b)=>a.at-b.at)
    return searchStatus + more + (rows.map(row=>row.html).join("") ||
      empty(
        kind === "nodes"
          ? "暂无可见交接。任务委托、结果和批注会显示在这里。"
          : history.loading ? "正在获取消息…" : chatQuery?"未找到匹配的消息、附件或委托":"还没有消息",

        kind === "nodes" ? "sync" : "people",
      )
    )
  }
  function conversations(): void {
    const id = showPeer(),
      ownRoom = room.kind === "local",
      pair = room.kind === "nodes",
      person = room.kind === "direct"
    const epoch = available(id)?.chatEpoch || ""
    const synced = person && available(id)?.route==="synced"
    const nextRoom = JSON.stringify([room, second, epoch])
    const changed = lastRoom !== nextRoom
    lastRoom = nextRoom
    if(changed){searchSeq++;chatQuery=""}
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
          : personName(available(id)!)
    patch(
      "roomHead",
      `<strong>${esc(caption)}</strong>${ownRoom ? "" : `<small>${pair ? icon("eye") + "只读" : room.kind==="device"?"设备工作台":synced?"私聊 · 跨设备同步":"私聊"}</small>`}${line}${split}${person&&!synced&&stationView().device?.networkSetup?`<button data-ui="nodes" data-value="${esc(id)}">${icon("sync")} 查看交接</button>`:""}${btn("preview", "", icon("windows") + "预览", "", "打开本地文件预览")}`,
    )
    if (pair) {
      const target = el("channelsView")
      target.classList.toggle("split", !!second)
      const ids = [id, second].filter(Boolean).sort()
      const old = new Map(
        Array.from(target.querySelectorAll<HTMLElement>(".scrollChat"), (b) => [
          b.dataset.node,
          b.scrollHeight - b.scrollTop - b.clientHeight < 44 ? undefined : b.scrollTop,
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
      if (changed) document.dispatchEvent(new Event("cooprequest"))
      const d = draft(epoch)
      if (changed) {
        el("privateRoom").innerHTML =
          `<label class="dmSearch">${icon("search")}<input type="search" placeholder="查找消息、附件或委托" aria-label="查找消息、附件或委托"></label><div id="privateMessages" class="scrollChat"></div><div class="directComposer"><div id="dmQuote"></div><div id="dmFiles"></div><textarea aria-label="私聊消息" rows="2" placeholder="发送消息，或粘贴图片"></textarea><input type="file" multiple hidden id="dmPicker"><div class="row">${btn("dmPick",id,icon("attach")+"附件","","添加图片、视频或文件")}${synced?"":`<button data-co="direct" data-id="${esc(id)}">${icon("graph")}委托</button>`+btn("offer",id,icon("clock")+"临时共享","","单独共享文件 15 分钟，可撤回")}${line}${btn("sendDM",id,icon("send")+"发送")}</div></div>`
        const input = el("privateRoom").querySelector("textarea")!
        const find = el("privateRoom").querySelector<HTMLInputElement>("input[type=search]")!
        find.oninput=()=>void searchChat(id,find.value).catch(actions.notify)
        const picker = el("dmPicker") as HTMLInputElement
        input.value = d.text
        input.oninput = () => { d.text = input.value; d.nonce=crypto.randomUUID() }
        input.onkeydown = e => {
          if (e.key==="Enter" && !e.shiftKey && !e.isComposing && !handset.matches) {
            e.preventDefault()
            void act("sendDM",id).catch(actions.notify)
          }
        }
        const add = (files:FileList) => {
          const next = [...d.files,...Array.from(files)]
          if (next.reduce((size,f)=>size+f.size,0)>64*1024*1024) return actions.notify("附件合计不超过 64 MiB")
          d.files = next
          d.nonce = crypto.randomUUID()
          render()
        }
        picker.onchange = () => {if(picker.files) add(picker.files); picker.value=""}
        input.onpaste = e => {
          if (e.clipboardData?.files.length) {e.preventDefault(); e.stopPropagation(); add(e.clipboardData.files)}
        }
      }
      patch("dmQuote",d.quote?btn("dmUnquote","",`<span>${esc(d.quote)}</span>`+icon("close"),"","取消引用"):"")
      patch("dmFiles",d.files.map((f,i)=>btn("dmRemove",String(i),icon("file")+`<span>${esc(f.name)}</span>${bytes(f.size)}`+icon("close"),"","移除 "+f.name)).join(""))
      const submit = el("privateRoom").querySelector<HTMLButtonElement>("[data-ui=sendDM]")!
      submit.disabled = d.busy || !epoch
      const box = el("privateMessages")
      const follow = changed || box.scrollHeight-box.clientHeight-box.scrollTop<44
      const routes=contactRoutes(id)
      const peers=routes.filter(p=>p.route!=="synced").map(p=>p.node)
      const cards=coopCards(peers,chatQuery)
      if (patch("privateMessages", messages("direct", id, cards)) && follow)
        box.scrollTop = box.scrollHeight
      const history=port.history({kind:"direct",peer:id})
      if (!chatQuery && routes.some(unread) && follow && !document.hidden && !studio.visible && !shell.classList.contains("expanded") &&
          !history.loading && !history.error && history.version>=routes.reduce((n,p)=>n+(p.chatVersion??0),0)) {
        port.read?.(id)
        for(const p of routes) localStorage.setItem("chat.read."+p.chatEpoch,String(p.incoming??0))
        channels()
      }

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
    const grantsHere = offers().filter((o) => o.peer === n && !o.share.automatic)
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
          : windowState(id) ? btn("window",id,windowStack+"<span>"+windowState(id)+"</span>","monitor chooseScreen") : empty("对方未共享桌面", "lock")
      const meta =
        localRoom && !local && !screenData(id)
          ? ""
          : `<div class="railName">${esc(label(id))}${line}${self && local ? btn("stopLocal", "", "停止预览") : !self && screenData(id) && windowState(id) ? btn("window",id,windowState(id)) : "<small>仅查看</small>"}</div>`
      return meta + body
    }
    patch(
      "monitors",
      direct
        ? `<div class="contact">${tag(personName(available(n)!))}${item(personName(available(n)!),available(n)?.route==="synced"?"经我的设备同步":fallbackName(n))}</div>`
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
    const pendingSchedules = (state?.messages??[]).filter(m=>m.card?.schedule)
    patch(
      "schedule",
      localRoom
        ? `<div class="railLabel">${icon("clock")}定时任务${line}${timers.length ? btn("timer", "", icon("plus"), "", "新建提醒") : ""}${btn("timers", "", icon("right"), "", "管理定时任务")}</div>` +
            pendingSchedules.map(m=>{
              const draft=m.card!.schedule!
              const time=draft.delay?icon("clock"):draft.next?new Date(draft.next).toLocaleTimeString("zh-CN",{hour:"2-digit",minute:"2-digit",hour12:false}):"—"
              return btn("draftSchedule",m.id,`<time>${time}</time>`+item(draft.goal||"补充日程",m.card!.kind==="when"?"信息待补充":draft.delay?draft.when+" · 确认后计时":"待确认"),"listing timerEntry pendingTime")
            }).join("") +
            (timers
              .map((t) => {
                const clock = new Date(t.next).toLocaleTimeString("zh-CN", {hour: "2-digit", minute: "2-digit", hour12:false})
                return btn(t.relay ? "relay" : "timers", t.id,
                  `<time>${t.relay?.paused ? icon("pause") : clock}</time>` +
                  item(t.goal, t.relay?.paused ? "已暂停" : new Date(t.next).toLocaleDateString("zh-CN",{month:"short",day:"numeric"}) + " · " + t.when),
                  "listing timerEntry")
              })

              .join("") || btn("timer", "", icon("plus") + "新建提醒", "createTimer"))
        : room.kind==="device"?desk.sidebar()
        : direct && available(n)?.route==="synced" ? note("消息与附件已保存到本机。回复会由已配对的设备转交，离线时自动排队。") : (direct ? "" : sharedSchedule(n)) +
            `<div class="railLabel">${icon("lock")}共享内容</div>` +
            (grantsHere
              .map((g) =>
                row(
                  (g.share.kind === "task" || g.share.kind === "sinan")
                    ? "task"
                    : g.share.kind === "profile"
                      ? "resource"
                      : g.share.kind === "screen"
                        ? "enlarge"
                        : g.share.kind === "plan" || g.share.kind === "swarm"
                          ? "resource"
                          : "transfers",
                  (g.share.kind === "task" || g.share.kind === "sinan") ? JSON.stringify([g.peer, g.share.task]) : g.peer,
                  g.share.kind === "plan" ? (g.share.project ? "工程协作" : "计划协作") : title(g.share.kind),
                  when(Date.parse(g.share.expires)) + " 到期",
                ),
              )
              .join("") || note("暂无对方共享的内容")),
    )
    patch(
      "quickLinks",
      localRoom
        ? ""
        : direct && available(n)?.route==="synced" ? btn("pair","",icon("lock")+"管理设备") : btn("rights", n, icon("windows") + "共享窗口与进度") + btn("resource", n, icon("pc") + "设备资源"),
    )
  }

  // Keep the scene mounted while other tasks move in the rail.
  const taskBoard = '<div class="boards"><div class="taskRail" id="taskRail"></div><div class="mapBody"><div id="taskHeader"></div><div id="miniGraph"></div><div id="taskFooter"></div></div></div>'
  function taskPanel() {
    const jobs = coopTasks()
    const local = views().map(v=>({
      id:flowKey(v), goal:nameFor(v), updated:v.flow.updated, phase:flowPhase(v), mode:flowMode(v),
      status:title(flowPhase(v)), round:v.flow.round, view:v, map:()=>taskMap(v),
    }))
    const list = [...local,...jobs].sort((a,b)=>b.updated-a.updated)
    const chosen = (pinnedTask && list.find(v=>v.id===selected)) || list[0]
    if (!chosen) {
      pinnedTask = false
      graphSig = ""
      patch("dockBody",empty("发起任务后，这里会显示实时步骤与进度。","graph"))
      return
    }
    selected = chosen.id
    const v = "view" in chosen ? chosen.view : undefined
    const job = "job" in chosen ? chosen.job : ""
    const child = "child" in chosen && local.find(t => !t.view.peer && t.view.plan?.id === chosen.child && t.view.plan.parent === job)
    const parent = v?.plan?.parent && !v.peer && jobs.find(j=>j.job===v.plan?.parent)
    const map = chosen.map()
    const points = map.points.filter(p=>!job || p.id!=="request")
    const done = points.filter(p=>p.state==="completed").length
    const running = points.filter(p=>p.state==="running")
    const blocked = points.filter(p=>["blocked","failed","uncertain"].includes(p.state))
    const swarm = v?.plan?.swarm
    const modeIcon = job || parent ? "interlink" : swarm ? "swarm" : "graph"
    const owner = v ? label(v.plan?.coordinator || v.peer || localName()) : ""
    const stats = swarm ? `已接单 ${points.length} 步` : `${done} / ${points.length} ${job ? "方交付" : "完成"}`
    const live = running.map(p=>job ? p.name : p.actor).filter((n,i,a)=>n && a.indexOf(n)===i)
    const current = live.length ? live.join("、")+" · "+(running.length>1 ? running.length+" 项并行" : running[0].status)
      : blocked.length && chosen.phase==="running" ? blocked[0].name+" · "+blocked[0].status : chosen.status
    const sub = [owner,chosen.round ? "第 "+chosen.round+" 轮" : "",v?.plan?.revision ? "v"+v.plan.revision : ""].filter(Boolean).join("  /  ")
    const details = job ? `<button type="button" data-co="job" data-id="${esc(job)}">协作详情${icon("right")}</button>` :
      btn("details",selected,(v?.plan ? "查看交接" : "详情与批注")+icon("right"))
    const jump = child ? btn("task",child.id,"本子网执行"+icon("right")) : parent ? btn("task",parent.id,"全局协作"+icon("right")) : ""
    patch("taskRail",list.map(t=>btn("task",t.id,phaseIcon(t.phase)+item(t.goal,t.mode+" · "+t.status),"listing"+(t.id===selected?" chosen":""),t.goal+" · "+t.mode+" · "+t.status)).join(""))
    patch("taskHeader",`<div class="mapLabel"><span class="taskMode">${icon(modeIcon)}${esc(chosen.mode)}</span><small>${esc(sub)}</small>${line}${jump}${v ? flowControls(v):""}${details}</div>
      <div class="taskHero"><div><b title="${esc(chosen.goal)}">${esc(chosen.goal)}</b>
      <small>${esc(current)}${blocked.length && running.length ? " · "+blocked.length+" 项受阻" : ""}</small></div>
      ${points.length ? `<div class="taskStats">${stats}<span>${points.map(p=>`<i data-state="${esc(p.state)}"></i>`).join("")}</span></div>` : ""}</div>`)
    const end = job ? "按子网回执更新" : swarm ? "按接单顺序动态展开" : "按依赖关系排列"
    patch("taskFooter",`<span>已完成</span><span>执行中</span><span>待执行</span><small>${end}</small>`)
    const next = JSON.stringify(map)
    if (next !== graphSig) {
      graphSig = next
      drawTaskMap(el("miniGraph"),map,step => {
        if (!job) return openFlow(chosen.id,step)
        const link = el("taskHeader").querySelector<HTMLButtonElement>('[data-co="job"]')!
        link.dataset.slot = step
        link.click()
        delete link.dataset.slot
      })
    }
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
      rows: stationView().subnetRows,
      peers: peers.map(p=>({...p,displayName:own(p)?label(p.node):personName(p)})), profiles,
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
  body.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" || event.isComposing || (event.target as HTMLElement).id !== "guideText") return
    event.preventDefault()
    body.querySelector<HTMLButtonElement>('[data-ui="search"]')?.click()
  })
  let inboxFilter="all"
  function inbox(){
    const filters=[["all","全部"],["act","待处理"],["timer","定时结果"],["issue","需关注"]]
    const toolbar=filters.map(([key,name])=>btn("inboxFilter",key,name,key===inboxFilter?"active":"")).join("")
    const content=pending(true,inboxFilter)
    return `<div class="sheet library">${sheetHead("通知")}<div class="noticeFilters">${toolbar}</div>${content||vacant("check","暂无相关通知")}</div>`
  }
  function pending(history = false, filter="all") {
    const items = state?.messages?.filter((m) => m.card) ?? []
    const jobs = state?.tasks?.filter((x) => x.approval) ?? []
    const failed = views().filter((v) => ["paused", "failed", "conflict"].includes(v.flow.phase))
    return (
      (filter==="all"||filter==="timer"?desk.notices(!history):"") +
      (filter==="all"||filter==="act"? jobs
        .map((x) => row("approval", x.approval!.id, taskTitle(x.goal), "待确认 · " + actionTitle(x.approval!.tool), "shield"))
        .join("") +
      items.map((x) => row("message", x.id, summary(x.text), "需要回复 · " + when(x.at), "bell")).join("") : "") +
      (filter==="all"||filter==="issue"?failed.map((v) => row("details", flowKey(v), nameFor(v), title(v.flow.phase), "pulse")).join(""):"")
    )
  }
  function outputPath(path:string) {
    const root=state?.workspace || ""
    const full=/^(?:[a-z]:[\\/]|\/)/i.test(path) || !root ? path : root.replace(/[\\/]$/,"")+"/"+path
    return root.includes("\\") ? full.replaceAll("/","\\") : full
  }
  let selectedProject=""
  const closedFolders=new Set<string>()
  function showFileMenu(id:string,anchor:HTMLElement,e?:MouseEvent) {
    const entry=state?.deliveries?.find(f=>f.id===id)
    if(!entry)return
    const load=async()=>{
      const r=await fetch("/api/outputs/"+encodeURIComponent(id))
      if(!r.ok)throw Error(await r.text())
      return new File([await r.blob()],baseName(entry.path))
    }
    const copyText=async()=>{
      const file=await load()
      if(file.size>2*1024*1024)throw Error("文件过大")
      const value=new TextDecoder("utf-8",{fatal:true}).decode(await file.arrayBuffer())
      if(value.includes("\0"))throw Error("二进制文件")
      return value
    }
    fileMenu({id,path:outputPath(entry.path)},anchor,()=>void load().then(saveFile).catch(actions.notify),copyText,e)
  }
  body.addEventListener("contextmenu",e=>{
    const anchor=(e.target as Element).closest<HTMLElement>(".outputLine [data-ui=output]")
    if(!anchor)return
    e.preventDefault()
    showFileMenu(anchor.dataset.value!,anchor,e)
  })
  function results() {
    const list = [...(state?.deliveries ?? [])].reverse()
    const messages = state?.messages ?? []
    const recorded = messages.filter((m) => m.rounds?.length)
    const active = state?.timers?.filter((t) => t.relay?.history?.length) ?? []
    const groups = new Map<string, typeof list>()
    for(const f of list) {
      const group=groups.get(f.task) ?? []
      group.push(f)
      groups.set(f.task,group)
    }
    const flows=views()
    if(!groups.has(selectedProject))selectedProject=""
    const files=Array.from(groups,([task,group])=>{
      const flow=flows.find(f=>!f.peer && f.flow.taskId===task)
      const request=messages.find(m=>m.id===task)?.text || (flow ? nameFor(flow) : taskTitle(task,"任务成果"))
      const goal=request.split(/[，。\n]/).find(part=>part.trim().length>=6)?.trim() || request
      const phase=flow && flowPhase(flow)
      const status=phase ? title(phase)+(phase==="completed" ? "" : " · 过程文件") : "文件记录"
      if(!selectedProject) {
        const kinds=[...new Set(group.map(f=>baseName(f.path).match(/\.([a-z0-9]{1,9})$/i)?.[1]?.toUpperCase()||"文件"))]
        const summary=group.map(f=>baseName(f.path)).join("、")
        return btn("project",task,`<span class="projectMeta">${icon("folder")}<small>${esc(status)}</small>${line}${icon("right")}</span>
          <strong>${esc(goal)}</strong>
          <span class="projectKinds">${kinds.slice(0,4).map(k=>"<small>"+esc(k)+"</small>").join("")}</span>
          <span class="projectMeta"><small>${group.length} 个文件</small>${line}<small>${when(group[0].at)}</small></span>`,
          "projectCard",request+" · "+summary)
      }
      if(task!==selectedProject)return ""
      const folders=new Map<string,typeof group>()
      for(const f of group){
        const path=outputPath(f.path)
        const dir=path.slice(0,Math.max(path.lastIndexOf("/"),path.lastIndexOf("\\")))
        const items=folders.get(dir)??[]
        items.push(f)
        folders.set(dir,items)
      }
      const roots=[...folders.keys()].sort((a,b)=>a.length-b.length||a.localeCompare(b))
      const below=(path:string,base:string)=>path.startsWith(base+"/")||path.startsWith(base+"\\")
      const parentOf=new Map(roots.map(dir=>[dir,roots.slice().reverse().find(k=>k!==dir&&below(dir,k))]))
      const rows=roots.slice().sort((a,b)=>a.localeCompare(b)).map(dir=>{
        const parent=parentOf.get(dir)
        if(roots.some(k=>below(dir,k)&&closedFolders.has(JSON.stringify([task,k]))))return ""
        const folder=parent?dir.slice(parent.length+1):dir
        const key=JSON.stringify([task,dir])
        const closed=closedFolders.has(key)
        const items=folders.get(dir)!
        const count=items.length+roots.filter(k=>below(k,dir)).reduce((n,k)=>n+folders.get(k)!.length,0)
        const files=closed?"":items.slice().sort((a,b)=>a.path.localeCompare(b.path)).map(f=>{
          const path=outputPath(f.path)
          return `<div class="outputLine">${btn("output",f.id,icon("file")+"<span>"+esc(baseName(path))+"</span>","listing",path)}
            ${btn("output",f.id,/\.(md|markdown|html?)$/i.test(path)?"预览":"查看","fileAction")}
            ${btn("fileMenu",f.id,"•••","fileAction","文件操作")}</div>`
        }).join("")
        return `<div class="projectFolder${parent?" nested":""}">${btn("foldFolder",key,icon("folder")+"<span>"+esc(folder||"项目根目录")+"</span>"+line+"<small>"+count+" 项</small>"+icon(closed?"right":"down"),"folderBar",dir)}${files}</div>`
      }).join("")
      return `<section class="outputGroup">${btn("project","",icon("back")+"全部项目","projectBack")}<header><b>${esc(goal)}</b><small>${esc(status)} · ${group.length} 个文件 · ${when(group[0].at)}</small></header>${rows}</section>`
    }).join("")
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
    return `<div class="sheet library">${sheetHead("任务成果", btn("preview", "", icon("folder") + "打开本地文件"))}
      ${selectedProject?files:files ? `<h3>${groups.size} 个项目 · ${list.length} 个文件</h3><div class="projectGrid">${files}</div>` : ""}
      ${!selectedProject && rounds ? `<h3>执行记录</h3>${rounds}` : ""}
      ${files || rounds ? "" : vacant("folder", "暂无交付记录", "可打开本地文件查看内容。")}</div>`
  }
  function transfers() {
    const wire=stationView().wireTransfers.map(t=>{
      const eta=t.rate>0 ? " · "+bytes(t.rate)+"/秒 · 约 "+Math.max(1,Math.ceil((t.total-t.bytes)/t.rate))+" 秒" : ""
      return `<div class="lineItem wireTransfer">${icon("transfer")}${item(t.name,t.direction+" · "+(available(t.peer)?.route==="synced"?personName(available(t.peer)!):label(t.peer))+" · "+when(t.at))}<div><small>${esc(t.status)} · ${bytes(t.bytes)} / ${bytes(t.total)}${eta}</small><progress aria-label="传输进度" max="${t.total||1}" value="${t.total?t.bytes:1}"></progress></div></div>`
    }).join("")
    const records = stationView().transfers
    const outgoing = new Map(records.filter((r) => r.grant).map((r) => [r.grant, r.name]))
    const uploads = grants().filter((g) => g.kind === "file")
    const download = offers().filter((g) => g.share.kind === "file" && g.share.artifact)
    const sharing = new Set(uploads.map(g=>g.id))
    const log = records
      .filter(r=>(!r.grant || !sharing.has(r.grant)) && (!r.incoming || !download.some(g=>g.peer===r.peer&&g.share.id===r.incoming)))
      .map(
        (r) =>
          `<div class="lineItem">${icon("file")}${item(r.name, (r.incoming?"来自 ":"发给 ")+label(r.peer) + " · " + when(r.at))}${line}<small>${esc(r.status)}</small></div>`,
      )
      .join("")
    const incoming =
      download
        .map(({ peer, share }) => {
          const k = JSON.stringify([peer, share.id])
          const receipt=records.find(r=>r.peer===peer&&r.incoming===share.id)
          const interrupted=receipt?.status==="未完成"
          return `<div class="lineItem">${icon("file")}${item(receivedName(share.fileName)||(receipt?.name!=="共享文件"&&receipt?.name)||"共享文件 · "+share.artifact!.sha256.slice(0,8), "来自 " + label(peer)+" · "+bytes(share.artifact!.bytes) + " · " + when(Date.parse(share.expires)) + " 到期"+(receipt?" · "+receipt.status:""))}${line}${btn("receive", k, interrupted?"继续接收并预览":"接收并预览")}${btn("save", k, "保存")}</div>`
        })
        .join("")
    const sent = uploads
        .map(
          (g) =>
            `<div class="lineItem">${icon("file")}${item(receivedName(g.fileName)||outgoing.get(g.id)||"共享文件", "发给 " +label(g.peer)+" · "+bytes(g.artifact?.bytes ?? 0) + " · " + when(Date.parse(g.expires)) + " 到期")}${line}${btn("revoke", g.id, "撤回")}</div>`,
        )
        .join("")
    const recipients = stationView().peers
    const send = recipients.length
      ? `<select id="transferTo" aria-label="发送文件给设备">
           <option value="" disabled selected>发送文件给…</option>
           ${recipients.map(p => `<option value="${esc(p.node)}">${esc(label(p.node))} · ${peerState(p)}</option>`).join("")}
         </select>`
      : stationView().device?.enabled ? btn("pair", "", icon("plus") + "连接设备") : ""
    return `<div class="sheet library">${sheetHead("文件传输",btn("preview", "", icon("file") + "本地预览") + send)}
      ${incoming ? `<h3>收到的文件 · ${download.length}</h3>${incoming}` : ""}${sent ? `<h3>我分享的文件 · ${uploads.length}</h3>${sent}` : ""}${log ? `<h3>传输记录</h3>${log}` : ""}${wire ? `<h3>设备间传输</h3>${wire}` : ""}
      ${incoming || sent || log || wire ? "" : vacant("transfer", "还没有传输记录", "配对后可向指定设备共享文件。")}</div>`
  }
  const memoryFlow = new MemoryFlow()
  const methods = new WorkMethods(actions.notify)
  let visibleMemory: Knowledge[] = []
  let memoryExpiry = 0
  function memory() {
    const now = Date.now()
    visibleMemory = (port.memory?.() ?? []).filter(k => k.expiresAt == null || k.expiresAt > now)
    const expiry = visibleMemory.reduce((at,k)=>Math.min(at, k.expiresAt ?? Infinity), Infinity)
    window.clearTimeout(memoryExpiry)
    if (expiry < Infinity) memoryExpiry = window.setTimeout(dock, Math.min(2147483647, expiry - now))
    const guide = capabilities.includes("learning.search")
    const source = stationView().device?.guides
    const { device,snapshotStale } = stationView()
    const desk = !snapshotStale && device?.managed && device.desk
    return `<div class="knowledge">${desk ? methods.view(desk) : ""}
    ${desk ? `<div class="hubLine methodLinks"><span>能力经验<small>在需要时优先询问有经验的设备</small></span>${btn("routes", "", icon("nodes") + "管理共享","hubAction")}</div>` : ""}
    ${snapshotStale ? `<p class="hubNote" role="status">暂时无法同步群体记忆。请检查本机连接后刷新。</p>` : `<section id="memoryFlow" aria-label="记忆传播拓扑"></section>`}
    ${guide ? `<div class="guideSearch">
      <div class="guideQuery">${icon("search")}<input id="guideText" aria-label="检索内容" placeholder="查找本机资料">${btn("search", "", "检索资料")}</div>
      <div class="guideSource"><label>资料集<input id="guideCollection" value="${esc(source?.collection)}" placeholder="名称"></label><label>版本<input id="guideVersion" value="${esc(source?.current)}" placeholder="版本号"></label></div><div id="citations"></div></div>` : ""}
    ${state ? `<div class="localVault"><h3>${icon("lock")}本机存储</h3><small id="memoryUsage"></small><progress id="memoryMeter" aria-labelledby="memoryUsage"></progress><div>${btn("settings", "history", "历史记录") + btn("review", "", "查看清理建议")}</div></div>` : ""}</div>`
  }
  function dock() {
    methods.sync()
    const waiting = pending()
    const folded = shell.classList.contains("collapsed")
    centers.visit(!folded && isCenter(tab) ? tab : undefined)
    el("centerNav").querySelectorAll<HTMLButtonElement>(".centerLink").forEach(b=>{
      b.setAttribute("aria-pressed",String(!folded && b.dataset.value===tab))
    })
    if (!centers.shared) {
      memoryFlow.clear()
      window.clearTimeout(memoryExpiry)
      visibleMemory = []
    }
    const mapOpen = !folded && tab === "network"
    shell.classList.toggle("mapOpen", mapOpen)
    el("alerts").setAttribute("aria-pressed", String(!folded && tab === "inbox"))
    const fold = el("dock").querySelector<HTMLButtonElement>('[data-ui="collapse"]')!
    fold.hidden = folded
    fold.title = fold.ariaLabel = "收起面板，返回对话"
    el("alerts").classList.toggle("unread", !!waiting)
    navigation.querySelector('[data-value="inbox"]')!.classList.toggle("unread", !!waiting)
    syncNavigation()
    const heading = sections.find(([id]) => id === tab)?.[2] ?? tabs.find(([id]) => id === tab)?.[2]
    el("handTitle").textContent = centerName(tab) || heading || ""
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
                results: "成果",
                transfers: "文件",
              }[id] || name) +
              "</small>",
            "tab" +
              (!folded && tab === id ? " chosen" : ""),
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
        ? taskBoard
        : tab === "network"
          ? network()
          : isCenter(tab) && state
            ? centers.view(state,memory)
            : tab === "inbox"
              ? inbox()
              : tab === "results"
                ? desk.notices(false)+results()
                : transfers()
    const focus = document.activeElement
    const search = mapOpen && focus instanceof HTMLInputElement && focus.id === "mapSearch" ? focus : null
    const caret = search?.selectionStart ?? 0
    const previous = mapOpen ? el("dockBody").querySelector<HTMLDetailsElement>(".netInfo[open]") : null
    const lastIndex = mapOpen ? body.querySelector<HTMLElement>(".netIndex") : null
    const scrollTop = lastIndex?.parentElement?.dataset.page === String(map.page) && !search ? lastIndex.scrollTop : 0
    const guide = centers.shared ? body.querySelector(".guideSearch") : null
    const listOffset = body.querySelector(".hubLog, .hubList:not(:has(.hubLog))")?.scrollTop
    if (patch("dockBody", html, mapOpen ? canvas.update : undefined)) {
      if (listOffset) body.querySelector(".hubLog, .hubList:not(:has(.hubLog))")?.scrollTo(0,listOffset)
      body.querySelectorAll<HTMLButtonElement>('.hub[aria-busy=true] .hubAction[data-ui^=hub],.hub[aria-busy=true] .hubReload')
        .forEach(b=>{b.disabled=true})
      if (isCenter(tab) && focus instanceof HTMLButtonElement && focus.closest(".hub")) {
        const next = Array.from(body.querySelectorAll<HTMLButtonElement>(".hub button"))
          .find(b => b.dataset.ui === focus.dataset.ui && b.dataset.value === focus.dataset.value)
        next?.focus({preventScroll:true})
      }
      if (guide) {
        const next = body.querySelector(".guideSearch")
        if (next && ["#guideCollection", "#guideVersion"].every(id =>
          guide.querySelector<HTMLInputElement>(id)?.defaultValue === next.querySelector<HTMLInputElement>(id)?.defaultValue)) {
          next.replaceWith(guide)
          if (focus instanceof HTMLInputElement && guide.contains(focus)) focus.focus({preventScroll:true})
        }
      }
      canvas.sync()
      if (scrollTop) {
        const list = body.querySelector<HTMLElement>(".netIndex")
        if (list) list.scrollTop = scrollTop
      }
      const details = el("dockBody").querySelector<HTMLDetailsElement>(".netInfo")
      if (previous && details && previous.dataset.node === details.dataset.node) details.open = true
      graphSig = ""
      if (search && !search.isConnected) {
        const field = el("mapSearch") as HTMLInputElement | null
        field?.focus({ preventScroll: true })
        field?.setSelectionRange(caret, caret)
      }
      if (mapOpen && focus instanceof HTMLButtonElement && !focus.isConnected && focus.closest(".netMap")) {
        const next = Array.from(el("dockBody").querySelectorAll<HTMLButtonElement>("button"))
          .find(b => b.dataset.ui === focus.dataset.ui && b.dataset.value === focus.dataset.value && b.dataset.cam === focus.dataset.cam)
        next?.focus({ preventScroll: true })
      }
    }
    if (centers.shared && state) {
      const {device, snapshotStale} = stationView()
      if (snapshotStale) memoryFlow.clear()
      else memoryFlow.sync(el("memoryFlow"),visibleMemory,device?.managed ? device.desk : undefined,
        localName(),device?.resources.displayName || "本机",!!port.forget)
    }
    if (centers.shared && state) {
      const meter = el("memoryMeter") as HTMLProgressElement
      meter.max = Math.max(1, state.limit)
      meter.value = state.used
      el("memoryUsage").textContent =
        `历史记录 ${bytes(state.used)} / ${bytes(state.limit)} · 暂存 ${state.days?.length ?? 0} 天`
    }
    if (tab === "tasks") taskPanel()
  }
  function chooseTab(id: string) {
    if (tab !== id) body.scrollTop=0
    tab = id
    shell.classList.remove("collapsed")
    shell.classList.add("expanded")
    dismiss()
    dock()
  }
  function returnToChat() {
    shell.classList.remove("expanded", "mapOpen")
    shell.classList.add("collapsed")
    syncNavigation()
  }
  handset.addEventListener("change", () => {
    if(isCenter(tab)&&document.querySelector(".extEditor[open]")){dismiss();dock();return}
    if (tab === "more") tab = "tasks"
    if (tab === "network" && shell.classList.contains("mapOpen")) {
      dismiss()
      dock()
      return
    }
    dismiss()
    returnToChat()
    dock()
  })
  function dismiss() {
    shell.removeAttribute("data-drawer")
    el("veil").hidden = true
  }
  async function select(next: Room) {
    if (studio.visible && !await studio.close(true)) return false
    if (next.kind !== "local" && !available(next.peer)) return false
    room = next
    second = ""
    if (next.kind !== "local") scope = own(available(next.peer)!) ? "own" : "people"
    returnToChat()
    dismiss()
    render()
    if (next.kind === "local") el("thread").scrollTop = el("thread").scrollHeight
    return true
  }
  function render() {
    if (!state) return
    if (second && !available(second)) second = ""
    channels()
    conversations()
    inspector()
    dock()
  }
  document.addEventListener("cooprefresh",()=>{
    channels()
    if(room.kind==="direct") conversations()
    if(tab==="tasks") dock()
  })
  document.addEventListener("cooptask",event=>{
    selected = (event as CustomEvent<string>).detail
    pinnedTask = true
    chooseTab("tasks")
  })
  body.addEventListener("change", e => {
    const target = e.target
    if (!(target instanceof HTMLSelectElement) || target.id !== "transferTo" || !target.value) return
    const peer = target.value
    target.value = ""
    void offer(peer, true).catch(actions.notify)
  })
  async function offer(peer: string, fromTransfers = false) {
    if (!available(peer)) throw Error("请先配对这台设备")
    const input = document.createElement("input")
    input.type = "file"
    input.onchange = async () => {
      const f = input.files?.[0]
      if (!f) return
      try {
        if (fromTransfers && !stationView().device?.desk?.peers?.some(p=>p.node===peer) &&
            !await ask(`向 ${label(peer)} 发送 ${f.name}（${bytes(f.size)}）？`)) return
        if (!available(peer)?.online) await refreshPeer(peer)
        await offerFile(peer, f)
        if (!fromTransfers) actions.notify("文件已共享，可在文件传输中撤回")
      } catch (e) {
        actions.notify(e)
      }
    }
    input.click()
  }
  async function receive(key: string, save: boolean) {
    const [peer, id] = JSON.parse(key)
    const g = offers().find((o) => o.peer === peer && o.share.id === id && o.share.kind === "file")
    if (!g?.share.artifact) throw Error("文件已撤回或已过期")
    const blob = await receiveFile(peer, g.share)
    const f = await receivedFile(blob, "收件-" + new Date().toTimeString().slice(0,8).replaceAll(":",""), !save,g.share.fileName)
    if (save) {
      saveFile(f)
      const record = stationView().transfers.find(r => r.incoming === id && r.peer === peer)
      if (record) {
        record.name = f.name
        record.status = "已请求保存 · 查看下载记录"
        dock()
      }
      actions.notify("已请求保存 " + f.name + "，可在下载记录中查看")
    } else {
      returnToChat()
      await studio.open(f, room.kind !== "nodes")
    }
  }

  async function act(op: string, id: string) {
    if(op.startsWith("desk")||op==="unquote")return desk.act(op,id)
    if(op.startsWith("hub")) {
      if(op==="hubSection") body.scrollTop=0
      return centers.handle(op,id)
    }
    switch (op) {
      case "inboxFilter":
        inboxFilter=id
        dock()
        return
      case "mobile":
        dismiss()
        if (id === "chat") {
          if (studio.visible && !await studio.close(true)) return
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
      case "people":
        dismiss()
        addPerson()
        return
      case "scope":
        scope = id
        if (scope==="people") document.dispatchEvent(new Event("cooprequest"))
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
      case "continueVersion":
      case "recallDay":
        if (!await select({kind:"local"})) return
        return actions.run(op==="continueVersion"?"version":"recall",id)
      case "inbox":
        id = "inbox"
        // fall through
      case "center":
      case "tab":
        if (tab === id && shell.classList.contains("expanded")) {
          returnToChat()
          dock()
          return
        }
        chooseTab(id)
        return
      case "results":
      case "transfers":
        chooseTab(op)
        return
      case "collapse":
        returnToChat()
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
      case "pair":
      case "rights":
        dismiss()
        showStation(op === "rights" || op === "profile" ? "files" : op, id)
        return
      case "draftSchedule":
        select({kind:"local"})
        requestAnimationFrame(()=>document.querySelector(`[data-msg="${CSS.escape(id)}"]`)?.scrollIntoView({block:"center"}))
        return
      case "timer":
        select({ kind: "local" })
        return actions.run("example", "timer")
      case "timers":
        dismiss()
        return actions.run("settings", "timers")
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
      case "window": return toggleWindow(id)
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
        if (!screenData(id)) throw Error("正在等待共享画面，请稍后再试")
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
      case "project":
        selectedProject=id
        body.scrollTop=0
        dock()
        return
      case "foldFolder":
        if(!closedFolders.delete(id))closedFolders.add(id)
        dock()
        return
      case "fileMenu": {
        const anchor=Array.from(body.querySelectorAll<HTMLElement>("[data-ui=fileMenu]")).find(b=>b.dataset.value===id)
        if(anchor)showFileMenu(id,anchor)
        return
      }
      case "chatOutput":
      case "locateOutput":
      case "output": {
        const item = state?.deliveries?.find((f) => f.id === id)
        if (!item) return
        const location={id,path:outputPath(item.path)}
        if(op==="locateOutput")return outputAction(location,false)
        const r = await fetch("/api/outputs/" + encodeURIComponent(id))
        if (!r.ok) throw Error(await r.text())
        const file = new File([await r.blob()], baseName(item.path))
        const scroll=body.scrollTop
        returnToChat()
        studio.onExit=op==="chatOutput"?undefined:{label:"返回任务成果",restore:()=>{chooseTab("results");body.scrollTop=scroll}}
        await studio.open(file,true,location)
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
      case "dmRetry":
        if(room.kind==="direct")await port.retry?.(room.peer,id)
        return
      case "dmQuote":
      case "dmUnquote": {
        if(room.kind!=="direct")return
        const d=draft(available(room.peer)?.chatEpoch||"")
        if(op==="dmUnquote")d.quote=undefined
        else {
          const [key,mine]=JSON.parse(id)
          const m=entries("direct",room.peer).find(m=>m.id===key && m.mine===mine)
          if(!m)return
          const body=m.text||m.attachments?.map(f=>f.name).join("、")||"附件"
          d.quote=Array.from(body.replace(/\s+/g," ")).slice(0,120).join("")+(body.length>120?"…":"")
        }
        d.nonce=crypto.randomUUID()
        conversations()
        el("privateRoom").querySelector("textarea")?.focus()
        return
      }
      case "chatBefore": {
        const target = JSON.parse(id)
        const find = () => target.kind==="direct" ? document.getElementById("privateMessages") : Array.from(el("channelsView").querySelectorAll<HTMLElement>(".scrollChat")).find(x=>x.dataset.node===target.peer)
        const box = find()
        const distance = box ? box.scrollHeight-box.scrollTop : 0
        await port.older(target)
        const next = find()
        if (next && distance) next.scrollTop = next.scrollHeight - distance
        return
      }
      case "dmPick":
        el("dmPicker").click()
        return
      case "dmRemove": {
        const d=draft(available(showPeer())?.chatEpoch || "")
        d.files=d.files.filter((_,i)=>i!==Number(id))
        d.nonce=crypto.randomUUID()
        return render()
      }
      case "sendDM": {
        const epoch=available(id)?.chatEpoch
        if (!epoch || room.kind!=="direct" || showPeer()!==id) return
        const d=draft(epoch)
        const text=d.text.trim(), nonce=d.nonce
        if ((!text && !d.files.length) || d.busy) return
        if (new TextEncoder().encode(text).length>128*1024) throw Error("消息过长，请拆开发送或添加为文件")
        d.busy=true
        render()
        try {
          const message=d.quote?"> "+d.quote+"\n\n"+text:text
          if(new TextEncoder().encode(message).length>128*1024)throw Error("消息和引用合计过长，请缩短后发送")
          await port.send(id,message,d.files,nonce)
          if (d.nonce===nonce) {
            d.text=""
            d.files=[]
            d.quote=undefined
            if(room.kind==="direct"&&room.peer===id&&chatQuery){
              const field=el("privateRoom").querySelector<HTMLInputElement>("input[type=search]")!
              field.value=""
              void searchChat(id,"")
            }
            d.nonce=crypto.randomUUID()
            if (room.kind==="direct" && showPeer()===id && epoch===available(id)?.chatEpoch) {
              const input=el("privateRoom").querySelector("textarea")!
              input.value=""
              if (!handset.matches) input.focus()
            }
          }
          if (room.kind==="direct" && showPeer()===id) el("privateMessages").scrollTop=el("privateMessages").scrollHeight
        } finally {
          d.busy=false
          render()
        }
        return
      }
      case "attachment": {
        const [kind, peer, key, mine] = JSON.parse(id)
        const epoch=available(peer)?.chatEpoch
        const file = await port.attachment({ kind, peer }, key, mine)
        if (room.kind===kind && showPeer()===peer && available(peer)?.chatEpoch===epoch)
          await studio.open(file, false)
        return
      }

      case "methodView":
      case "methodNew":
        return methods.open(op==="methodView" ? id : undefined)
      case "forgetMemory":
        if (port.forget && await ask("移除本机的这条经验？子网设备下次同步时将撤回对应提示。")) await port.forget(id)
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
  picker.multiple = true
  picker.onchange = async () => {
    const files=Array.from(picker.files??[])
    picker.value = ""
    if(!files.length)return
    returnToChat()
    try{
      for(const f of files){
        await studio.open(f)
        if(!studio.visible)break
      }
    }catch(e){actions.notify(e)}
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
    if (["receive", "save","attachment"].includes(op)) (b as HTMLButtonElement).disabled = true
    void act(op, b.dataset.value ?? "")
      .catch(actions.notify)
      .finally(() => {
        if (["receive", "save","attachment"].includes(op)) (b as HTMLButtonElement).disabled = false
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
      dock()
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
