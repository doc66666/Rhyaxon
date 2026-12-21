// Offline only. Read the lab's Git checkpoints and usage, never emit prompts,
// file contents, tool arguments, project paths or provider credentials.
import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { readFileSync } from "node:fs"
import { basename, join, resolve } from "node:path"
import { pathToFileURL } from "node:url"

const hash = text => createHash("sha256").update(text).digest("hex")
const json = file => JSON.parse(readFileSync(file, "utf8"))
const sum = (rows, key) => rows.reduce((s, row) => s + (row[key] ?? 0), 0)
const percent = (n, d) => d ? Math.round(10000 * n / d) / 100 : null

function checkpoints(dir) {
  const git = (args, input) => execFileSync("git", ["-C", join(dir, "state.json.pool.git"), ...args],
    {input, maxBuffer: 128 << 20, windowsHide: true})
  const list = git(["log", "--all", "--topo-order", "--reverse", "--format=%H%x09%P%x09%s"]).toString().trim()
  if (!list) return []
  const metas = list.split("\n").map(line => {
    const [id, parents, encoded] = line.split("\t")
    return {id, parents: parents.split(" ").filter(Boolean), ...JSON.parse(Buffer.from(encoded, "base64url"))}
  })
  const raw = git(["cat-file", "--batch"], metas.map(m => m.id + ":context.json\n").join(""))
  let pos = 0
  return metas.map(meta => {
    const end = raw.indexOf(10, pos)
    const header = raw.toString("ascii", pos, end).match(/^[0-9a-f]+ blob (\d+)$/)
    if (!header) throw new Error("Missing checkpoint")
    pos = end + 1 + Number(header[1]) + 1
    return {...meta, blocks: JSON.parse(raw.subarray(end + 1, pos - 1))}
  })
}

