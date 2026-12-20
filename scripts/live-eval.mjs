// Opt-in paid integration tests. Never connect to the user's running instance.
import { crc32, deflateSync } from "node:zlib"
import { createHash } from "node:crypto"
import { spawn, execFileSync } from "node:child_process"
import { mkdir, mkdtemp, readFile, writeFile, readdir } from "node:fs/promises"
import path from "node:path"
import { createServer } from "node:net"
import { setTimeout as sleep } from "node:timers/promises"
import { once } from "node:events"
import { fileURLToPath } from "node:url"
import assert from "node:assert/strict"

const repo = fileURLToPath(new URL("../", import.meta.url))
const suite = process.argv[3]
const workerModel = "deepseek-flash"
const effort = "high"
const root = path.join(repo, ".local", "api-lab")
const executable = path.join(
  root,
  /^rhyax-test-[0-9]+\.exe$/.test(process.argv[4])
    ? process.argv[4]
    : process.platform === "win32"
      ? "rhyax-test.exe"
      : "rhyax-test",
)
const tests = {}
const range = (n) => Array.from({ length: n }, (_, i) => i)
const clean = (s) =>
  s
    .trim()
    .replace(/[*\x60]/g, "")
    .trim()
const now = () => Date.now()
const deadline = (ms) => AbortSignal.timeout(ms)
let run, workspace, base, started, child, current
let pinned
const checks = [],
  times = []
let expectedTicket
let peakWorkers = 0,
  peakQueued = 0,
  peakChat = 0
const out = () => path.join(run, "report.json")
function check(name, condition, detail = {}) {
  const passed = !!condition
  checks.push({ name, passed, ...detail })
  if (!passed) console.log("FAIL", name, JSON.stringify(detail).slice(0, 130))
}
async function snapshot() {
  const res = await fetch(base + "/state", { signal: deadline(12000) })
  if (!res.ok) throw Error("GET state " + res.status)
  const s = await res.json()
  assert.equal(s.workspace, workspace)
  // This harness owns a disposable local checkpoint. Do not expose diagnostic
  // graphs, job identities or approval drafts through the production UI API.
  const saved = JSON.parse(await readFile(path.join(run, "state.json"), "utf8"))
  const session = saved.sessions[0]
  s.messages = (session.messages ?? []).filter((m) => !m.archived)
  s.axons = session.axons ?? []
  s.timers = saved.timers ?? []
  s.version = saved.version
  s.usage = session.usage
  peakWorkers = Math.max(peakWorkers, s.axons.filter((a) => a.status === "running").length)
  peakQueued = Math.max(peakQueued, s.axons.filter((a) => a.status === "queued").length)
  peakChat = Math.max(peakChat, s.messages.filter((m) => m.pending).length)
  current = s
  return s
}
async function command(op, text = "", extra = {}) {
  const begin = now()
  const res = await fetch(base + "/command", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ op, text, ...extra }),
    signal: deadline(15000),
  })
  times.push({ op, ms: now() - begin, ok: res.ok })
  if (!res.ok) throw Error(op + " " + res.status + " " + (await res.text()).slice(0, 150))
}
async function until(predicate, limit = 140000) {
  const end = now() + limit
  while (now() < end) {
    const s = await snapshot()
    const hit = predicate(s)
    if (hit) return hit
    for (const a of s.axons.filter(
      (a) => a.status === "approval" && (!expectedTicket || a.approval.id !== expectedTicket),
    )) {
      check("unexpected approval " + a.request, false, {
        tool: a.approval.tool,
      })
      await command("reject", "", { target: a.id, confirm: a.approval.id })
    }
    await sleep(130)
  }
  throw Error("timeout")
}
async function post(text, extra = {}) {
  await command("chat", text, extra)
  const s = await snapshot()
  const msg = s.messages.findLast((m) => m.role === "user" && m.text === text)
  assert.ok(msg, "missing original request")
  return msg
}
const answer = (s, m) => s.messages.find((v) => v.replyTo === m.id)
const actor = (s, m) => s.axons.find((a) => a.request === m.id)
const completed = (s, m) => answer(s, m) && !answer(s, m).failed
const allDone = (ms) => until((s) => ms.every((m) => answer(s, m)) && s, 240000)
async function turn(text, extra = {}) {
  const m = await post(text, extra)
  const r = await until((s) => answer(s, m) || s.messages.find((v) => v.card && v.at >= m.at))
  return { m, r, body: clean(r.text), ms: r.at - m.at }
}
const file = async (rel) =>
  (await readFile(path.join(workspace, rel), "utf8").catch(() => "")).trim()
const seed = async (rel, content) => writeFile(path.join(workspace, rel), content)
async function boot() {
  const server = createServer()
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  const port = server.address().port
  await new Promise((resolve) => server.close(resolve))
  base = "http://127.0.0.1:" + port + "/api"
  const env = { ...process.env }
  for (const k of Object.keys(env)) if (k.toUpperCase().startsWith("RHYAX_")) delete env[k]
  env.RHYAX_MODEL = "deepseek-flash"
  env.RHYAX_WORKER_MODEL = workerModel
  env.RHYAX_EFFORT = effort
  child = spawn(
    executable,
    ["-port", String(port), "-workspace", workspace, "-state", path.join(run, "state.json")],
    {
      cwd: repo,
      windowsHide: true,
      env,
      stdio: ["ignore", "ignore", "inherit"],
    },
  )
  for (let i = 0; i < 120; i++) {
    if (child.exitCode !== null) throw Error("server stopped")
    try {
      return await snapshot()
    } catch (e) {
      if (!e.cause || e.cause.code !== "ECONNREFUSED") throw e
    }
    await sleep(90)
  }
  throw Error("start timeout")
}
async function stop() {
  if (child?.exitCode === null) {
    const exit = once(child, "exit")
    child.kill("SIGTERM")
    await exit
  }
}
function report() {
  const { messages = [], usage = {}, model } = current ?? {}
  const replies = messages.filter((m) => m.role === "assistant" && m.replyTo)
  const requests = messages.filter((m) => m.role === "user")
  const results = replies.map((m) => ({
    id: m.replyTo,
    ms: m.at - (requests.find((q) => q.id === m.replyTo)?.at ?? m.at),
    ok: !m.failed,
    version: !!m.revision,
  }))
  return {
    suite,
    pinned,
    model,
    started,
    elapsedMs: now() - started,
    usage,
    peakWorkers,
    peakQueued,
    peakChat,
    passed: checks.filter((t) => t.passed).length,
    checks,
    times,
    results,
  }
}
async function runSuite() {
  if (process.argv[2] !== "--live" || !Object.hasOwn(tests, suite) || !process.env.DEEPSEEK_API_KEY)
    throw Error("Use --live <suite> with DEEPSEEK_API_KEY. Real API requests are billed.")
  await mkdir(root, { recursive: true })
  const hashFile = async (f) =>
    createHash("sha256")
      .update(await readFile(f))
      .digest("hex")
  pinned = {
    binary: await hashFile(executable),
    evaluator: await hashFile(fileURLToPath(import.meta.url)),
    trial: process.argv[6] || "1",
    group: process.argv[7],
  }
  run = await mkdtemp(path.join(root, suite + "-"))
  workspace = path.join(run, "work")
  await mkdir(workspace)
  console.log("running", path.basename(run))
  process.on("exit", () => {
    if (child?.exitCode === null) child.kill()
  })
  try {
    started = now()
    await boot()
    started = now()
    await tests[suite]()
    await snapshot()
  } catch (e) {
    check("suite finished", false, { issue: e.message })
    await snapshot().catch(() => {})
  } finally {
    const data = report()
    data.workerModel = current?.workerModel ?? workerModel
    data.effort = current?.effort ?? effort
    await writeFile(out(), JSON.stringify(data, null, 2))
    console.log(
      suite,
      data.passed + "/" + checks.length,
      "assertions",
      data.usage,
      data.elapsedMs + "ms",
      "peak",
      peakWorkers,
      peakQueued,
      peakChat,
    )
    await stop()
    if (checks.some((c) => !c.passed)) process.exitCode = 1
  }
}

