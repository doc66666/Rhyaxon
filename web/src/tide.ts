// Living node marks. Each family has a different flow field. The same opaque
// device ID drives its silhouette, direction and palette in every view.
const tau = Math.PI * 2
const { sin, cos, PI } = Math
const tints = [
  ["#759ac7", "#bddeff"], ["#798fc3", "#d5ccff"],
  ["#4e9caa", "#b3edda"], ["#b98e78", "#ffdfc0"],
  ["#7589a5", "#dce7f9"], ["#4a93ba", "#b1e9ff"],
]
type Curve = (u: number) => [number, number]
type Ctx = CanvasRenderingContext2D

export function drawTide(ctx: Ctx, seed: number, time: number, small: boolean) {
  const shape = (seed >>> 4) & 7
  const [shade, light] = tints[(seed >>> 10) % tints.length]
  const phase = time * tau / 8 + (seed % 31) * tau / 31
  const pulse = sin(phase)
  const r = ctx.canvas.width / 100
  ctx.setTransform(r, 0, 0, r, 50*r, 50*r)
  ctx.clearRect(-50,-50,100,100)
  const ink = ctx.createLinearGradient(-22,-36,24,38)
  ink.addColorStop(0, "#f5f8ff")
  ink.addColorStop(.45, light)
  ink.addColorStop(1, shade)
  ctx.lineCap = ctx.lineJoin = "round"
  ctx.fillStyle = ink
  ctx.strokeStyle = ink
  ctx.lineWidth = small ? 3.5 : 1.7

  function bead([x,y]: [number,number], size = 2.8) {
    ctx.globalAlpha = 1
    ctx.beginPath()
    ctx.arc(x, y, small ? Math.max(4.5, size) : size, 0, tau)
    ctx.fill()
  }
  function trace(curve: Curve, opacity: number, signal?: number) {
    ctx.beginPath()
    const steps = small ? 42 : 82
    for (let i=0; i<=steps; i++) {
      const [x,y] = curve(i/steps)
      ctx.lineTo(x, y)
    }
    ctx.globalAlpha = opacity
    ctx.stroke()
    if (signal !== undefined) bead(curve(signal), 3.3)
  }
  function bundle(n: number, paint: (v: number, i: number) => void) {
    for (let i=0; i<n; i++) paint(i/(n-1), i)
  }
  // A signal turns back smoothly at either end of an open strand.
  const travel = .5 - .49 * cos(phase*2)
  const drift = .09 * pulse
  ctx.rotate(drift)
  if (shape === 0) {
    // A streaming wave, with two points of convergence.
    ctx.rotate(-.36)
    bundle(small ? 5 : 10, (v,i) => trace(u => [
      (u-.5)*82,
      (v-.5)*36 + 12*sin(u*tau + v*1.4 + .85*pulse) - 3*sin(PI*v),
    ], .52 + .45*sin(PI*v), i === 1 ? travel : undefined))
  } else if (shape === 1) {
    // Crossed elliptical orbits, seen from a precessing plane.
    ctx.rotate(phase/2)
    for(let i=0; i<3; i++) {
      ctx.rotate(PI/3)
      trace(u => [41*cos(tau*u), (13+3*sin(phase*2))*sin(tau*u)],
        .88, (time/4 + i/3) % 1)
    }
    bead([0,0], 5+.9*sin(phase*2))
  } else if (shape === 2 || shape === 6) {
    // A tidal shell, or a lobed membrane around a nucleus.
    const shell = shape === 2
    ctx.rotate((shell ? -.45 : .32) + .2*pulse)
    bundle(small ? 4 : 8, (v,i) => trace(u => {
      const a = u*tau
      const k = shell ? 2 : 5
      const radius = 14 + 23*v + (shell ? 4 : 6)*cos(a*k - v*3 + phase)
      return [radius*cos(a) + (shell ? 12*(1-v) : 0), radius*sin(a)]
    }, .44+.5*v, i === 2 ? (time/8)%1 : undefined))
    bead([shell ? 12 : 0,0], 3.8)
  } else if (shape === 3) {
    // A folded loop with a hollow center.
    ctx.rotate(-.7)
    bundle(small ? 5 : 10, (v,i) => trace(u => {
      const a = u*tau, b = v*PI*.6 + .5*pulse
      return [35*cos(a)*cos(b) - 18*sin(a)*sin(b), 35*cos(a)*sin(b) + 18*sin(a)*cos(b)]
    }, .36+.54*v, i === 1 ? (time/4)%1 : undefined))
  } else if (shape === 4) {
    // Three currents spiral into a shared center.
    ctx.rotate(phase*2/3)
    for (let j=0; j<3; j++) {
      ctx.rotate(tau/3)
      bundle(small ? 3 : 5, (v,i) => trace(u => {
        const a = 2.85*u + v*(1.5-.7*u) + .18*sin(phase+u*PI)
        const radius = 10+u*(33-6*v)
        return [radius*cos(a), radius*sin(a)]
      }, .98-.56*v, i===0 ? 1 : undefined))
    }
    bead([0,0], 4.4+.8*pulse)
  } else if (shape === 5) {
    // Branching synapses. Each path terminates at a distinct receptor.
    const arms = small ? 6 : 8
    ctx.rotate(-.4)
    for (let i=0; i<arms; i++) {
      ctx.rotate(tau/arms)
      const bend = .27*sin(phase*2 + i*tau/arms)
      const branch: Curve = u => {
        const a = u*(.5+bend) + .155*sin(tau*u)
        const radius = 8 + (i%2 ? 34 : 26)*u
        return [radius*cos(a),radius*sin(a)]
      }
      trace(branch,.9,i%3===1 ? travel : undefined)
      bead(branch(1),3.4)
      if (!small) {
        const [x,y] = branch(.54)
        trace(u => [x+11*u, y+10*u*u], .65, 1)
      }
    }
    bead([0,0], 5.5+.7*pulse)
  } else {
    // A double helix. The paired currents swap depth as they pass.
    ctx.rotate(.74)
    for (const sign of [-1,1]) {
      bundle(small ? 3 : 6, (v,i) => trace(u => [
        (u-.5)*77, sign*(24-14*v)*sin(2.25*PI*u+.75*pulse+.58*v)
      ], .98-.52*v, i===0 ? (sign>0 ? travel : 1-travel) : undefined))
    }
  }
  ctx.globalAlpha = 1
}

