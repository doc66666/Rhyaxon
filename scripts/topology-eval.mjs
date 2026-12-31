// Real TLS peers on loopback and the P3 probe simulator. The separate
// large-layout pass substitutes a network snapshot in the browser.
import assert from "node:assert/strict"
import { resolve } from "node:path"

export async function checkTopology(browser, node, root) {
  const base = await node("desktop")
  const identify = async (host, name, role) => {
    const { scan, draft } = await host.post({ op: "profile.review" })
    await host.post({ op: "profile.save", payload: { scan, draft: { ...draft, name, role } } })
  }
  await identify(base, "北辰", "工作站")
  const roster = [
    ["archive", "云仓", "归档服务器"],
    ["book", "星舟", "笔记本"],
    ["edge", "望潮", "采集服务器"],
    ["render", "远山", "开发工作站"],
    ["worker", "长桥", "渲染工作站"],
  ]
  const devices = []
  for (const [alias, name, role] of roster) {
    const peer = await node(alias)
    await identify(peer, name, role)
    const invite = await base.post({ op: "invite" })
    const acceptance = await peer.post({ op: "accept", payload: invite })
    await base.post({ op: "complete", payload: acceptance })
    const refs = []
    if (alias === "edge" || alias === "archive") {
      refs.push((await peer.post({ op: "probe.register", id: "S3" })).ref)
      if (alias === "edge") refs.push((await peer.post({ op: "probe.register", id: "S5" })).ref)
    }
    const access = await peer.post({ op: "profile", peer: "lab/desktop", tags: ["测试资料"], devices: refs })
    await base.post({ op: "list", peer: "lab/" + alias })
    devices.push({ peer, access, refs })
  }

  for (const [owner, id] of [["reef","studio"], ["reef","design"], ["harbor","laptop"], ["isle","compute"], ["sail","mobile"]]) {
    const other = await node(id, owner)
    const invite = await base.post({ op: "invite" })
    await base.post({ op: "complete", payload: await other.post({ op: "accept", payload: invite }) })
  }
  const errors = []
  const page = await browser.newPage({ viewport: { width: 1366, height: 850 }, hasTouch: true })
  page.setDefaultTimeout(12000)
  page.on("pageerror", e => errors.push(e.message))
  await page.goto(base.url)
  await page.fill("#input", "保留这份草稿")
  await page.click('#dockTabs [data-value="network"]')
  const map = page.locator(".netMap")
  const machines = map.locator(".netMachine")
  const archive = map.locator('[data-ui="node"][data-value="lab/archive"]')
  await archive.filter({ hasText: "云仓" }).waitFor()
  await map.locator('.netGear[data-value="lab/edge"]').filter({ hasText: "2" }).waitFor()
  await page.locator('#channels .channel').filter({ hasText: "长桥" }).waitFor()
  const marks = await page.locator("#channels .channel tide-mark").evaluateAll(nodes => nodes.map(p => (Number(p.dataset.seed) >>> 4) & 7))
  assert.ok(new Set(marks).size >= 5)
  await page.evaluate(() => document.fonts.ready)
  assert.ok(await page.evaluate(() => [...document.fonts].some(f => f.family.includes("JetBrains Mono") && f.status === "loaded")))
  assert.equal(await machines.count(), 6)
  assert.equal(await map.locator(".netWires path[data-peer]").count(), await map.locator(".netMachine:is(.connected,.available)").count())
  for (const [width, height] of [[1366,850], [390,844], [320,670], [812,576]]) {
    await page.setViewportSize({ width, height })
    await page.mouse.move(1,1)
    await page.evaluate(() => document.fonts.ready)
    const bounds = await machines.evaluateAll(list => list.map(el => {
      const r = el.getBoundingClientRect()
      const label = el.querySelector(".netLabel").getBoundingClientRect()
      return { left: Math.min(r.left,label.left), right: Math.max(r.right,label.right),
        top: r.top, bottom: label.bottom, size: r.width }
    }))
    assert.equal(bounds.length, 6)
    for (const [i, a] of bounds.entries()) {
      assert.ok(a.size >= 44 && a.left >= 0 && a.right <= width + 1, JSON.stringify(a))
      for (const b of bounds.slice(i + 1)) {
        assert.ok(a.bottom <= b.top || a.top >= b.bottom || a.right <= b.left || a.left >= b.right,
          "overlapping device labels at " + width + JSON.stringify([a,b]))
      }
    }
    assert.ok(await page.locator("#dockBody").evaluate(el => el.scrollWidth <= el.clientWidth + 1))
    for (const gear of await map.locator(".netGear").all()) {
      assert.ok(await gear.evaluate(el => {
        const r = el.getBoundingClientRect()
        return r.left >= 0 && r.right <= innerWidth && el.contains(document.elementFromPoint(r.x+r.width/2, r.y+r.height/2))
      }), "blocked peripheral at " + width)
    }
    await map.locator(".netMachine.local canvas").waitFor()
    await page.screenshot({ path: resolve(root, width+"-map.png") })
  }
  await page.setViewportSize({ width: 1366, height: 850 })
  await checkGestures(page, map, archive)
  await map.locator('.netGear[data-value="lab/edge"]').click()
  const probes = map.locator(".netInfo[open] .netPeripheral")
  assert.equal(await probes.count(), 2)
  assert.match(await probes.first().innerText(), /模拟温度.*\n.*仅查看/s)
  await page.screenshot({ path: resolve(root, "peripherals.png") })
  await devices[2].peer.post({op:"probe.withdraw", id:devices[2].access.id, payload:{ref:devices[2].refs[0]}})
  // The original grant ID is unchanged. Let the normal peer notification update the map.
  await probes.filter({hasText:"S3"}).waitFor({state:"detached"})
  await probes.filter({hasText:"S5"}).waitFor()
  assert.equal(await probes.count(), 1)
  // Explicitly contact one device in each subnet. Pairing alone is not a route.
  for (const peer of ["harbor/laptop","reef/studio","isle/compute","sail/mobile"]) {
    await base.post({ op:"refreshPeer", peer })
  }
  await map.locator('[data-ui="map"][data-value="people"]').click()
  await map.locator(".netWires path[data-peer]").nth(3).waitFor({state:"attached"})
  assert.equal(await map.locator('[data-ui="subnet"]').count(), 4)
  const reef = map.locator('[data-ui="subnet"][data-value="owner/reef"]')
  assert.match(await reef.innerText(), /可见 2 台/)
  assert.equal(await map.locator(".netGear").count(), 0)
  await page.mouse.move(1,1)
  await page.screenshot({ path: resolve(root, "subnets.png") })
  await reef.click()
  assert.equal(await machines.count(), 3)
  assert.equal(await map.locator('[data-ui="desk"]').count(), 0)
  await map.locator('[data-ui="map"][data-value="people"]').click()
  await page.setViewportSize({ width: 390, height: 844 })
  await page.screenshot({ path: resolve(root, "390-subnets.png") })
  await map.locator('.netScope [data-value="own"]').click()
  await archive.click()
  await map.locator(".netIdentity").click()
  await map.locator(".netInfo[open]").filter({ hasText: "测试资料" }).waitFor()
  assert.equal(await map.locator('[data-ui="desk"]').count(), 0)
  await page.keyboard.press("Escape")
  await machines.filter({ hasText: "长桥" }).click()
  assert.equal(await map.locator(".netIdentity b").innerText(), "长桥")
  await archive.click()
  await devices[0].peer.post({ op: "revoke", id: devices[0].access.id })
  await base.post({ op: "list", peer: "lab/archive" })
  await map.locator(".netIdentity").filter({ hasText: "未共享能力档案" }).waitFor()
  assert.equal(await map.locator(".netInfo").getAttribute("data-node"), "lab/archive")
  assert.ok(!(await map.locator(".netInfo").textContent()).includes("测试资料"))
  assert.equal(await map.locator('.netGear[data-value="lab/archive"]').count(), 0)
  await page.click('#handNav [data-value="chat"]')
  assert.equal(await page.inputValue("#input"), "保留这份草稿")
  assert.deepEqual(errors, [])
  console.log("OK 11 stations, 5 subnets, responsive map, P3 probe and grant withdrawal", root)
  if(process.env.RHY_OBSERVERS_FILE){
    const {readFile}=await import("node:fs/promises")
    const views=JSON.parse(await readFile(process.env.RHY_OBSERVERS_FILE,"utf8"))
    assert.equal(views.length,4)
    for(const [i,view] of views.entries()){
      const capture=async route=>route.request().postDataJSON()?.op==="network"?route.fulfill({json:view}):route.continue()
      await page.route("**/api/station",capture)
      await page.setViewportSize({width:1366,height:850})
      await page.click('#dockTabs [data-value="network"]')
      const plane=page.locator(".netPlane")
      await plane.locator('[data-peer="'+view.peers[0].node+'"]').first().waitFor({state:"attached",timeout:15000}).catch(async()=>{
       await plane.locator('[data-key="'+view.peers[0].node+'"]').waitFor({state:"attached",timeout:3000})
      })
      await page.waitForFunction(expected=>{
        const displayed=[...document.querySelectorAll(".netVertex")].map(e=>e.dataset.key).filter(k=>k&&!k.startsWith("via-")).sort()
        return JSON.stringify(displayed)===JSON.stringify(expected)&&document.querySelectorAll(".netVertex").length===4
      },view.peers.map(p=>p.node).sort())
      const wires=plane.locator('.netWires path')
      assert.equal(await plane.locator('.netVertex').count(),4)
      assert.equal(await plane.locator('.netVertex[data-key^="via-"]').count(),3-view.peers.length)
      assert.equal(await plane.locator('.netWires path[data-peer].connected:not(.lighthouse),.netWires path.reported[data-route="direct"]').count(),3)
      assert.equal(await plane.locator('.netWires path[data-peer^="via-"]').count(),0)
      for(const peer of view.peers){
        // This four-observer fixture has a direct spanning tree. An idle
        // relay candidate is reachable via a reported edge, not a live hop.
        const active=peer.online && peer.connected
        assert.equal(await wires.and(plane.locator('[data-peer="'+peer.node+'"]')).count(),active?1:0)
        assert.equal(await plane.locator('path.lighthouse[data-peer="'+peer.node+'"]').count(),active&&peer.route==="relay"?1:0)
        if(!active) {
          const incident=plane.locator('path.reported[data-from="'+peer.node+'"],path.reported[data-to="'+peer.node+'"]')
          assert.ok(await incident.count()>0, "missing indirect edge for "+peer.node)
        }
      }
      await page.screenshot({path:resolve(root,"observer-"+i+".png")})
      await page.click('#dockTabs [data-value="network"]')
      await page.unroute("**/api/station",capture)
    }
    console.log("OK four captured observer projections, local/remote edges and relay labels")
  }
  await checkLargeMap(page, root)
  assert.deepEqual(errors, [])
}

