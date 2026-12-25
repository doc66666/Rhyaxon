import { icon } from "./art"
import { deviceGlyph, deviceSymbols, machineArt, subnetArt } from "./device-art"
import { esc, peerState, probeName, probeStatus } from "./station"
import type { Device, Peer, Profile } from "./station"
import { button as btn, nickname, avatar } from "./ui"

type Peripheral = NonNullable<Profile["devices"]>[number]
type Route = "connected" | "available" | "unknown"
type Entry = {
  key: string
  name: string
  state: Route
  subtitle: string
  members: Peer[]
  card?: Profile
}
export type MapState = {
  scope: string
  subnet: string
  node: string
  query: string
  layout?: "detail" | "index"
  page: number
  pages: number
}
export function mapState(scope = "own", subnet = "", node = ""): MapState {
  return { scope, subnet, node, page: 0, pages: 1, query: "", layout: node ? "detail" : undefined }
}

type MapInput = {
  device?: Device
  peers: Peer[]
  ownCount: number
  navigation: MapState
  profiles: Map<string, Profile>
  canUse: (node: string) => boolean
  localName: string
}

function systemName(profile?: Profile) {
  const os = profile?.os || ""
  return os === "darwin" ? "macOS" : os.charAt(0).toUpperCase() + os.slice(1)
}

// Only draw this device's observations. An owner identity is not proof
// that any two of their paired devices can reach one another.
function route(peer: Peer): Route {
  if (peer.connected) return "connected"
  if (peer.online && peer.route !== "unknown" && peer.route !== "stale") return "available"
  return "unknown"
}
export const subnetKey = (p: Peer) => p.subject ? "owner/" + p.subject : "peer/" + p.node
function subnetName(p: Peer) {
  const owner = p.subject
  if (!owner) return "未确认归属 · " + nickname(p.node)
  return /^u-[a-f0-9]{32}$/.test(owner) ? "子网 " + owner.slice(-6) : owner
}

function subnets(peers: Peer[]): Entry[] {
  const grouped = new Map<string, Peer[]>()
  for (const p of peers) {
    const key = subnetKey(p)
    const members = grouped.get(key) ?? []
    members.push(p)
    grouped.set(key, members)
  }
  return Array.from(grouped, ([key, members]): Entry => {
    const live = members.filter(p => route(p) === "connected").length
    const ready = members.filter(p => route(p) === "available").length
    const state = live ? "connected" : ready ? "available" : "unknown"
    const status = live ? "已连接 " + live : ready ? "可连接 " + ready : "未确认连接"
    return { key, members, name: subnetName(members[0]), state, subtitle: `可见 ${members.length} 台 · ${status}` }
  }).sort((a,b) => a.key.localeCompare(b.key))
}

// Search only the same published fields the inspector can show.
function matches(entry: Entry, q: string, profiles: Map<string, Profile>) {
  return entry.name.toLowerCase().includes(q) || entry.members.some(p => {
    const card = profiles.get(p.node)
    return [p.node, p.subject, card?.displayName, card?.role, card?.os, ...(card?.tags ?? []),
      ...(card?.tools ?? []), ...(card?.devices ?? []).map(probeName)].join(" ").toLowerCase().includes(q)
  })
}

function links(visible: Entry[]) {
  return `<svg class="netWires" width="1" height="1" aria-hidden="true" fill="none">
    ${visible.map(({ state, key }) => state === "unknown" ? "" :
      `<path class="${state}" data-peer="${esc(key)}" vector-effect="non-scaling-stroke"/>`).join("")}
  </svg>`
}

