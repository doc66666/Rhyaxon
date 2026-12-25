import signature from "../../assets/rhyaxon.svg"
import { observeMotion } from "./motion"

const tau = Math.PI * 2
const round = (x: number) => Math.round(x * 100) / 100

// The same travelling swell carries the two pen strokes and the three waves.
function swell(phase: number, x: number, row = 0) {
  const k = phase - tau * (x / 337 + row * .155)
  const gain = row === 0 ? .7 : 1
  return {
    x: 6.6 * Math.sin(k) * Math.sin(Math.PI * x / 323),
    y: gain * (5.8 * Math.cos(k) + 1.35 * Math.sin(2 * k + .42)),
    slope: .64 * gain * tau / 337 * (5.8 * Math.sin(k) - 2.7 * Math.cos(2 * k + .42)),
  }
}

function wave(path: SVGPathElement, row: number) {
  const d = path.getAttribute("d")!
  // Both edges of the ribbon are absolute cubic curves in opposite order.
  // Move each knot with its handles so the ink keeps its width and tangent.
  const pairs = /(\d+) (\d+)/g
  const xs = Array.from(d.matchAll(pairs), m => Number(m[1]))
  const last = xs.length - 1
  const knots: number[] = []
  for (let j = 0; j <= last / 2; j += 3) knots.push((xs[j] + xs[last - j]) / 2)
  return (phase: number) => {
    const offsets = knots.map(x => swell(phase, x, row))
    let i = 0
    path.setAttribute("d", d.replace(pairs, (_, x, y) => {
      const index = Math.round(Math.min(i, last - i) / 3)
      i++
      const shift = offsets[index]
      return round(+x + shift.x) + " " + round(+y + shift.y + shift.slope * (+x - knots[index]))
    }))
  }
}

function node(group: SVGGElement, x: number, y: number, base: number) {
  return (phase: number) => {
    const shift = swell(phase, x)
    const angle = round(4.24 * Math.sin(phase - tau * x / 337 + .35))
    group.setAttribute("transform",
      `translate(${round(shift.x * .28)} ${round(base + shift.y * .87)}) rotate(${angle} ${x} ${y})`)
  }
}

export function mountBrand(host: HTMLElement) {
  host.innerHTML = signature
  const symbol = host.querySelector<SVGGElement>(".rx-symbol")!
  const strokes = [
    node(symbol.querySelector<SVGGElement>(".west")!, 45, 45, -2),
    node(symbol.querySelector<SVGGElement>(".east")!, 257, 116, -6),
    ...Array.from(symbol.querySelectorAll<SVGPathElement>(".sea path"), wave),
  ]
  observeMotion(host, {
    draw(seconds) {
      const phase = (seconds % 5.6) * tau / 5.6
      for (const stroke of strokes) stroke(phase)
    },
  })
}
