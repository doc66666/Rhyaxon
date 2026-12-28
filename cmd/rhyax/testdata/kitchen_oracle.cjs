// After delivery only. The solver is checked against every small pack combination.
const assert = require("node:assert/strict")
const { plan } = require("./kitchen")
let seed = 319,
  short = 0,
  full = 0,
  adjusted = 0,
  mixed = 0
function pick(n) {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
  return Math.floor((seed * n) / 4294967296)
}
const ingredient = "flour",
  prepDate = "2026-02-10"
for (let trial = 0; trial < 1000; trial++) {
  const a = 1 + pick(5),
    b = 1 + pick(3),
    first = 1 + pick(9),
    second = 1 + pick(11)
  const events = [
    { id: "a", dish: "A", delta: a + 1 },
    { id: "b", dish: "B", delta: b },
    { id: "c", dish: "A", delta: -1 },
  ]
  events.push({ ...events[0] })
  const recipes = [
    { dish: "A", ingredient, gramsPerServing: first },
    { dish: "B", ingredient, gramsPerServing: second },
  ]
  const lots = ["2026-02-09", prepDate, prepDate, "2026-02-11"].map((expiry, i) => ({
    expiry,
    ingredient,
    id: "batch" + i,
    grams: pick(12) + 1,
  }))
  const quotes = Array.from({ length: 3 }, (_, i) => ({
    id: "q" + i,
    ingredient,
    packGrams: 1 + pick(12),
    priceCents: pick(10),
    maxPacks: pick(5),
  }))
  const input = { prepDate, events, recipes, lots: [...lots].reverse(), quotes: [...quotes].reverse() }
  if (trial % 2) input.prepBufferPercent = 1 + pick(30)
  const { report, csv } = plan(input)
  const raw = a * first + b * second
  const required = Math.ceil((raw * (100 + (input.prepBufferPercent || 0))) / 100)
  if (required > raw) adjusted++
  assert.equal(report.needs[0].rawRequiredGrams, raw)
  assert.equal(report.needs[0].requiredGrams, required)
  let need = required
  for (const lot of lots) {
    const issued = lot.expiry < prepDate ? 0 : Math.min(need, lot.grams)
    const row = report.batches.find((r) => r.id === lot.id)
    assert.equal(row.issuedGrams, issued)
    assert.equal(row.remainingGrams, lot.grams - issued)
    need -= issued
  }
  let best
  for (let i = 0; i <= quotes[0].maxPacks; i++)
    for (let j = 0; j <= quotes[1].maxPacks; j++)
      for (let k = 0; k <= quotes[2].maxPacks; k++) {
        const count = [i, j, k]
        const grams = quotes.reduce((n, q, x) => n + q.packGrams * count[x], 0)
        const cost = quotes.reduce((n, q, x) => n + q.priceCents * count[x], 0)
        const rank = [Math.max(0, need - grams), cost, Math.max(0, grams - need), i + j + k]
        const difference = best ? rank.findIndex((v, x) => v !== best[x]) : -1
        if (!best || (difference >= 0 && rank[difference] < best[difference])) best = rank
      }
  assert.deepEqual(
    [
      report.balances[0].shortageGrams,
      report.totalCostCents,
      report.balances[0].surplusGrams,
      report.purchases.reduce((n, row) => n + row.packs, 0),
    ],
    best,
  )
  const rows = csv.trim().split(/\r?\n/).slice(1)
  assert.equal(rows.length, report.purchases.length)
  for (const line of rows) {
    const [name, id, packs, weight, price, cost] = line.split(",")
    const q = quotes.find((v) => v.id === id)
    assert.ok(q && name === ingredient && +packs > 0 && +packs <= q.maxPacks)
    assert.equal(+weight, q.packGrams)
    assert.equal(+price, q.priceCents)
    assert.equal(+cost, +packs * q.priceCents)
  }
  if (best[0]) short++
  if (need === 0) full++
  if (report.purchases.length > 1) mixed++
}
console.log(JSON.stringify({ checked: 1000, short, full, adjusted, mixed }))
