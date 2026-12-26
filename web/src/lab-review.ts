type Reading = { sample_id: string; elapsed_s: number; value: number | null; source: string; unit: string; quality: string }
type Rule = { guideRevision: string; section: string; unit: string; threshold: number; operator: string; consecutive: number; maxIntervalSeconds: number }
type Row = { reading: Reading; state: string; reason?: string }
type Evaluation = {
  rule: Rule
  rows: Row[]
  triggers?: { sampleId: string; elapsedSeconds: number; evidence: string[] }[]
  missing?: string[]
  blocking?: { sampleId: string; reason: string }[]
}
type Report = { revision: number; rule: Rule; readings: Reading[]; evaluation: Evaluation }
export type Review = {
  ready: boolean
  sourceName?: string
  focus?: string
  version?: string
  sources?: { source: string; excerpt: string }[]
  task: string
  digest: string
  current: Report
  previous?: Report
  comparison: Evaluation
  rejections: number
  pending?: { id: string; base: string; candidate: { reading: Reading; confirmation: { confirmedUntil: string } } }
}
const el = (id: string) => document.getElementById(id)!
const value = (r: Reading) => r.value == null ? "缺测" : `${r.value} ${r.unit}`
const test = (r: Rule) => `${r.operator.replace(">=", "≥").replace("<=", "≤")} ${r.threshold} ${r.unit}`
function outcome(e: Evaluation) {
  const alarms = e.triggers?.map(x => `${x.sampleId}（${x.elapsedSeconds} 秒）告警`).join("、")
  const issues = e.blocking?.map(x => x.sampleId).join("、")
  return (alarms || (issues ? "待核对" : "未触发")) + (issues ? ` · ${issues} 数据异常` : "")
}
function explanation(row: Row, evaluation: Evaluation) {
  const { rule } = evaluation
  const id = row.reading.sample_id
  const hit = evaluation.triggers?.find(x => x.sampleId === id)
  if (hit) return `${hit.evidence.join(" + ")} 连续达标，触发告警`
  switch (row.state) {
    case "unit-conflict": return `单位与 ${rule.unit} 不符，不换算，连续计数中断`
    case "unusable": return row.reason?.includes("non-finite") ? "数值无效，连续计数中断" : "读数质量异常，连续计数中断"
    case "missing": return "缺测，连续计数中断"
    case "gap": return "采样间隔异常，重新计数"
    case "no-trigger": {
      const run = row.reason?.match(/^run of (\d+) passing samples/)
      return run ? `达标 ${run[1]} 次，未满连续 ${rule.consecutive} 次` : "未满足 " + test(rule)
    }
    default: return "待核对"
  }
}
function line(tag: string, content: string) {
  const item = document.createElement(tag)
  item.textContent = content
  return item
}

export function showReport(v: Review, source: string) {
  const active = !!(v.ready && v.task)
  const r = active ? v.current : undefined
  const focus = v.focus || r?.evaluation.triggers?.[0]?.sampleId || v.previous?.evaluation.triggers?.[0]?.sampleId
  const point = r?.readings.find(x => x.sample_id === focus)
  const guide = r?.rule.guideRevision || v.sources?.[0]?.source.split("/")[0]
  el("reviewStart").hidden = !!source || !v.ready || active
  el("reviewStart").textContent = guide ? "按 " + guide + " 复核实验 07" : "复核实验 07"
  el("labBasis").textContent = v.ready ? (v.sources ?? []).map(c => c.source + " · " + c.excerpt).join("\n") : "缺少现行讲义或原始记录，暂不能复核。"
  el("labEvidence").hidden = !r
  el("reportSummary").textContent = ""
  el("labRows").replaceChildren()
  el("labRule").textContent = ""
  el("labCompare").textContent = ""
  el("reviewChoice").hidden = !active || !v.pending
  el("proposalText").textContent = ""
  el("reviseSample").hidden = !point || r?.revision !== 1 || !!v.pending
  if (!r) {
    el("labRecord").textContent = ""
    return
  }
  const version = (report: Report) => {
    const sample = report.readings.find(x => x.sample_id === focus)
    return [`第 ${report.revision} 版`, sample && sample.sample_id + " " + value(sample), report.rule.guideRevision + " " + outcome(report.evaluation)].filter(Boolean).join(" · ")
  }
  el("reportSummary").append(line("strong",version(r)))
  if (v.previous) el("reportSummary").append(line("small","原报告 · " + version(v.previous)))
  const rule = r.rule, comparison = v.comparison.rule
  el("labRule").textContent = `${guide} · 连续 ${rule.consecutive} 次 ${test(rule)}。缺测或间隔超过 ${rule.maxIntervalSeconds} 秒中断计数。`
  const inferred = comparison.guideRevision === "G1" && guide === "G2"
    ? `G1 的 ${comparison.maxIntervalSeconds} 秒上限按采样周期推断，G2 明确规定了中断间隔。` : ""
  el("labCompare").textContent = `同表对照 · ${comparison.guideRevision}（${test(comparison)}）${outcome(v.comparison)}。${inferred}`
  for (const row of r.evaluation.rows) {
    const item = document.createElement("li")
    item.dataset.state = row.state
    const {reading: x} = row
    item.append(line("b", x.sample_id), line("time", x.elapsed_s + " 秒"), line("span", value(x)), line("small", explanation(row,r.evaluation)))
    el("labRows").append(item)
  }
  el("labRecord").textContent = ["报告保存在" + (source || "本机"), v.rejections ? `已保留原报告 ${v.rejections} 次` : "", point?.source === "manual-entry" ? "人工录入" : point?.source === "simulated" ? "模拟补测" : ""].filter(Boolean).join(" · ")
  if (point) {
    el("useProbe").textContent = "模拟补测 " + point.sample_id
    const field = el("manualSample") as HTMLInputElement
    field.placeholder = `${point.sample_id} 温度（${point.unit}）`
    field.setAttribute("aria-label",field.placeholder)
  }
  const p = v.pending?.candidate
  if (p) {
    const until = new Date(p.confirmation.confirmedUntil).toLocaleTimeString("zh-CN", { hour12: false })
    el("proposalText").textContent = `${p.reading.sample_id} · ${p.reading.source === "simulated" ? "模拟补测" : "人工录入"} ${value(p.reading)}。确认后保留旧版并生成新版，${until} 前有效。`
  }
}
