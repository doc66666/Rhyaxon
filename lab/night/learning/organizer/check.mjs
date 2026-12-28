// Local fixture verification only. It neither starts a client nor records a trial.
import assert from "node:assert/strict"
import { readFileSync, readdirSync } from "node:fs"

const root = new URL("../", import.meta.url)
const read = path => readFileSync(new URL(path, root), "utf8").trim()
const contents = {
  "A/campus": ["brief.md"], "A/peers": ["questions.md"],
  "B/campus": ["guide-g2.md", "tcp.md"], "B/peers": ["course.md"],
  "C/campus": ["guide-g1.md", "tcp-notes.md"], "C/peers": ["tutor.md"],
  "D/campus": ["experiment.md", "readings.csv"], "D/peers": ["revision.md"],
}
for (const [dir, names] of Object.entries(contents)) {
  const files = readdirSync(new URL(dir + "/", root), { withFileTypes: true })
  assert.deepEqual(files.map(f=>f.name).sort(), names, dir)
  for (const f of files) {
    assert(f.isFile(), f.name)
    const text = read(dir + "/" + f.name)
    assert(text && !/LOCAL_ONLY_|private_note|组织者|�|7382|证据对|只改一处/.test(text), f.name)
    assert.doesNotMatch(text,dir.endsWith("campus") ? /P12/ : /实验 07|P8|S[1-6]|Q[1-4]/)
  }
}
const prompts = JSON.parse(read("prompts.json"))
const keys = ["swarm","plan","planFollowup","methodTest","methodControl","delegate","discuss","handoff"]
assert.deepEqual(Object.keys(prompts).sort(), keys.sort())
for (const k of keys) {
  assert.equal(typeof prompts[k], "string")
  assert(prompts[k].trim())
  assert.doesNotMatch(prompts[k], /LOCAL_ONLY_|private_note|7382|证据对|只改一处/)
}
// The addressed peer is selected in the controller. Assert the evidence in the
// student's question here and the actual single recipient in night-rehearsal.
for (const k of ["delegate","handoff"]) {
  for(const term of ["7301","80 字节","SYN=0","没缺包"])assert(prompts[k].includes(term))
}
assert.match(prompts.delegate,/7381/)
assert.match(prompts.discuss,/FIN=1/)
assert.match(prompts.handoff,/P12\.1.*FIN=0.*P12\.2.*FIN=1/)
for (const k of ["delegate","discuss","handoff"]) {
  assert.match(prompts[k], /P12/)
  assert.doesNotMatch(prompts[k], /实验|S[1-6]|Q[1-4]|缺测|°C|P8/)
  assert.doesNotMatch(prompts[k], k==="handoff" ? /乙/ : /丙/)
}
assert.doesNotMatch(prompts.delegate, /FIN|P12\.[12]/)
const memory = JSON.parse(read("memory.json"))
assert(memory.title && [...memory.title].length<=50 && prompts.methodTest.includes(memory.title))
assert(memory.body && [...memory.body].length<=500)
assert(memory.tags.length>=1 && memory.tags.length<=6 && memory.tags.every(t=>t&&[...t].length<=24))
assert.doesNotMatch(JSON.stringify(memory), /[0-9]|P8|TCP|°C|FIN/)
assert(memory.tags.every(t=>!prompts.methodControl.includes(t)))

const table = path => read(path).split(/\r?\n/).filter(s=>s.startsWith("|")).slice(2)
  .map(s=>s.slice(1,-1).split("|").map(t=>t.trim()))