async function checkGestures(page, map, archive) {
  const pos = async loc => {
    const {x,y,width,height} = await loc.boundingBox()
    return {x:x+width/2,y:y+height/2}
  }
  const drag = async (p,dx,dy) => {
    await page.mouse.move(p.x,p.y)
    await page.mouse.down()
    await page.mouse.move(p.x+dx,p.y+dy,{steps:9})
    await page.mouse.up()
  }
  const at = (p, q, dx, dy) => {
    assert.ok(Math.abs((q.x-p.x)-dx)<2 && Math.abs((q.y-p.y)-dy)<2, JSON.stringify({p,q,dx,dy}))
  }
  const root = map.locator(".netMachine.local")
  const sensor = map.locator('.netGear[data-value="lab/archive"]')
  const wire = map.locator('path[data-peer="lab/archive"]')
  const d = await wire.getAttribute("d")
  const p = await pos(archive), h = await pos(root), s = await pos(sensor)
  await drag(p,-53,32)
  at(p, await pos(archive), -53,32)
  at(h, await pos(root),0,0)
  at(s, await pos(sensor),-53,32)
  assert.notEqual(await wire.getAttribute("d"),d)
  assert.equal(await map.locator(".netIdentity b").innerText(),"北辰")
  const plane = await map.locator(".networkLines").boundingBox()
  await drag({x:plane.x+45,y:plane.y+90},33,20)
  at(h,await pos(root),33,20)
  await archive.click()
  await map.locator(".netIdentity").filter({hasText:"云仓"}).waitFor()
  at(p,await pos(archive),-20,52)
  const anchor = await pos(root)
  await page.mouse.move(anchor.x,anchor.y)
  await page.mouse.wheel(0,-120)
  const percent = map.locator('[data-cam="fit"]')
  await percent.filter({hasText:"127%"}).waitFor()
  at(anchor,await pos(root),0,0)
  await map.locator('[data-cam="art"]').click()
  assert.ok(await archive.locator(".netRig").isVisible())
  await map.locator('[data-cam="art"]').click()
  await map.locator('[data-cam="reset"]').click()
  at(p,await pos(archive),0,0)
  const canvas = root.locator("canvas")
  const sample = () => canvas.evaluate(c => c.toDataURL())
  const before = await sample()
  await page.waitForFunction(v => document.querySelector(".netMachine.local canvas")?.toDataURL() !== v, before)
  await page.click("#motion")
  const still = await sample()
  await page.waitForTimeout(160)
  assert.equal(await sample(),still)
  await page.click("#motion")
  await page.emulateMedia({reducedMotion:"reduce"})
  const reduced = await sample()
  await page.waitForTimeout(160)
  assert.equal(await sample(),reduced)
  await page.emulateMedia({reducedMotion:"no-preference"})
  await page.setViewportSize({width:390,height:844})
  // Wait for ResizeObserver and auto-fit before measuring the two touch points.
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
  const mid = await pos(root)
  const client = await page.context().newCDPSession(page)
  const touch = (type, gap) => client.send("Input.dispatchTouchEvent",{type,
    touchPoints:gap ? [-1,1].map((v,id)=>({id,x:mid.x+v*gap,y:mid.y})) : []})
  const initial = parseInt(await percent.innerText())
  await touch("touchStart",42)
  await touch("touchMove",54)
  await touch("touchMove",75)
  await touch("touchEnd",0)
  const final = parseInt(await percent.innerText())
  assert.ok(final > initial*1.5,JSON.stringify({mid,initial,final}))
  await client.detach()
  await page.setViewportSize({width:1366,height:850})
  await map.locator('[data-cam="reset"]').click()
  console.log("OK drag and pan, attached sensors, selection stability, focal zoom, rig mode, pause, reduced motion and pinch")
}

