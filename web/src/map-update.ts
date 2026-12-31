// Keep the live drawing surface mounted across network polls. The template
// is inert: parsing the next snapshot never starts a second set of painters.
function attributes(current: Element, next: Element, keep?: string) {
  for (const name of current.getAttributeNames()) {
    if (name !== keep && !next.hasAttribute(name)) current.removeAttribute(name)
  }
  for (const {name, value} of next.attributes) {
    if (current.getAttribute(name) !== value) current.setAttribute(name, value)
  }
}

function part(current: Element, next: Element, selector: string) {
  const a = current.querySelector(selector), b = next.querySelector(selector)
  if (a && b) {
    if (!a.isEqualNode(b)) a.replaceWith(b)
  } else if (a) a.remove()
  else if (b) current.append(b)
}

function vertices(plane: Element, next: Element) {
  const byKey = new Map(Array.from(plane.querySelectorAll<HTMLElement>(".netVertex"), v => [v.dataset.key, v]))
  let changed = false
  // Keep existing slots even when snapshots arrive in a different order.
  for (const vertex of next.querySelectorAll<HTMLElement>(".netVertex")) {
    const current = byKey.get(vertex.dataset.key)
    if (!current) {
      plane.append(vertex)
      changed = true
      continue
    }
    byKey.delete(vertex.dataset.key)
    attributes(current.querySelector(".netMachine")!, vertex.querySelector(".netMachine")!)
    attributes(current.querySelector("tide-mark")!, vertex.querySelector("tide-mark")!)
    part(current, vertex, ".netRig")
    part(current, vertex, ".netLabel")
    part(current, vertex, ".netGear")
  }
  for (const v of byKey.values()) v.remove()
  return changed || byKey.size > 0
}

function edgeKey(path: SVGPathElement) {
  const {peer, from, to} = path.dataset
  return JSON.stringify(peer !== undefined ? [peer] : [from, to].sort())
}

function wires(current: Element, next: Element) {
  // Only reconcile source paths. LinkMotion owns the other SVG children.
  const byKey = new Map(Array.from(current.querySelectorAll<SVGPathElement>(":scope > path"), p => [edgeKey(p), p]))
  let changed = false
  for (const path of next.querySelectorAll<SVGPathElement>(":scope > path")) {
    const key = edgeKey(path)
    const live = byKey.get(key)
    if (!live) {
      current.insertBefore(path, current.querySelector(".wireMotion"))
      changed = true
      continue
    }
    byKey.delete(key)
    if (live.getAttribute("class") !== path.getAttribute("class")) changed = true
    attributes(live, path, "d")
    const title = live.querySelector("title")
    if (title && title.textContent !== path.textContent) title.textContent = path.textContent
  }
  for (const path of byKey.values()) path.remove()
  return changed || byKey.size > 0
}

export function updateMap(surface: HTMLElement, html: string, relayout: () => void) {
  const template = document.createElement("template")
  template.innerHTML = html
  const map = surface.closest(".netMap")
  const next = template.content.firstElementChild
  const graph = next?.querySelector<HTMLElement>(".networkLines")
  if (!map || !next || !graph || graph.dataset.local !== surface.dataset.local ||
      graph.dataset.space !== surface.dataset.space || graph.dataset.query !== surface.dataset.query) return false

  attributes(map, next)
  if (surface.dataset.count !== graph.dataset.count) surface.dataset.count = graph.dataset.count
  // The camera and expanded inspector belong to this view, not to the report.
  const controls = map.querySelector(".netTools")
  if (controls) next.querySelector(".netTools")?.replaceWith(controls.cloneNode(true))
  const info = map.querySelector<HTMLDetailsElement>(".netInfo[open]")
  const incoming = next.querySelector<HTMLDetailsElement>(".netInfo")
  if (info && incoming && info.dataset.node === incoming.dataset.node) incoming.open = true
  for (const selector of [".netTop", ".netLegend", ".netHint", ".netFoot"]) part(map, next, selector)

  const devicesChanged = vertices(surface.querySelector(".netPlane")!, graph)
  const linksChanged = wires(surface.querySelector(".netWires")!, graph.querySelector(".netWires")!)
  if (devicesChanged || linksChanged) relayout()
  return true
}
