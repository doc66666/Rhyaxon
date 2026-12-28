// Post-delivery audit. Never loaded into a model or a development turn.
// Compare with exhaustive enumeration and all-pairs shortest paths, not the
// submitted program's own scheduling or navigation implementation.
const assert = require('node:assert/strict')
const { plan } = require('./index.js')
let seed = 61735
function random(n) {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
  return Math.floor(seed * n / 4294967296)
}
const stamp = m => String(Math.floor(m / 60)).padStart(2,'0') + ':' + String(m%60).padStart(2,'0')
const venues = ['A','B','C','D','E']
let impossible=0, exits=0, empty=0
for(let run=0;run<500;run++){
  const d=venues.map((_,i)=>venues.map((_,j)=>i===j?0:Infinity))
  const walks=[]
  for(let i=0;i<5;i++)for(let j=0;j<i;j++)if(random(5)<3){
    const minutes=random(10)
    walks.push({from:venues[i],to:venues[j],minutes})
    d[i][j]=d[j][i]=minutes
  }
  for(let k=0;k<5;k++)for(let i=0;i<5;i++)for(let j=0;j<5;j++)d[i][j]=Math.min(d[i][j],d[i][k]+d[k][j])
  const budget=random(25)
  const events=Array.from({length:8},(_,id)=>{
    const start=480+random(75)
    return {id:'E'+id,room:random(5),start,end:start+1+random(20),price:random(11),interest:random(9)}
  })
  const input={start:{venue:'A',time:'08:00'},venues,walks,budget,events:events.map(e=>({
    id:e.id,venue:venues[e.room],start:stamp(e.start),end:stamp(e.end),price:e.price,interest:e.interest
  }))}
  const deadline=480+random(110), gate=run%2?random(5):null
  if(gate!==null){input.exit={venue:venues[gate],time:stamp(deadline)};exits++}
  const sorted=events.slice().sort((a,b)=>a.start-b.start)
  const choices=[]
  outer:for(let mask=0;mask<256;mask++){
    let time=480, room=0, cost=0, score=0, minutes=0
    const ids=[]
    for(let i=0;i<8;i++){
      if(!(mask&(1<<i)))continue
      const e=sorted[i],walk=d[room][e.room]
      if(time+walk>e.start || cost+e.price>budget)continue outer
      room=e.room;time=e.end;minutes+=walk;score+=e.interest;cost+=e.price;ids.push(e.id)
    }
    if(gate!==null){
      if(time+d[room][gate]>deadline)continue
      minutes+=d[room][gate]
    }
    choices.push({score,cost,minutes,ids})
  }
  choices.sort((a,b)=>b.score-a.score||a.cost-b.cost||a.minutes-b.minutes)
  if(!choices.length){
    assert.throws(()=>plan(input),RangeError)
    impossible++
    continue
  }
  const actual=plan(input),best=choices[0]
  assert.deepEqual([actual.totalInterest,actual.totalCost,actual.totalWalkMinutes,actual.remainingBudget],
    [best.score,best.cost,best.minutes,budget-best.cost], 'trial '+run)
  assert.ok(choices.some(c=>c.score===best.score && c.cost===best.cost && c.minutes===best.minutes &&
    c.ids.join(',')===actual.eventIds.join(',')))
  if(!actual.eventIds.length)empty++
  const rooms=['A',...actual.eventIds.map(id=>input.events.find(e=>e.id===id).venue)]
  if(gate!==null)rooms.push(venues[gate])
  assert.equal(actual.legs.length, rooms.length-1)
  for(const [i,leg] of actual.legs.entries()){
    assert.deepEqual([leg.from,leg.to,leg.path[0],leg.path.at(-1)],[rooms[i],rooms[i+1],rooms[i],rooms[i+1]])
    let len=0
    for(let k=1;k<leg.path.length;k++){
      const a=leg.path[k-1],b=leg.path[k]
      len+=walks.find(x=>(x.from===a&&x.to===b)||(x.from===b&&x.to===a)).minutes
    }
    assert.equal(len,leg.minutes)
    assert.equal(len,d[venues.indexOf(leg.from)][venues.indexOf(leg.to)])
  }
}
console.log(JSON.stringify({checked:500, exits, impossible, empty}))
