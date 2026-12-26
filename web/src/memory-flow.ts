import { icon } from "./art"
import { LinkMotion } from "./link-motion"
import type { Knowledge } from "./partners"
import { esc, type DeskIndex } from "./station"
import { avatar, button, when } from "./ui"

type Step = { from: string; to: string; at?: number }
type RecordView = {
  key: string
  summary: string
  source: string
  adopters: readonly string[]
  kind: "转交" | "采用" | "能力经验"
  steps: readonly Step[]
  knowledge?: Knowledge
}
type Topic = { key: string; title: string; items: Set<RecordView> }
type Device = Topic & { id: string }
type Edge = Topic & { from: Device; to: Device }
type Point = { x: number; y: number }
const pair = (a: string, b: string) => JSON.stringify([a,b])

// This is an authorized information graph, never a guess from the transport topology.
// In particular, an enabled share is not evidence of receipt by the other device.
export function memoryGraph(list: readonly Knowledge[], desk: DeskIndex | undefined, local: string, name: string) {
  const names = new Map((desk?.peers ?? []).map(p => [p.node, p.name]))
  names.set(local, name)
  const records: RecordView[] = list.map(k => ({
    key: JSON.stringify(["knowledge", k.id]), summary:k.summary, source:k.source,
    adopters:k.adoptedBy, kind:k.route?"能力经验":k.hops ? "转交" : "采用", knowledge:k,
    steps:k.hops ?? [...new Set(k.adoptedBy)].filter(id => id !== k.source)
      .map(to => ({from:k.source, to})),
  }))
  function experience(source: string, hints: string[]) {
    for (const hint of new Set(hints)) records.push({
      key:JSON.stringify(["hint", source, hint]), summary:hint, source,
      kind:"能力经验", adopters:[], steps:source === local ? [] : [{from:source, to:local}],
    })
  }
  if(!desk?.knowledge)experience(local, desk?.experience ?? [])
  for (const p of desk?.peers ?? []) if (!desk?.knowledge && p.routes && p.hints) experience(p.node, p.hints)

  const devices = new Map<string, Device>()
  const links = new Map<string, Edge>()
  function device(id: string, r: RecordView) {
    let node = devices.get(id)
    if (!node) {
      const title = names.get(id) || (names.has(id) || /^u-[\da-f]{32}\/d-/.test(id) ? "设备 " + id.slice(-6) : id)
      node = {id, key:JSON.stringify(["node",id]), title, items:new Set()}
      devices.set(id, node)
    }
    node.items.add(r)
    return node
  }
  for (const r of records) {
    device(r.source,r)
    for (const id of r.adopters) device(id,r)
    for (const step of r.steps) {
      if (!step.from || !step.to || step.from === step.to) continue
      const from = device(step.from,r), to = device(step.to,r)
      const key = pair(from.id,to.id)
      let link = links.get(key)
      if (!link) {
        link = {key:JSON.stringify(["edge",key]), title:from.title+" → "+to.title, from, to, items:new Set()}
        links.set(key,link)
      }
      link.items.add(r)
    }
  }
  return {records, nodes:[...devices.values()], edges:[...links.values()], devices, links}
}
type Graph = ReturnType<typeof memoryGraph>

// Layer sources, relays and recipients in a stable order. Break cycles only
// for positioning: both original directed edges remain inspectable.
function layers(g: Graph) {
  const ranks = new Map<Device,number>()
  const degree = new Map(g.nodes.map(n=>[n,0]))
  const next = new Map(g.nodes.map(n=>[n,[] as Device[]]))
  for (const {from,to} of g.edges) {
    next.get(from)!.push(to)
    degree.set(to, degree.get(to)!+1)
  }
  const pending = new Set(g.nodes)
  const queue = g.nodes.filter(n => !degree.get(n))
  const columns: Device[][] = []
  for (let i=0; pending.size; i++) {
    if (i === queue.length) queue.push(pending.values().next().value!)
    const node = queue[i], rank = ranks.get(node) ?? 0
    pending.delete(node)
    ;(columns[rank] ??= []).push(node)
    for (const dest of next.get(node)!) {
      if (!pending.has(dest)) continue
      ranks.set(dest, Math.max(rank+1,ranks.get(dest) ?? 0))
      degree.set(dest, degree.get(dest)!-1)
      if (degree.get(dest) === 0) queue.push(dest)
    }
  }
  return columns
}

function curve(a: Point, b: Point, reverse: boolean, long: boolean) {
  const sign = b.x > a.x ? 1 : -1
  const sx = a.x + 30*sign, tx = b.x - 34*sign
  const dx = (tx-sx)*.46
  if (long || sign < 0) {
    const y = 13
    return `M${sx} ${a.y} C${sx+dx*.37} ${a.y} ${sx} ${y} ${sx+dx*.6} ${y} H${tx-dx*.6} C${tx} ${y} ${tx-dx*.37} ${b.y} ${tx} ${b.y}`
  }
  const bend = reverse ? 25 : 0
  return `M${sx} ${a.y} C${sx+dx} ${a.y+bend} ${tx-dx} ${b.y+bend} ${tx} ${b.y}`
}

