// Post-delivery only. Exhaustively enumerate small schedules, with no
// access to implementation modules other than the published entry point.
const assert = require("node:assert/strict")
const {run} = require("./index")
let seed = 27182818
function random(n) {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
  return Math.floor((seed / 4294967296) * n)
}

let feasible = 0, outages = 0, binding = 0, unlimited = 0
for (let trial=0; trial<1000; trial++) {
  const n = 1 + random(6)
  const capacity = random(6)
  const battery = { capacity, initial:random(capacity+1), minFinal:random(capacity+1),
    maxCharge:random(4), maxDischarge:random(4) }
  const demandRate = random(12)
  const ordered = Array.from({length:n}, (_,hour)=>{
    const r={hour,load:random(6),pv:random(5)}
    if (trial%3 && random(2)) r.gridLimit = random(5)
    return r
  })
  const tariffs = ordered.map(({hour})=>({start:hour,end:hour+1,price:random(8)}))
  const input={horizon:n,records:[...ordered].reverse(),tariffs,battery,demandRate}
  if (ordered.some(r=>r.gridLimit===0)) outages++
  if (ordered.every(r=>r.gridLimit===undefined)) unlimited++
  let cost=Infinity, moves=Infinity
  function walk(h,soc,peak,energy,total) {
    if (h===n) {
      if (soc<battery.minFinal) return
      const bill=energy+peak*demandRate
      if (bill<cost || (bill===cost && total<moves)) { cost=bill; moves=total }
      return
    }
    const {load,pv,gridLimit=Infinity}=ordered[h]
    for(let end=0;end<=capacity;end++) {
      const change=end-soc
      if (change>battery.maxCharge || -change>battery.maxDischarge || -change>Math.max(0,load-pv)) continue
      const grid=Math.max(0,load+change-pv)
      if (grid<=gridLimit) walk(h+1,end,Math.max(grid,peak),energy+grid*tariffs[h].price,total+Math.abs(change))
    }
  }
  walk(0,battery.initial,0,0,0)
  const test=()=>run(JSON.parse(JSON.stringify(input)))
  if (!Number.isFinite(cost)) {
    assert.throws(test,/无可行解/)
    continue
  }
  feasible++
  const {hours,summary}=test()
  assert.equal(hours.length,n)
  let soc=battery.initial,peak=0,movement=0,energy=0
  for (let h=0;h<n;h++) {
    const row=hours[h]
    const {load,pv,gridLimit}=ordered[h]
    const {charge,discharge,buy,spill}=row
    assert.equal(row.hour,h)
    for(const v of [charge,discharge,buy,spill]) assert.ok(Number.isInteger(v)&&v>=0)
    assert.ok(!charge || !discharge)
    assert.ok(charge<=battery.maxCharge && discharge<=battery.maxDischarge && discharge<=Math.max(0,load-pv))
    soc+=charge-discharge
    assert.ok(soc>=0 && soc<=capacity)
    assert.equal(row.soc,soc)
    assert.equal(pv+buy+discharge,load+charge+spill)
    assert.ok(buy<=(gridLimit??Infinity))
    assert.equal(row.gridLimitHit,gridLimit===buy)
    if (row.gridLimitHit) binding++
    peak=Math.max(peak,buy)
    movement+=charge+discharge
    energy+=buy*tariffs[h].price
    assert.equal(row.energyCost,buy*tariffs[h].price)
  }
  assert.ok(soc>=battery.minFinal)
  assert.equal(movement,moves)
  assert.equal(summary.totalCost,cost)
  assert.equal(energy+peak*demandRate,cost)
  assert.equal(summary.energyCost,energy)
  assert.equal(summary.demandCost,peak*demandRate)
  assert.equal(summary.peak,peak)
}
console.log(JSON.stringify({checked:1000,feasible,infeasible:1000-feasible,outages,binding,unlimited}))