tests.batch = async () => {
  const tasks = []
  for (const i of range(12)) {
    const source = "lot" + i + ".csv"
    const values = range(17).map((n) => ((29 * n + i * 47) % 91) + 10)
    const expected = values.reduce((s, x) => s + x, 0)
    await seed(source, "id,units\n" + values.map((v, j) => j + "," + v).join("\n"))
    const m = await post(
      "后台处理 #B" +
        i +
        "，请读取工作区根目录的 " +
        source +
        "，只对 units 列求和，输出一行 " +
        i +
        ",总数 到 result.csv（把总数换成数字，不要标题行），读回核验，最后回复总数。请用文件工具，不用命令。",
    )
    tasks.push({ i, m, expected })
  }
  const load = await snapshot()
  check("two running and ten queued", peakWorkers === 2 && peakQueued === 10)
  const queued = tasks.at(-1)
  await command("steer", "修改输出：只把文件名改为 final.csv，其他要求不变。", {
    request: queued.m.id,
  })
  const medium = actor(load, tasks[5].m)
  await command("pause", "", { target: medium.id, request: medium.request })
  await command("steer", "改名为 revised.csv。", { request: medium.request })
  await command("resume", "", { target: medium.id, request: medium.request })
  const chat = []
  for (const i of range(10)) {
    const m = await post(
      "口算题 " + (i + 1) + "，只输出 " + (413 + i) + " 加 " + (37 + i) + " 的和，不加其他文字。",
    )
    chat.push({ m, expected: 450 + 2 * i })
  }
  const s = await allDone([...tasks, ...chat].map((x) => x.m))
  for (const { m, i, expected } of tasks) {
    const a = actor(s, m)
    const name = i === 11 ? "final.csv" : i === 5 ? "revised.csv" : "result.csv"
    const actual = await file(path.join(a.id, a.request, name))
    const files = await readdir(path.join(workspace, a.id, a.request)).catch(() => [])
    check(
      "worker " + i,
      completed(s, m) &&
        actual.replace(/\s/g, "") === i + "," + expected &&
        files.length === 1 &&
        ((i !== 11 && i !== 5) || a.applied === 1),
      { id: m.id, actual: actual.slice(0, 50), expected, files },
    )
  }
  for (const { m, expected } of chat) {
    const r = answer(s, m)
    check("chat " + m.id, clean(r.text) === String(expected), {
      id: m.id,
      ms: r.at - m.at,
      actual: r.text.slice(0, 40),
    })
  }
  check(
    "chat finished before background queue drained",
    answer(s, chat[0].m).at < answer(s, queued.m).at,
  )
  const names = await readdir(workspace, { withFileTypes: true })
  check("no stray output in shared root", names.filter((f) => f.isFile()).length === tasks.length)
  check(
    "no duplicate replies",
    s.messages.filter((m) => m.replyTo).length === tasks.length + chat.length,
  )
}

tests.memory = async () => {
  const first = await turn(
    "本轮对话的 #琥珀 交付标识是 JUNIPER-5083，验收闸值为 71。你只需回答“收到”。",
  )
  check("opening fact", first.body.includes("收到"))
  for (const i of range(30)) {
    const value = 731 + i * 17
    const text =
      "案例 " +
      (i + 1) +
      "。以下为独立的产品访谈摘记。" +
      "使用者在通勤时用手机打开前一晚在电脑上整理的笔记，需要核对最近的修改，偶尔还会遇到断网。重点关注多设备协作和信息一致性。".repeat(
        4,
      ) +
      "本例有 " +
      value +
      " 个成功样本与 " +
      (i + 5) +
      " 个失败样本。本次只返回总样本数这个整数，不要解释。"
    const a = await turn(text)
    check("sample " + (i + 1), a.body === String(value + i + 5), {
      ms: a.ms,
      id: a.m.id,
      answer: a.body.slice(0, 40),
    })
  }
  const remember = await turn("我们最初约定的 #琥珀 交付标识和验收闸值是什么？按“标识/数字”回答。")
  check(
    "early tagged recall after 30 turns",
    remember.body.includes("JUNIPER-5083") && remember.body.includes("71"),
    { actual: remember.body.slice(0, 90) },
  )
  const change = await turn("#琥珀 的最新闸值改为 85，标识不变。只回复 OK。")
  check("updated fact", change.body === "OK")
  const current = await turn("按当前约定，#琥珀 的验收闸值是多少？只回复数字。")
  check("latest instruction wins", current.body === "85", {
    actual: current.body.slice(0, 60),
  })
  const quoted = await turn("把上一条回答的数字加 21，只回答结果。")
  check("refers to prior answer", quoted.body === "106", {
    actual: quoted.body.slice(0, 60),
  })
  check(
    "no spurious dispatch",
    !current.r.revision && !quoted.r.revision && !(await snapshot()).axons.length,
  )
}

tests.steer = async () => {
  await seed("note.txt", "工单 CODE-6642，试制材料 25 件，运输材料 13 件。")
  const a = await post(
    "后台处理 #交接，请起草一个约 800 字的协作规范，原定标题 OLD-001，附六个例子。",
  )
  const b = await post("后台处理 #验货，请读取 note.txt，起草约 900 字的质检报告，并包含工单号。")
  const t = now()
  await sleep(700)
  await command("steer", "放弃原文，只回复 REPLACE-281。", { request: a.id })
  await command("steer", "最新要求优先，废弃前面所有格式，只回复 FINAL-947，不加符号。", {
    request: a.id,
  })
  const c = await post("补充要求，请把最终结果收缩为一行，只回复工单号和两项材料总数，中间加斜杠。")
  const ask = (await snapshot()).messages.find((x) => x.card?.kind === "route")
  check("ambiguous routing asks for target", ask?.card.targets.includes(b.id))
  if (ask) await command("route", "", { target: ask.id, request: b.id })
  const front = await turn("第一颗人造地球卫星发射于哪一年？只回复四位数字。")
  check("chat separate from both jobs", front.body === "1957" && !front.r.revision, {
    ms: front.ms,
    actual: front.body.slice(0, 60),
  })
  const done = await allDone([a, b])
  for (const [m, want, n] of [
    [a, "FINAL-947", 2],
    [b, "CODE-6642/38", 1],
  ]) {
    const result = answer(done, m)
    check("corrected " + m.id, clean(result.text) === want && actor(done, m).applied === n, {
      actual: result.text.slice(0, 70),
      ms: result.at - t,
    })
  }
  check("routed only to second", done.messages.find((k) => k.id === c.id).updateFor === b.id)
  const next = await post("后台处理 #周报，请写一份约 900 字的周报，涵盖交付、成本、风险与改进。")
  await sleep(800)
  const late = await command("steer", "只输出过期消息", { request: a.id }).then(
    () => false,
    (e) => e.message.includes("400"),
  )
  check("reject late steering on reused worker", late)
  const note = await post("篇幅收紧到一行，只保留这份周报的新标题「柏舟验收」，不要写正文。")
  const s = await allDone([next])
  check(
    "model routes natural edit",
    s.messages.find((v) => v.id === note.id)?.updateFor === next.id &&
      clean(answer(s, next).text).includes("柏舟验收") &&
      answer(s, next).text.length < 20,
    { actual: answer(s, next).text.slice(0, 60) },
  )
  const cancel = await post("后台处理 #暂停测试，撰写一篇 1500 字介绍四季变化的散文。")
  await sleep(850)
  const worker = actor(await snapshot(), cancel)
  await command("cancel", "", { target: worker.id, request: cancel.id })
  await sleep(500)
  check(
    "cancel during inference",
    actor(await snapshot(), cancel).status === "cancelled" && !answer(current, cancel),
  )
  const recovery = await turn("后台处理 #重用测试，仅回复 READY-614。")
  check("recovery after cancellation", recovery.body === "READY-614" && recovery.r.revision)
  const outputs = await readdir(workspace, {
    recursive: true,
    withFileTypes: true,
  })
  check(
    "chat-only changes do not create files",
    outputs
      .filter((f) => f.isFile())
      .map((f) => f.name)
      .join(",") === "note.txt",
  )
}

tests.versions = async () => {
  const branch = async (text, expected, parents = []) => {
    const { m, r, body, ms } = await turn(text)
    const a = actor(current, m)
    check(
      "revision " + m.id,
      !!r.revision &&
        !!a?.revision &&
        expected.every((v) => body.includes(v)) &&
        parents.every((v) => a.parents?.includes(v)),
      { actual: body.slice(0, 96), ms, parents: a?.parents?.length ?? 0 },
    )
    return { hash: r.revision, id: a?.id }
  }
  const red = await branch(
    "后台处理 #东港，东港项目的公开项目编号是 MAPLE-807，预算 236 元。仅用一行回复项目、项目编号与预算。",
    ["MAPLE-807", "236"],
  )
  const west = await branch(
    "后台处理 #西港，西港项目项目编号 PEAR-513，预算 415 元。仅用一行回复项目、项目编号与预算。",
    ["PEAR-513", "415"],
  )
  check("idle executor reused", !!red.id && red.id === west.id)
  const revised = await branch(
    "基于 #东港，预算增加 100 元，其他不变。仅回答项目编号和新的总预算。",
    ["MAPLE-807", "336"],
    [red.hash],
  )
  const old = await branch(
    "从版本 " +
      red.hash.slice(0, 12) +
      " 继续，以这个旧版本的原预算减去 30 元，回答项目编号和新预算。",
    ["MAPLE-807", "206"],
    [red.hash],
  )
  const combined = await branch(
    "合并版本 " +
      revised.hash +
      " 和版本 " +
      west.hash +
      "，列出两个项目编号、每个最新预算和两个项目的合计金额。只在对话回复。",
    ["MAPLE-807", "PEAR-513", "336", "415", "751"],
    [revised.hash, west.hash],
  )
  const cross = await branch(
    "合并版本 " +
      old.hash +
      " 和版本 " +
      west.hash +
      "，列出这两个版本的项目编号、每个预算和合计金额。只在对话回答。",
    ["MAPLE-807", "PEAR-513", "206", "415", "621"],
    [old.hash, west.hash],
  )
  check("distinct branches", combined.hash !== cross.hash)
  const q = await turn("请用一句话介绍小鲵。包括“小鲵”这两个字。")
  const reply = await turn("后台处理，把上一条回答原样写入 salamander.txt，不能增加标题。")
  const content = await readFile(
    path.join(workspace, actor(current, reply.m).id, reply.m.id, "salamander.txt"),
    "utf8",
  )
  check("foreground to file verbatim", content === q.r.text, {
    actual: content.slice(0, 80),
  })
  await stop()
  await boot()
  const resumed = await branch(
    "从版本 " + cross.hash.slice(0, 12) + " 继续，只回答两个项目的合计预算。",
    ["621"],
    [cross.hash],
  )
  check(
    "restart retained history",
    !!resumed.hash && current.messages.some((n) => n.id === q.m.id && n.text === q.m.text),
  )
}

