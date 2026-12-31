// A starts two top-level swarm tasks. C holds each task and B owns its branch.
// Only the model transport is synthetic. Both PCs must run the real commands.
import assert from "node:assert/strict"
import {randomBytes,createHash} from "node:crypto"
import {readFile,writeFile,mkdir} from "node:fs/promises"
import {resolve} from "node:path"
const hash=b=>createHash("sha256").update(b).digest("hex")
const nonce=randomBytes(8).toString("hex")
const receipts=[]
let ids=[],dirs=[],operation=""
const json=v=>({content:JSON.stringify(v)})
const tool=(name,args)=>({content:"",tool_calls:[{id:randomBytes(8).toString("hex"),type:"function",function:{name,arguments:JSON.stringify(args)}}]})
export async function model(q){
 const m=q.messages,all=m.map(x=>x.content).join("\n")
 const raw=all.match(/执行环境 (\{[^\n]+?\})。交接文件/)
 if(!raw){
  if(operation)console.log("no execution environment",q.tools?.map(t=>t.function.name),all.includes("LOCALITY-081"))
  return json({answer:"文档核查"})
 }
 const env=JSON.parse(raw[1]),who=ids.indexOf(env.executingDevice.node)
 assert.ok(who===1||who===2)
 const branch="BRANCH-"+operation+"-"+nonce
 const done="FINISH-"+operation+"-"+nonce
 const count=m.slice(m.findLastIndex(v=>v.role==="user")).filter(v=>v.role==="tool").length
 console.log("run",operation,who,count,all.includes(branch))
 if(who===2&&all.includes(branch))return json({action:"complete",text:done})
 const payload=nonce+"-output-"+who
 const path=resolve(dirs[who],"output.txt")
 const code="const fs=require('fs'),a=require('assert'),f="+JSON.stringify(path)+",v="+JSON.stringify(payload)+";"+
  (operation==="make"?"fs.writeFileSync(f,v,{flag:'wx'});a.equal(fs.readFileSync(f,'utf8'),v);":"a.equal(fs.readFileSync(f,'utf8'),v);fs.unlinkSync(f);a.ok(!fs.existsSync(f));")+
  "console.log('OK-"+nonce+"',f)"
 if(count===0)return tool("write_file",{path:"run.cjs",text:code})
 if(count===1)return tool("run_command",{command:"node run.cjs"})
 const last=String(m.at(-1).content)
 if(!last.includes("exit 0")||!last.includes("OK-"+nonce)){
  console.log("command problem",last.slice(0,140))
  return json({action:"escalate",text:"No receipt"})
 }
 receipts.push({operation,actor:who===1?"B":"C",at:Date.now(),output:last.slice(0,500)})
 if(who===1)return json({action:"complete",text:branch})
 return json({action:"gather",text:"C 已完成 "+operation,requests:[{kind:"delegate",node:ids[1],question:"LOCALITY-081 "+operation+" 处理 Studio 的独立测试目录，保留其他文件"}]})
}
export async function locality({pcs,pcIds,poll,key,record,send}){
 assert.equal(pcs.length,3)
 ids=pcIds
 dirs=pcs.map(p=>resolve(p.home,"verify-"+nonce))
 for(const [i,dir] of dirs.entries()){
  await mkdir(dir)
  await writeFile(resolve(dir,"keep.txt"),nonce+"-keep-"+i)
  if(!i)await writeFile(resolve(dir,"output.txt"),nonce+"-original")
 }
 const snap=()=>Promise.all(dirs.map(async(dir,i)=>{
  const output=await readFile(resolve(dir,"output.txt")).catch(e=>{if(e.code!=="ENOENT")throw e})
  const keep=hash(await readFile(resolve(dir,"keep.txt")))
  return {actor:"ABC"[i],dir,keep,output:output?hash(output):null}
 }))
 const before=await snap(),runs=[]
 const a=pcs[0]
 for(const op of ["make","clean"]){
  operation=op
  const goal="LOCALITY-081 "+op+" "+nonce+" "+(op==="make"?"在两台远端各做一份成品":"只清理两台远端各自的成品")+"，保留其他文件和发起端原件"
  const id=await a.action("plan",{id:key(),payload:{goal,swarm:true,discover:true,peers:[ids[2]],entry:ids[2]}})
  let last
  const r=await poll(async()=>{
   last=(await a.action("plans")).find(x=>x.id===id)
   return last&&["blocked","failed","completed"].includes(last.phase)&&last
  },48).catch(()=>{console.log("timed out",last?.phase,last?.problem);throw Error("swarm timeout")})
  console.log("swarm",id,r.phase,r.problem,r.answer?.slice(0,80))
  assert.equal(r.phase,"completed")
  assert.ok(r.answer.includes("FINISH-"+op+"-"+nonce))
  const after=await snap()
  assert.deepEqual(after[0],before[0])
  for(const i of [1,2]){
   assert.equal(after[i].keep,before[i].keep)
   assert.equal(after[i].output,op==="make"?hash(nonce+"-output-"+i):null)
  }
  const mobileID=hash("plan\0"+id).slice(0,32)
  const view=await poll(async()=>{
   const v=await send("status",{device:"local"})
   return v.plans?.[mobileID]?.phase==="completed"&&v
  },40)
  assert.ok(!view.view.messages?.some(m=>m.text.includes(nonce)))
  const rows=await poll(async()=>{
   const all=(await (await fetch(a.url+"/api/state")).json()).messages||[]
   const pairs=all.filter(m=>m.planId===id)
   return pairs.some(m=>m.text.includes(r.answer))&&pairs
  })
  assert.equal(rows.length,2)
  assert.equal(rows.filter(m=>m.text.includes(r.answer)).length,1)
  const status=await Promise.all(pcs.map(async p=>{
   const plan=(await p.action("plans")).find(x=>x.id===id)
   return {phase:plan?.phase,revision:plan?.revision,answer:plan?.answer}
  }))
  assert.ok(status.every(p=>p.phase==="completed"&&p.answer===r.answer))
  runs.push({op,id,after,answer:r.answer,messages:rows.length,phone:view.plans[mobileID].phase,status})
  await record("locality",{before,runs,receipts})
 }
 assert.deepEqual(receipts.map(r=>r.actor),["C","B","C","B"])
 console.log("PASS C then B, both write and clean own outputs, A original and three unrelated hashes unchanged")
}