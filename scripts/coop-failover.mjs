// Real station processes and TLS, local fake model only. Each instance
// reopens its original network port, private state and workspace on restart.
import { spawn } from "node:child_process"
import { createServer } from "node:http"
import { once } from "node:events"
import { mkdtemp, mkdir, readFile, readdir } from "node:fs/promises"
import { resolve } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import assert from "node:assert/strict"

const root = await mkdtemp(resolve(".local/failover-"))
console.log("run", root)
const env = { ...process.env }
for (const k of Object.keys(env)) if (/^(RHYAX_|DEEPSEEK_|OPENAI_)/i.test(k)) delete env[k]
const addresses = new Map(),
  running = new Map(),
  counts = new Map(),
  writes = new Map()
const hold = new Set(),
  resumed = new Set()
const bump = (m, k) => m.set(k, (m.get(k) || 0) + 1).get(k)
async function bind(server) {
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return server.address().port
}
async function port() {
  const server = createServer(),
    p = await bind(server)
  await new Promise((r) => server.close(r))
  return p
}
async function until(label, check, timeout = 40000) {
  const end = Date.now() + timeout
  while (Date.now() < end) {
    const result = await check()
    if (result) return result
    await delay(90)
  }
  throw Error("timeout " + label)
}

const model = createServer(async (req, res) => {
  if (req.method === "GET") return res.end('{"data":[]}')
  let data = ""
  for await (const chunk of req) data += chunk
  const name = req.url.split("/")[1]
  const messages = JSON.parse(data).messages
  const answer = (s, tool) =>
    res.end(
      JSON.stringify({
        choices: [
          {
            finish_reason: tool ? "tool_calls" : "stop",
            message: { role: "assistant", content: s, tool_calls: tool ? [tool] : undefined },
          },
        ],
      }),
    )
  const text = data.match(/CASE-[0-9]+/)?.[0]
  const id = text + "/" + name
  if (data.includes("将本子网可承接")) return answer('{"answer":"Node.js"}')
  if (data.includes("为各子网分工")) {
    bump(counts, text)
    return answer(
      JSON.stringify({
        contract: "Two distinct default exports",
        parts: [
          { role: "集成", depends: [1, 2] },
          { role: "左", depends: [] },
          { role: "右", depends: [] },
        ],
      }),
    )
  }
  if (!text || data.includes("据集成结果")) {
    console.error("unexpected request", name, text)
    return answer("blocked")
  }
  const left = name === "one" || name === "reserve"
  const file = name === "home" ? "sum.test.mjs" : left ? "a.mjs" : "b.mjs"
  const value = Number(text.slice(5))
  const source =
    name === "home"
      ? `import a from './a.mjs';import b from './b.mjs';import test from 'node:test';import assert from 'node:assert/strict';test('sum',()=>assert.equal(a+b,` +
        String(42 + value) +
        "))" +
        (value === 10 ? "\nawait new Promise(resolve=>setTimeout(resolve,1500))" : "")
      : "export default " + (left ? 20 + value : 22)
  const tool = (fn, args) =>
    answer(null, {
      type: "function",
      id: "tool_" + messages.length,
      function: { name: fn, arguments: JSON.stringify(args) },
    })
  const from = messages.find((m) => m.role === "user")?.content || ""
  const prior = from.includes("writable") && from.includes(file)
  if (!messages.some((m) => m.role === "tool")) {
    if (prior) return tool("read_file", { path: file })
    bump(writes, id)
    return tool("write_file", { path: file, text: source })
  }
  if (prior && data.includes(source)) resumed.add(id)
  while (hold.has(id) && !res.destroyed) await delay(60)
  if (!res.destroyed) return answer("saved " + text)
})
const modelPort = await bind(model)
async function start(name, auto = true) {
  if (!addresses.has(name)) addresses.set(name, [await port(), await port()])
  const [http, mesh] = addresses.get(name)
  const dir = resolve(root, name)
  await mkdir(dir, { recursive: true })
  const url = "http://127.0.0.1:" + http
  const proc = spawn(
    resolve(".local/rhyax-mesh.exe"),
    [
      "-state",
      resolve(dir, "state.json"),
      "-node",
      name + "/desk",
      "-workspace",
      dir,
      "-port",
      String(http),
      "-mesh-listen",
      "127.0.0.1:" + mesh,
      ...(auto ? ["-resume-committed"] : []),
    ],
    {
      windowsHide: true,
      stdio: ["ignore", "ignore", "pipe"],
      env: { ...env, RHYAX_MODEL: "fixture", RHYAX_BASE_URL: "http://127.0.0.1:" + modelPort + "/" + name },
    },
  )
  let log = ""
  proc.stderr.on("data", (b) => {
    log = (log + b).slice(-1500)
  })
  running.set(name, proc)
  await until("boot " + name, async () => {
    if (proc.exitCode !== null) throw Error("failed boot " + name + log)
    return fetch(url + "/api/state")
      .then((r) => r.ok)
      .catch(() => false)
  })
  console.log("online", name, proc.pid)
}
async function kill(name) {
  const p = running.get(name)
  if (p && p.exitCode === null && p.signalCode === null) {
    const exit = once(p, "exit")
    p.kill("SIGKILL")
    await exit
    console.log("offline", name)
  }
  running.delete(name)
}
async function post(name, op, payload = {}, id = "") {
  const res = await fetch("http://127.0.0.1:" + addresses.get(name)[0] + "/api/station", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ op, id, payload }),
  })
  if (!res.ok) throw Error(name + " " + op + " " + (await res.text()))
  return res.json()
}
const get = async (n, id) => (await post(n, "coop.list")).Jobs[id]
async function watch(n, id, predicate, timeout) {
  return until(
    n + " " + id,
    async () => {
      const j = await get(n, id)
      if (!j) return false
      if (predicate(j)) return j
      if (["hung", "left", "stopped", "done"].includes(j.Phase))
        throw Error(n + " " + j.Phase + " " + j.Reason + " " + JSON.stringify(j.Build?.Checks))
    },
    timeout,
  )
}
async function launch(k) {
  const id = await post("home", "coop.start", {
    Goal: "Node.js 两个模块加总 CASE-" + k,
    Project: true,
    Mode: "joint",
    Parties: [{ Peer: "one/desk" }, { Peer: "two/desk" }],
  })
  for (const n of ["one", "two"]) {
    await watch(n, id, (j) => j.Phase === "invited")
    await post(n, "coop.accept", {}, id)
  }
  return id
}
async function verify(id, k) {
  const end = await watch("home", id, (j) => j.Phase === "done", 65000)
  assert.equal(counts.get("CASE-" + k), 1)
  assert.equal(end.Spec.Round, 1)
  assert.equal(end.Build.Starts.length, k === 10 ? 2 : 1)
  assert.equal(end.Build.Checks.length, 1)
  assert.match(end.Build.Checks[0], /exit 0/)
  assert.equal(
    await readFile(resolve(root, "home", end.Build.Folder, "a.mjs"), "utf8"),
    "export default " + (20 + k),
  )
  for (const r of end.Reports) assert.equal(r.Version, end.Notes?.length || 0)
  return end
}

