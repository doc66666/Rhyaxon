import { icon } from "./art"

// A cross section of the same ribbon on the welcome screen and in the
// navigation rail. Only the curve changes. Stroke colour and alpha are fixed.
function tide(g: CanvasRenderingContext2D, w: number, h: number, t: number, compact: boolean) {
  const { sin, cos } = Math
  const count = compact ? 14 : Math.max(15, Math.min(31, Math.floor(w / 15)))
  const ink = g.createLinearGradient(-w * 0.5, 0, w * 0.5, 0)
  ink.addColorStop(0, compact ? "#8795ad30" : "#a9bad300")
  ink.addColorStop(0.21, "#a9bad361")
  ink.addColorStop(0.54, compact ? "#90a4c280" : "#b6c5d8ab")
  ink.addColorStop(0.8, "#d6deed95")
  ink.addColorStop(1, compact ? "#8698b024" : "#abb9cf00")
  g.strokeStyle = ink
  g.lineWidth = compact ? 0.73 : 0.86
  for (let i = 0; i < count; i++) {
    const u = i / (count - 1),
      v = u - 0.5
    const a = sin(t * 0.32 + u * 1.4),
      b = cos(t * 0.24 + u * 1.3)
    // Adjacent segments share a tangent, including while the weave moves.
    const x = -0.11 + 0.135 * v + 0.022 * a,
      y = 0.05 + 0.49 * v + 0.04 * b
    const dx = 0.12 - 0.07 * v,
      dy = 0.26 - 0.28 * v + 0.09 * a
    const p = 0.286 - 0.089 * v + 0.03 * b,
      q = -0.12 + 0.255 * v - 0.085 * a
    const tx = 0.09 + 0.036 * v,
      ty = 0.21 - 0.25 * v - 0.05 * b
    g.beginPath()
    g.moveTo(-w * 0.51, h * (0.12 + 0.14 * v))
    g.bezierCurveTo(-w * 0.3, h * (0.22 - 0.33 * v), w * (x - dx), h * (y - dy), w * x, h * y)
    g.bezierCurveTo(
      w * (x + dx),
      h * (y + dy),
      w * (-0.022 + 0.1 * v),
      h * (0.51 - 0.32 * v + 0.12 * b),
      w * (0.065 + 0.102 * v),
      h * (0.01 - 0.1 * v),
    )
    g.bezierCurveTo(
      w * (0.152 + 0.104 * v),
      h * (-0.49 + 0.12 * v - 0.12 * b),
      w * (p - tx),
      h * (q - ty),
      w * p,
      h * q,
    )
    g.bezierCurveTo(
      w * (p + tx),
      h * (q + ty),
      w * 0.46,
      h * (0.18 - 0.08 * v),
      w * 0.51,
      h * (0.07 - 0.09 * v),
    )
    g.stroke()
  }
}

export function threads(canvas: HTMLCanvasElement, toggle?: HTMLElement, idleRate = 1) {
  const ctx = canvas.getContext("2d")
  const reduce = matchMedia("(prefers-reduced-motion: reduce)")
  let stopped = false
  try {
    stopped = localStorage.getItem("rhyaxon.still") === "1"
  } catch {
    // Motion remains controllable when storage is blocked.
  }
  let width = 0,
    height = 0,
    lanes = 0,
    pending = false,
    compact = false
  let clock = 0,
    last = 0,
    timer = 0
  function frame() {
    window.clearTimeout(timer)
    if (!ctx || document.hidden || !width || !height) return
    const now = performance.now()
    const moving = !stopped && !reduce.matches
    if (moving && last) clock += Math.min(now - last, 200) * (pending ? 0.0025 : lanes ? 0.0016 : 0.00075 * idleRate)
    last = now
    ctx.clearRect(-width / 2, -height / 2, width, height)
    tide(ctx, width, Math.min(height * 0.86, width * 0.38), clock, compact)
    if (moving) timer = window.setTimeout(frame, pending || lanes ? 60 : Math.max(40, 125 / idleRate))
  }
  function resize() {
    width = canvas.clientWidth
    height = canvas.clientHeight
    if (ctx && width && height) {
      const density = Math.min(2, Math.max(1.5, devicePixelRatio))
      canvas.width = Math.round(width * density)
      canvas.height = Math.round(height * density)
      ctx.setTransform(density, 0, 0, density, canvas.width / 2, canvas.height / 2)
    }
    frame()
  }
  function sync() {
    document.body.classList.toggle("still", stopped)
    if (toggle) {
      toggle.hidden = reduce.matches
      toggle.title = toggle.ariaLabel = stopped ? "开启动效" : "暂停动效"
      toggle.innerHTML = icon(stopped ? "play" : "tide")
    }
    frame()
  }
  if (toggle) toggle.onclick = () => {
    stopped = !stopped
    sync()
    try {
      localStorage.setItem("rhyaxon.still", stopped ? "1" : "0")
    } catch {
      // Keep the preference for the lifetime of this page.
    }
  }
  new ResizeObserver(resize).observe(canvas)
  reduce.addEventListener("change", sync)
  document.addEventListener("visibilitychange", frame)
  sync()
  return {
    update(running: number, waiting: boolean) {
      if (lanes === running && pending === waiting) return
      lanes = running
      pending = waiting
      frame()
    },
    dock(reading: boolean) {
      if (reading === compact) return
      compact = reading
      resize()
    },
  }
}
