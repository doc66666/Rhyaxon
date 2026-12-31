import { icon } from "./art"
import { architecture } from "./presentation"
import { deviceGlyph, deviceSymbols, machineArt, subnetArt } from "./device-art"
import { esc, peerState, probeName, probeStatus } from "./station"
import type { Device, Peer, Profile, MapRow } from "./station"
import { button as btn, nickname, avatar } from "./ui"

type Peripheral = NonNullable<Profile["devices"]>[number]
type Route = "connected" | "available" | "unknown"
type Entry = {
  key: string
  name: string
  state: Route
  subtitle: string
  members: Peer[]
  indirect?: boolean
  via?: string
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
  handset?: boolean
  rows?:MapRow[]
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
  if (!peer.online || ["offline","pending","unknown","stale"].includes(peer.route)) return "unknown"
  if (peer.connected) return "connected"
  if (peer.online && peer.route !== "unknown" && peer.route !== "stale") return "available"
  return "unknown"
}
export const subnetKey = (p: Peer) => p.subject ? "owner/" + p.subject : "peer/" + p.node
function subnetName(p: Peer) {
  const owner = p.subject
  if(p.displayName && owner?.startsWith("u-"))return p.displayName+" 的子网"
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
    const status = live ? "已连接 " + live : ready ? "待验证 " + ready : "未确认连接"
    return { key, members, name: subnetName(members[0]), state, subtitle: `可见 ${members.length} 台 · ${status}` }
  }).sort((a,b) => a.key.localeCompare(b.key))
}

// Search only the same published fields the inspector can show.
function matches(entry: Entry, q: string, profiles: Map<string, Profile>) {
  return entry.name.toLowerCase().includes(q) || entry.members.some(p => {
    const card = profiles.get(p.node)
    return [p.node, p.subject, p.displayName, card?.displayName, card?.role, card?.os, ...(card?.tags ?? []),
      ...(card?.tools ?? []), ...(card?.devices ?? []).map(probeName)].join(" ").toLowerCase().includes(q)
  })
}

type ReportedLink = {from:string;to:string;route:string;note:string}

// These entries never go into the contact picker or the execution directory.
export function expandMap(entries:Entry[], rows:MapRow[]):ReportedLink[] {
  if (!rows.length) return []
  const known = new Map<string,Entry>(), labels=new Map(rows.map(r=>[r.id,r.name]))
  for (const e of entries) {
    const id=e.members[0]?.mapId
    if (!id) continue
    known.set(id,e)
    if (!e.card?.displayName && labels.get(id)) e.name=labels.get(id)!
  }
  // Select the most recent report before traversing the graph. Replay order
  // must not choose the route or hide a reachable subtree.
  type Observation = {from:string;to:string;route:string;age:number}
  const latest=new Map<string,Observation>()
  // "available" is cached reachability, not a live hop.
  const down=(r:string)=>r!=="direct"&&r!=="relay"
  for (const row of rows.slice(1)) {
    for(const link of row.links??[]) {
      if(link.to===rows[0].id || link.to===row.id) continue
      const key=[link.to,row.id].sort().join("/")
      const prev=latest.get(key), age=row.age??0
      if (prev && (prev.age<age || (prev.age===age &&
        (down(prev.route)!==down(link.route) ? down(prev.route) : prev.from<=row.id)))) continue
      latest.set(key,{from:row.id,to:link.to,route:link.route,age})
    }
  }
  const adjacency=new Map<string,Observation[]>()
  for(const e of latest.values()) {
    for(const id of [e.from,e.to]){
      if(!adjacency.has(id))adjacency.set(id,[])
      adjacency.get(id)!.push(e)
    }
  }
  const queue=Array.from(known.keys()).filter(id=>known.get(id)!.state==="connected").sort()
  const reached=new Set(queue)
  for(let pos=0;pos<queue.length;pos++){
    const id=queue[pos],src=known.get(id)!
    for(const e of adjacency.get(id)??[]){
      const other=e.from===id?e.to:e.from
      const unavailable=down(e.route)
      const routeName=unavailable?"等待回应":"间接可见"
      let target=known.get(other)
      if(!target){
        target={key:"via-"+other,name:labels.get(other)||"设备 "+other.slice(-6),
          state:"unknown",indirect:true,members:[],subtitle:routeName}
        entries.push(target)
        known.set(other,target)
      }
      if(!unavailable && !reached.has(other)){
        reached.add(other)
        target.via=src.key
        target.state="available"
        target.subtitle="间接可见"
        queue.push(other)
      }
    }
  }
  // Keep the last known roster visible even if its only bridge is down.
  // Rows are already membership-filtered and aged by the local runtime.
  for (const row of rows.slice(1)) {
    if (known.has(row.id) || row.id===rows[0].id) continue
    const entry:Entry={key:"via-"+row.id,name:row.name||"设备 "+row.id.slice(-6),
      state:"unknown",indirect:true,members:[],subtitle:"等待回应"}
    entries.push(entry)
    known.set(row.id,entry)
  }
  const edges:ReportedLink[]=[]
  for(const e of latest.values()){
    const a=known.get(e.from),b=known.get(e.to)
    if(!down(e.route)&&a&&b&&reached.has(e.from)&&reached.has(e.to))
      edges.push({from:a.key,to:b.key,route:e.route,get note(){return `${a.name} 报告与 ${b.name} ${e.route==="direct"?"直连":e.route==="relay"?"经灯塔中继":"待验证"} · ${Math.floor(e.age/1000)} 秒前`}})
  }
  return edges
}