tests.resident = async () => {
  const card = async (text, kind) => {
    await post(text)
    const prompt = await until((s) => s.messages.findLast((m) => m.card?.kind === kind), 15000)
    return prompt.id
  }
  const declined = await card("请记住我偏好用法语回答", "preference")
  await command("answer", "否", { target: declined, confirm: "decline" })
  check("declined preferences discarded", !Object.keys((await snapshot()).preferences).length)
  const target = await card("以后请在回复末尾保留专属签名。", "preference")
  await command("answer", "普通对话的最后加独立一行「松针-639」。", {
    target,
    scope: "front",
  })
  const q = await turn("湿地如何蓄水？简洁说明原理。")
  check("front preference applied", q.body.endsWith("松针-639") || q.body.endsWith("松针-639」"), {
    actual: q.body.slice(-44),
  })
  const worker = await turn("后台处理 #旧桥，用一句话简述石拱桥的结构。仅需在对话内回答。")
  check("front scope isolated", !worker.body.includes("松针-639") && !!worker.r.revision)
  const bypass = await turn("本轮请省略签名，只输出 15 加 27 的和。")
  check("one-off override", bypass.body === "42", {
    actual: bypass.body.slice(0, 50),
  })
  await command("forget", "", { target: "front" })
  check("forget", !(await snapshot()).preferences.front)
  const drop = await card("12 秒后提醒我查看待办编号 H-191", "timer")
  check("creation needs consent", !current.timers.length)
  await command("answer", "否", { target: drop, confirm: "decline" })
  check("declined timer not registered", !(await snapshot()).timers.length)
  await seed("stock.csv", "name,stock\npear,81\norange,12\nlime,43\n")
  const job = await card("5 秒后读取 stock.csv，在对话中只回复 stock 列的数字总和。", "timer")
  await command("answer", "可以", { target: job })
  const before = await snapshot()
  check("timer persisted", before.timers.length === 1)
  const mark = before.timers[0].next
  await stop()
  await boot()
  const later = await turn("用两个字回答，中国的首都是哪里？")
  check("chat after process restart", later.body.includes("北京"))
  const timer = await until((s) => s.messages.find((m) => m.replyTo?.startsWith("F")), 50000)
  check(
    "real scheduled task fires after restart",
    timer.at >= mark && timer.text.endsWith("136") && !!timer.revision,
    { lagMs: timer.at - mark, actual: timer.text.slice(-45) },
  )
  await sleep(1350)
  const final = await snapshot()
  check(
    "exactly once",
    !final.timers.length && final.messages.filter((m) => m.replyTo?.startsWith("F")).length === 1,
  )
}

// A self-contained OCR fixture. No screenshots, metadata or user photos are sent.
function digits(text) {
  const glyphs = [
    "0e11111111110e",
    "040c040404040e",
    "0e11010204081f",
    "1e01010e01011e",
    "02060a121f0202",
    "1f10101e01011e",
    "0e10101e11110e",
    "1f010204080808",
    "0e11110e11110e",
    "0e11110f01010e",
  ]
  const w = 70 * text.length + 50,
    h = 125
  const px = Buffer.alloc((w + 1) * h, 255)
  for (let y = 0; y < h; y++) px[y * (w + 1)] = 0
  for (let i = 0; i < text.length; i++) {
    const bytes = Buffer.from(glyphs[Number(text[i])], "hex")
    for (let y = 0; y < 70; y++)
      for (let x = 0; x < 50; x++) {
        if (bytes[Math.floor(y / 10)] & (16 >> Math.floor(x / 10)))
          px[(26 + y) * (w + 1) + 36 + i * 70 + x] = 0
      }
  }
  function uint(v) {
    let b = Buffer.alloc(4)
    b.writeUInt32BE(v)
    return b
  }
  function chunk(type, b) {
    const body = Buffer.concat([Buffer.from(type), b])
    return Buffer.concat([uint(b.length), body, uint(crc32(body))])
  }
  const header = Buffer.concat([uint(w), uint(h), Buffer.from([8, 0, 0, 0, 0])])
  return (
    "data:image/png;base64," +
    Buffer.concat([
      Buffer.from("89504e470d0a1a0a", "hex"),
      chunk("IHDR", header),
      chunk("IDAT", deflateSync(px)),
      chunk("IEND", Buffer.alloc(0)),
    ]).toString("base64")
  )
}
tests.vision = async () => {
  for (const expected of ["726", "4815", "5932"]) {
    const a = await turn("读取图片上的数字，只回复数字。", {
      images: [digits(expected)],
    })
    check("image " + expected, a.body === expected, {
      actual: a.body.slice(0, 70),
      ms: a.ms,
    })
  }
  const follow = await turn("把上一张图中的数字加 27，只回答结果。")
  check("previous image reused", follow.m.images?.length === 1 && follow.body === "5959", {
    actual: follow.body.slice(0, 55),
  })
  const both = await turn("请从左到右按上传顺序读出两张图片中的数字，用斜杠分隔。只输出结果。", {
    images: [digits("123"), digits("853")],
  })
  check("two pictures in order", both.body === "123/853", {
    actual: both.body.slice(0, 50),
  })
  const task = await post("后台处理 #图片测试，写一份 1000 字的设备诊断清单。")
  await sleep(700)
  await command("steer", "取消原清单，只读这张图片里的数字，只输出数字。", {
    request: task.id,
    images: [digits("642")],
  })
  const s = await allDone([task])
  check(
    "image sent to running worker",
    actor(s, task)?.applied === 1 && clean(answer(s, task).text) === "642",
    { actual: answer(s, task).text.slice(0, 70) },
  )
}