try {
  for (const n of ["home", "one", "two", "reserve"]) {
    await start(n)
    if (n !== "home") await post("home", "complete", await post(n, "accept", await post("home", "invite")))
  }
  hold.add("CASE-1/one")
  hold.add("CASE-1/two")
  const id = await launch(1)
  const snap = await watch("home", id, (j) =>
    j.Reports.slice(1).every((r) => r.State === "running" && Object.keys(r.Code.Tree || {}).length === 1),
  )
  await kill("one")
  await watch("home", id, (j) => j.Build.Missing?.[1])
  hold.delete("CASE-1/two")
  await watch("home", id, (j) => j.Reports[2].State === "done" && j.Build.Missing?.[1])
  console.log("OK independent completion during outage")
  await start("one")
  await until("checkpoint read", () => resumed.has("CASE-1/one"))
  await kill("home")
  hold.delete("CASE-1/one")
  await watch("one", id, (j) => j.Reports[1].State === "done")
  await start("home")
  const end = await verify(id, 1)
  assert.deepEqual(end.Reports[1].Code.Tree, snap.Reports[1].Code.Tree)
  assert.equal(writes.get("CASE-1/one"), 1)
  const worker = await get("one", id)
  assert.equal(worker.Build.Starts.length, 1)
  assert.equal(worker.Build.Resumes, 1)
  console.log(
    "OK abrupt worker restart, origin restart, same job, exact file, one planner and one dispatch per slot",
  )

  hold.add("CASE-2/one")
  const second = await launch(2)
  await watch("home", second, (j) => j.Reports[1].Code?.Tree?.["a.mjs"])
  await post("home", "coop.pause", {}, second)
  await kill("home")
  await start("home", false)
  assert.equal((await get("home", second)).Phase, "recovering")
  for (const text of ["输出简要说明", "改成不要说明", "沿用原有文件名"])
    await post("home", "coop.add", { Text: text }, second)
  await post("home", "coop.resume", {}, second)
  await watch("one", second, (j) => j.Notes?.length === 3)
  hold.delete("CASE-2/one")
  assert.equal((await verify(second, 2)).Notes.length, 3)
  console.log("OK default startup waits for explicit recovery, ordered amendments after pause")

  hold.add("CASE-3/one")
  const third = await launch(3)
  await watch("home", third, (j) => j.Reports[1].Code?.Tree?.["a.mjs"])
  await post("home", "coop.stop", {}, third)
  hold.delete("CASE-3/one")
  await watch("one", third, (j) => j.Phase === "stopped")
  assert.equal((await get("home", third)).Build.Folder, undefined)
  console.log("OK late completion cannot publish after stop")

  if (process.argv.includes("--partition")) {
    hold.add("CASE-4/one")
    const fourth = await launch(4)
    await watch("home", fourth, (j) => j.Reports[1].Code?.Tree?.["a.mjs"])
    await kill("one")
    const missing = await watch("home", fourth, (j) => j.Build.Missing?.[1])
    const swap = () =>
      post("home", "coop.replace", { Text: "one/desk", Parties: [{ Peer: "reserve/desk" }] }, fourth)
    await assert.rejects(swap())
    await delay(Math.max(0, missing.Build.Missing[1] - Date.now() + 200))
    await swap()
    await watch("reserve", fourth, (j) => j.Phase === "invited")
    await post("reserve", "coop.accept", {}, fourth)
    await start("one")
    const retired = await get("one", fourth)
    assert.equal(retired.Build.Resumes ?? 0, 0)
    const handed = await verify(fourth, 4)
    assert.equal(handed.Build.Moves.length, 1)
    assert.ok(resumed.has("CASE-4/reserve"))
    assert.equal((await get("one", fourth)).Build.Resumes ?? 0, 0)
    console.log("OK sustained unavailability, grace, authenticated replacement, returning stale worker")
  }
  const reviewing = await launch(10)
  await watch("home", reviewing, (j) => j.Phase === "review")
  await assert.rejects(post("two", "coop.add", { Text: "未授权的补充" }, reviewing))
  const edits = ["保留输入格式", "保留输出格式"]
  await Promise.all(edits.map((Text) => post("home", "coop.add", { Text }, reviewing)))
  const integrated = await verify(reviewing, 10)
  assert.deepEqual(integrated.Notes.slice().sort(), edits.slice().sort())
  assert.equal(integrated.Build.Starts[1].Version, 2)
  console.log("OK concurrent edits during integration invalidate prior delivery; non-owner rejected")
  const ids = await Promise.all([5, 6, 7, 8, 9].map(launch))
  const jobs = await Promise.all(ids.map((id, i) => verify(id, i + 5)))
  assert.equal(new Set(jobs.map((j) => j.Build.Folder)).size, 5)
  assert.equal(
    (await readdir(resolve(root, "home"))).filter((p) => p.startsWith("sinan-")).length,
    process.argv.includes("--partition") ? 9 : 8,
  )
  console.log("OK five concurrent jobs on same stations with identical filenames, distinct verified outputs")
} finally {
  hold.clear()
  await Promise.all(Array.from(running.keys(), kill))
  model.closeAllConnections()
  model.close()
}
