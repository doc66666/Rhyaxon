// Real TLS peers on loopback. Only the names and roles are test data.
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
    const access = await peer.post({ op: "profile", peer: "lab/desktop", tags: ["测试资料"] })
    await base.post({ op: "list", peer: "lab/" + alias })
    devices.push({ peer, access })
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
    await page.screenshot({ path: resolve(root, width+"-map.png") })
  }
  await page.setViewportSize({ width: 390, height: 844 })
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
  await page.click('#handNav [data-value="chat"]')
  assert.equal(await page.inputValue("#input"), "保留这份草稿")
  assert.deepEqual(errors, [])
  console.log("OK six paired devices, responsive map, stable selection, grant withdrawal and draft", root)
}