function controls() {
  const tool = (action: string, glyph: string, label: string) =>
    `<button type="button" data-cam="${action}" aria-label="${label}" title="${label}">${icon(glyph)}</button>`
  return `<div class="netTools" role="group" aria-label="拓扑视图">
    ${tool("out","minus","缩小")}<button type="button" data-cam="fit" title="适应画布" aria-label="适应画布">100%</button>${tool("in","plus","放大")}
    ${tool("home","target","定位本机")}${tool("reset","restore","恢复默认布局")}
    <button type="button" data-cam="art" aria-label="切换设备造型" title="切换设备造型" aria-pressed="false">${icon("pc")}${icon("tide")}</button>
  </div>`
}

function gearGlyph(d: Peripheral) {
  return d.sample === "gpu-core" ? "gpu" : d.kind === "sensor.temperature" || d.source === "simulated" ? "thermometer" : "plug"
}
function gearState(devices: Peripheral[]) {
  if (devices.some(d => probeStatus(d) === "在线")) return "ready"
  return devices.some(d => probeStatus(d) === "忙碌") ? "busy" : "offline"
}
function hardware(card?: Profile, node = "") {
  const devices = card?.devices
  if (!devices?.length) return ""
  const names = devices.map(d => probeName(d) + " · " + probeStatus(d)).join("，")
  const glyphs = Array.from(new Set(devices.map(gearGlyph))).slice(0, 2)
  return btn("gear", node, glyphs.map(icon).join("") + (devices.length > 1 ? `<b>${devices.length}</b>` : ""),
    "netGear " + gearState(devices), "查看外设 · " + names)
}
function peripherals(card?: Profile) {
  return (card?.devices ?? []).map(d =>
    `<div class="netPeripheral ${gearState([d])}">${icon(gearGlyph(d))}<span>${esc(probeName(d))}
    <small>${esc([probeStatus(d), d.viewOnly && "仅查看"].filter(Boolean).join(" · "))}</small></span></div>`,
  ).join("")
}

const bands = [["connected", "已连接"], ["available", "可连接"], ["unknown", "未确认连接"]] as const
function overview(visible: Entry[], filtered: Entry[], upper: boolean, home: string) {
  const sections = bands.map(([route, name]) => {
    const rows = visible.filter(e => e.state === route)
    if (!rows.length) return ""
    const total = filtered.filter(e => e.state === route).length
    const items = rows.map(e => {
      const glyph = upper ? "nodes" : deviceGlyph(e.card?.os, e.card?.role)
      const devices = e.card?.devices ?? []
      const attached = devices.length ? `<span class="netAccessory ${gearState(devices)}">${icon(gearGlyph(devices[0]))}</span>` : ""
      return btn(upper ? "subnet" : "locate", e.key, icon(glyph) + `<b>${esc(e.name)}</b>` + attached,
        "netTile", e.name + " · " + e.subtitle + (devices.length ? " · 外设 " + devices.length : ""))
    }).join("")
    return `<section class="netBand ${route}"><h3>${name} <span>${total === rows.length ? total : rows.length + " / " + total}</span></h3><div>${items}</div></section>`
  }).join("")
  return `<div class="netIndex"><div class="netOrigin">${icon(upper ? "nodes" : "pc")}<b>${esc(home)}</b></div>${sections}</div>`
}