// No synthetic traffic reaches peers. This pass measures UI behavior only.
async function checkLargeMap(page, root) {
  const roles = ["归档服务器","笔记本","渲染工作站","采集服务器","手机"]
  const names = ["北辰","云仓","星舟","寒山","云岫","天枢","听澜","风帆"]
  const items = Array.from({length: 120}, (_, i) => {
    const node = "lab/site-" + String(i).padStart(3, "0")
    const d = { sample:"gpu-core", ref:"device-test", kind:"sensor.temperature", source:"nvidia-smi",
      online:true, busy:false, checkedAt:Date.now(), viewOnly:true }
    const profile = { node, subject:"lab", os:i%5 === 4 ? "android" : "linux", role: roles[i%5],
      displayName:names[i%8] + " " + String(i).padStart(3,"0"),
      devices: i%11 === 0 ? [d] : [], mcp: [{tag:"普通工具",description:"不属于已登记的硬件"}] }
    const share = {id:node, peer:"lab/desktop", kind:"profile", expires:new Date(Date.now()+60000).toISOString(), profile}
    if (i === 1) share.expires = "2001-01-01T00:00:00Z"
    if (i === 2) share.boundTask = "private"
    return {node, subject:"lab", online:i%7 !== 6, connected:i%7 < 2, route:i%7 === 6 ? "stale" : "available", shares:[share]}
  })
  let peers = items, topology = []
  await page.route("**/api/station", route => {
    if (route.request().postDataJSON()?.op !== "network") return route.continue()
    return route.fulfill({json:{peers, topology}})
  })
  await page.setViewportSize({ width: 1366, height: 850 })
  await page.click('#dockTabs [data-value="network"]')
  const map = page.locator(".netMap")
  const search = map.locator("#mapSearch")
  await map.locator('.networkLines[data-count="120"]').waitFor()
  assert.equal(await map.locator(".netVertex").count(), 121)
  await page.screenshot({path:resolve(root,"dense-map.png")})
  await map.locator('[data-ui="layout"]').click()
  await map.locator(".netIndex").waitFor()
  assert.equal(await map.locator(".netTile").count(), 48)
  assert.equal(await map.locator(".netAccessory").count(), 5)
  assert.match(await map.locator(".netPager").innerText(), /1 \/ 3/)
  assert.ok(!(await map.locator(".netIndex").innerText()).includes("星舟 002"))
  assert.ok(!(await map.locator(".netIndex").innerText()).includes("云仓 001"))
  await page.screenshot({path:resolve(root,"dense.png")})
  await map.locator('[data-value="next"]').click()
  await map.locator('[data-value="next"]').click()
  assert.equal(await map.locator(".netTile").count(),24)
  await search.fill("显卡核心温度")
  assert.equal(await map.locator(".netTile").count(),10)
  await map.locator('[data-ui="locate"][data-value="lab/site-110"]').click()
  assert.equal(await map.locator(".netIdentity b").innerText(), "听澜 110")
  assert.equal(await map.locator('.netGear[data-value="lab/site-110"] .gpu').count(),1)
  await search.fill("无此设备")
  await map.locator('[data-ui="clearMap"]').click()
  await map.locator('[data-ui="layout"]').click()
  await page.setViewportSize({ width: 320, height: 670 })
  await page.screenshot({path:resolve(root,"320-dense.png")})
  assert.ok(await page.locator("#dockBody").evaluate(el => el.scrollWidth <= el.clientWidth+1))
  await search.pressSequentially("site-119")
  await map.locator('[data-ui="locate"][data-value="lab/site-119"]').click()
  assert.equal(await map.locator(".netIdentity b").innerText(),"风帆 119")
  console.log("OK 120-device snapshot, filtered paging, resource search, private profile isolation and jump to node")
  await page.setViewportSize({width:1366,height:850})
  await search.fill("")
  peers = [0,3,7,4,5,6].map((i,k)=>({...items[i],connected:k<3}))
  await map.locator('.networkLines[data-count="6"]').waitFor()
  await map.locator('[data-cam="reset"]').click()
  const arcs = map.locator(".netWires .wireMotion.spark")
  const check = async n => {
    await page.waitForFunction(n=>document.querySelectorAll(".netWires .wireMotion.spark + path.connected").length===n,n)
    assert.equal(await arcs.count(),n)
    assert.equal(await map.locator(".netWires .wireMotion.tide").count(),0)
  }
  await check(3)
  const arc = arcs.first()
  assert.equal(await arc.locator("path").count(),3)
  const start = await arc.locator("path").last().getAttribute("d")
  await page.waitForFunction(d=>{
    const p=document.querySelector(".netWires .wireMotion.spark")?.querySelector("path:last-child")
    return p?.getAttribute("d") && p.getAttribute("d")!==d
  },start)
  await page.screenshot({path:resolve(root,"arcs.png")})
  await page.click("#motion")
  assert.equal(await arc.evaluate(el=>getComputedStyle(el).display),"none")
  assert.equal(await map.locator(".netWires path.connected:visible").count(),3)
  await page.click("#motion")
  for (let i=0;i<3;i++) await map.locator('[data-cam="out"]').click()
  await check(0)
  await map.locator('[data-cam="reset"]').click()
  await check(3)
  peers[0].connected=false
  await map.locator('path[data-peer="lab/site-000"].available').waitFor({state:"attached"})
  await check(2)
  peers[0].connected=true
  await check(3)
  // An undirected edge can be reported by either endpoint on each poll.
  // A timestamp, ordering or reporter change must not discard live painters.
  const [a,b] = peers
  a.mapId = "a"
  b.mapId = "b"
  const report = (from, to, age, route) => [
    {id:"local"}, {id:from, age, links:[{to,route}]}, {id:to},
  ]
  topology = report("a","b",1000,"direct")
  const link = map.locator(".netWires > path.reported")
  await link.locator("title").filter({hasText:"1 秒前"}).waitFor({state:"attached"})
  await map.locator('[data-cam="in"]').click()
  const handles = await map.evaluateHandle(m => {
    const curve = m.querySelector("path.reported")
    const plane = m.querySelector(".netPlane")
    return {
      curve, d:curve.getAttribute("d"), plane, transform:plane.style.transform,
      stable:[...m.querySelectorAll(".netVertex, .orb canvas, .netWires > path, .wireMotion")],
      slots:[...m.querySelectorAll(".netVertex")].map(v=>[v,v.style.left,v.style.top]),
    }
  })
  peers = peers.slice().reverse()
  topology = report("b","a",3000,"direct")
  await link.locator("title").filter({hasText:"3 秒前"}).waitFor({state:"attached"})
  const stable = () => handles.evaluate(({curve,d,plane,transform,stable,slots}) =>
    !!d && curve.getAttribute("d") === d && plane.style.transform === transform &&
    stable.some(el=>el.tagName==="CANVAS") && stable.every(el=>el.isConnected) &&
    slots.every(([v,x,y])=>v.style.left===x && v.style.top===y))
  assert.ok(await stable(), "A newer report replaced a portrait, moved a device or flipped its wire")
  topology = report("a","b",4000,"relay")
  await map.locator("path.reported.relay").waitFor({state:"attached"})
  assert.ok(await stable(), "Route change discarded the camera or painters")
  topology = report("b","a",5000,"offline")
  await link.waitFor({state:"detached"})
  await handles.dispose()
  await map.locator('[data-cam="reset"]').click()
  console.log("OK live portraits and arcs, stable positions and camera, reversed reports, relay and withdrawal")
  peers.push(...["reef","bay"].map((subject,i)=>({node:subject+"/home",subject,online:true,connected:i===0,route:"available",shares:[]})))
  await map.locator('[data-ui="map"][data-value="people"]').click()
  await map.locator(".netSubnets path.available").waitFor({state:"attached"})
  await check(1)
  console.log("OK active arcs, zoom, pause, disconnect, reconnect and subnet overview")
}
