import { icon } from "./art"
import { avatar } from "./tide"
import { LinkMotion } from "./link-motion"

// Only display fields enter the canvas. In particular a subnet receipt isn't a
// grant to inspect the individual devices working behind it.
export type TaskPoint = {
  id: string
  deps: string[]
  name: string
  identity: string
  actor: string
  state: string
  status: string
  flagged?: boolean
  reassigned?: boolean
  subnet?: boolean
}
export type TaskMap = {
  id: string
  points: TaskPoint[]
  empty: string
}

type Position = { x: number; y: number }
type Edge = { from: number; to: number; line: SVGPathElement }
const svg = <K extends keyof SVGElementTagNameMap>(tag: K) =>
  document.createElementNS("http://www.w3.org/2000/svg", tag)
const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(max, value))

// Longest-path columns keep forks and joins aligned, including dependencies
// arriving out of order. Preserve back edges if an imported graph has a cycle.
function layers(points: TaskPoint[]) {
  const index = new Map(points.map((p,i) => [p.id,i]))
  const parents = points.map(p => p.deps.map(d => index.get(d)).filter((i): i is number => i !== undefined))
  const depth: number[] = []
  for (let pass = 0; pass < points.length; pass++) {
    let changed = false
    parents.forEach((deps,i) => {
      if (depth[i] !== undefined || !deps.every(k => depth[k] !== undefined)) return
      depth[i] = Math.max(0, ...deps.map(k => depth[k]+1))
      changed = true
    })
    if (!changed) break
  }
  const cols: number[][] = []
  points.forEach((_,i) => (cols[depth[i] ?? 0] ??= []).push(i))
  return { parents, cols }
}

let nextArrow = 0
class TaskScene extends HTMLElement {
  private motion = new LinkMotion("tide")
  private arrow = "task-arrow-" + nextArrow++
  private frame = document.createElement("div")
  private plane = document.createElement("div")
  private wires = svg("svg")
  private tools = document.createElement("div")
  private level = document.createElement("button")
  private watcher = new ResizeObserver(() => this.layout())
  private points: TaskPoint[] = []
  private cols: number[][] = []
  private edges: Edge[] = []
  private buttons: HTMLButtonElement[] = []
  private activate = (_id: string) => {}
  private structure = ""
  private scale = 1
  private fitScale = 1
  private pan = {x:0, y:0}
  private custom = false
  private contacts = new Map<number, Position>()
  private moved = false
  private compact = false

  constructor() {
    super()
    this.frame.className = "taskFrame"
    this.plane.className = "graph"
    this.wires.setAttribute("aria-hidden", "true")
    this.plane.append(this.wires)
    this.frame.append(this.plane)
    this.tools.className = "taskZoom"
    for (const [name, factor, glyph] of [["缩小", 1/1.2, "minus"], ["适应画布", 0, ""], ["放大", 1.2, "plus"]] as const) {
      const b = factor ? document.createElement("button") : this.level
      b.type = "button"
      b.title = name
      b.setAttribute("aria-label", name)
      if (glyph) b.innerHTML = icon(glyph)
      b.onclick = () => factor ? this.zoom(factor) : this.fit()
      this.tools.append(b)
    }
    this.frame.onwheel = e => {
      if (this.compact) return
      e.preventDefault()
      this.zoom(Math.exp(clamp(-e.deltaY*.0017, -.5, .5)), this.relative(e))
    }
    this.frame.onpointerdown = e => {
      if (e.button !== 0 || this.compact) return
      if (!this.contacts.size) this.moved = false
      this.contacts.set(e.pointerId, this.relative(e))
    }
    this.frame.onpointermove = e => {
      const old = this.contacts.get(e.pointerId)
      if (!old) return
      const pos = this.relative(e)
      if (!this.moved && Math.hypot(pos.x-old.x,pos.y-old.y)<4) return
      this.moved = true
      this.frame.setPointerCapture(e.pointerId)
      this.contacts.set(e.pointerId,pos)
      const pair = [...this.contacts.values()].find(p => p !== pos)
      if (pair) {
        const distance = (p: Position) => Math.hypot(p.x-pair.x,p.y-pair.y)
        this.zoom(distance(pos)/Math.max(1,distance(old)),pair)
      } else {
        this.pan.x += pos.x-old.x
        this.pan.y += pos.y-old.y
        this.custom = true
        this.paint()
      }
    }
    this.frame.onpointerup = this.frame.onpointercancel = e => { this.contacts.delete(e.pointerId) }
    this.frame.onlostpointercapture = e => {
      if (e.target === this.frame) this.contacts.delete(e.pointerId)
    }
    this.frame.onpointerleave = e => {
      if (!this.frame.hasPointerCapture(e.pointerId)) this.contacts.delete(e.pointerId)
    }
  }

