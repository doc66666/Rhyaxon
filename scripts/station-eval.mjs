// Two real mesh processes, fake chat endpoint, synthetic display source.
// Build with scripts/with-mesh.ps1 build first. No credentials or desktop capture.
import { chromium } from "playwright-core"
import { spawn } from "node:child_process"
import { createServer } from "node:http"
import { once } from "node:events"
import { mkdtemp, mkdir } from "node:fs/promises"
import { resolve } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import assert from "node:assert/strict"

const env = { ...process.env }
for (const k of Object.keys(env)) if (/^(RHYAX_|DEEPSEEK_API_KEY)/i.test(k)) delete env[k]
const children = [],
  errors = []
const root = await mkdtemp(resolve(".local/station-"))
const listen = async (server) => {
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return server.address().port
}
const fake = createServer(async (req, res) => {
  if (req.method === "GET" && req.url === "/models") return res.end('{"data":[]}')
  let data = ""
  for await (const chunk of req) data += chunk
  if (data.includes("DELTA-42"))
    res.end(JSON.stringify({ choices: [{ message: { content: "修订已送达" } }] }))
  // Other synthetic workers stay active until the test ends.
})
const model = await listen(fake)
const wait = async (fn) => {
  for (let n = 0; n < 160; n++) {
    if (await fn()) return
    await delay(100)
  }
  throw new Error("condition timed out")
}
async function node(id) {
  const tmp = createServer(),
    port = await listen(tmp)
  await new Promise((done) => tmp.close(done))
  const dir = resolve(root, id)
  await mkdir(dir)
  const proc = spawn(
    resolve(".local/rhyax-mesh.exe"),
    [
      "-state",
      resolve(dir, "node.json"),
      "-port",
      String(port),
      "-node",
      "lab/" + id,
      "-workspace",
      dir,
      ...(id === "pc" ? ["-guides", resolve("docs/plan/lab/guides.json")] : []),
    ],
    {
      windowsHide: true,
      env: { ...env, RHYAX_BASE_URL: "http://127.0.0.1:" + model, RHYAX_MODEL: "fixture" },
      stdio: "ignore",
    },
  )
  children.push(proc)
  const url = "http://127.0.0.1:" + port
  await wait(() =>
    fetch(url + "/api/state")
      .then((r) => r.ok)
      .catch(() => false),
  )
  const post = async (data, path = "/api/station", bin = false) => {
    const r = await fetch(url + path, {
      method: "POST",
      headers: { "Content-Type": bin ? "application/octet-stream" : "application/json" },
      body: bin ? data : JSON.stringify(data),
    })
    if (!r.ok) throw new Error(await r.text())
    return data.op === "receive" ? Buffer.from(await r.arrayBuffer()) : r.json()
  }
  return { url, post, flows: async () => await (await fetch(url + "/api/flows")).json() }
}
let browser
try {
  const a = await node("pc"),
    b = await node("pad")
  const inv = await a.post({ op: "invite" })
  const acceptance = await b.post({ op: "accept", payload: inv })
  await a.post({ op: "complete", payload: acceptance })
  assert.equal((await a.post({ op: "peers" }))[0].online, true)
  console.log("OK paired devices")
  assert.deepEqual((await a.post({ op: "capabilities" })).map((v) => v.name), ["learning.search", "mesh.peers"])
  assert.deepEqual((await b.post({ op: "capabilities" })).map((v) => v.name), ["mesh.peers"])
  const search = {
    op: "read",
    payload: {
      provider: "learning", capability: "learning.search", version: 1,
      arguments: { collection: "lab-07", current: "G2", compare: ["G1"], text: "为什么两组报警结论不同？" },
    },
  }
  assert.deepEqual((await a.post(search)).result.sources.map((s) => s.source), ["G2/2.1", "G1/2.1"])
  await assert.rejects(() => b.post(search))
  await assert.rejects(() => b.post({ ...search, peer: "lab/pc" }))
  console.log("OK local guide citations, catalog and paired device isolation")
  assert.equal((await b.post({ op: "match", needs: {} })).length, 0)
  const profile = await a.post({ op: "profile", peer: "lab/pad", tags: ["开发", "build"] })
  const ranked = await b.post({ op: "match", needs: { cpu: 1, tags: ["开发"], tools: ["git"] } })
  assert.equal(ranked[0].node, "lab/pc")
  assert.ok(ranked[0].fingerprint)
  assert.equal((await b.post({ op: "match", needs: { tags: ["unavailable"] } })).length, 0)
  await a.post({ op: "revoke", id: profile.id })
  assert.equal((await b.post({ op: "match", needs: {} })).length, 0)
  console.log("OK scoped profiles, resource filters and revoke")
  await a.post({ op: "chat", text: "后台处理 #aa 一号任务" }, "/api/command")
  await a.post({ op: "chat", text: "后台处理 #bb 二号任务" }, "/api/command")
  await wait(async () => (await a.flows()).flows?.filter((t) => t.phase === "running").length === 2)
  const [task, other] = (await a.flows()).flows
  const peer = "lab/pc"
  const share = await a.post({ op: "share", peer: "lab/pad", task: task.taskId })
  const list = await b.post({ op: "list", peer })
  assert.equal(list.length, 1)
  const before = await b.post({ op: "flow", peer, share })
  const input = {
    taskId: task.taskId,
    stepId: "task",
    attemptId: before.steps[0].attemptId,
    expectedRevision: before.revision,
    planVersion: before.planVersion,
    operationId: "op-1",
    kind: "guide",
    data: "DELTA-42",
  }
  await assert.rejects(() => b.post({ op: "annotate", peer, share, intent: input }))
  input.kind = "note"
  await b.post({ op: "annotate", peer, share, intent: input })
  await b.post({ op: "annotate", peer, share, intent: input })
  const marked = await b.post({ op: "flow", peer, share })
  assert.equal(marked.marks.length, 1)
  const delta = await b.post({ op: "events", peer, share, afterSeq: before.seq })
  assert.equal(delta.cursor.afterSeq, marked.seq)
  assert.deepEqual(delta.events.map((e) => [e.taskId, e.kind]), [[task.taskId, "note"]])
  const gap = await b.post({ op: "events", peer, share, afterSeq: marked.seq + 1 })
  assert.equal(gap.snapshot.seq, marked.seq)
  assert.equal(gap.snapshot.marks.length, 1)
  const grant = await a.post({ op: "share", peer: "lab/pad", task: task.taskId, guide: true })
  await assert.rejects(() => b.post({ op: "flow", peer, share }))
  await assert.rejects(() => b.post({ op: "events", peer, share, afterSeq: before.seq }))
  console.log("OK task isolation, event delta, snapshot fallback, idempotent notes, revoked and denied grants")
  const data = Buffer.alloc(520000, 97)
  const file = await a.post(data, "/api/station/file?peer=lab%2Fpad", true)
  assert.deepEqual(await b.post({ op: "receive", peer, share: file }), data)
  assert.deepEqual(await b.post({ op: "receive", peer, share: file }), data)
  await a.post({ op: "revoke", id: file.id })
  console.log("OK multi-chunk file and duplicate receipt")
  browser = await chromium.launch({ channel: "chrome", headless: true })
  const pages = []
  for (const [node, width] of [
    [a, 1210],
    [b, 390],
  ]) {
    const page = await browser.newPage({ viewport: { width, height: 820 } })
    page.setDefaultTimeout(12000)
    page.on("pageerror", (e) => errors.push(e.message))
    page.on("console", (msg) => {
      if (msg.text().includes("Content Security Policy")) errors.push(msg.text())
    })
    // Only the test page supplies the synthetic chooser.
    await page.addInitScript(() => {
      Object.defineProperty(navigator.mediaDevices, "getDisplayMedia", {
        value: async () => {
          const canvas = document.createElement("canvas")
          canvas.width = 480
          canvas.height = 270
          const ctx = canvas.getContext("2d")
          setInterval(() => {
            ctx.fillStyle = "#202938"
            ctx.fillRect(0, 0, 480, 270)
            ctx.fillStyle = "white"
            ctx.font = "24px sans-serif"
            ctx.fillText("Test window · " + Date.now(), 24, 80)
          }, 150)
          return canvas.captureStream(4)
        },
      })
    })
    await page.goto(node.url, { waitUntil: "domcontentloaded" })
    await page.click("#stationOpen")
    await page.locator("#diagram button").first().waitFor()
    assert.ok(await page.locator("#station").evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
    await page.waitForTimeout(350)
    await page.screenshot({ path: resolve(root, node === a ? "wide.png" : "phone.png") })
    pages.push(page)
  }
  const [left, right] = pages
  await right.fill("#note", "DELTA-42")
  await right.click("#guide")
  await wait(
    async () => (await a.flows()).flows.find((f) => f.taskId === task.taskId).phase === "completed",
  )
  assert.equal((await a.flows()).flows.find((f) => f.taskId === other.taskId).phase, "running")
  console.log("OK cross-node GUI guidance and task completion")
  await left.click("#devicesTab")
  await right.click("#devicesTab")
  await left.click("#shareScreen")
  const img = right.locator("#screens img")
  await img.waitFor()
  await right.waitForFunction(() => document.querySelector("#screens img")?.naturalWidth === 480)
  await left.click("#shareScreen")
  await img.waitFor({ state: "detached" })
  await wait(async () => !(await a.flows()).shares.some((s) => s.kind === "screen"))
  assert.deepEqual(errors, [])
  console.log("OK read-only preview, stop and revocation", root)
} finally {
  await browser?.close()
  for (const child of children) child.kill()
  fake.closeAllConnections()
  fake.close()
}
