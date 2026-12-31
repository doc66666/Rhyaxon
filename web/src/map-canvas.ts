import { updateMap } from "./map-update"
import { LinkMotion } from "./link-motion"

// World positions stay independent of the camera. No coordinates are sent to
// the network. Only pointer movement changes the stored device offsets.
type Point = { x: number; y: number }
type Vertex = Point & { key: string; el: HTMLElement; wire?: SVGPathElement }
type Camera = Point & { scale: number; auto: boolean; offsets: Map<string, Point> }
const fresh = (): Camera => ({ x:0, y:0, scale:1, auto:true, offsets:new Map() })
const distance = (a: Point, b: Point) => Math.hypot(a.x-b.x, a.y-b.y)
const clamp = (n: number, min: number, max: number) => Math.min(max, Math.max(min, n))

// Leave a lane through the center for the local device. Larger graphs add
// concentric rings, keeping angular spacing wide enough for names at 100%.
function layout(count: number, width: number, height: number): Point[] {
  const positions = [{x:0,y:0}]
  if (count === 1) {
    const x = Math.min(226, width*.215)
    return [{x:-x,y:height*.14},{x,y:-height*.14}]
  }
  if (count <= 6) {
    for (let i=0; i<count; i++) {
      const side = i%2 === 0 ? 1 : -1
      const n = Math.ceil((count - i%2)/2)
      const row = Math.floor(i/2) - (n-1)/2
      const dx = n === 3 && row === 0 ? .34 : .295
      positions.push({x:side*width*dx, y:row*height*(n === 2 ? .47 : .326)})
    }
    return positions
  }
  const aspect = clamp(width/height, .86, 1.65)
  let ring = 1
  while (positions.length <= count) {
    const n = Math.min(count+1-positions.length, 8*ring)
    for (let j=0; j<n; j++) {
      const a = Math.PI*2*(j+(ring%2 ? .5 : .18))/n
      positions.push({ x:ring*204*aspect*Math.cos(a), y:ring*192*Math.sin(a) })
    }
    ring++
  }
  return positions
}