// A module path may be relative to the worker, the task mount or the
// published snapshot. Only collapse known owner/task/module combinations.
// Equal pages seen by separate workers can reflect legitimate dependencies.
function logicalPath(report) {
  const paths = new Map()
  for (const round of report.rounds ?? []) {
    const team = round.team
    for (const m of team?.work ?? []) {
      if (!m.id?.startsWith("module/") || !m.worker || !team.task) continue
      const mod = m.id.slice(7)
      paths.set(m.worker + "/" + team.task + "/" + mod + "/", mod + "/")
      if (report.dir) paths.set(report.dir + "/" + mod + "/", mod + "/")
    }
  }
  return path => {
    const name = path.replaceAll("\\", "/").replace(/^\.\//, "")
    for (const [prefix, module] of paths) {
      if (name.startsWith(prefix)) return module + name.slice(prefix.length)
    }
    return name
  }
}

export function reads(checkpoints, report) {
  let reads = 0, repeated = 0, across = 0, compactions = 0, merges = 0, parentsUsed = 0, failed = 0, repeatedBytes = 0
  const runs = new Map()
  const normalize = report && logicalPath(report)
  const perRun = new Set(), perActor = new Set(), perTask = new Set()
  for (const {Run, Actor, Stage, blocks, parents = []} of checkpoints) {
    if (!runs.has(Run)) runs.set(Run, {seen: new Set(), results: new Map(), epoch: 0})
    const run = runs.get(Run)
    if (Stage === "start" && parents.length) parentsUsed++
    if (Stage === "start" && parents.length > 1) merges++
    if (Stage === "compact") {
      compactions++
      run.epoch++
    }
    for (const b of blocks) {
      // A tool event can appear in many commits and be inherited by another
      // invocation. Only its original body is comparable, never a preview.
      if (!b.ID.startsWith(Run + "-") || run.seen.has(b.ID) || !b.Body) continue
      run.seen.add(b.ID)
      const label = b.Text.split(" · ", 1)[0]
      if (label.startsWith("read_file 失败")) {
        failed++
        continue
      }
      if (!label.startsWith("read_file ")) continue
      reads++
      const digest = hash(b.Body)
      const key = label + "\0" + digest
      if (normalize) {
        const logical = normalize(label.slice("read_file ".length)) + "\0" + digest
        perRun.add(Run + "\0" + logical)
        perActor.add((Actor ?? Run) + "\0" + logical)
        perTask.add(logical)
      }
      if (run.results.has(key)) {
        repeated++
        repeatedBytes += Buffer.byteLength(b.Body)
        if (run.results.get(key) < run.epoch) across++
      }
      run.results.set(key, run.epoch)
    }
  }
  const counts = {runs: runs.size, parentsUsed, merges, compactions, reads, failed, repeated, across, repeatedBytes}
  if (normalize) Object.assign(counts, {repeatByRun: reads - perRun.size, repeatByActor: reads - perActor.size,
    repeatByTask: reads - perTask.size})
  return counts
}

// Compare the same actor at a particular invocation on two lab copies.
// Never combine an interactive recovery with the initial completion rate.
export function actorReads(dir, actor, invocation = 0) {
  const own = checkpoints(dir).filter(row => row.Actor === actor)
  const selected = own.filter(row => row.Stage === "start").sort((a,b) => a.Time - b.Time)[invocation]
  if (!selected) throw new Error("Missing invocation")
  return reads(own.filter(row => row.Run === selected.Run))
}

// Inspect actual Git edges and the prompt-visible blocks saved before a
// worker's first inference. Repeated receipts for a waiting lead are not runs.
export function lineage(commits, rounds) {
  const byID = new Map(commits.map(c => [c.id, c]))
  const byRun = new Map(commits.filter(c => c.Stage === "start").map(c => [c.Run, c]))
  const last = new Map(), tasks = []
  for (const [index, h] of rounds.entries()) {
    for (const {worker, revision} of [h, ...(h.members ?? [])]) {
      if (!revision || last.get(worker) === revision) continue
      const end = byID.get(revision), start = byRun.get(end?.Run)
      const prior = last.get(worker)
      last.set(worker, revision)
      const row = {round:index+1, worker, prior:!!prior, matched:false, inherited:false, imported:[], missing:0}
      tasks.push(row)
      if (!end || !start || end.Actor !== worker || start.Actor !== worker || end.Stage !== "end") continue
      row.matched = true
      const loaded = new Map(start.blocks.map(b => [b.ID, b]))
      for (const [i,id] of start.parents.entries()) {
        const parent = byID.get(id), head = parent?.blocks.at(-1)
        const copy = head && loaded.get(head.ID)
        if (!copy || !parent.Actor || parent.Stage !== "end" || parent.Scope !== start.Scope || !copy.Text?.trim()) {
          row.missing++
          continue
        }
        if (i === 0 && id === prior && parent.Actor === worker) row.inherited = true
        if (parent.Actor !== worker) row.imported.push(parent.Actor)
      }
    }
  }
  return {tasks, reused: tasks.filter(t => t.inherited).length,
    merged: tasks.filter(t => t.inherited && t.imported.length && !t.missing).length,
    imports: tasks.reduce((n,t) => n+t.imported.length,0),
    unconfirmed: tasks.filter(t => !t.matched || t.missing || t.prior && !t.inherited).length}
}

// Elapsed wall time between stage observations, rounded by the live runner.
// In a member-only round "verify" can include worker time, so count only
// explicitly named model stages and never bill idle or worker time as audit.
function intervals(report) {
  const stages = (report.stage ?? []).map(line => /^(\d+)s r(\d+) (\w+)\s*(.*)/.exec(line)).filter(Boolean)
  return stages.map(([,start,round,phase,label],i) => ({
    round:Number(round), phase, start:Number(start), stage:label.split("正在修正")[0],
    seconds:Math.max(0, Number(stages[i+1]?.[1] ?? Math.floor(report.elapsedMs/1000)) - Number(start))
  }))
}

export function stageTimes(report) {
  const times = {writing:0, auditing:0, designing:0, writerCalls:0, auditCalls:0}
  for (const {stage,seconds} of intervals(report)) {
    if (/生成边界与集成测试|生成增量验收文件|局部修正 .*测试函数/.test(stage)) {
      times.writing += seconds
      times.writerCalls++
    } else if (/复核需求与断言|分批复核断言|分组复核|独立核对新增场景与原始规则/.test(stage)) {
      times.auditing += seconds
      times.auditCalls++
    } else if (/拆解需求与模块接口|局部修正模块接口|推导验收标准与边界|为追加需求设计集成测试|独立拆分需求并设计反例|对未检出的反例|核对局部用例的需求编号/.test(stage)) {
      times.designing += seconds
    }
  }
  return times
}

// Compare the same milestone even when one trial stopped before follow-ups.
// Parallel stages count once in wall time, not once per model request.
export function initialTimings(report) {
  const all=intervals(report)
  const start=all.find(s=>s.round===1 && s.phase==="working")?.start ?? null
  const delivered=all.find(s=>s.round===1 && s.phase==="verify" && start!==null && s.start>=start)?.start ?? null
  const initial=all.filter(s=>s.round===0)
  const durations=pattern=>initial.filter(s=>pattern.test(s.stage)).map(s=>s.seconds)
  return {
    start, delivered, working:delivered===null?null:delivered-start,
    design:durations(/拆解需求与模块接口|局部修正模块接口|推导验收标准与边界/),
    render:durations(/生成边界与集成测试/),
    repairs:durations(/局部修正 .*测试函数/),
    audits:durations(/复核需求与断言|分批复核断言|分组复核/),
    incompleteGroups:durations(/分组不完整/).length,
    regenerated:durations(/重新生成完整输出/).length
  }
}

export function trial(dir) {
  const report = json(join(dir, "autonomy.json"))
  const state = json(join(dir, "state.json"))
  const usage = report.usage ?? state.sessions[0].usage
  const last = report.rounds?.at(-1)
  const commits = checkpoints(dir)
  const hit = usage.cacheHit ?? 0, miss = usage.cacheMiss ?? 0
  return {
    trial: basename(dir), binary: report.binary.slice(0, 12), model: report.model,
    prompt: hash(report.brief + "\n" + report.update), done: report.done,
    rounds: report.rounds?.length ?? 0, elapsedMs: report.elapsedMs, changeMs: report.changeMs,
    active: report.activeAtChange?.length ?? 0,
    replies: report.chats.filter(c => c.During && c.Reply?.trim()).map(c => c.LatencyMs),
    modules: last?.moduleChecks?.filter(m => m.status === "pass").length ?? 0,
    cases: last?.check?.tests?.length ?? 0, criteria: last?.criteria?.filter(c => c.status === "pass").length ?? 0,
    killed: last?.check?.strength?.killed?.length ?? 0, survived: last?.check?.strength?.survived?.length ?? 0,
    calls: usage.calls, reported: usage.reported, tokens: usage.tokens,
    hit, miss, cachePct: percent(hit, hit + miss),
    summaries: usage.summaries ?? 0, fallbacks: usage.fallbacks ?? 0,
    summaryTokens: usage.summaryTokens ?? 0, summaryHit: usage.summaryHit ?? 0, summaryMiss: usage.summaryMiss ?? 0,
    ...reads(commits, report),
    changeEvents: report.changeEvents, lineage: lineage(commits,report.rounds ?? []), stages: stageTimes(report),
    initial:initialTimings(report)
  }
}

export function aggregate(rows) {
  if (!rows.length || new Set(rows.map(r => r.model + ":" + r.prompt)).size !== 1)
    throw new Error("Expected comparable trials of the same model and natural-language inputs")
  if (new Set(rows.map(r => r.trial)).size !== rows.length) throw new Error("Duplicate trial")
  const totals = Object.fromEntries(["tokens","reported","calls","hit","miss","summaries","fallbacks",
    "summaryTokens","summaryHit","summaryMiss","runs","parentsUsed","merges","compactions","reads","failed","repeated",
    "across","repeatedBytes","rounds"].map(k => [k, sum(rows, k)]))
  for (const k of ["repeatByRun", "repeatByActor", "repeatByTask"]) {
    if (rows.every(r => Number.isInteger(r[k]))) totals[k] = sum(rows, k)
  }
  const {tokens, reported, reads, repeated, hit, miss, summaryTokens} = totals
  const cacheTrials = rows.filter(r => r.hit + r.miss > 0).length
  return {
    n: rows.length, done: rows.filter(r => r.done).length, ...totals,
    perTrial: Math.round(tokens / rows.length), perReportedCall: reported ? Math.round(tokens / reported) : null,
    cacheTrials, cachePct: percent(hit, hit + miss), summaryPct: percent(summaryTokens, tokens),
    repeatPct: percent(repeated, reads)
  }
}

// Recovery receipts include the original counters. Verify actual ancestry
// across copies and keep these rows out of the cold-start denominator.
export function recoverySummary(cold, result, usage, commits) {
  if (cold.done || !cold.rounds?.length || !result.frozen || !result.done ||
      !cold.rounds.every((r,i) => r.revision && r.revision === result.rounds?.[i]?.revision) ||
      !Number.isFinite(usage.tokens - cold.usage.tokens) || usage.tokens < cold.usage.tokens)
    throw new Error("Expected a frozen recovery of this paused run")
  const rounds = result.rounds
  const last = rounds.at(-1)
  const strength = last.check?.strength
  return {
    recovered: true, originalTokens: cold.usage.tokens, totalTokens: usage.tokens,
    addedTokens: usage.tokens - cold.usage.tokens, cachePct: percent(usage.cacheHit, usage.cacheHit + usage.cacheMiss),
    history: rounds.map((r,i) => ({
      delivery: i+1, cases: r.check?.tests?.length, passed: r.check?.test === "pass",
      moduleTests: r.moduleChecks?.reduce((n,m) => n+(m.tests?.length ?? 0),0),
      inheritedChecks: r.moduleChecks?.filter(m => m.checkedRound > 0 && m.checkedRound < i+1).length
    })),
    verifiedCriteria: last.criteria?.filter(c => c.status === "pass" && c.verifiedBy?.length).length,
    detected: strength?.killed?.length ?? 0, survived: strength?.survived?.length ?? 0,
    inconclusive: strength?.inconclusive?.length ?? 0, truncated: !!strength?.truncated,
    lineage: lineage(commits, rounds), reads: reads(commits, {rounds, dir:cold.dir})
  }
}

if (process.argv[1] && pathToFileURL(resolve(process.argv[1])).href === import.meta.url) {
  if (process.argv[2] === "--recovery") {
    const [from, to] = process.argv.slice(3)
    const record = recoverySummary(json(join(from,"autonomy.json")), json(join(to,"result.json")),
      json(join(to,"state.json")).sessions[0].usage, checkpoints(to))
    console.log(JSON.stringify(record, null, 2))
  } else {
    const rows = process.argv.slice(2).map(trial)
    console.log(JSON.stringify({total: aggregate(rows), rows}, null, 2))
  }
}