  connectedCallback() {
    this.append(this.frame,this.tools)
    this.watcher.observe(this.frame)
  }
  disconnectedCallback() {
    this.contacts.clear()
    this.watcher.disconnect()
    this.motion.clear()
  }

  private relative(e: MouseEvent) {
    const r = this.frame.getBoundingClientRect()
    return {x:e.clientX-r.left-r.width/2,y:e.clientY-r.top-r.height/2}
  }
  private paint() {
    const {x,y} = this.pan
    this.plane.style.transform = `translate(${x}px,${y}px) scale(${this.scale})`
    this.level.textContent = Math.round(this.scale*100)+"%"
  }
  private fit() {
    this.custom = false
    this.pan = {x:0,y:0}
    this.scale = this.fitScale
    this.paint()
  }
  private zoom(factor: number, anchor = {x:0,y:0}) {
    this.custom = true
    const s = clamp(this.scale*factor, Math.min(.35,this.fitScale), 3)
    this.pan.x = anchor.x+(this.pan.x-anchor.x)*s/this.scale
    this.pan.y = anchor.y+(this.pan.y-anchor.y)*s/this.scale
    this.scale = s
    this.paint()
  }

  update(map: TaskMap, choose: (id:string)=>void, selected: string) {
    this.activate = choose
    const points = map.points.slice(0,128)
    const structure = JSON.stringify([map.id,points.map(p=>[p.id,p.deps])])
    if (structure !== this.structure) {
      this.structure = structure
      this.custom = false
      const {cols,parents} = layers(points)
      this.cols = cols
      this.wires.innerHTML = `<defs><marker id="${this.arrow}" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M2 1L8 5L2 9" stroke="#87909c" stroke-width="1.6" fill="none"/></marker></defs>`
      this.edges = parents.flatMap((deps,to) => deps.map(from => {
        const line = svg("path")
        line.setAttribute("marker-end", "url(#"+this.arrow+")")
        this.wires.append(line)
        return {from,to,line}
      }))
      // Keep a pressed button and its focus across receipt updates, including
      // the arrival of new branches while the user is inspecting a swarm.
      const old = new Map(this.points.map((p,i)=>[p.id,this.buttons[i]]))
      this.buttons = points.map((p,i) => {
        const b = old.get(p.id) ?? document.createElement("button")
        old.delete(p.id)
        b.className = "step"
        b.dataset.step = String(i)
        b.type = "button"
        b.onclick = e => { if (!this.moved || !e.detail) this.activate(p.id) }
        if (!b.parentElement) this.plane.append(b)
        return b
      })
      old.forEach(b => b.remove())
    }
    this.points = points
    this.buttons.forEach((b,i) => {
      const p = points[i]
      b.setAttribute("aria-pressed", String(p.id === selected))
      const signature = JSON.stringify(p)
      if (b.dataset.point === signature) return
      b.dataset.point = signature
      b.dataset.state = p.state
      b.classList.toggle("subnetPoint",!!p.subnet)
      const glyph = p.state === "completed" ? "check" : p.state === "paused" ? "pause" :
        ["blocked","failed","cancelled"].includes(p.state) ? "close" : ""
      b.innerHTML = `<span class="taskMark">${avatar(p.identity,p.state==="running",true)}<i class="phase">${glyph ? icon(glyph) : ""}</i></span><b></b><small></small>`
      b.querySelector<HTMLElement>(".phase")!.dataset.phase = p.state
      const name = b.querySelector("b")!
      name.textContent = p.name
      if (p.flagged) name.insertAdjacentHTML("beforeend",icon("bookmark"))
      if (p.reassigned) name.insertAdjacentHTML("beforeend",icon("restore"))
      const caption = [p.actor,p.status].filter(Boolean).join(" · ")
      b.querySelector("small")!.textContent = caption
      b.title = p.name+"　"+caption+(p.reassigned ? " · 已改派" : "")
    })
    for (const e of this.edges) {
      const a = points[e.from], b = points[e.to]
      const live = b.state === "running" && a.state === "completed"
      e.line.setAttribute("class",live ? "conducting" : b.state === "completed" ? "settled" : "idle")
    }
    this.layout()
  }