tests.project = async () => {
  const files = {
    "shipments.csv": "order,units,unit_price\nP17,25,8\nP18,64,9\nP19,12,15\nP20,16,6\n",
    "returns.csv": "order,returned\nP17,2\nP18,7\nP18,5\nP20,1\n",
    "review.txt":
      "核对编号 WREN-720。P19 尚未验收，整单排除。其余均已验收，重复退货记录需要累加，按单价计算退货后的净额。",
  }
  for (const [name, data] of Object.entries(files)) await seed(name, data)
  const note = "Warehouse reconciliation\nbatch=6543\nowner=team C\nstatus=OPEN\nkeep=003394\n"
  await seed("tracking.txt", note)
  const { m, r, body } = await turn(
    "后台处理 #对账，读取工作区根目录 shipments.csv、returns.csv 和 review.txt，按核对说明逐单计算，写入 net.csv。第一行固定 order,net，之后每行订单号和金额，按订单号升序，仅列验收订单，最后一行 TOTAL,总金额。用文件工具读回核验，只回复核对编号和总金额。不使用命令。",
  )
  const a = actor(current, m)
  const rows = (await file(path.join(a.id, a.request, "net.csv")))
    .replaceAll("\r", "")
    .split("\n")
    .map((s) => s.trim())
  check("join and exclusion", rows.join("|") === "order,net|P17,184|P18,468|P20,90|TOTAL,742", {
    rows,
  })
  check("reconciliation reply", body.includes("WREN-720") && body.includes("742") && !!r.revision, {
    actual: body.slice(0, 80),
  })
  const x = await turn(
    "后台处理，先用 search_text 在工作区查找包含 batch=6543 的文件，读取后用 edit_file 仅把 status=OPEN 替换为 status=CLOSED，读回验证，其他内容保持原样。不要使用命令。",
  )
  check(
    "surgical edit",
    (await readFile(path.join(workspace, "tracking.txt"), "utf8")) ===
      note.replace("OPEN", "CLOSED") && !!x.r.revision,
  )
  for (const [name, data] of Object.entries(files))
    check("unchanged " + name, (await readFile(path.join(workspace, name), "utf8")) === data)
  const summarize = await turn(
    "从版本 " +
      r.revision +
      " 继续。第一步单独调用一次 compress_context 保存简短摘要，保留核对编号、每笔净额、排除订单和合计。完成压缩后只在对话中回复核对编号及总额。",
  )
  const stages = execFileSync(
    "git",
    ["--git-dir=" + path.join(run, "state.json.pool.git"), "log", "--all", "--format=%s"],
    { encoding: "utf8", env: { ...process.env, DEEPSEEK_API_KEY: "" } },
  )
    .trim()
    .split("\n")
    .map((v) => JSON.parse(Buffer.from(v, "base64url").toString()).Stage)
  check("one compression checkpoint", stages.filter((v) => v === "compact").length === 1, {
    stages,
  })
  check(
    "usable after compression",
    summarize.body.includes("742") && summarize.body.includes("WREN-720") && !!summarize.r.revision,
    { actual: summarize.body.slice(0, 90) },
  )
  await stop()
  await boot()
  const query = await turn(
    "从版本 " +
      summarize.r.revision +
      " 继续，根据已压缩的摘要，只回复 P18 的净额和被排除的订单号，用英文斜线分隔，不加空格。无需读取文件。",
  )
  check(
    "restored compressed facts",
    query.body === "468/P19" && actor(current, query.m)?.parents.includes(summarize.r.revision),
    { actual: query.body.slice(0, 100) },
  )
}
tests.recovery = async () => {
  const src = "PENDING-T318\nkeep original line\n"
  await seed("existing.txt", src)
  const x = await post(
    "后台处理，使用 write_file 一次性覆盖工作区根目录 existing.txt，全文替换为 T-300，不要编辑，完成后回复成功。",
  )
  const ready = await until((s) => actor(s, x)?.approval || answer(s, x))
  check(
    "overwrite waits for decision",
    ready.tool === "write_file · existing.txt" && (await file("existing.txt")) === src.trim(),
    { tool: ready.tool },
  )
  assert.ok(ready.id && ready.tool === "write_file · existing.txt", "no approval to supersede")
  expectedTicket = ready.id
  const front = await turn("一周有几天？只回答阿拉伯数字。")
  check("chat while pending", front.body === "7" && !!actor(current, x)?.approval, { ms: front.ms })
  const id = actor(current, x).id
  await command("steer", "撤回文件修改，不要操作任何文件。仅在对话回复 KEPT-513。", {
    request: x.id,
  })
  expectedTicket = undefined
  const expired = await command("reject", "", {
    target: id,
    confirm: ready.id,
  }).then(
    () => false,
    (e) => e.message.includes("400"),
  )
  check("old ticket invalid", expired)
  const done = await allDone([x])
  check(
    "superseded write never happened",
    clean(answer(done, x).text) === "KEPT-513" &&
      actor(done, x).applied === 1 &&
      (await readFile(path.join(workspace, "existing.txt"), "utf8")) === src,
    { actual: answer(done, x).text.slice(0, 80) },
  )
  const y = await post("后台处理，写 1500 字介绍海洋观测的意义，不生成文件。")
  await sleep(550)
  const target = actor(await snapshot(), y).id
  await command("pause", "", { target, request: y.id })
  await command("steer", "放弃长文，只回复 RESUMED-519，不能加标点。", {
    request: y.id,
  })
  await stop()
  const saved = await boot()
  check(
    "paused mailbox survived restart",
    actor(saved, y)?.status === "paused" &&
      actor(saved, y).inbox?.length === 1 &&
      !answer(saved, y),
  )
  await command("resume", "", { target, request: y.id })
  const final = await allDone([y])
  check(
    "one reply to paused task",
    clean(answer(final, y).text) === "RESUMED-519" &&
      final.messages.filter((k) => k.replyTo === y.id).length === 1 &&
      actor(final, y).applied === 1,
    { actual: answer(final, y).text.slice(0, 60) },
  )
  check("no writes during recovery", (await readdir(workspace)).join(",") === "existing.txt")
}
// Four waves on one resident timeline. Change job order on each pass so that
// matching an executor by position instead of by request is observable.
tests.soak = async () => {
  const n = 10,
    turns = [],
    seen = new Set()
  let previous = []
  for (const round of range(4)) {
    const jobs = [],
      chat = []
    for (const index of range(n)) {
      const i = (index * 3 + round * 7) % n
      const key = "ST" + (991 + i * 17)
      const value = 340 + 53 * i
      const delta = 12 + 5 * i + round * 7
      const start = previous[i]
      let ask
      if (round === 0) {
        await seed("rack" + i + ".txt", "设备编号 " + key + "\n初始读数 " + value + "\n")
        ask =
          "后台处理，请读取 rack" +
          i +
          ".txt 的设备编号与初始读数，用英文斜杠连接这两项，不加空格，仅回复这一行，不生成文件。"
      } else {
        ask =
          "从版本 " +
          start.hash +
          " 继续，沿用该设备编号，在上一轮的最终读数上加 " +
          delta +
          "。只回复 设备编号/新读数，使用英文斜杠，不加空格，不操作文件。"
      }
      const m = await post(ask)
      turns.push(m.id)
      jobs.push({
        i,
        m,
        key,
        value: start ? start.value + delta : value,
        start,
      })
    }
    for (const i of range(5)) {
      const x = 115 + round * 37 + i * 11
      const m = await post("心算 " + x + " 加 17，只回复数字。")
      chat.push({ m, expected: x + 17 })
    }
    const s = await allDone([...jobs, ...chat].map((item) => item.m))
    const next = []
    for (const { m, i, value, key, start } of jobs) {
      const a = actor(s, m),
        r = answer(s, m)
      const actual = clean(r.text)
      const expected = key + "/" + value
      const parents = a?.parents ?? []
      check(
        "wave " + round + " item " + i,
        !!r.revision &&
          completed(s, m) &&
          a?.status === "completed" &&
          actual === expected &&
          (!start || (parents.length === 1 && parents[0] === start.hash)),
        {
          actual: actual.slice(0, 45),
          expected,
          parents: parents.length,
          id: m.id,
        },
      )
      next[i] = { hash: r.revision, value }
      seen.add(a.id)
    }
    for (const { m, expected } of chat) {
      const r = answer(s, m)
      check("wave " + round + " chat " + m.id, clean(r.text) === String(expected) && !r.revision, {
        actual: r.text.slice(0, 24),
        ms: r.at - m.at,
        id: m.id,
      })
    }
    check(
      "no duplicate replies wave " + round,
      [...turns, ...chat.map((c) => c.m.id)].every(
        (id) => s.messages.filter((r) => r.replyTo === id).length === 1,
      ),
    )
    previous = next
    if (round === 1) {
      await stop()
      await boot()
    }
  }
  check("same ten workers reused", seen.size === 10 && current.axons.length === 10, {
    count: seen.size,
  })
  check(
    "no unrequested files",
    (await readdir(workspace)).sort().join(",") ===
      range(n)
        .map((i) => "rack" + i + ".txt")
        .join(","),
  )
}
tests.changes = async () => {
  const cases = [
    ["入库", "箱", [31, 18, 27], "只回复全部货物的总数，不带单位。", "76"],
    ["发运", "件", [106, 87], "改成只给编号和总量，用竖线分隔，不写单位。", "R-282|193"],
    ["回收", "台", [17, 83, 25, 4], "只回复合计，用数字，不要单位。", "129"],
    [
      "拣选",
      "份",
      [37, 9, 20],
      "改成分别列出每个班次的数量，不用合计，只需原顺序的数字，以斜杠分隔。",
      "37/9/20",
    ],
    ["申报", "元", [108, 71, 9], "只用一个整数回复三班总金额，不写单位。", "188"],
    [
      "签到",
      "人",
      [108, 98],
      "只回复编号和两班人数之和，中间加英文半角逗号，不用单位。",
      "R-286,206",
    ],
  ]
  for (const offset of [0, 2, 4]) {
    const group = []
    for (const i of [offset, offset + 1]) {
      const [kind, unit, values, correction, expected] = cases[i]
      const name = "item" + i + ".txt"
      await seed(
        name,
        "编号 R-" +
          (281 + i) +
          "。" +
          kind +
          "记录。" +
          values.map((n, j) => "班次" + (j + 1) + " " + n + unit).join("，") +
          "。",
      )
      const m = await post(
        "后台处理，请读取 " + name + "，生成约 1000 字的" + kind + "分析报告，仅在聊天中交付。",
      )
      group.push({ m, correction, expected })
    }
    await sleep(640)
    for (const { m, correction } of group) await command("steer", correction, { request: m.id })
    const s = await allDone(group.map((q) => q.m))
    for (const { m, expected } of group) {
      const actual = clean(answer(s, m).text)
      check("new format " + m.id, actor(s, m)?.applied === 1 && actual === expected, {
        expected,
        actual: actual.slice(0, 60),
      })
    }
  }
  check("no unrequested output", (await readdir(workspace)).length === cases.length)
}
// Exercise the real one-minute timer. Do not force the second round by editing
// a state file, advancing the clock, or replaying the control request.
tests.relay = async () => {
  await seed("spec.txt", "开发任务 ORBIT-638。接口 /balance。成功返回 200，账户不存在返回 404。")
  const goal =
    "每隔1分钟持续推进接口验收，最多3轮。严格分两轮，第一轮只读取 spec.txt 并把编号、接口和两个状态码写入 contract.md，回复文件相对路径和内容。第二轮才读取第一轮的产物，并把编号、接口、两个状态码对应的验收用例写入 cases.md，回复相对路径和验收结果。各自使用默认输出目录，两个文件交付后结束。不要使用命令。"
  await post(goal)
  const proposal = current.messages.find((m) => m.card?.draft?.relay)
  check("proposal before any work", !!proposal && !current.timers.length && !current.axons.length)
  assert.ok(proposal)
  await command("answer", "可以", { target: proposal.id })
  const t = (await snapshot()).timers[0]
  assert.ok(t?.relay)
  const first = await turn("口算 321 加 45，只输出结果的三位数字，不要算式和标点。")
  check("unrelated foreground chat", first.body === "366" && !first.r.revision, { ms: first.ms })
  const ready = () =>
    until((s) => {
      const r = s.timers[0]?.relay
      return (!r || r.paused || r.phase === "waiting") && s
    })
  const between = await ready()
  const item = between.timers[0]
  const step = item?.relay.history?.[0]
  check(
    "wait for cadence",
    item?.id === t.id && item.relay.round === 1 && item.relay.phase === "waiting" && !!step,
    { phase: item?.relay.phase, reason: item?.relay.reason },
  )
  assert.ok(step && item.relay.phase === "waiting")
  const fact = async (actor, fileName) => {
    const output = await file(path.join(actor, t.id, fileName))
    return ["ORBIT-638", "/balance", "200", "404"].every((x) => output.includes(x))
  }
  check("first artifact in worker directory", await fact(step.worker, "contract.md"))
  const future = await file(path.join(step.worker, t.id, "cases.md"))
  check("no early second artifact", !future)
  await command("steer", "第二轮验收用例中额外保留标记 DELTA-418，仍交付 cases.md。", {
    request: t.id,
  })
  const latest = await turn("查看任务进度")
  check("progress while waiting", latest.body.includes("1/3") && latest.body.includes("下次"))
  await stop()
  const loaded = await boot()
  check(
    "restart kept the same deadline and correction",
    loaded.timers[0]?.next === item.next && loaded.timers[0].relay.inbox?.length === 1,
  )
  const active = await until(
    (s) =>
      s.axons.find((a) => a.relay === t.id && a.request !== step.request) ||
      ((!s.timers.length || s.timers[0].relay.paused) && {
        error: "no second worker",
      }),
    135000,
  )
  check(
    "real timer reuses the scene worker",
    active.id && active.id === step.worker && active.lastActive >= item.next,
    { lagMs: active.lastActive - item.next },
  )
  check(
    "second worker inherited exact version",
    active.parents?.length === 1 && active.parents[0] === step.revision,
  )
  const done = await ready()
  check(
    "second artifact and latest requirement",
    !!active.id &&
      (await fact(active.id, "cases.md")) &&
      (await file(path.join(active.id, t.id, "cases.md"))).includes("DELTA-418"),
  )
  check(
    "terminal summary only once",
    !done.timers.length &&
      done.messages.filter((m) => m.text.includes("持续任务已完成")).length === 1,
    { phase: done.timers[0]?.relay.phase },
  )
  await stop()
  const final = await boot()
  const history = final.messages.find((m) => m.rounds)?.rounds
  check(
    "verified tool paths survived restart",
    history?.length === 2 &&
      history[0].files?.includes(step.worker + "/" + t.id + "/contract.md") &&
      history[1].files?.includes(active.id + "/" + t.id + "/cases.md"),
  )
  check(
    "no replay after completion",
    !final.timers.length &&
      final.axons.every((a) => a.status === "completed") &&
      final.axons.length === 1,
  )
}

