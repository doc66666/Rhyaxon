import { icon } from "./art"
import { deviceSymbols, machineArt } from "./device-art"
import { esc, peerState } from "./station"
import type { Device, Peer, Profile } from "./station"
import { button as btn } from "./ui"

export const pageSize = 4

type MapInput = {
  device?: Device
  peers: Peer[]
  scope: string
  selection: string
  page: number
  label: (node: string) => string
  profile: (node: string) => Profile | undefined
  canUse: (node: string) => boolean
}

function systemName(profile?: Profile) {
  const os = profile?.os || ""
  return os === "darwin" ? "macOS" : os.charAt(0).toUpperCase() + os.slice(1)
}

// Only draw this device's own observations. A pairing is not a live route.
function route(peer: Peer) {
  if (peer.connected) return "connected"
  if (peer.online && peer.route !== "unknown" && peer.route !== "stale") return "available"
  return "unknown"
}

function peerName(peer: Peer, scope: string, label: string) {
  if (scope === "own" || !peer.subject) return label
  const user = /^u-[a-f0-9]{32}$/.test(peer.subject) ? peer.subject.slice(-6) : peer.subject
  return user + " · " + label
}

// Anchor points in a 6 x 6 grid, shared with the node positions in shell.css.
const corners = [[5,1], [1,5], [1,1], [5,5]]
function links(peers: Peer[]) {
  const pair = peers.length === 1
  const origin = pair ? [1.5,3.75] : [3,3]
  return `<svg class="netWires" viewBox="0 0 6 6" preserveAspectRatio="none" aria-hidden="true">
    ${peers.map((p,i) => {
      const state = route(p)
      if (state === "unknown") return ""
      const [x,y] = pair ? [4.5,2.25] : corners[i]
      return `<line class="${state}" vector-effect="non-scaling-stroke" x1="${origin[0]}" y1="${origin[1]}" x2="${x}" y2="${y}"/>`
    }).join("")}
  </svg>`
}

export function topology(input: MapInput) {
  const { device, peers, scope, label } = input
  const local = device?.node ?? "local"
  const selected = peers.find(p => p.node === input.selection)
  const target = selected?.node ?? local
  const name = (p?: Peer) => p ? peerName(p, scope, label(p.node)) : label(local)
  const profile = (p?: Peer) => p ? input.profile(p.node) : device?.resources
  const pages = Math.max(1, Math.ceil(peers.length / pageSize))
  const page = input.page
  const visible = peers.slice(page * pageSize, (page + 1) * pageSize)
  const coordinator = device?.enabled && scope === "own" ? device.desk?.choice.node : undefined
  function machine(p?: Peer) {
    const card = profile(p)
    const node = p?.node ?? local
    const caption = name(p)
    const state = p ? peerState(p) : "本机"
    const leader = coordinator === node
    const detail = [systemName(card), state].filter(Boolean).join(" · ")
    const text = [caption, leader ? "默认司南" : "", detail].filter(Boolean).join(" · ")
    return `<button class="netMachine ${p ? route(p) : "local"}" type="button" data-ui="node" data-value="${esc(p?.node)}"
      aria-label="${esc(text)}" title="${esc(text)}" aria-pressed="${target === node}">
      ${machineArt(card?.os, card?.role)}
      <span class="netLabel"><span><i></i><b>${esc(caption)}</b>${leader ? "<em>司南</em>" : ""}</span><small>${esc(detail)}</small></span>
    </button>`
  }

  const count = peers.filter(p => p.connected).length
  const heading = scope === "own" ? "我的子网" : "用户网络"
  const info = !device ? "正在读取设备" : !device.enabled ? "本机独立运行"
    : peers.length ? `已配对 ${peers.length} 台 · 保持连接 ${count} 台`
    : scope === "own" ? "当前仅有本机" : "尚未连接其他用户"
  const tabs = [["own","我的子网"], ["people","用户网络"]].map(([id,title]) =>
    `<button type="button" data-ui="map" data-value="${id}" aria-pressed="${scope === id}">${title}</button>`,
  ).join("")
  const pager = pages > 1 ? `<div class="netPager">
    ${btn("mapPage", "prev", icon("back"), "", "上一组设备")}
    <span>${page+1} / ${pages}</span>
    ${btn("mapPage", "next", icon("arrow"), "", "下一组设备")}</div>` : ""
  const card = profile(selected)
  const details = card ? [card.role, systemName(card), card.arch].filter(Boolean).join(" · ")
    : selected ? "未共享能力档案" : "正在读取"
  const state = selected ? peerState(selected) : "本机"
  const metrics = [
    ["逻辑核", card?.cpu ?? "—"], ["空闲执行位", card?.slots ?? "—"], ["连接", state],
  ].map(([key,value]) => `<div><dt>${key}</dt><dd>${esc(value)}</dd></div>`).join("")
  const tools = [...(card?.tools ?? []), ...(card?.tags ?? [])]
  const description = card ? [
    card.description,
    tools.length && "工具与能力 · " + tools.join("、"),
    card.devices?.length && "外设 · " + card.devices.map(d => d.ref + (d.online ? " 在线" : " 离线")).join("、"),
  ].filter(Boolean).map(text => `<p>${esc(text)}</p>`).join("") : ""
  const actions = selected
    ? btn("nodes", target, "查看交接", "netLink") +
      (input.canUse(target) ? btn("desk", target, "进入设备" + icon("arrow"), "enterDevice") : "")
    : (device?.enabled ? btn("rights", "", "管理授权", "netLink") : "") +
      btn("local", "", "本机对话" + icon("arrow"), "enterDevice")
  return `<section class="netMap" aria-label="${heading}">
    <div class="netTop"><div><div class="netScope">${tabs}</div><small>${info}</small></div>
      ${device?.enabled ? btn("pair", "", icon("plus") + (scope === "own" ? "接入设备" : "连接用户"), "netPair") : ""}
    </div>
    <div class="networkLines" data-count="${visible.length}">
      ${deviceSymbols}${links(visible)}${machine()}${visible.map(machine).join("")}
    </div>
    <div class="netLegend">${visible.length ? '<span>已连接</span><span>可连接</span>' : ""}
      ${pager}${btn("taskView", "", "查看任务" + icon("arrow"), "netLink")}
    </div>
    <div class="netFoot">
      <details class="netInfo" data-node="${esc(target)}">
        <summary class="netIdentity" aria-label="设备资源 · ${esc(name(selected))}">
          ${icon("pc")}<span><b>${esc(name(selected))}</b><small>${esc(details)}</small></span>${icon("right")}
        </summary>
        <div><strong>${esc(name(selected))}</strong><p>${esc(details)}</p>${description}
          ${btn("profile", target, "共享设置" + icon("right"), "netLink")}
        </div>
      </details>
      <dl>${metrics}</dl>
      <div class="netActions">${actions}</div>
    </div>
  </section>`
}
