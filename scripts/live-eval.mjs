// Opt-in paid integration tests. Never connect to the user's running instance.
import { crc32, deflateSync } from "node:zlib"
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
const root = path.join(repo, ".local", "api-lab")
const executable = path.join(root, process.platform === "win32" ? "rhyax-test.exe" : "rhyax-test")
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
  s.messages ??= []
  s.axons ??= []
  s.timers ??= []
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
      check("unexpected approval " + a.request, false, { tool: a.approval.tool })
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
  child = spawn(
    executable,
    ["-port", String(port), "-workspace", workspace, "-state", path.join(run, "state.json")],
    { cwd: repo, windowsHide: true, env, stdio: ["ignore", "ignore", "inherit"] },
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
    const actual = await file(path.join(a.id, name))
    const files = await readdir(path.join(workspace, a.id)).catch(() => [])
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
  check("latest instruction wins", current.body === "85", { actual: current.body.slice(0, 60) })
  const quoted = await turn("把上一条回答的数字加 21，只回答结果。")
  check("refers to prior answer", quoted.body === "106", { actual: quoted.body.slice(0, 60) })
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
  const outputs = await readdir(workspace, { recursive: true, withFileTypes: true })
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
    path.join(workspace, actor(current, reply.m).id, "salamander.txt"),
    "utf8",
  )
  check("foreground to file verbatim", content === q.r.text, { actual: content.slice(0, 80) })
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
  await command("answer", "普通对话的最后加独立一行「松针-639」。", { target, scope: "front" })
  const q = await turn("湿地如何蓄水？简洁说明原理。")
  check("front preference applied", q.body.endsWith("松针-639") || q.body.endsWith("松针-639」"), {
    actual: q.body.slice(-44),
  })
  const worker = await turn("后台处理 #旧桥，用一句话简述石拱桥的结构。仅需在对话内回答。")
  check("front scope isolated", !worker.body.includes("松针-639") && !!worker.r.revision)
  const bypass = await turn("本轮请省略签名，只输出 15 加 27 的和。")
  check("one-off override", bypass.body === "42", { actual: bypass.body.slice(0, 50) })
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
    const a = await turn("读取图片上的数字，只回复数字。", { images: [digits(expected)] })
    check("image " + expected, a.body === expected, { actual: a.body.slice(0, 70), ms: a.ms })
  }
  const follow = await turn("把上一张图中的数字加 27，只回答结果。")
  check("previous image reused", follow.m.images?.length === 1 && follow.body === "5959", {
    actual: follow.body.slice(0, 55),
  })
  const both = await turn("请从左到右按上传顺序读出两张图片中的数字，用斜杠分隔。只输出结果。", {
    images: [digits("123"), digits("853")],
  })
  check("two pictures in order", both.body === "123/853", { actual: both.body.slice(0, 50) })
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
  const rows = (await file(path.join(a.id, "net.csv")))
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
  const expired = await command("reject", "", { target: id, confirm: ready.id }).then(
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
  await command("steer", "放弃长文，只回复 RESUMED-519，不能加标点。", { request: y.id })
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
      jobs.push({ i, m, key, value: start ? start.value + delta : value, start })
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
        { actual: actual.slice(0, 45), expected, parents: parents.length, id: m.id },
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
    ["签到", "人", [108, 98], "只回复编号和两班人数之和，中间加英文半角逗号，不用单位。", "R-286,206"],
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
await runSuite()
