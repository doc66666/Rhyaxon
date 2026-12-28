import { observeMotion } from "./motion"

type Effect = "tide" | "spark" | "beam"
type Sample = { x: number; y: number; nx: number; ny: number; s: number; taper: number }
const tau = 2 * Math.PI
const strandPhases = [-1.16, 1.19, -.53, .56]
const round = (n: number) => Math.round(n * 100) / 100
const clamp = (n: number, low: number, high: number) => Math.max(low, Math.min(n, high))
const smooth = (x: number) => x <= 0 ? 0 : x >= 1 ? 1 : x*x*(3-2*x)
const svg = <T extends keyof SVGElementTagNameMap>(type: T) =>
  document.createElementNS("http://www.w3.org/2000/svg", type)
let serial = 0

// Each strand follows the normal of the actual routing curve. Nodes cover
// the ends of network wires, so run the arc between their visible rims.
class Wire {
  readonly group = svg("g")
  private gradient = svg("linearGradient")
  private strands: SVGPathElement[] = []
  private samples: Sample[] = []
  private route = ""
  private inset = 0
  private length = 0
  private span = 0
  private resting = false

  constructor(private source: SVGPathElement, private effect: Effect, private offset: number) {
    const id = "wire-gradient-" + ++serial
    const arc = effect === "spark"
    this.group.classList.add("wireMotion", effect)
    this.gradient.id = id
    this.gradient.setAttribute("gradientUnits", "userSpaceOnUse")
    this.gradient.innerHTML = effect === "beam"
      ? `<stop stop-color="#51657a"/><stop offset=".21" stop-color="#5f7993"/>
         <stop offset=".45" stop-color="#7e9ab6"/><stop offset=".7" stop-color="#badbf7"/>
         <stop offset=".83" stop-color="#edf9ff"/><stop offset=".89" stop-color="#d7eafb"/>
         <stop offset=".97" stop-color="#6f93ac"/><stop offset="1" stop-color="#51657a"/>`
      : `<stop stop-color="#69839a"/><stop offset=".25" stop-color="#7d9db7"/>
      <stop offset=".46" stop-color="#c4dff3"/><stop offset=".6" stop-color="#f1faff"/>
      <stop offset=".77" stop-color="#a6c8e3"/><stop offset="1" stop-color="#69839a"/>`
    this.group.append(this.gradient)
    const count = effect === "beam" ? 1 : arc ? 3 : 5
    for (let k=0; k<count; k++) {
      const main = k === count-1
      const p = svg("path")
      p.setAttribute("stroke", main ? "url(#"+id+")" : k%2 ? "#abbfd8" : "#81aecb")
      p.setAttribute("stroke-width", effect === "beam" ? "1.82" : main ? "1.26" : ".9")
      if (!main) p.setAttribute("stroke-opacity", arc ? ".38" : k%2 ? ".59" : ".44")
      if (arc) p.setAttribute("vector-effect","non-scaling-stroke")
      if (main && source.hasAttribute("marker-end")) p.setAttribute("marker-end",source.getAttribute("marker-end")!)
      this.strands.push(p)
      this.group.append(p)
    }
    // Keep the original path for static views and for geometry measurements.
    source.before(this.group)
  }

  update(inset: number, time: number) {
    const d = this.source.getAttribute("d") || ""
    if (d === this.route && inset === this.inset) return
    this.route = d
    if (this.effect === "beam") this.strands[0].setAttribute("d", d)
    this.inset = inset
    const length = this.length = this.source.getTotalLength()
    const visible = Math.max(0,length-2*inset)
    this.span = clamp(visible*.19,11,39)
    const amplitude = (this.effect==="tide" ? 8.2 : 5.2) * Math.sqrt(clamp((visible-18)/112,0,1))
    const n = clamp(Math.ceil(length/(this.effect==="spark" ? 1.2 : 1.8)),26,320)
    const pos = Array.from({length:n+1},(_,i)=>this.source.getPointAtLength(i/n*length))
    this.samples = pos.map(({x,y},i)=>{
      const a=pos[Math.max(0,i-1)], b=pos[Math.min(n,i+1)]
      const dist = Math.hypot(b.y-a.y,b.x-a.x) || 1
      const s = i/n*length
      const taper = amplitude * smooth((Math.min(s,length-s)-inset)/(this.span*.7))
      return {x,y,nx:(a.y-b.y)/dist,ny:(b.x-a.x)/dist,s,taper}
    })
    this.draw(time)
  }