function links(visible: Entry[], reported:ReportedLink[]) {
  const shown=new Set(visible.map(e=>e.key))
  return `<svg class="netWires" width="1" height="1" aria-hidden="true" fill="none">
    ${reported.filter(e=>shown.has(e.from)&&shown.has(e.to)).map(e=>`<path class="reported ${e.route==='relay'?'relay':''}" data-from="${esc(e.from)}" data-to="${esc(e.to)}" data-route="${esc(e.route)}" vector-effect="non-scaling-stroke"><title>${esc(e.note)}</title></path>`).join("")}
    ${visible.map(({ state, key, indirect, via, members }) => indirect || via || state === "unknown" ? "" :
      `<path class="${state}${members.length===1 && members[0].route==="relay"?" lighthouse":""}" data-peer="${esc(key)}" vector-effect="non-scaling-stroke"/>`).join("")}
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

const bands = [["connected", "已连接"], ["available", "待验证"], ["unknown", "未确认连接"]] as const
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
  if (selected?.indirect) return `<div class="netFoot"><div class="netIdentity">${icon("nodes")}<span><b>${esc(selected.name)}</b><small>${esc(selected.subtitle)}</small></span></div><span>同子网 · 未与本机配对，仅查看连接</span></div>`
  const { device, localName, canUse } = input
  const node = selected?.key ?? device?.node ?? "local"
  const card = selected ? selected.card : device?.resources
  const name = selected?.name ?? localName
  const details = selected?.members[0]?.legacy ? "对方使用旧版客户端，更新后可同步完整拓扑" : card ? [card.role, systemName(card), architecture(card.arch)].filter(Boolean).join(" · ")
    : selected ? "未共享能力档案" : "正在读取"
  const state = selected ? peerState(selected.members[0]) : "本机"
  const sample=selected?.members[0]?.sample
  const fresh=sample&&selected?.members[0]?.online&&Date.now()-sample.at<30000?sample:undefined
  const comparison=fresh?`<div class="routeScore" aria-label="最近路径测量"><span>短消息优选<b>${fresh.preferRelay?"中继":"直连"}</b></span><span>直连 ${fresh.directMs} ms</span><span>中继 ${fresh.relayMs} ms</span></div>`:""
  const metrics = [
    ["逻辑核", card?.cpu ?? "—"], ["空闲执行位", card?.unlimited ? "不限" : card?.queueable ? "忙碌，可排队" : card?.slots ?? "—"], ["连接", state],
  ].map(([key,value]) => `<div><dt>${key}</dt><dd>${esc(value)}</dd></div>`).join("")
  const tools = [...(card?.tools ?? []), ...(card?.tags ?? [])]
  const member=selected?.members[0]
  const transport=member?.directFamily && member.connected && member.online && member.route==="direct" ? member.directFamily+" 直连" :
    member?.connected && member.online && member.route==="relay" ? "灯塔中继可用，后台会尝试直连" : ""
  const probes=member?.punchAttempts ? "本次运行 · IPv4 同步打洞 "+member.punchAttempts+" 次，超时 "+(member.punchTimeouts??0)+" 次" : ""
  const helper=member?.lastHelper && input.peers.find(p=>p.mapId===member.lastHelper)
  const via=helper && member?.viaAt ? "最近经子网节点 "+(helper.displayName||nickname(helper.node))+" 转发 · "+new Date(member.viaAt).toLocaleTimeString() : ""
  const description = [transport,via,probes,card?.description, tools.length && "工具与能力 · " + tools.join("、")]
    .filter(Boolean).map(text => `<p>${esc(text)}</p>`).join("")
  const actions = selected && input.navigation.scope!=="own" && device?.networkSetup
    ? btn("direct",node,icon("chat")+" 发消息","enterDevice")
    : selected ? btn("nodes", node, "查看交接", "netLink") +
      (canUse(node) ? btn("desk", node, "进入设备" + icon("arrow"), "enterDevice") : "")
    : (device?.enabled ? btn("rights", "", input.handset ? "连接信息" : "设备互通", "netLink") : "") +
      btn("local", "", "本机对话" + icon("arrow"), "enterDevice")
  return `<div class="netFoot">
      <details class="netInfo" data-node="${esc(node)}">
        <summary class="netIdentity" aria-label="设备资源 · ${esc(name)}">
          ${icon(deviceGlyph(card?.os, card?.role))}<span><b>${esc(name)}</b><small>${esc(details)}</small></span>${icon("right")}
        </summary>
        <div><strong>${esc(name)}</strong><p>${esc(details)}</p>${peripherals(card)}${description}
          ${btn("profile", node, input.handset ? "设备详情" : "共享设置" + icon("right"), "netLink")}
        </div>
      </details>
      ${comparison||`<dl>${metrics}</dl>`}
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
    return { key: p.node, name: p.displayName || card?.displayName || fallback, card, state: route(p), members: [p],
      subtitle: [systemName(card), peerState(p),p.legacy?"建议更新对方客户端":""].filter(Boolean).join(" · ") }
  })

  const reported=own?expandMap(entries,input.rows??[]):[]
  if(own){
    const counts=new Map<string,number>()
    for(const e of entries)counts.set(e.name,(counts.get(e.name)??0)+1)
    // Even the last four digits may collide when a lab reuses one name.
    const occupied=new Set([localName,...counts.keys()])
    for(const e of [...entries].sort((a,b)=>a.key.localeCompare(b.key))){
      if((counts.get(e.name)??0)<2 && e.name!==localName)continue
      const suffix=(e.members[0]?.mapId||e.key).slice(-4)
      const base=e.name+" · "+suffix
      let name=base
      for(let i=2;occupied.has(name);i++)name=base+" ("+i+")"
      occupied.add(name)
      e.name=name
    }
  }
  const names=new Map(entries.map(e=>[e.key,e.name]))
  for(const e of entries)if(e.via && names.has(e.via))e.subtitle="间接可见 · 经 "+names.get(e.via)
  const indirect=entries.filter(e=>e.indirect).length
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
    const status = upper ? e ? e.members.length + " 台 · " + (e.state === "connected" ? "已连接" : e.state === "available" ? "待验证" : "待确认") : detail
      : e?.indirect || e?.via ? e.state==="unknown"?"等待回应":"间接可见" : e ? peerState(e.members[0]) : "本机"
    const text = [caption, leader ? "本机默认司南，具体任务以任务流程为准" : "", detail].filter(Boolean).join(" · ")
    const state = e?.state ?? "local"
    const action = upper ? (e ? "subnet" : "map") : "node"
    const symbol = upper ? "nodes" : deviceGlyph(card?.os, card?.role)
    return `<div class="netVertex" data-key="${esc(e?.key ?? "")}"><button class="netMachine ${state}" type="button" data-ui="${action}" data-value="${esc(e?.key ?? (upper ? "own" : ""))}"
      aria-label="${esc(text)}" title="${esc(text)}" ${upper ? "" : `aria-pressed="${(nav.node || local) === node}"`}>
      ${avatar(node, state !== "unknown", true)}
      ${upper ? subnetArt(e?.key) : machineArt(card?.os, card?.role)}
      <span class="netDot" aria-hidden="true"></span>
      <span class="netLabel"><span><i></i><b>${esc(caption)}</b>${leader ? "<em>默认司南</em>" : ""}${upper ? icon("right") : ""}</span><small>${icon(symbol)}<span>${esc(detail)}</span><span>${esc(status)}</span></small></span>
    </button>${upper ? "" : hardware(card, e?.key)}</div>`
  }

  const heading = own ? "我的子网" : upper ? "子网互联" : subnetName(group[0])
  const info = !device ? "正在读取设备" : !device.enabled ? "本机独立运行"
    : upper ? `外部子网 ${entries.length} · 可见设备 ${peers.length} 台`
    : entries.length ? `已配对 ${entries.length-indirect} 台 · ${indirect?"间接可见 "+indirect+" 台 · ":""}本机已连接 ${entries.filter(e=>!e.indirect&&!e.via&&e.state==="connected").length} 台${own&&(peers.some(p=>p.legacy)||entries.some(e=>e.state==="unknown"||e.state==="available"&&!e.via))?" · 部分连接待确认":""}` : "当前仅有本机"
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
        data-local="${esc(local)}" data-query="${esc(q)}" data-count="${visible.length}" tabindex="0" role="group" aria-label="网络画布，拖动平移，滚轮或双指缩放，按 0 适应画布">
      <div class="netPlane">${deviceSymbols}${links(visible,reported)}${machine()}${visible.map(machine).join("")}</div>
    </div>`
  const pair = device?.enabled && !input.handset ? btn(!own&&device.networkSetup?"people":"pair", "", icon("plus") + (own ? "接入设备" : "添加联系人"), "netPair") : ""
  return `<section class="netMap" data-page="${nav.page}" aria-label="${esc(heading)}">
    <div class="netTop"><div><div class="netScope">${tabs}</div><small>${info}</small></div>${search}${pair}</div>
    ${body}
    <div class="netLegend">${visible.length && !index ? '<span>本机连接</span><span>待验证</span>'+(members.some(p=>p.route==="relay")||reported.some(e=>e.route==="relay")?'<span class="relayKey">灯塔中继</span>':'')+''+(reported.length?'<span class="reportedKey">邻居报告</span>':'') : ""}
      ${q ? `<b>${filtered.length} 项</b>` : ""}${pager}${!index && (!q || visible.length) ? controls() : ""}${btn("taskView", "", "查看任务" + icon("arrow"), "netLink")}
    </div>
    ${upper ? `<div class="netHint">${icon("nodes")}${peers.length ? "选择子网查看已配对设备。连线仅代表本机观测到的连接。" : "连接其他用户后，这里会显示可见的子网。"}</div>` : inspector(input, filtered[pos])}
  </section>`
}