function inspector(input: MapInput, selected?: Entry) {
  const { device, localName, canUse } = input
  const node = selected?.key ?? device?.node ?? "local"
  const card = selected ? selected.card : device?.resources
  const name = selected?.name ?? localName
  const details = card ? [card.role, systemName(card), card.arch].filter(Boolean).join(" · ")
    : selected ? "未共享能力档案" : "正在读取"
  const state = selected ? peerState(selected.members[0]) : "本机"
  const metrics = [
    ["逻辑核", card?.cpu ?? "—"], ["空闲执行位", card?.slots ?? "—"], ["连接", state],
  ].map(([key,value]) => `<div><dt>${key}</dt><dd>${esc(value)}</dd></div>`).join("")
  const tools = [...(card?.tools ?? []), ...(card?.tags ?? [])]
  const description = [card?.description, tools.length && "工具与能力 · " + tools.join("、")]
    .filter(Boolean).map(text => `<p>${esc(text)}</p>`).join("")
  const actions = selected
    ? btn("nodes", node, "查看交接", "netLink") +
      (canUse(node) ? btn("desk", node, "进入设备" + icon("arrow"), "enterDevice") : "")
    : (device?.enabled ? btn("rights", "", "管理授权", "netLink") : "") +
      btn("local", "", "本机对话" + icon("arrow"), "enterDevice")
  return `<div class="netFoot">
      <details class="netInfo" data-node="${esc(node)}">
        <summary class="netIdentity" aria-label="设备资源 · ${esc(name)}">
          ${icon(deviceGlyph(card?.os, card?.role))}<span><b>${esc(name)}</b><small>${esc(details)}</small></span>${icon("right")}
        </summary>
        <div><strong>${esc(name)}</strong><p>${esc(details)}</p>${peripherals(card)}${description}
          ${btn("profile", node, "共享设置" + icon("right"), "netLink")}
        </div>
      </details>
      <dl>${metrics}</dl>
      <div class="netActions">${actions}</div>
    </div>`
}

