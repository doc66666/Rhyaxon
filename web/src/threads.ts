import { icon } from "./art"

const tau = 2 * Math.PI
const { sin, cos } = Math

// One family of closed curves. The 1:2 frequency ratio forms the crossing.
// Offset each path by its position through the bundle, never by random noise.
function weave(
  g: CanvasRenderingContext2D,
  height: number,
  t: number,
  compact: boolean,
  lanes: number,
) {
  const count = compact ? 11 : height < 152 ? 24 : 34
  const steps = compact ? 120 : 264
  const scale = height / 219
  const phase = 0.12 + 0.19 * sin(0.55 * t)
  const twist = 2.4 + 0.32 * sin(0.39 * t)
  const spread = 1.55 + 0.21 * sin(0.72 * t)
  const xAt = (a: number, u: number) => 150 * cos(a) + u * 82 * sin(2 * a + twist)
  const yAt = (a: number, u: number) =>
    46 * sin(2 * a + phase + spread * u) + u * 88 * sin(a - 0.23)

  g.save()
  g.scale(scale, scale)
  g.lineWidth = (compact ? 0.74 : 0.79) / Math.sqrt(scale)
  for (let n = 0; n < count; n++) {
    const u = n / (count - 1) - 0.5
    const shine = (1 + cos(t * 0.83 - 4.7 * u)) * 0.075
    const opacity = (compact ? 0.39 : 0.3) + Math.abs(u) * 0.96 + shine
    g.strokeStyle = `rgba(241,241,241,${opacity})`
    g.beginPath()
    for (let i = 0; i < steps; i++) {
      const angle = (tau * i) / steps
      g.lineTo(xAt(angle, u), yAt(angle, u))
    }
    g.closePath()
    g.stroke()
  }
  // One moving point for each running worker. Numbers and statuses remain
  // available in the task strip regardless of how much room the symbol has.
  for (let n = 0; n < lanes; n++) {
    const a = t * 1.44 + (n * tau) / lanes
    const u = (n + 0.5) / lanes - 0.5
    g.beginPath()
    g.arc(xAt(a, u), yAt(a, u), (compact ? 1.45 : 2.35) / scale, 0, tau)
    g.fillStyle = "white"
    g.strokeStyle = "#080808"
    g.lineWidth = 1.5 / scale
    g.stroke()
    g.fill()
  }
  g.restore()
}

function tracks(
  g: CanvasRenderingContext2D,
  width: number,
  height: number,
  small: boolean,
  sending: boolean,
  t: number,
) {
  const start = height * (small ? 1.16 : 1.08)
  const length = width / 2 - start
  if (length < 26) return
  for (const side of [-1, 1]) {
    g.save()
    g.scale(side, 1)
    const rail = g.createLinearGradient(start, 0, start + length, 0)
    rail.addColorStop(0, "#555")
    rail.addColorStop(1, "#15151500")
    g.fillStyle = rail
    g.fillRect(start, -0.5, length, 1)
    if (!small && length > 125) {
      for (let i = 1; i <= 8; i++) {
        const h = i === 4 ? 9 : 4
        const x = start + length * 0.18 + 7 * i
        g.fillRect(x, -h / 2, 0.9, h)
      }
    }
    g.fillStyle = "#aaa"
    const size = small ? 2 : 3
    g.fillRect(start - size / 2, -size / 2, size, size)
    if (sending) {
      const fraction = (t * 0.7) % 1
      const dx = side === 1 ? fraction : 1 - fraction
      g.globalAlpha = sin(fraction * Math.PI)
      g.fillStyle = "white"
      g.fillRect(start + length * dx - 4, -0.8, 8, 1.6)
    }
    g.restore()
  }
}

export function threads(canvas: HTMLCanvasElement, toggle: HTMLElement) {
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
  let movement: Animation | undefined
  function frame() {
    window.clearTimeout(timer)
    if (!ctx || document.hidden || !width || !height) return
    const now = performance.now()
    const moving = !stopped && !reduce.matches && (!compact || pending || lanes > 0)
    if (moving && last) clock += Math.min(now - last, 100) * 0.001
    last = now
    ctx.clearRect(-width / 2, -height / 2, width, height)
    const h = Math.min(height, width * 0.4)
    tracks(ctx, width, h, compact, pending, clock)
    weave(ctx, h, clock, compact, lanes)
    if (moving) timer = window.setTimeout(frame, 40)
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
    toggle.hidden = reduce.matches
    toggle.title = toggle.ariaLabel = stopped ? "开启动效" : "暂停动效"
    toggle.innerHTML = icon(stopped ? "play" : "tide")
    if (stopped || reduce.matches) movement?.cancel()
    frame()
  }
  toggle.onclick = () => {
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
    dock(before: DOMRect | null, reading: boolean) {
      if (reading === compact) return
      compact = reading
      movement?.cancel()
      resize()
      if (!before?.height || !height || !width) return
      const next = canvas.getBoundingClientRect()
      const y = before.top + before.height / 2 - next.top - next.height / 2
      const scale = before.height / next.height
      movement = canvas.animate(
        [{ transform: `translateY(${y}px) scale(${scale})` }, { transform: "none" }],
        { duration: 480, easing: "cubic-bezier(.23,.78,.22,1)" },
      )
    },
  }
}