// A single clock serves the visible marks. Lists can contain hundreds of
// dormant nodes. Only visible canvases allocate a backing store.
const moving = new Set<TideMark>()
const reduced = matchMedia("(prefers-reduced-motion: reduce)")
let frame = 0, last = 0, elapsed = 0
function tick(now: number) {
  frame = 0
  if (!moving.size || document.hidden || reduced.matches || document.body.classList.contains("still")) {
    last = 0
    return
  }
  if (!last || now-last >= 1000/24) {
    if (last) elapsed += Math.min(now-last, 100)/1000
    last = now
    for (const mark of moving) mark.draw(elapsed)
  }
  frame = requestAnimationFrame(tick)
}
function wake() {
  if (!frame && moving.size) frame = requestAnimationFrame(tick)
}
const visible = new IntersectionObserver(entries => {
  for (const e of entries) {
    const mark = e.target as TideMark
    if (e.isIntersecting && mark.isConnected) {
      mark.draw(elapsed)
      if (!mark.hasAttribute("data-off")) moving.add(mark)
    } else moving.delete(mark)
  }
  wake()
})
class TideMark extends HTMLElement {
  private ctx?: Ctx
  private seed = 0
  connectedCallback() {
    this.seed = Number(this.dataset.seed)
    visible.observe(this)
  }
  disconnectedCallback() {
    visible.unobserve(this)
    moving.delete(this)
  }
  draw(time: number) {
    if (!this.ctx) {
      const canvas = document.createElement("canvas")
      canvas.width = canvas.height = this.hasAttribute("data-large") ? 256 : 88
      this.replaceChildren(canvas)
      this.ctx = canvas.getContext("2d") ?? undefined
    }
    if (this.ctx) drawTide(this.ctx, this.seed, time, this.ctx.canvas.width < 100)
  }
}
customElements.define("tide-mark", TideMark)
reduced.addEventListener("change", wake)
document.addEventListener("visibilitychange", wake)
new MutationObserver(wake).observe(document.body, {attributes:true, attributeFilter:["class"]})

export function avatar(name: string, online = true, large = false) {
  const seed = Array.from(name).reduce((a,c) => Math.imul(a^c.charCodeAt(0),16777619)>>>0, 2166136261)
  return `<tide-mark class="orb" data-seed="${seed}"${online ? "" : " data-off"}${large ? " data-large" : ""} aria-hidden="true"></tide-mark>`
}