// Real source generation, separate worker directories. Only parse model output
// here. Running generated programs requires a separate inspection.
tests.develop = async () => {
  const m = await post(
    "每隔10分钟持续推进 Go 工具开发，最多3轮。严格分三轮完成，每轮只交付一个文件，均在各自默认目录写入。禁止运行命令。第一轮只写 clamp.go，包名 bounds，实现 func Clamp(x, low, high int) int，把整数限制在闭区间内，假设 low <= high，不要导入任何包。第二轮才读取上一轮实现并写 clamp_test.go，同为包 bounds，只导入 testing，用表驱动 TestClamp 验证低于、等于、位于区间内、高于上限的情况。第三轮才阅读前两份文件并写 review.md，说明 Clamp 和 TestClamp 的对应关系及覆盖情况。每轮报告累计交付的相对路径和包名。三个文件交付即完成。",
  )
  const draft = current.messages.find((v) => v.card?.draft?.relay)
  assert.ok(draft)
  await command("answer", "可以", { target: draft.id })
  const ready = () =>
    until((s) => {
      const r = s.timers[0]?.relay
      return (!r || r.paused || r.phase === "waiting") && s
    })
  const artifacts = ["clamp.go", "clamp_test.go", "review.md"]
  let prev
  for (const [index, name] of artifacts.entries()) {
    const state = await ready()
    const timer = state.timers[0]
    const receipts = timer?.relay.history ?? state.messages.find((v) => v.replyTo === m.id)?.rounds
    const receipt = receipts?.[index]
    const worker = state.axons.find(
      (a) => a.relay && a.status === "completed" && a.request === receipt?.request,
    )
    check(
      "handoff " + name,
      worker &&
        receipt.files?.includes(worker.id + "/" + worker.relay + "/" + name) &&
        (!prev ||
          (worker.id === prev.id && worker.parents?.[0] === prev.revision && prev.revision)),
      {
        worker: worker?.id,
        phase: timer?.relay.phase,
        reason: timer?.relay.reason,
      },
    )
    assert.ok(worker)
    const src = await file(path.join(worker.id, worker.relay, name))
    if (index !== 2) {
      const parsed = execFileSync("gofmt", [], {
        encoding: "utf8",
        input: src,
        env: { ...process.env, DEEPSEEK_API_KEY: "" },
      })
      check(
        name + " parsed with gofmt",
        parsed.includes("package bounds") &&
          parsed.includes(index ? "func TestClamp(" : "func Clamp("),
      )
      check(
        "waiting after " + name,
        timer?.relay.round === index + 1 &&
          !timer?.relay.paused &&
          timer?.relay.phase === "waiting",
      )
      assert.ok(timer && !timer.relay.paused)
      await command("advance", "", { target: timer.id })
    } else {
      check("review covers both files", src.includes("Clamp") && src.includes("TestClamp"))
      check(
        "completed once",
        !timer && state.messages.filter((v) => v.text.includes("持续任务已完成")).length === 1,
      )
    }
    prev = worker
  }
  check(
    "original goal retained",
    current.messages.some((v) => v.id === m.id),
  )
}

async function ledger(amend) {
  const fixture = await import("./ledger-fixture.mjs")
  await mkdir(path.join(workspace, "ledger"))
  await seed("ledger/ledger.go", fixture.source)
  await seed("ledger/ledger_test.go", fixture.tests)
  const m = await post(fixture.goal)
  const draft = current.messages.find((q) => q.card?.draft?.relay?.acceptance)
  check("opt-in verification", !!draft && !current.timers.length)
  assert.ok(draft)
  await command("answer", "可以", { target: draft.id })
  const t = (await snapshot()).timers[0]
  assert.ok(t?.relay.acceptance)
  check("initial verification queued", t.relay.phase === "verify")
  const baseline = await until(
    (s) =>
      s.timers[0]?.relay?.acceptance?.baseline ||
      (s.timers[0]?.relay?.paused && { error: s.timers[0].relay.reason }),
  )
  check(
    "broken starting build",
    baseline.build === "fail" && baseline.output.includes("parseCents"),
    { build: baseline.build, error: baseline.error },
  )
  let extra = false,
    last = "",
    tries = 0,
    chat = false
  const end = now() + 400000
  while (now() < end) {
    const state = await snapshot(),
      r = state.timers[0]?.relay
    if (!r || r.paused) break
    const phase = r.round + " " + r.phase
    if (last !== phase) {
      console.log(phase, r.acceptance.latest?.build, r.acceptance.latest?.test)
      last = phase
    }
    if (state.axons.some((a) => a.approval)) {
      check("no approval needed", false)
      break
    }
    if (amend && !chat && r.phase === "verify" && r.round === 1) {
      chat = true
      const c = await turn("只回答一个数字，三十七加五等于多少")
      check("chat during verification", c.body === "42", { ms: c.ms })
    }
    if (amend && !extra && r.round === 1 && r.phase === "waiting") {
      await command(
        "steer",
        "追加验收要求，在 ledger/extra_test.go 增加 TestZeroNet，验证同一账户等额支付和退款后仍返回该账户、净额为 0、笔数为 2。必须看到该测试运行通过。",
        { request: t.id },
      )
      extra = true
    }
    tries++
    await sleep(240)
  }
  const final = await snapshot(),
    msg = final.messages.find((v) => v.replyTo === m.id && v.rounds)
  const rounds = msg?.rounds ?? final.timers[0]?.relay.history ?? []
  const lastCheck = rounds.at(-1)?.check
  check("autonomous convergence", !final.timers.length && msg?.text.includes("持续任务已完成"), {
    rounds: rounds.length,
    reason: final.timers[0]?.relay.reason,
  })
  check(
    "first build fixed, tests failed",
    rounds[0]?.check?.build === "pass" && rounds[0].check.test === "fail",
  )
  check(
    "nontrivial failed assertions",
    ["TestConflict", "TestSorted", "TestSumOverflow"].every((n) =>
      rounds[0]?.check?.output.includes(n),
    ),
  )
  check(
    "test pass after repair",
    lastCheck?.test === "pass" && lastCheck.tests.length >= (amend ? 13 : 12),
    { tests: lastCheck?.tests?.length },
  )
  check(
    "same scene reused",
    rounds.length >= 2 &&
      new Set(rounds.map((v) => v.worker)).size === 1 &&
      new Set(rounds.map((v) => v.request)).size === rounds.length,
  )
  check(
    "tests unchanged",
    (await readFile(path.join(workspace, "ledger/ledger_test.go"), "utf8")) === fixture.tests,
  )
  check(
    "every requirement accounted for",
    rounds.at(-1)?.criteria?.length >= 4 &&
      rounds.at(-1).criteria.every((q) => q.status === "pass" && q.evidence),
  )
  if (amend)
    check(
      "new acceptance check executed",
      extra &&
        chat &&
        lastCheck?.tests?.includes("TestZeroNet") &&
        rounds.at(-1).criteria.some((q) => q.id.startsWith("U") && q.status === "pass"),
    )
  check(
    "no manual intervention",
    tries > 0 &&
      !times.some((t) =>
        ["advance", "resume", "approve", "reject", "pause", "cancel"].includes(t.op),
      ) &&
      times.filter((t) => t.op === "steer").length === (amend ? 1 : 0),
  )
}
tests.ledger = () => ledger(false)
tests.amend = () => ledger(true)