const control = (op: string, glyph: string, title: string) =>
  `<button type="button" data-mf="${op}" title="${title}" aria-label="${title}">${icon(glyph)}</button>`

export class MemoryFlow {
  private host?: HTMLElement
  private graph: Graph = memoryGraph([],undefined,"","")
  private stamp = ""
  private selected = ""
  private previous = ""
  private scale = 1
  private links = new LinkMotion("beam")
  private observer = new ResizeObserver(() => this.draw())
  private removable = false

  clear() {
    if (!this.host) return
    this.graph = memoryGraph([],undefined,"","")
    this.links.clear()
    this.observer.disconnect()
    if (this.host) {
      this.host.onclick = this.host.onkeydown = null
      this.host.replaceChildren()
    }
    this.host = undefined
    this.stamp = this.selected = this.previous = ""
    this.scale = 1
  }

  sync(host: HTMLElement, list: readonly Knowledge[], desk: DeskIndex | undefined, local: string, name: string, removable: boolean) {
    const stamp = JSON.stringify([local,name,list,desk?.experience,
      desk?.peers?.map(p=>[p.node,p.name,p.routes,p.hints]),removable])
    if (this.host === host && stamp === this.stamp) return
    this.links.clear()
    this.observer.disconnect()
    this.host = host
    this.stamp = stamp
    this.removable = removable
    this.graph = memoryGraph(list,desk,local,name)
    const {nodes, edges, records} = this.graph
    if (!records.length) {
      this.selected = this.previous = ""
      host.innerHTML = `<div class="mfEmpty">${icon("pool")}<div><b>暂无可见的记忆</b><p>收到共享经验后，流向会显示在这里。本机对话和偏好不会自动公开。</p></div></div>`
      return
    }
    const has = (key:string) => [...nodes,...edges,...records].some(t=>t.key === key)
    if (!has(this.selected)) this.selected = ""
    if (!has(this.previous)) this.previous = ""
    const adoption = edges.some(edge => [...edge.items].some(r=>r.kind === "采用"))
    host.innerHTML = `<div class="mfHead"><b>记忆流向</b><small>${nodes.length} 个节点　${edges.length} 条流向</small>
      <span class="spacer"></span>${control("out","minus","缩小")}${control("fit","target","复位")}${control("in","plus","放大")}</div>
      <div class="mfGrid"><div class="mfPlot"><div class="mfScroll" tabindex="0" aria-label="记忆流向图"><div class="mfSpace"></div></div>
      <div class="mfLegend">${edges.length ? '<span>→　传播方向</span>' : "暂无可见传播链"}${adoption ? '<span>┄　来源与采用方</span>' : ""}</div></div>
      <div class="mfDetail"></div></div>`
    host.onclick = event => this.click(event)
    host.onkeydown = event => {
      const target = (event.target as Element).closest<SVGGElement>("g[data-mf]")
      if (target && (event.key==="Enter" || event.key===" ")) {
        event.preventDefault()
        this.click(event)
      }
    }
    const scroll = host.querySelector<HTMLElement>(".mfScroll")!
    let drag: {x:number; y:number; left:number; top:number} | undefined
    scroll.onpointerdown = e => {
      if (e.pointerType !== "mouse" || e.button || (e.target as Element).closest("[data-mf]")) return
      drag = {x:e.clientX,y:e.clientY,left:scroll.scrollLeft,top:scroll.scrollTop}
      scroll.setPointerCapture(e.pointerId)
    }
    scroll.onpointermove = e => {
      if (drag) scroll.scrollTo(drag.left+drag.x-e.clientX,drag.top+drag.y-e.clientY)
    }
    scroll.onlostpointercapture = () => { drag = undefined }
    this.observer.observe(scroll)
    this.draw()
  }

  private click(event: Event) {
    const target = (event.target as Element).closest<HTMLElement>("[data-mf]")
    if (!target || !this.host) return
    const op = target.dataset.mf!
    const zoom = ["in","out","fit"].includes(op)
    if (zoom) {
      this.scale = op === "fit" ? 1 : Math.min(2.5, Math.max(.65, this.scale * (op === "in" ? 1.25 : .8)))
      this.draw()
      if (op === "fit") this.host.querySelector(".mfScroll")!.scrollTo(0,0)
      return
    }
    const {nodes,edges,records} = this.graph
    const i = Number(target.dataset.index)
    const topic = op === "node" ? nodes[i] : op === "edge" ? edges[i] : op === "record" ? records[i] : null
    const next = topic?.key ?? (op === "back" ? this.previous : "")
    this.previous = op === "record" ? this.selected : ""
    this.selected = next === this.selected ? "" : next
    this.details()
    this.highlight()
    const panel = this.host.querySelector<HTMLElement>(".mfDetail")!
    panel.scrollTop = 0
    if (op !== "node" && op !== "edge") {
      panel.querySelector("button")?.focus({preventScroll:true})
    }
    if (panel.getBoundingClientRect().top > window.innerHeight - 170) panel.scrollIntoView({block:"nearest"})
  }

