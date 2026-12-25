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
  const page = await browser.newPage({ viewport: { width: 1366, height: 850 } })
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
  const marks = await page.locator("#channels .channel .orb svg path").evaluateAll(paths => paths.map(p => p.getAttribute("d")))
  assert.ok(new Set(marks).size >= 5)
  await page.evaluate(() => document.fonts.ready)
  assert.ok(await page.evaluate(() => [...document.fonts].some(f => f.family.includes("JetBrains Mono") && f.status === "loaded")))
  assert.equal(await machines.count(), 5)
  assert.equal(await map.locator(".netWires line").count(), await map.locator(".netMachine:is(.connected,.available)").count())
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
    assert.equal(bounds.length, 5)
    for (const [i, a] of bounds.entries()) {
      assert.ok(a.size >= 44 && a.left >= 0 && a.right <= width + 1, JSON.stringify(a))
      for (const b of bounds.slice(i + 1)) {
        assert.ok(a.bottom <= b.top || a.top >= b.bottom || a.right <= b.left || a.left >= b.right,
          "overlapping device labels at " + width)
      }
    }
    assert.ok(await page.locator("#dockBody").evaluate(el => el.scrollWidth <= el.clientWidth + 1))
    for (const gear of await map.locator(".netGear").all()) {
      assert.ok(await gear.evaluate(el => {
        const r = el.getBoundingClientRect()
        return r.left >= 0 && r.right <= innerWidth && el.contains(document.elementFromPoint(r.x+r.width/2, r.y+r.height/2))
      }), "blocked peripheral at " + width)
    }
    await page.screenshot({ path: resolve(root, width+"-map.png") })
  }
  await page.setViewportSize({ width: 1366, height: 850 })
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
  await map.locator(".netWires line").nth(3).waitFor({state:"attached"})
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
  await map.locator('[data-value="next"]').click()
  await machines.filter({ hasText: "长桥" }).click()
  assert.equal(await map.locator(".netIdentity b").innerText(), "长桥")
  await map.locator('[data-value="prev"]').click()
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
  await checkLargeMap(page, root)
  assert.deepEqual(errors, [])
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
  await page.route("**/api/station", route => {
    if (route.request().postDataJSON()?.op !== "network") return route.continue()
    return route.fulfill({json:{peers:items}})
  })
  await page.setViewportSize({ width: 1366, height: 850 })
  await page.click('#dockTabs [data-value="network"]')
  const map = page.locator(".netMap")
  const search = map.locator("#mapSearch")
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
  await map.locator('[data-value="lab/site-110"]').click()
  assert.equal(await map.locator(".netIdentity b").innerText(), "听澜 110")
  assert.equal(await map.locator('.netGear[data-value="lab/site-110"] .gpu').count(),1)
  await search.fill("无此设备")
  await map.locator('[data-ui="clearMap"]').click()
  await map.locator('[data-ui="layout"]').click()
  await page.setViewportSize({ width: 320, height: 670 })
  await page.screenshot({path:resolve(root,"320-dense.png")})
  assert.ok(await page.locator("#dockBody").evaluate(el => el.scrollWidth <= el.clientWidth+1))
  await search.pressSequentially("site-119")
  await map.locator('[data-value="lab/site-119"]').click()
  assert.equal(await map.locator(".netIdentity b").innerText(),"风帆 119")
  console.log("OK 120-device snapshot, filtered paging, resource search, private profile isolation and jump to node")
}