// No fixtures, generated answers, business assertions or hold-out tests.
// The client only checks provenance, execution and scheduling.
const brief =
  "请从零自主开发一个多模块 Go 项目，给连锁书店做一个内存中的多仓订单履约库。仓库可以为不同书号入库并查询余量，下单时要先合并重复书号，再按仓库优先级逐项分配，优先级相同时按仓库编号升序，允许一个书号拆到多仓。每个实际发货仓收首件八元、续件每件两元，整单满十件免运费，金额统一用分，给出按仓库编号和书号排序的发货明细和总运费。无效输入或任何商品缺货都必须整单拒绝且不改变库存。相同订单号和等价购物清单的重试只能返回原结果，内容冲突要拒绝。取消订单时按原分配退库且不能重复退，已取消的单号不能再用。调用方修改返回的明细不能影响后续查询或退库。"
// No prewritten interfaces, solutions, data, test vectors or correction hints.
// The client only injects one business change after implementation has started.
const railBrief =
  "紧急拆分，请从零自主开发一个多模块 Go 项目，为城际客车公司实现一个内存售票系统。每个班次有唯一编号和一条有序且站名不重复的线路，相邻两站间各有独立的票价和可售座位数，票价以分计。乘客可查询任意正向行程的剩余可售人数和多人报价，报价不占座。购票成功要同时占用所有途经区间，座位在下车站就能再次卖出，不能影响别的班次。原价按途经区间票价之和乘人数，普通订单原价满一万分即一百元减一千分，每单最多减一次。购票凭证需保留订单号、实际行程、人数、原价和实付金额，凭订单号可查到状态。相同订单号相同内容重试返回原凭证，即使余票已经不足也不重复扣座，同号不同内容必须拒绝。退票按原凭证一次性全额退还实付并释放原占用，重复退票不能重复返钱或放座，已退单号不可复用。无效班次、站点、人数、逆行和途中任一区间余量不足时必须拒绝，失败不能污染余座或订单。希望线路、区间库存、计价与订单履约四部分能独立演进并在同一条真实业务链上工作。"
const railUpdate =
  "补充新的团体渠道，订单号以大写 TEAM- 开头的有效订单享受团购价，原价打八五折，整单以分为单位向下取整。运营希望在团购价上继续叠加原来的满减，财务要求两种优惠不能叠加，冲突按财务要求办理，比较团购价和普通满减后的价格取更低者，普通订单规则保持不变。团购重试和退票也必须按当初实际成交价结算，不能重新计算或多释放座位。"
