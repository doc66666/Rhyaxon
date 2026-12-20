import test from "node:test"
import assert from "node:assert/strict"
import { reads, aggregate, lineage, stageTimes, recoverySummary, initialTimings } from "./mesh-metrics.mjs"

test("contract repair belongs to design even when the compiler diagnostic spans lines", () => {
  const report = {stage:[
    "0s r0 verify 拆解需求与模块接口",
    "69s r0 verify 局部修正模块接口 slot · 正在修正 # project.local/slot\nslot/stub.go:3:6: Remaining redeclared",
    "80s r0 verify 推导验收标准与边界",
    "120s r0 verify 生成边界与集成测试", "145s r0 verify 整批复核未完整返回，分组复核", "150s r1 working"
  ], elapsedMs:150000}
  assert.deepEqual(initialTimings(report).design, [69,11,40])
  assert.equal(stageTimes(report).designing, 120)
  assert.equal(stageTimes(report).writing, 25)
  assert.equal(stageTimes(report).auditing, 5)
  assert.deepEqual(initialTimings(report).audits, [5])
})

test("first delivery is distinct from later change testing and a stopped design", () => {
  const stage=["0s r0 verify 拆解需求与模块接口","9s r0 verify 生成边界与集成测试（两组并行）",
    "20s r0 verify 生成边界与集成测试（分组不完整，重新生成完整文件）",
    "31s r0 verify 局部修正 1 个测试函数 · 正在修正 重新生成完整输出",
    "39s r0 verify 复核需求与断言","48s r1 working","111s r1 verify 复核需求与断言"]
  assert.deepEqual(initialTimings({stage,elapsedMs:172000}),{start:48,delivered:111,working:63,
    design:[9],render:[11,11],repairs:[8],audits:[9],incompleteGroups:1,regenerated:0})
  const stopped=initialTimings({stage:stage.slice(0,5),elapsedMs:42000})
  assert.equal(stopped.working,null)
  assert.equal(stopped.start,null)
  assert.deepEqual(stopped.audits,[3])
})

test("recovery counts the original once and excludes same-delivery retests from cross-round reuse", () => {
  const start = {revision:"original"}
  const cold = {rounds:[start], usage:{tokens:12}, done:false}
  const result = {done:true, frozen:true, rounds:[start, {revision:"new", moduleChecks:[
    {checkedRound:1, reused:true}, {checkedRound:2, reused:true}
  ]}]}
  const usage = {tokens:30, cacheHit:60, cacheMiss:20}
  const row = recoverySummary(cold, result, usage, [])
  assert.equal(row.addedTokens,18)
  assert.equal(row.cachePct,75)
  assert.equal(row.history[1].inheritedChecks,1)
  assert.throws(() => recoverySummary({...cold,done:true},result,usage,[]))
  assert.throws(() => recoverySummary(cold,{...result,rounds:[{revision:"other"}]},usage,[]))
  assert.throws(() => recoverySummary(cold,result,{tokens:3},[]))
})

test("verify a merge from both recorded parents and materialized context", () => {
  const block = ID => ({ID, Text:"receipt"})
  const start = (Actor, Run, parents=[], blocks=[]) => ({id:Run+"-start", Actor, Run, Stage:"start", parents, blocks})
  const end = (Actor, Run) => ({id:Run, Actor, Run, Stage:"end", blocks:[block(Run)]})
  const logs = [start("A","a"), end("A","a"), start("B","b"), end("B","b"),
    start("A","next",["a","b"],[block("a"),block("b")]), end("A","next")]
  const rounds = [{worker:"A",revision:"a",members:[{worker:"B",revision:"b"}]},
    {worker:"A",revision:"a"}, {worker:"A",revision:"next"}]
  const good = lineage(logs, rounds)
  assert.equal(good.tasks.length,3)
  assert.equal(good.reused,1)
  assert.equal(good.merged,1)
  assert.deepEqual(good.tasks[2].imported,["B"])
  logs[4].blocks.pop()
  assert.equal(lineage(logs, rounds).merged,0)
  assert.equal(lineage(logs, rounds).unconfirmed,1)
})