  private draw() {
    const host = this.host
    const area = host?.querySelector<HTMLElement>(".mfScroll")
    if (!host || !area?.clientWidth) return
    const g = this.graph
    const columns = layers(g)
    const minGap = area.clientWidth < 440 ? 112 : 159
    const pad = area.clientWidth < 440 ? 50 : 68
    const width = Math.max(area.clientWidth, (columns.length-1)*minGap+2*pad)
    const compact = area.clientWidth < 440
    const height = Math.max(area.clientHeight,Math.max(...columns.map(c=>c.length))*(compact ? 91 : 107)+20)
    const gap = (width-pad*2)/Math.max(1,columns.length-1)
    const points = new Map<Device,Point>()
    columns.forEach((col,x) => col.forEach((node,y)=>{
      const spread = Math.min((height-20)/col.length, 176)
      points.set(node, {x:columns.length > 1 ? pad+x*gap : width/2, y:(height-26)/2+(y-(col.length-1)/2)*spread})
    }))
    this.links.clear()
    const space = area.querySelector<HTMLElement>(".mfSpace")!
    const z = this.scale
    const offsetX = Math.max(0,(area.clientWidth-width*z)/2)
    const offsetY = Math.max(0,(area.clientHeight-height*z)/2)
    space.style.width = width*z+"px"
    space.style.height = height*z+"px"
    space.style.margin = `${offsetY}px ${offsetX}px`
    const edges = g.edges.map((edge,i)=>{
      const a=points.get(edge.from)!, b=points.get(edge.to)!
      const d = curve(a,b,g.links.has(pair(edge.to.id,edge.from.id)),Math.abs(b.x-a.x)>gap*1.1)
      const grouped = edge.items.size > 1
      const caption = esc(edge.title+" · "+edge.items.size+" 条")
      return `<g class="mfEdge" data-mf="edge" data-index="${i}" tabindex="0" role="button" aria-label="${caption}">
        <title>${caption}</title><path class="mfLine" d="${d}" marker-end="url(#memoryArrow)"/>
        <path class="mfHit" d="${d}"/><g class="mfCount${grouped ? "" : " single"}">
          <circle r="10"/><text y="4">${edge.items.size}</text></g></g>`
    }).join("")
    const buttons = g.nodes.map((n,i)=>`<button class="mfNode" type="button" data-mf="node" data-index="${i}"
      aria-label="${esc(n.title)} · ${n.items.size} 条" title="${esc(n.title)}">
      <span>${avatar(n.id,true,true)}</span><b>${esc(n.title)}</b></button>`).join("")
    space.innerHTML = `<svg width="100%" height="100%" viewBox="0 0 ${width} ${height}" aria-label="传播链">
      <defs><marker id="memoryArrow" markerWidth="8" markerHeight="10" refX="7" refY="5" orient="auto" markerUnits="userSpaceOnUse">
      <path d="M1 1L7 5L1 9" fill="none" stroke="#b0bfd0" stroke-width="1.4"/></marker></defs>${edges}</svg>${buttons}`
    space.querySelectorAll<SVGPathElement>(".mfLine").forEach(path => {
      const mid = path.getPointAtLength(path.getTotalLength()*.5)
      const label = path.parentElement!.querySelector(".mfCount")!
      label.setAttribute("transform",`translate(${mid.x} ${mid.y < 26 ? mid.y+16 : mid.y-16})`)
    })
    space.querySelectorAll<HTMLElement>(".mfNode").forEach((el,i)=>{
      const {x,y} = points.get(g.nodes[i])!
      el.style.left=x*z+"px"
      el.style.top=y*z+"px"
      el.style.transform=`translate(-50%, -50%) scale(${z})`
    })
    this.details()
    this.highlight()
  }