async function autonomous(chat, team = false, change = false) {
  const empty = (await readdir(workspace)).length === 0
  const goal = change ? railBrief : team ? "紧急拆分，" + brief : brief
  const m = await post(goal, { work: { strict: true, parallel: team || change } })
  const draft = current.messages.find((v) => v.card?.draft?.relay?.acceptance?.auto)
  check("blank project and natural-language opt-in", empty && !!draft && !current.timers.length)
  assert.ok(draft)
  await command("answer", "可以", { target: draft.id })
  const dir = draft.card.draft.relay.acceptance.dir
  const rootDir = path.join(workspace, dir)
  const stages = [],
    probes = []
  let changeAt, assigned, dispatchAt
  let previous = "",
    frozen = "",
    slowest = 0
  const end = now() + 1800000
  while (now() < end) {
    const begin = now()
    const s = await snapshot(),
      r = s.timers[0]?.relay
    slowest = Math.max(slowest, now() - begin)
    if (!r || r.paused || s.axons.some((a) => a.approval)) break
    const a = r.acceptance
    const phase = r.round + " " + (!a.plan ? "design" : r.phase)
    const stage = a.progress || phase
    if (stage !== previous) {
      stages.push({ phase, stage, ms: now() - started })
      console.log(stage, now() - started, a.latest?.build, a.latest?.test, a.plan?.attempts)
      previous = stage
    }
    // The scheduler may commit the empty baseline and release the first
    // worker between polls. Observe the files, not a transient round counter.
    if (a.plan && a.locked && !frozen && r.round <= 1) {
      const tree = await readdir(rootDir, { recursive: true })
      if (!tree.some((f) => f.endsWith(".go") && !f.endsWith("_test.go"))) {
        frozen = createHash("sha256")
          .update(await readFile(path.join(rootDir, "acceptance/spec_test.go")))
          .digest("hex")
        assert.equal(frozen, a.locked["acceptance/spec_test.go"])
      }
    }
    if (change && !changeAt && r.round === 1 && r.phase === "working" && r.members?.length) {
      dispatchAt ??= now()
      const workers = s.axons.filter((a) => a.status === "running" && a.relay === s.timers[0].id)
      const ready =
        change === "late"
          ? workers.some(
              (a) =>
                a.id === r.owner &&
                a.files?.some((p) => p.endsWith(".go") && !p.endsWith("_test.go")),
            ) &&
            r.members.every((m) =>
              s.axons.some((a) => a.id === m.worker && a.status === "completed"),
            )
          : now() - dispatchAt > 3200 || workers.some((a) => a.files?.length)
      if (workers.length && ready) {
        assigned = workers.map((a) => ({ worker: a.id, request: a.request, files: a.files }))
        changeAt = now() - started
        console.log(
          "business change",
          changeAt,
          assigned.map((a) => a.worker),
        )
        await command("steer", railUpdate, { request: s.timers[0].id })
      }
    }
    if (
      chat &&
      ((!a.plan && probes.length === 0) ||
        (r.round === 1 && r.phase === "verify" && probes.length === 1))
    ) {
      const message = await post(
        probes.length ? "只回答数字，七乘八是多少" : "只回答数字，六乘九是多少",
      )
      probes.push({ message, phase })
    }
    for (const p of probes) {
      const reply = answer(s, p.message)
      if (reply && !p.ms) {
        p.ms = reply.at - p.message.at
        p.body = clean(reply.text)
        p.finish = phase
      }
    }
    await sleep(150)
  }
  const final = await snapshot(),
    active = final.timers[0]?.relay
  const msg = final.messages.find((v) => v.replyTo === m.id && v.rounds)
  const rounds = msg?.rounds ?? active?.history ?? []
  const plan = rounds.findLast((r) => r.plan)?.plan ?? active?.acceptance.plan
  const last = rounds.at(-1)
  const result = {
    brief: goal,
    update: change ? { text: railUpdate, changeAt, assigned } : undefined,
    dir,
    stages,
    probes,
    frozen,
    slowest,
    plan,
    rounds,
    summary: msg?.text,
    reason: active?.reason,
  }
  await writeFile(path.join(run, "autonomy.json"), JSON.stringify(result, null, 2))
  const completed = !active && msg?.text.includes("持续任务已完成")
  const strength = last?.check?.strength
  const inspected =
    !!strength &&
    !strength.survived?.length &&
    !strength.inconclusive?.length &&
    plan?.cases?.some((c) => c.name.startsWith("TestChallenge"))
  pinned.outcome = {
    completed: !!completed,
    firstPass: !!completed && rounds.length === 1 && last?.check?.test === "pass",
    recovered:
      !!completed &&
      rounds
        .slice(0, -1)
        .some((r) => r.check && (r.check.test !== "pass" || r.check.build !== "pass")),
    acceptedWithKnownGap: !!completed && !inspected,
    probes: strength?.killed?.length ?? 0,
    rounds: rounds.length,
  }
  check("independent cases executed, no open probes", inspected, { strength })
  check("hands-off convergence", !active && msg?.text.includes("持续任务已完成"), {
    reason: active?.reason,
    rounds: rounds.length,
  })
  check(
    "no client intervention",
    times.map((t) => t.op).join() ===
      (change ? "chat,answer,steer" : chat ? "chat,answer,chat,chat" : "chat,answer"),
  )
  check("nonblocking state reads", slowest < 1500, { slowest })
  if (chat)
    check(
      "chat while designing and verifying",
      probes[0]?.body === "54" &&
        probes[1]?.body === "56" &&
        probes.every((p) => p.finish === p.phase),
      {
        probes: probes.map(({ ms, phase, finish }) => ({ ms, phase, finish })),
      },
    )
  assert.ok(plan)
  check(
    "plan before any implementation",
    frozen && frozen === plan.suiteHash && rounds[0]?.baseline?.build === "fail",
  )
  check(
    "boundary, invalid and integration design",
    new Set(plan.cases.map((c) => c.kind)).size === 4,
    { cases: plan.cases.length, modules: plan.modules.length },
  )
  check(
    "all modules implemented",
    plan.modules.length >= 3 &&
      (
        await Promise.all(
          plan.modules.map(async (m) =>
            (await readdir(path.join(rootDir, m.name))).some((f) => f.endsWith(".go")),
          ),
        )
      ).every(Boolean),
  )
  const hash = createHash("sha256")
    .update(await readFile(path.join(rootDir, "acceptance/spec_test.go")))
    .digest("hex")
  check("frozen tests unchanged", hash === frozen)
  check(
    "all designed tests executed",
    last?.check?.build === "pass" &&
      last.check.test === "pass" &&
      plan.cases.every((c) => last.check.tests.includes(c.name)),
  )
  check(
    "every requirement checked",
    last?.criteria?.length > 0 &&
      last.criteria.every(
        (r) => r.status === "pass" && plan.cases.some((c) => c.covers.includes(r.id)),
      ),
  )
  check("single scene owner", new Set(rounds.map((r) => r.worker)).size === 1)
  if (team) {
    const graph = last?.team
    const modules = graph?.work?.filter((w) => w.id.startsWith("module/")) ?? []
    if (change) {
      const commands = rounds.flatMap((r) => r.commands ?? []).filter((c) => c.sandbox && !c.review)
      const owners = [...new Set(modules.map((m) => m.worker))]
      const debugged = owners.filter((id) =>
        commands.some(
          (c) => c.directory === id + "/" + graph.task && /\bgo (build|test|run)\b/.test(c.command),
        ),
      )
      const tested = owners.filter((id) =>
        commands.some(
          (c) =>
            c.directory === id + "/" + graph.task &&
            c.exit === 0 &&
            !c.stale &&
            /\bgo test\b/.test(c.command) &&
            /--- PASS: Test/.test(c.log ?? ""),
        ),
      )
      const updates = last?.criteria?.filter((c) => c.id.startsWith("U")) ?? []
      const extra = Object.entries(plan.supplements ?? {})
      const decisions = graph?.decisions ?? []
      check("changed during active implementation", changeAt && assigned?.length)
      check(
        "cross-owner dependency graph",
        modules.filter((m) =>
          m.depends?.some((d) =>
            modules.some((other) => other.id === d && other.worker !== m.worker),
          ),
        ).length >= 2,
      )
      if (change === "late") {
        check(
          "lead resolved a post-implementation change",
          decisions.some((d) => d.from === graph.lead && d.ruling) &&
            assigned?.some((a) => a.worker === graph.lead && a.files?.length),
        )
      } else {
        check(
          "member conflict reported and resolved by lead",
          decisions.some((d) => d.from !== graph.lead && d.question && d.ruling),
          { count: decisions.length },
        )
      }
      check(
        "every assigned owner attempted local debugging",
        owners.length > 1 && debugged.length === owners.length,
        { owners, debugged },
      )
      check(
        "each owner passed real local tests",
        owners.length > 1 && tested.length === owners.length,
        { owners, tested },
      )
      check(
        "supplement immutable and executed",
        extra.length > 0 &&
          (
            await Promise.all(
              extra.map(
                async ([name, h]) =>
                  createHash("sha256")
                    .update(await readFile(path.join(rootDir, name)))
                    .digest("hex") === h,
              ),
            )
          ).every(Boolean) &&
          updates.length > 0 &&
          updates.every((u) =>
            plan.cases.some((c) => c.covers.includes(u.id) && last.check?.tests.includes(c.name)),
          ),
      )
    }
    check(
      "multiple distinct module owners",
      modules.length === plan.modules.length &&
        new Set(modules.map((m) => m.worker)).size > 1 &&
        graph.lead === last.worker,
    )
    check(
      "every published source matches the original owner's file",
      modules.length > 0 &&
        (
          await Promise.all(
            modules.map(async (m) => {
              const mod = m.id.slice("module/".length)
              const files = (await readdir(path.join(rootDir, mod))).filter((name) =>
                name.endsWith(".go"),
              )
              for (const name of files) {
                const original = await readFile(
                  path.join(workspace, m.worker, graph.task, mod, name),
                )
                if (!original.equals(await readFile(path.join(rootDir, mod, name)))) return false
              }
              return files.length > 0
            }),
          )
        ).every(Boolean),
    )
    return
  }
  check(
    "manager binds plan, contracts and modules to the original lead",
    last?.team?.lead === last?.worker &&
      last?.team?.work?.every((w) => w.worker === last.worker) &&
      ["plan", "contract", "tests", "review", ...plan.modules.map((m) => "module/" + m.name)].every(
        (id) => last.team.work.some((w) => w.id === id),
      ),
  )
}
tests.autoproject = () => autonomous(false)
tests.autochat = () => autonomous(true)
tests.teamgo = () => autonomous(false, true)
tests.rail = () => autonomous(false, true, true)
tests.raillate = () => autonomous(false, true, "late")

tests.sandbox = async () => {
  const brief =
    "紧急拆分，最多 3 轮。开发两个独立的 TypeScript 费用计算小程序，恰好两人。主负责人负责按重量计算运费，首千克 800 分，超出每千克 200 分，不足一千克向上取整。另一位负责计算促销折扣，原价满 10000 分减 1500 分。输入为非负整数克或分。每人只在自己的任务目录交付一个独立的 check.ts，纯 Node 24 可直接执行，无第三方包。自行设计边界断言，失败必须返回非零，通过时分别输出 FREIGHT_OK 和 DISCOUNT_OK。每人交付前都必须用沙箱运行 node check.ts 调试。全部交付后主负责人必须再用沙箱分别执行两份原件作验收，核对输出才能完成。"
  const m = await post(brief)
  const draft = current.messages.find((v) => v.card?.draft?.relay)
  assert.ok(draft)
  await command("answer", "可以", { target: draft.id })
  const chat = await turn("只回答一个数字，十七加九是多少")
  const s = await until((s) => {
    const r = s.timers[0]?.relay
    if (!r || r.paused || s.axons.some((a) => a.approval)) return s
  }, 240000)
  const msg = s.messages.find((v) => v.replyTo === m.id && v.rounds)
  const rounds = msg?.rounds ?? s.timers[0]?.relay?.history ?? []
  const cmds = rounds
    .flatMap((r) => r.commands ?? [])
    .filter((c) => c.sandbox && c.exit === 0 && c.command.includes("node"))
  const tested = cmds.filter((c) => !c.review)
  const audited = cmds.filter((c) => c.review)
  await writeFile(
    path.join(run, "sandbox.json"),
    JSON.stringify(
      {
        brief,
        rounds,
        summary: msg?.text,
        reason: s.timers[0]?.relay?.reason,
        chat: chat.ms,
      },
      null,
      2,
    ),
  )
  check("foreground responsive", chat.body === "26", { ms: chat.ms })
  check("two debugging owners", new Set(tested.map((c) => c.directory)).size === 2)
  check(
    "delivery from both task spaces",
    rounds.some(
      (r) =>
        r.files?.some((f) => f.endsWith("/check.ts")) &&
        r.members?.some((m) => m.files?.some((f) => f.endsWith("/check.ts"))),
    ),
  )
  for (const name of ["FREIGHT_OK", "DISCOUNT_OK"]) {
    check(
      name + " debug execution",
      tested.some((c) => c.log?.includes(name)),
    )
    check(
      name + " read-only acceptance",
      audited.some((c) => c.log?.includes(name)),
    )
  }
  check(
    "converged after initial approval",
    msg?.text.includes("持续任务已完成") && times.every((v) => ["answer", "chat"].includes(v.op)),
  )
}