test("verification timers exclude workers and previous rejection details", () => {
  const stage=["0s r0 verify 第 1 次 · 推导验收标准与边界", "12s r0 verify 第 1 次 · 生成边界与集成测试",
    "42s r0 verify 第 1 次 · 复核需求与断言 · 正在修正 生成增量验收文件", "51s r1 working", "180s r1 verify"]
  assert.deepEqual(stageTimes({stage,elapsedMs:200000}),{writing:30, auditing:9, designing:12, writerCalls:1, auditCalls:1})
  const extra = ["0s r2 verify 核对局部用例的需求编号","9s r2 verify 独立核对新增场景与原始规则",
    "25s r2 verify 复核需求与断言（两组并行）","32s r2 review"]
  assert.deepEqual(stageTimes({stage:extra,elapsedMs:40000}),{writing:0,auditing:23,designing:9,writerCalls:0,auditCalls:2})
})

test("count original tool outputs once, including repeat after compaction", () => {
  const read = (ID, Body, path = "a.go") => ({ID, Text: "read_file " + path + " · preview", Body})
  const initial = [read("aa-1", "x"), read("aa-2", "x"), read("aa-3", "x", "b.go")]
  const snapshots = [
    {Run: "aa", Stage: "before-compact", blocks: initial},
    {Run: "aa", Stage: "compact", blocks: initial},
    {Run: "aa", Stage: "end", blocks: [...initial, read("aa-4", "y"), read("aa-5", "x"), read("aa-6", "error", "失败 a.go")]},
    {Run: "bb", Stage: "start", parents: ["one", "two"], blocks: initial},
    {Run: "bb", Stage: "end", blocks: [read("bb-1", "x")]},
  ]
  assert.deepEqual(reads(snapshots), {runs: 2, parentsUsed: 1, merges: 1, compactions: 1, reads: 6,
    failed: 1, repeated: 2, across: 1, repeatedBytes: 2})
})

test("token weighting, unknown historical rates and mismatched comparisons", () => {
  const row = {trial:"a", model:"model", prompt:"same", tokens:100, reported:1, calls:1, hit:0, miss:0}
  assert.equal(aggregate([row]).cachePct, null)
  const rows = [{...row, hit:10}, {...row, trial:"b", miss:90}]
  assert.equal(aggregate(rows).cachePct, 10)
  assert.throws(() => aggregate([row, row]))
  assert.throws(() => aggregate([row, {...row, trial:"c", prompt:"other"}]))
})

test("logical paths separate repeats within a run, across invocations and across actors", () => {
  const team = {task: "T1", work: [{id: "module/lib", worker: "A1"}]}
  const report = {dir: "project", rounds: [{team}]}
  const snapshot = (Run, Actor, ...paths) => ({Run, Actor, Stage: "end", blocks: paths.map((name, i) =>
    ({ID: Run + "-" + i, Text: "read_file " + name + " · snippet", Body: "page"}))})
  const rows = [
    snapshot("r1", "A1", "lib/x.go", "A1\\T1\\lib\\x.go", "project/other/x.go"),
    snapshot("r2", "A1", "project/lib/x.go", "A1/T2/lib/x.go"),
    snapshot("r3", "A2", "./lib/x.go", "A2/T1/lib/x.go")
  ]
  const counts = reads(rows, report)
  assert.equal(counts.reads, 7)
  assert.equal(counts.repeated, 0)
  assert.equal(counts.repeatByRun, 1)
  assert.equal(counts.repeatByActor, 2)
  assert.equal(counts.repeatByTask, 3)
  assert.equal(aggregate([{...counts, trial: "one"}]).repeatByTask, 3)
  assert.equal(aggregate([{...counts, trial: "one"}, {trial: "legacy"}]).repeatByTask, undefined)
})