const trace = table("B/campus/tcp.md")
assert.deepEqual(trace.map(r=>r[1]), ["L","R","M"])
const lineWith = (file,term) => {
  const line=read(file).split(/\r?\n/).find(s=>s.includes(term))
  assert(line && line.length<=160, "关键原文应可以在单一短摘录中核对 "+file)
  return line
}
const tcpExcerpt=lineWith("B/campus/tcp.md","例题 P8 的到达次序")
assert(tcpExcerpt.includes(trace.map(([,name,seq,len])=>name+" "+seq+"/"+len).join("、")))
let next = 4201
const buffered = new Set()
const acks = trace.map(([,,start,n]) => {
  assert(Number(n)>0 && Number(n)<=1024)
  for(let i=0;i<Number(n);i++) buffered.add(Number(start)+i)
  while(buffered.has(next)) next++
  return next
})
assert.deepEqual(acks,[4321,4321,4521])
assert(prompts.swarm.includes(String(acks[2])))
const revisions = table("D/peers/revision.md")
assert.deepEqual(revisions.map(r=>r.slice(0,2)),[["P12.1","已归档"],["P12.2","当前有效"]])
const erratum=lineWith("D/peers/revision.md","勘误记录 R12")
for (const [rev,state,seq,len,syn,fin] of revisions) {
  assert(erratum.includes(rev+" "+state+"，FIN="+fin))
  assert(erratum.includes("起始序号 "+seq+"、载荷 "+len+" 字节、SYN="+syn))
}
assert.deepEqual(revisions.map(r=>r.slice(2).reduce((s,x)=>s+Number(x),0)),[7381,7382])

const [columns,...lines] = read("D/campus/readings.csv").split(/\r?\n/)
assert.equal(columns,"sample_id,elapsed_s,temp_c")
const rawExcerpt=lineWith("D/campus/experiment.md","实验 07 原表")
assert(rawExcerpt.includes(lines.map(row=>{
  const [id,at,value]=row.split(",")
  return id+" "+at+"秒 "+(value||"缺测")
}).join("、")))
const samples=lines.map((line,i)=>{
  const fields=line.split(",")
  assert.equal(fields.length,3)
  assert.equal(fields[0],"S"+(i+1))
  assert.equal(Number(fields[1]),i*10)
  return fields[2]==="" ? null : Number(fields[2])
})
assert.deepEqual(samples,[29.5,30,30.2,null,31,29.7])
function triggers(values,threshold,inclusive=true) {
  const meets = x=>x!=null && (inclusive ? x>=threshold : x>threshold)
  return values.flatMap((x,i)=>meets(values[i-1]) && meets(x) ? [i+1] : [])
}
assert.match(read("B/campus/guide-g2.md"),/达到或超过 30\.0/)
assert.match(read("C/campus/guide-g1.md"),/严格大于 30\.0/)
assert.deepEqual(triggers(samples,30),[3])
assert.deepEqual(triggers(samples,30,false),[])
assert(prompts.planFollowup.includes("29.9"))
const changed = samples.slice()
changed[1]=29.9
assert.deepEqual(triggers(changed,30),[])
const voltage = Array.from(prompts.methodTest.matchAll(/Q[1-4] (缺测|[0-9.]+)/g),m=>m[1]==="缺测"?null:Number(m[1]))
assert.deepEqual(voltage,[2.55,null,2.5,2.49])
assert.deepEqual(triggers(voltage,2.5),[])
assert.deepEqual(triggers([...voltage.slice(0,3),2.5],2.5),[4])

const shots=read("organizer/shoot.csv").split(/\r?\n/).slice(1)
assert.equal(shots.length,17)
for (const row of shots) {
  const fields=row.split(",")
  assert.equal(fields.length,10,row)
  assert(fields.slice(5).every(v=>!v), "模板不能预填实测记录")
}
const field=read("organizer/field.csv").split(/\r?\n/).slice(1)
assert.equal(field.length,11)
const all=[...shots,...field].map(row=>row.split(","))
assert.equal(new Set(all.map(fields=>fields[0])).size,all.length)
assert(all.every(fields=>fields.length===10&&fields.slice(5).every(v=>!v)))
console.log("素材自检通过。12 份分角色资料、8 条输入、教学判据与 28 个空白镜位已核对。未运行设备联测。")