export function topology(input: MapInput) {
  const { device, peers, profiles, navigation: nav, ownCount, localName } = input
  const local = device?.node ?? "local"
  const own = nav.scope === "own"
  const group = !own && nav.subnet ? peers.filter(p => subnetKey(p) === nav.subnet) : []
  if (nav.subnet && !group.length) Object.assign(nav, mapState(nav.scope))
  const upper = !own && !group.length
  const members = own ? peers : group
  const entries = upper ? subnets(peers) : members.map((p): Entry => {
    const card = profiles.get(p.node)
    const fallback = /^u-[a-f0-9]{32}\/d-[a-f0-9]{32}$/.test(p.node) ? "设备 " + p.node.slice(-6) : nickname(p.node)
    return { key: p.node, name: card?.displayName || fallback, card, state: route(p), members: [p],
      subtitle: [systemName(card), peerState(p)].filter(Boolean).join(" · ") }
  })

  const q = nav.query.trim().toLowerCase()
  const filtered = q ? entries.filter(e => matches(e, q, profiles)) : entries
  const index = nav.layout === "index"
  const size = index ? 48 : Math.max(1, filtered.length)
  const pos = !upper && !index ? filtered.findIndex(e => e.key === nav.node) : -1
  if (pos < 0) nav.node = ""
  nav.pages = Math.max(1, Math.ceil(filtered.length / size))
  nav.page = pos >= 0 ? Math.floor(pos / size) : Math.max(0, Math.min(nav.page, nav.pages - 1))
  const visible = filtered.slice(nav.page * size, (nav.page + 1) * size)
  const coordinator = device?.enabled && own ? device.desk?.choice.node : undefined
  const home = upper ? "我的子网" : localName
  function machine(e?: Entry) {
    const card = e ? e.card : device?.resources
    const node = e?.key ?? local
    const caption = e?.name ?? home
    const leader = !upper && coordinator === node
    const detail = e?.subtitle ?? (upper ? `可见 ${ownCount} 台` : [systemName(card), "本机"].filter(Boolean).join(" · "))
    const status = upper ? e ? e.members.length + " 台 · " + (e.state === "connected" ? "已连接" : e.state === "available" ? "可连接" : "待确认") : detail
      : e ? peerState(e.members[0]) : "本机"
    const text = [caption, leader ? "默认司南" : "", detail].filter(Boolean).join(" · ")
    const state = e?.state ?? "local"
    const action = upper ? (e ? "subnet" : "map") : "node"
    const symbol = upper ? "nodes" : deviceGlyph(card?.os, card?.role)
    return `<div class="netVertex" data-key="${esc(e?.key ?? "")}"><button class="netMachine ${state}" type="button" data-ui="${action}" data-value="${esc(e?.key ?? (upper ? "own" : ""))}"
      aria-label="${esc(text)}" title="${esc(text)}" ${upper ? "" : `aria-pressed="${(nav.node || local) === node}"`}>
      ${avatar(node, state !== "unknown", true)}
      ${upper ? subnetArt(e?.key) : machineArt(card?.os, card?.role)}
      <span class="netDot" aria-hidden="true"></span>
      <span class="netLabel"><span><i></i><b>${esc(caption)}</b>${leader ? "<em>司南</em>" : ""}${upper ? icon("right") : ""}</span><small>${icon(symbol)}<span>${esc(detail)}</span><span>${esc(status)}</span></small></span>
    </button>${upper ? "" : hardware(card, e?.key)}</div>`
  }

  const heading = own ? "我的子网" : upper ? "子网互联" : subnetName(group[0])
  const count = entries.filter(e => e.state === "connected").length
  const info = !device ? "正在读取设备" : !device.enabled ? "本机独立运行"
    : upper ? `外部子网 ${entries.length} · 可见设备 ${peers.length} 台`
    : entries.length ? `已配对 ${entries.length} 台 · 已连接 ${count} 台` : "当前仅有本机"
  const tabs = group.length
    ? btn("map", "people", icon("back") + "子网互联") + `<b>${esc(heading)}</b>`
    : [["own","我的子网"], ["people","子网互联"]].map(([id,title]) =>
      `<button type="button" data-ui="map" data-value="${id}" aria-pressed="${nav.scope === id}">${title}</button>`,
    ).join("")
  const pager = nav.pages > 1 ? `<div class="netPager">
    ${btn("mapPage", "prev", icon("back"), "", "上一组")}
    <span>${nav.page + 1} / ${nav.pages}</span>
    ${btn("mapPage", "next", icon("arrow"), "", "下一组")}</div>` : ""
  const search = entries.length > 4 || nav.query || index ? `<div class="netOptions">
    <label>${icon("search")}<input id="mapSearch" type="search" autocomplete="off" aria-label="搜索当前拓扑" placeholder="${upper ? "子网或设备" : "设备、角色或外设"}" value="${esc(nav.query)}"></label>
    ${btn("layout", index ? "detail" : "index", icon(index ? "nodes" : "more") + (index ? "关系图" : "总览"), "netMode")}
    </div>` : ""
  const body = q && !filtered.length
    ? `<div class="empty">没有匹配项${btn("clearMap", "", "清除搜索", "netLink")}</div>`
    : index && visible.length ? overview(visible, filtered, upper, home)
    : `<div class="networkLines${upper ? " netSubnets" : ""}" data-space="${esc(own ? "own" : nav.subnet || "people")}"
        data-query="${esc(q)}" data-count="${visible.length}" tabindex="0" role="group" aria-label="网络画布，拖动平移，滚轮或双指缩放，按 0 适应画布">
      <div class="netPlane">${deviceSymbols}${links(visible)}${machine()}${visible.map(machine).join("")}</div>
    </div>`
  const pair = device?.enabled ? btn("pair", "", icon("plus") + (own ? "接入设备" : "连接用户"), "netPair") : ""
  return `<section class="netMap" data-page="${nav.page}" aria-label="${esc(heading)}">
    <div class="netTop"><div><div class="netScope">${tabs}</div><small>${info}</small></div>${search}${pair}</div>
    ${body}
    <div class="netLegend">${visible.length && !index ? '<span>已连接</span><span>可连接</span>' : ""}
      ${q ? `<b>${filtered.length} 项</b>` : ""}${pager}${!index && (!q || visible.length) ? controls() : ""}${btn("taskView", "", "查看任务" + icon("arrow"), "netLink")}
    </div>
    ${upper ? `<div class="netHint">${icon("nodes")}${peers.length ? "选择子网查看已配对设备。连线仅代表本机观测到的连接。" : "连接其他用户后，这里会显示可见的子网。"}</div>` : inspector(input, filtered[pos])}
  </section>`
}
