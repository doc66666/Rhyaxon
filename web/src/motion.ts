// Shared by the header, node portraits and topology. Only visible elements tick.
type Painter = { draw: (time: number) => void }
const painters = new WeakMap<Element, Painter>()
const moving = new Set<Painter>()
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
    for (const painter of moving) painter.draw(elapsed)
  }
  frame = requestAnimationFrame(tick)
}
function wake() {
  if (!frame && moving.size) frame = requestAnimationFrame(tick)
}
const visible = new IntersectionObserver(entries => {
  for (const e of entries) {
    const painter = painters.get(e.target)
    if (!painter) continue
    if (e.isIntersecting && e.target.isConnected) {
      painter.draw(elapsed)
      if (!e.target.hasAttribute("data-off")) moving.add(painter)
    } else moving.delete(painter)
  }
  wake()
})
export function observeMotion(target: Element, painter: Painter) {
  painters.set(target, painter)
  visible.observe(target)
  return () => {
    visible.unobserve(target)
    painters.delete(target)
    moving.delete(painter)
  }
}
reduced.addEventListener("change", wake)
document.addEventListener("visibilitychange", wake)
new MutationObserver(wake).observe(document.body, {attributes:true, attributeFilter:["class"]})