  private layout() {
    const w = this.frame.clientWidth, h = this.frame.clientHeight
    if (!w || !h || !this.points.length) return
    const compact = this.closest("#miniGraph") !== null && !this.closest(".expanded")
    const vertical = !compact && w < 610 && h > w*.78
    if (this.compact !== compact || this.classList.contains("vertical") !== vertical) this.custom = false
    this.compact = compact
    this.classList.toggle("vertical",vertical)
    this.classList.toggle("condensed",compact)
    const columns = this.cols.length, rows = Math.max(...this.cols.map(c => c.length))
    const small = compact || h<360
    const unit = compact ? 32 : vertical ? clamp(h/columns-62,38,52) : small ? 42 : clamp(w/12,52,76)
    const row = vertical ? clamp((w-16)/rows,101,184) : clamp((h-12)/rows,small ? 88 : 135,186)
    const col = vertical ? clamp((h-4)/columns,104,182) : clamp((w-20)/columns,small ? 133 : 162,256)
    const coords: Position[] = []
    this.cols.forEach((ids,d) => ids.forEach((id,i) => {
      const u = (d-(columns-1)/2)*col, v = (i-(ids.length-1)/2)*row
      coords[id] = {x:vertical ? v : u, y:(vertical ? u : v) - (small || vertical ? 18 : 23)}
    }))
    this.plane.style.setProperty("--coin",unit+"px")
    this.plane.style.setProperty("--caption",Math.min(172,(vertical ? row : col)-9)+"px")
    this.buttons.forEach((b,i)=>{
      b.style.left = coords[i].x+"px"
      b.style.top = coords[i].y+"px"
    })
    const gap = unit/2 + (vertical ? 4 : small ? 5 : 9)
    for (const e of this.edges) {
      const a = coords[e.from], b = coords[e.to]
      const x = (a.x+b.x)/2, y = (a.y+b.y)/2
      let path: string
      if (vertical) {
        const start = a.y+gap+39, end = b.y-gap
        const m = end>start ? (start+end)/2 : y+84
        path = `M${a.x} ${start} C${a.x} ${m} ${b.x} ${m} ${b.x} ${end}`
      } else if (b.x <= a.x) {
        path = `M${a.x-gap} ${a.y} C${a.x-gap-52} ${a.y} ${b.x-gap-52} ${b.y} ${b.x-gap} ${b.y}`
      } else {
        path = `M${a.x+gap} ${a.y} C${x} ${a.y} ${x} ${b.y} ${b.x-gap} ${b.y}`
      }
      e.line.setAttribute("d",path)
    }
    this.motion.sync(this.frame, this.edges.filter(e => e.line.classList.contains("conducting")).map(e => e.line))
    const bw = vertical ? row*rows : col*columns, bh = vertical ? col*columns : row*rows
    this.fitScale = Math.max(.01,Math.min(1,(w-4)/bw,(h-4)/bh))
    if (this.custom) return this.paint()
    this.fit()
  }
}
customElements.define("task-scene",TaskScene)

export function drawTaskMap(host: HTMLElement, map: TaskMap, choose: (id:string)=>void, selected="") {
  if (!map.points.length) {
    host.textContent = map.empty
    return
  }
  let scene = host.querySelector<TaskScene>("task-scene")
  if (!scene) {
    scene = new TaskScene()
    host.replaceChildren(scene)
  }
  scene.update(map,choose,selected)
}