export function mapCanvas(host: HTMLElement) {
  const motion = new LinkMotion("spark")
  let surface: HTMLElement | null = null
  let plane: HTMLElement | null = null
  let vertices: Vertex[] = []
  const cameras = new Map<string, Camera>()
  let camera = fresh()
  let width = 0, height = 0, unit = 84, art = false
  const contacts = new Map<number, Point>()
  let active: { origin: Point; node?: Vertex; moved: boolean } | undefined
  let skipClick = false
  const watcher = new ResizeObserver(() => resize())

  function edges() {
    const center = vertices[0]
    for (const v of vertices) {
      v.el.style.left = v.x + "px"
      v.el.style.top = v.y + "px"
      v.el.classList.toggle("west", v.x < 0)
      if (!v.wire) continue
      const dx = (v.x - center.x)*.44
      const d = `M${center.x} ${center.y} C${center.x+dx} ${center.y} ${v.x-dx} ${v.y} ${v.x} ${v.y}`
      if (v.wire.getAttribute("d") !== d) v.wire.setAttribute("d", d)
    }
    const byKey=new Map(vertices.map(v=>[v.key,v]))
    plane?.querySelectorAll<SVGPathElement>(".netWires path[data-from]").forEach(path=>{
      // Both endpoints may report this undirected link. A newer report
      // from the opposite endpoint must not flip the bend of the curve.
      const [from,to]=[path.dataset.from!,path.dataset.to!].sort()
      const a=byKey.get(from), b=byKey.get(to)
      if(!a||!b)return
      const midX=(a.x+b.x)/2,midY=(a.y+b.y)/2
      const bend=Math.hypot(midX-center.x,midY-center.y)<unit ? .4:.12
      path.setAttribute("d",`M${a.x} ${a.y} Q${midX+(a.y-b.y)*bend} ${midY+(b.x-a.x)*bend} ${b.x} ${b.y}`)
    })
  }
  function syncArcs() {
    if (!surface || camera.scale < .65) return motion.clear()
    const paths: SVGPathElement[] = []
    for (const v of vertices) {
      if (!v.wire?.classList.contains("connected")) continue
      // Only animate peers in frame. Panning back or zooming in on a dense
      // network restores the arcs without a new discovery request.
      if (Math.abs(camera.x+v.x*camera.scale) > width/2+unit*camera.scale/2 ||
          Math.abs(camera.y+v.y*camera.scale) > height/2+unit*camera.scale/2) continue
      paths.push(v.wire)
    }
    motion.sync(surface,paths,unit/2)
  }
  function paint() {
    if (!plane || !surface) return
    const {scale,x,y} = camera
    const tx = width/2+x, ty = height/2+y
    plane.style.transform = `translate(${tx}px,${ty}px) scale(${scale})`
    surface.style.backgroundPosition = `${tx}px ${ty}px`
    surface.classList.toggle("showRigs", art)
    surface.classList.toggle("compactMap", scale < .65)
    surface.classList.toggle("farMap", scale < .38)
    surface.style.setProperty("--inverse", String(1/scale))
    syncArcs()
    const level = host.querySelector<HTMLElement>('[data-cam="fit"]')
    if (level) level.textContent = Math.round(scale*100) + "%"
    host.querySelector('[data-cam="art"]')?.setAttribute("aria-pressed", String(art))
  }
  function fit() {
    if (!vertices.length) return
    let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity
    for (const v of vertices) {
      const half = Math.max(unit*.6, Math.min(width*.15, 98))
      left = Math.min(left, v.x-half)
      right = Math.max(right, v.x+half)
      top = Math.min(top, v.y-unit*.6)
      bottom = Math.max(bottom, v.y+unit*.5+50)
    }
    camera.scale = Math.min(1, (width-6)/(right-left), (height-8)/(bottom-top))
    camera.x = -(left+right)*camera.scale/2
    camera.y = -(top+bottom)*camera.scale/2
    camera.auto = true
    paint()
  }
  function center(v: Vertex) {
    camera.scale = Math.max(1, camera.scale)
    camera.x = -v.x*camera.scale
    camera.y = -v.y*camera.scale-18
    camera.auto = false
    paint()
  }
  function resize(force = false) {
    if (!surface || !plane || !surface.clientWidth || !surface.clientHeight) return
    if (!force && width === surface.clientWidth && height === surface.clientHeight) return
    if (!force && Math.abs(width-surface.clientWidth) > 150) camera.auto = true
    width = surface.clientWidth
    height = surface.clientHeight
    const n = vertices.length-1
    unit = n > 6 ? 93 : clamp(Math.min(height*.326-(width <= 480 ? 52 : 68), width*.19), 46, 110)
    if (n < 5) unit = clamp(Math.min(height*.24, width*.21), 55, 120)
    if (n <= 1) unit = clamp(Math.min(height*.38, width*.31), 72, 155)
    if (!n) unit = Math.min(186, height*.49, width*.55)
    plane.style.setProperty("--unit", unit+"px")
    const anchors = layout(n, width, height)
    vertices.forEach((v,i) => {
      const delta = camera.offsets.get(v.key)
      v.x = anchors[i].x + (delta?.x ?? 0)
      v.y = anchors[i].y + (delta?.y ?? 0)
    })
    edges()
    if (camera.auto) fit()
    else paint()
  }

  function sync() {
    const next = host.querySelector<HTMLElement>(".networkLines")
    if (next === surface) return
    watcher.disconnect()
    motion.clear()
    const sameSpace = !!surface && !!next && surface.dataset.space === next.dataset.space && surface.dataset.query === next.dataset.query
    if (!sameSpace) {
      contacts.clear()
      active = undefined
    }
    surface = next
    plane = surface?.querySelector<HTMLElement>(".netPlane") ?? null
    vertices = []
    if (!surface || !plane) return
    const key = surface.dataset.space ?? ""
    const prior = cameras.get(key)
    const saved = prior ?? fresh()
    if (!prior) cameras.set(key, saved)
    if (!sameSpace) camera = surface.dataset.query ? fresh() : saved
    reindex()
    watcher.observe(surface)
  }
  function update(html: string) {
    return !!surface && host.contains(surface) && updateMap(surface, html, reindex)
  }
  function reindex() {
    if (!plane) return
    const wires = new Map(Array.from(plane.querySelectorAll<SVGPathElement>(".netWires > path[data-peer]"), wire => [wire.dataset.peer,wire]))
    const nodes = plane.querySelectorAll<HTMLElement>(".netVertex")
    vertices = Array.from(nodes, el => {
      const key = el.dataset.key ?? ""
      const wire = wires.get(key)
      return {el,key,x:0,y:0,wire}
    })
    if (active?.node) {
      active.node = vertices.find(v => v.key === active?.node?.key)
      if (!active.node) active = undefined
    }
    resize(true)
  }
  function locate(id: string) {
    const v = vertices.find(v => v.key === id)
    if (v) center(v)
  }
  function zoom(factor: number, anchor = {x:0,y:0}) {
    const scale = clamp(camera.scale * factor, .04, 3.5)
    const ratio = scale/camera.scale
    camera.x = anchor.x+(camera.x-anchor.x)*ratio
    camera.y = anchor.y+(camera.y-anchor.y)*ratio
    camera.scale = scale
    camera.auto = false
    paint()
  }
  function point(event: MouseEvent) {
    const box = surface!.getBoundingClientRect()
    return {x:event.clientX-box.left-width/2, y:event.clientY-box.top-height/2}
  }
  function move(delta: Point, v?: Vertex) {
    camera.auto = false
    if (v) {
      const shift = camera.offsets.get(v.key) ?? {x:0,y:0}
      const dx = delta.x/camera.scale, dy = delta.y/camera.scale
      shift.x += dx
      shift.y += dy
      camera.offsets.set(v.key, shift)
      v.x += dx
      v.y += dy
      edges()
      syncArcs()
    } else {
      camera.x += delta.x
      camera.y += delta.y
      paint()
    }
  }
  host.addEventListener("wheel", e => {
    if (!surface?.contains(e.target as Node)) return
    e.preventDefault()
    const dy = e.deltaY * (e.deltaMode ? 24 : 1)
    zoom(Math.exp(-clamp(dy, -200, 200)*.002), point(e))
  }, { passive:false })

  const hit = (el: Element) => vertices.find(v => v.el === el.closest(".netVertex"))
  host.addEventListener("pointerdown", e => {
    skipClick = false
    const target = e.target as Element
    if (!surface?.contains(target) || e.button !== 0 || contacts.size >= 2) return
    const p = point(e)
    contacts.set(e.pointerId, p)
    if (contacts.size === 1) {
      active = { origin:p, node:hit(target), moved:false }
    } else {
      active = { origin:p, moved:true }
      for (const id of contacts.keys()) host.setPointerCapture(id)
    }
  })
  host.addEventListener("pointermove", e => {
    const prev = contacts.get(e.pointerId)
    if (!prev || !active || !surface) return
    const current = point(e)
    if (!active.moved) {
      if (distance(active.origin,current) < 5) return
      host.setPointerCapture(e.pointerId)
      active.moved = true
    }
    surface.classList.add("dragging")
    const other = Array.from(contacts.entries()).find(([id]) => id !== e.pointerId)?.[1]
    const dx = current.x-prev.x, dy = current.y-prev.y
    if (other) {
      const anchor = {x:(other.x+prev.x)/2, y:(other.y+prev.y)/2}
      zoom(distance(current,other)/Math.max(1,distance(prev,other)),anchor)
      move({x:dx/2,y:dy/2})
    } else move({x:dx,y:dy}, active.node)
    contacts.set(e.pointerId, current)
  })
  function release(e: PointerEvent) {
    if (!contacts.delete(e.pointerId)) return
    skipClick = !!active?.moved
    if (!contacts.size) {
      surface?.classList.remove("dragging")
      active = undefined
    }
  }
  window.addEventListener("pointerup", release, true)
  window.addEventListener("pointercancel", release, true)
  host.addEventListener("click", e => {
    if (skipClick && e.detail > 0) {
      e.stopPropagation()
      e.preventDefault()
      skipClick = false
      return
    }
    if (!surface) return
    const target = e.target as Element
    const action = target.closest<HTMLElement>("[data-cam]")?.dataset.cam
    switch (action) {
      case "in": zoom(1.25); break
      case "out": zoom(.8); break
      case "fit": fit(); break
      case "home": locate(""); break
      case "reset":
        camera.offsets.clear()
        camera.auto = true
        resize(true)
        break
      case "art": art = !art; paint(); break
      default: {
        const v = hit(target)
        if (v && camera.scale < .65) center(v)
      }
    }
  }, true)
  host.addEventListener("keydown", e => {
    if (!surface?.contains(e.target as Node) || e.ctrlKey || e.metaKey || e.altKey) return
    const arrows: Record<string,Point> = {ArrowLeft:{x:-30,y:0},ArrowRight:{x:30,y:0},ArrowUp:{x:0,y:-30},ArrowDown:{x:0,y:30}}
    if (e.key.startsWith("Arrow") && arrows[e.key]) move(arrows[e.key], e.shiftKey ? hit(e.target as Element) : undefined)
    else if (e.key === "+" || e.key === "=") zoom(1.25)
    else if (e.key === "-") zoom(.8)
    else if (e.key === "0") fit()
    else return
    e.preventDefault()
  })
  return {sync, update, locate}
}