  draw(time: number) {
    const tide = this.effect === "tide"
    const cycle = (time/2.36 + this.offset) % 1
    const beam = this.effect === "beam"
    const phase = this.effect === "spark" ? cycle * 1.78 : cycle
    const travel = phase + (tide ? .026 : .019)*Math.sin(phase*tau)
    const visible = this.length - 2*this.inset
    const center = this.inset + visible*(-.28+1.56*travel)
    // Arcs have a quiet interval. Avoid rewriting idle paths every frame.
    if (visible <= 1 || center > this.length - this.inset + 3*this.span) {
      if (!this.resting) {
        this.group.classList.add("resting")
        this.resting = true
      }
      return
    }
    if (this.resting) {
      this.group.classList.remove("resting")
      this.resting = false
    }
    const end = this.samples.length-1
    const at = this.samples[clamp(Math.round(center/this.length*end),0,end)]
    const width = beam ? clamp(visible*.8,28,140) : clamp(visible*.66,38,115)
    const a = center-at.s-width*(beam ? .85 : .58), b = a+width
    this.gradient.setAttribute("x1",String(round(at.x+a*at.ny)))
    this.gradient.setAttribute("y1",String(round(at.y-a*at.nx)))
    this.gradient.setAttribute("x2",String(round(at.x+b*at.ny)))
    this.gradient.setAttribute("y2",String(round(at.y-b*at.nx)))
    if (beam) return
    const t = cycle*tau
    const fade = smooth((Math.min(center,this.length-center)-this.inset)/this.span+.78)
    const paths = this.strands.map(()=>"")
    const main = paths.length-1
    for (const {x,y,nx,ny,s,taper} of this.samples) {
      const u = (s-center)/this.span
      const w = Math.abs(u)>3 ? 0 : taper * Math.exp(-u*u)
      for (let k=w<.09 ? main : 0; k<=main; k++) {
        const phi = k===main ? 0 : strandPhases[k]
        let shift = 0
        if (w>.012 && tide) {
          const f = u*3.7+phi+.48*Math.sin(t*2+phi)-.52*t
          const level = k===main ? 1 : k<2 ? .71 : .89
          shift = w*level*(Math.sin(f)+.15*Math.sin(2*f+phi+.4*t))
        } else if (w>.012) {
          const q = s*.129+4.2*phi
          const arc = .56*Math.sin(q*1.4-4*t+Math.sin(q-9*t)) + .35*Math.sin(q*3.5+13*t+phi)
            + .23*Math.sin(q*6.1-15*t) + .15*Math.sin(q*9+18*t) + .085*Math.sin(q*18-25*t)
          shift = w*(.82+.18*Math.cos(t*24))*arc
        }
        paths[k] += (paths[k] ? "L" : "M")+round(x+shift*nx)+" "+round(y+shift*ny)
      }
    }
    this.strands.forEach((p,k)=>{
      if (k!==main) p.style.opacity = String(round(fade))
      p.setAttribute("d",paths[k])
    })
  }
}

// One registration per visible diagram, independent of its number of edges.
export class LinkMotion {
  private lines = new Map<SVGPathElement,Wire>()
  private stop?: () => void
  private time = 0

  constructor(private effect: Effect) {}

  sync(host: HTMLElement, paths: SVGPathElement[], inset=0) {
    const active = new Set(paths)
    for (const [path,wire] of this.lines) {
      if (!active.has(path)) {
        wire.group.remove()
        this.lines.delete(path)
      }
    }
    if (!paths.length) return this.clear()
    paths.forEach((path,i)=>{
      let wire = this.lines.get(path)
      if (!wire) {
        wire = new Wire(path,this.effect,.27+i*.173)
        this.lines.set(path,wire)
      }
      wire.update(inset,this.time)
    })
    this.stop ??= observeMotion(host,this)
  }

  draw(time: number) {
    this.time = time
    for (const wire of this.lines.values()) wire.draw(time)
  }

  clear() {
    this.stop?.()
    this.stop = undefined
    for (const wire of this.lines.values()) wire.group.remove()
    this.lines.clear()
  }
}