  private details() {
    const host = this.host!
    const {nodes,edges,records,devices} = this.graph
    const topic = [...nodes,...edges].find(t=>t.key===this.selected)
    const record = records.find(t=>t.key===this.selected)
    const entries = topic ? [...topic.items] : records
    const kind = topic ? ("from" in topic ? "传播链" : "节点") : "全部"
    const heading = record ? "记忆详情" : topic?.title ?? "全部记忆"
    const name = (id:string) => esc(devices.get(id)?.title || id)
    const detail = host.querySelector<HTMLElement>(".mfDetail")!
    const positions = new Map(records.map((r,i)=>[r,i]))
    const rows = record ? "" : entries.map(r=>{
      const step = topic && "from" in topic ? r.steps.find(s=>s.from===topic.from.id && s.to===topic.to.id) : undefined
      const scope = r.knowledge?.method ? "工作方法" : r.kind === "能力经验" ? "能力经验" : r.kind==="采用" ? "采用关系" : "共享记忆"
      let label = step?.at ? when(step.at) : "来源 "+name(r.source)
      if (topic && "id" in topic) {
        const id = topic.id
        const roles = [
          r.source===id ? "来源" : "",
          r.kind!=="采用" && r.steps.some(s=>s.to===id) ? "收到" : "",
          r.kind!=="采用" && r.steps.some(s=>s.from===id) ? "发出" : "",
          r.adopters.includes(id) ? "采用" : "",
        ]
        label = roles.filter(Boolean).join(" / ")
      }
      return `<button type="button" class="mfRow" data-mf="record" data-index="${positions.get(r)}">
        <small>${scope}　·　${label}</small><span>${esc(r.summary)}</span>${icon("right")}</button>`
    }).join("")
    const selectNode = (id:string) =>
      `<button type="button" data-mf="node" data-index="${nodes.indexOf(devices.get(id)!)}">${name(id)}</button>`
    let info = ""
    if (record) {
      const r = record
      const k = r.knowledge
      const path = r.steps.map(step=>{
        const index = edges.indexOf(this.graph.links.get(pair(step.from,step.to))!)
        if(index < 0) return ""
        return `<button type="button" class="mfHop" data-mf="edge" data-index="${index}">${name(step.from)} → ${name(step.to)}${step.at ? `<time>${when(step.at)}</time>` : ""}</button>`
      }).join("")
      info = `<p>${esc(r.summary)}</p><div class="mfPeople">来源 ${selectNode(r.source)}</div>
        ${r.adopters.length ? `<div class="mfPeople">采用 ${r.adopters.map(selectNode).join("")}</div>` : ""}
        <small>${k?.method ? (r.adopters.length ? "工作方法 · 已确认采用" : "工作方法 · 尚无采用记录") : r.kind === "能力经验" ? "最近七天 · 能力发现" : r.kind==="采用" ? "仅记录采用关系，转发路径未知" : "已确认的转交"}</small>
        ${k?.method ? "" : path || (k ? "<p>暂无可见转交记录</p>" : "")}
        ${k ? `<small>${[k.lastUsed && "上次使用　"+when(k.lastUsed),k.expiresAt && "到期　"+when(k.expiresAt)].filter(Boolean).join("<br>")}</small>` : ""}
        ${k?.method ? button("methodView", k.method, "查看工作方法") : k && this.removable && (!k.route||k.localKey) ? button("forgetMemory", k.id, "移除这条记忆") : ""}`
    }
    detail.innerHTML = `<div class="mfTitle">${record ? control("back","back","返回列表") : ""}<b>${esc(heading)}</b>
      ${record ? "" : `<small>${entries.length} 条</small>`}${topic || record ? control("reset","close","显示全部记忆") : ""}</div>
      ${topic ? `<small>${kind} · ${"from" in topic ? "沿此方向共享或采用" : "发出、收到或采用"}</small>` : ""}
      ${info || rows}`
  }

  private highlight() {
    const host=this.host!
    const g=this.graph
    const record = g.records.find(t=>t.key===this.selected)
    const edge = g.edges.find(t=>t.key===this.selected)
    const node = g.nodes.find(t=>t.key===this.selected)
    const near = new Set<Device>()
    const paths: SVGPathElement[] = []
    host.querySelectorAll<SVGGElement>(".mfEdge").forEach((el,i)=>{
      const link=g.edges[i]
      const lit=record ? link.items.has(record) : edge ? link===edge : !node || link.from===node || link.to===node
      const inferred = record && lit ? record.kind==="采用" : [...link.items].every(r=>r.kind==="采用")
      el.classList.toggle("adoption", inferred)
      if(lit) {
        near.add(link.from)
        near.add(link.to)
        if (!el.classList.contains("adoption") && paths.length<32) paths.push(el.querySelector<SVGPathElement>(".mfLine")!)
      }
      el.classList.toggle("muted",!lit)
      el.setAttribute("aria-pressed",String(link===edge))
    })
    host.querySelectorAll<HTMLElement>(".mfNode").forEach((el,i)=>{
      const n = g.nodes[i]
      const lit = !this.selected || node===n || (record ? n.items.has(record) : near.has(n))
      el.classList.toggle("muted",!lit)
      el.setAttribute("aria-pressed",String(n===node))
    })
    this.links.sync(host.querySelector<HTMLElement>(".mfSpace")!, paths)
  }
}