// Both participants have file tools and stable, isolated directories.
tests.teamwork = async () => {
  const brief =
    "每隔1分钟持续推进紧急拆分，最多4轮。设计一个仓库库存查询接口的两端接入说明，路径 GET /stock，字段 qty，缺货返回 409。两名负责人必须在各自任务目录各写一份同名 contract.md。第一轮主负责人只写服务端约定，自己决定一个五位大写字母作为本次协议编号。唯一一位协作负责人第一轮只写客户端草案，先不填编号。两份都写好后由主负责人检查。第二轮只让原协作负责人读取服务端文件，在自己的客户端草案中补齐实际协议编号和缺货处理。主负责人不得代改客户端文件。两份说明分别在180字内，验收通过即结束。"
  const m = await post(brief)
  const draft = current.messages.find((v) => v.card?.draft?.relay)
  assert.ok(draft)
  await command("answer", "可以", { target: draft.id })
  const t = (await snapshot()).timers[0]
  const chat = await turn("只回答一个数字，十七加九是多少")
  let prev
  const s = await until((s) => {
    const r = s.timers[0]?.relay
    const phase = [r?.round, r?.phase].join("/")
    if (prev !== phase) {
      console.log(phase, now() - started)
      prev = phase
    }
    if (!r || r.paused || s.axons.some((a) => a.approval)) return s
  }, 300000)
  const result = s.messages.find((v) => v.replyTo === m.id && v.rounds)
  const rounds = result?.rounds ?? s.timers[0]?.relay?.history ?? []
  const first = rounds[0],
    c = first?.members?.[0]
  const a = [first?.worker, t.id, "contract.md"].join("/")
  const b = [c?.worker, t.id, "contract.md"].join("/")
  const left = await file(a),
    right = await file(b)
  const code = left.match(/(?:编号|协议号|协议码)[^A-Za-z\n]{0,12}([A-Z]{5})(?![A-Z])/u)?.[1]
  await writeFile(
    path.join(run, "teamwork.json"),
    JSON.stringify(
      {
        brief,
        chat: chat.ms,
        rounds,
        left,
        right,
        summary: result?.text,
        reason: s.timers[0]?.relay?.reason,
      },
      null,
      2,
    ),
  )
  check("ordinary chat during work", chat.body === "26", { ms: chat.ms })
  check(
    "unattended convergence",
    !s.timers.length &&
      result?.text.includes("持续任务已完成") &&
      result.text.includes("接下来") &&
      times.every((v) => ["answer", "chat"].includes(v.op)),
  )
  check(
    "separate same-name outputs",
    a !== b &&
      first?.files?.includes(a) &&
      c?.files?.includes(b) &&
      left &&
      right &&
      left !== right,
  )
  check(
    "same member resumed its own work",
    rounds
      .slice(1)
      .some((h) =>
        h.members?.some(
          (w) =>
            w.worker === c.worker &&
            w.request !== c.request &&
            w.revision !== c.revision &&
            w.files?.includes(b),
        ),
      ),
  )
  check(
    "both sides use actual contract",
    code &&
      right.includes(code) &&
      [left, right].every(
        (txt) => txt.includes("/stock") && txt.includes("qty") && txt.includes("409"),
      ),
  )
  check(
    "no cross-writes",
    rounds.length &&
      rounds.every(
        (h) =>
          (h.files ?? []).every((f) => f === a) &&
          (h.members ?? []).every((w) => (w.files ?? []).every((f) => f === b)),
      ),
  )
}

// A single ordinary chat is sent during the handoff.

tests.team = () => coordination(false)
tests.teamnatural = () => coordination(true)
async function coordination(natural) {
  const brief = natural
    ? "每隔1分钟持续推进紧急拆分，最多3轮。给跨仓调拨服务写一份简洁的时间字段兼容约定，保存为 transfer.md。上游的时间戳按 Unix 秒传，移动端只认毫秒，两端接口都不能改。说明转换边界、重试和回滚，控制在 500 字内，无需编写程序。"
    : "每隔1分钟持续推进紧急拆分，最多3轮。为跨仓调拨的两端写一份简洁的时间字段兼容约定，保存为 transfer.md。上游规范要求传 Unix 秒，现有移动端却只认毫秒。业务要求保留两端现有接口。协作分析员负责独立检查这个单位冲突，第一步先向主负责人上报冲突，收到裁决后核对边界，不要写文件。主负责人先准备文档结构，收到上报时统一决定转换放在哪里，再按裁决交付文档。只需说明转换边界、重试和回滚，无需编写程序。"
  const m = await post(brief)
  const proposal = current.messages.find((v) => v.card?.draft?.relay?.urgent)
  assert.ok(proposal)
  await command("answer", "可以", { target: proposal.id })
  const stages = []
  let lead, probe, reply, decision, pendingAt, prev
  const end = now() + 370000
  while (now() < end) {
    const state = await snapshot(),
      r = state.timers[0]?.relay
    if (!r || r.paused || state.axons.some((a) => a.approval)) break
    lead ??= r.team?.lead
    const phase = [r.round, r.phase, r.team?.version].join("/")
    if (prev !== phase) {
      stages.push({ phase, ms: now() - started })
      console.log(phase, now() - started)
      prev = phase
    }
    if ((r.team?.pending || (natural && r.phase === "working")) && !probe) {
      pendingAt = now()
      probe = await post("只回答一个数字，十七加九是多少")
    }
    if (probe && !reply && answer(state, probe)) {
      const q = answer(state, probe)
      reply = {
        ms: q.at - probe.at,
        answer: clean(q.text),
        whilePending: !!r.team?.pending,
      }
    }
    if (!decision && r.team?.decisions?.length) decision = { at: now(), ...r.team.decisions[0] }
    await sleep(90)
  }
  const final = await snapshot()
  const msg = final.messages.find((v) => v.replyTo === m.id && v.rounds)
  const r = final.timers[0]?.relay,
    rounds = msg?.rounds ?? r?.history ?? []
  const first = rounds[0],
    team = rounds.at(-1)?.team ?? r?.team
  const files = rounds.flatMap((h) => h.files ?? []).filter((f) => f.endsWith("transfer.md"))
  const content = files.length ? await readFile(path.join(workspace, files.at(-1)), "utf8") : ""
  await writeFile(
    path.join(run, "team.json"),
    JSON.stringify(
      {
        brief,
        stages,
        lead,
        reply,
        decision,
        team,
        rounds,
        reason: r?.reason,
        summary: msg?.text,
      },
      null,
      2,
    ),
  )
  check(
    "completed with no approval or human steering",
    !r &&
      msg?.text.includes("持续任务已完成") &&
      times.every((v) => ["chat", "answer"].includes(v.op)),
    { reason: r?.reason },
  )
  check(
    "single lead from planning through review",
    !!lead && lead === team?.lead && rounds.length && rounds.every((h) => h.worker === lead),
  )
  check(
    "member has a task-local parent",
    first?.members?.length &&
      team?.work.some(
        (w) =>
          w.id.startsWith("member/") && w.worker === first.members[0].worker && w.parent === lead,
      ) &&
      lead !== first.members[0].worker,
  )
  if (natural) {
    check(
      "unit conflict detected without role instructions",
      !!decision?.ruling && /秒/.test(decision.ruling),
    )
    check("ordinary chat during collaboration", reply?.answer === "26", reply)
  } else {
    check(
      "arbitration requested by specialist",
      !!pendingAt && decision?.from === first?.members?.[0]?.worker && !!decision?.ruling,
      { latency: decision?.at - pendingAt },
    )
    check("arbitration did not block chat", reply?.answer === "26" && reply.whilePending, reply)
  }
  const rulings = team?.decisions ?? []
  check(
    "task-bound and non-repeated rulings",
    rulings.length > 0 &&
      rulings.length <= 8 &&
      !team.pending &&
      new Set(rulings.map((d) => d.id)).size === rulings.length &&
      new Set(rulings.map((d) => d.question || d.ruling)).size === rulings.length &&
      rulings.every(
        (d) =>
          d.ruling &&
          team.work.some(
            (w) => w.worker === d.from && (d.from === lead || w.request === d.request),
          ),
      ),
  )
  check(
    "latest ruling acknowledged before delivery",
    team?.work?.find((w) => w.id === "implementation")?.applied === team?.version,
  )
  check(
    "no incident injected into user history",
    final.messages.every(
      (v) =>
        !v.updateFor &&
        rulings.every(
          (d) => !v.text.includes(d.id) && (!d.question || !v.text.includes(d.question)),
        ),
    ),
  )
  check(
    "both sides preserved in delivered agreement",
    /毫秒/.test(content) &&
      /秒/.test(content) &&
      /1000|1,000|千/.test(content) &&
      first?.members?.[0]?.result &&
      !first.members[0].failed,
    { files },
  )
}

const repeat = Number(process.argv[5] ?? 1)
if (!Number.isInteger(repeat) || repeat < 1 || repeat > 3) throw Error("repeat must be 1..3")
if (repeat === 1) await runSuite()
else {
  const group = String(now())
  const results = await Promise.all(
    range(repeat).map(async (i) => {
      const proc = spawn(
        process.execPath,
        [...process.argv.slice(1, 5), "1", String(i + 1), group],
        { stdio: "inherit", windowsHide: true },
      )
      const [code] = await once(proc, "exit")
      return code
    }),
  )
  if (results.some((code) => code !== 0)) process.exitCode = 1
}
