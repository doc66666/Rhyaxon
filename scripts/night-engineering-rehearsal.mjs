// Four archived clients. Test admission, the real Node sandbox and live
// steering without any external provider, generated source, or deliverable.
import assert from "node:assert/strict"
import {createHash} from "node:crypto"
import {readFile} from "node:fs/promises"
import {join} from "node:path"
import {setTimeout as delay} from "node:timers/promises"
import {withNightFixture} from "./night-rehearsal.mjs"

const text=async path=>(await readFile(path,"utf8")).trim()
const json=async path=>JSON.parse(await text(path))
const brief=await text("lab/night/engineering/brief.txt")
const follow=await text("lab/night/engineering/followup.txt")
const hash=value=>createHash("sha256").update(value).digest("hex")
const verbose=process.argv.includes("--verbose")
const step="metrics"
let nodes, firstNavigator, delivered, started=false
const neverWrite="BLOCKED: 离线联调仅核对授权、题面与追加送达，不生成工程文件。"

async function fixture(request){
  const {messages,tools=[]}=request
  const last=String(messages.findLast(m=>m.role==="user")?.content??"")
  if(last.includes('"stage"')&&last.includes('"replyFormat"')){
    const data=JSON.parse(last.slice(last.indexOf("{")))
    if(data.stage==="navigator"){
      firstNavigator??=data
      return JSON.stringify({steps:[{id:step,node:nodes.B.id,check:"汇总链路统计并核对原始记录"}]})
    }
    return JSON.stringify({blocked:neverWrite})
  }
  if(tools.some(t=>t.function?.name==="read_task")){
    const read=messages.some(m=>m.role==="tool"&&m.content?.includes(brief))
    const guided=messages.some(m=>m.role==="user"&&m.content?.includes(follow))
    if(verbose)console.log("worker", {read,guided,turns:messages.length})
    if(!started){
      started=true
      // The real CLI polls for an executing step. Let the guide interrupt
      // this outstanding model turn, including on a slow first launch.
      await delay(2900)
    }
    if(!read && !messages.some(m=>m.role==="tool")){
      return {tool_calls:[{id:"read_goal",type:"function",function:{name:"read_task",arguments:"{}"}}]}
    }
    if(guided&&read)delivered=true
    return neverWrite
  }
  return JSON.stringify({answer:"离线联调"})
}

await withNightFixture(fixture,async ctx=>{
  nodes=ctx.nodes
  const {A,B,C,D}=nodes
  const {calls,cli,grant,bindRoles,output,root}=ctx
  assert.equal(new Set([A,B,C,D].map(x=>x.id.split("/")[0])).size,1)
  await bindRoles("campus",nodes)
  const secrets=[]
  for(const x of Object.values(nodes)){
    secrets.push(x.profile.material)
    const course=await text(join(root,x.role,"Lab/campus/course.md"))
    secrets.push(...course.split(/\r?\n/).filter(line=>line.length>18&&!line.startsWith("#")))
  }
  // A valid text plan includes classroom wording, yet cannot grant a
  // project. Issue B's project authorization last to check this boundary.
  await grant(A,B,"Plan")
  for(const worker of [C,D,B]){
    if(worker===B)await assert.rejects(cli(A,"ready","engineering"),/请在 B .*授权/)
    const offer=await grant(A,worker,"Project")
    assert.equal(offer.peer,A.id)
    assert.equal(offer.kind,"plan")
    assert.equal(offer.project,true)
    assert(!offer.boundTask && Date.parse(offer.expires)>Date.now())
    const p=offer.profile
    assert(p.slots>0 && p.tools.includes("node"))
    assert(!p.material && !p.peerReads && !p.files?.length && !p.devices?.length)
  }
  const before=calls.length
  try {
    await cli(A,"ready","engineering")
  } catch (error) {
    const rows=(await A.post("network")).peers
    for(const x of [B,C,D]){
      const match=g=>g.kind==="plan"&&g.project&&g.peer===A.id&&!g.boundTask
      const direct=await A.post("list",{peer:x.id})
      console.log(x.role,"active engineering grant",{
        cached:!!rows.find(p=>p.node===x.id)?.shares?.some(match),direct:!!direct?.some(match),
      })
    }
    throw error
  }
  assert.equal((await A.post("plans")??[]).length,0,"ready submitted a plan")
  const log=await cli(A,"run","engineering","--send","--append","--seconds","55")
  const receipt=await json(join(output,"control","engineering-1.json"))
  const plan=(await A.post("plans")??[]).find(p=>p.id===receipt.id)
  assert(plan?.project && !plan.swarm)
  if(verbose)console.log("phase",plan.phase,"events",plan.events?.slice(-2),"CLI",log.slice(-380))
  assert.equal(receipt.goal,hash(brief))
  assert.equal(firstNavigator?.goal,brief,"coordinator did not receive the engineering brief")
  assert.equal(firstNavigator.devices.length,3,"expected three authorized workers")
  assert.deepEqual(firstNavigator.devices.map(d=>d.node).sort(),[B.id,C.id,D.id].sort())
  assert(started,"worker did not receive the project toolset")
  assert(receipt.amended,"CLI did not append to an active step")
  assert.equal(plan.changes?.filter(c=>c.origin===step&&c.action==="guide"&&c.text===follow).length,1)
  const rows=(await text(join(output,"runs","engineering-1.jsonl"))).split("\n").map(JSON.parse)
  assert(rows.some(r=>r.type==="progress"&&r.steps?.some(s=>s.role==="B"&&s.active)))
  const edits=rows.filter(r=>r.type==="append")
  assert.equal(edits.length,1)
  assert.equal(edits[0].step,1)
  assert.equal(edits[0].digest,hash(follow))
  assert(delivered,"worker model did not receive both the original CSV and follow-up")
  for(const request of calls.slice(before)){
    const raw=JSON.stringify(request)
    assert(!secrets.some(line=>raw.includes(line)),"guide contents or material ID leaked into engineering")
  }
  assert(!plan.folder)
  console.log("OK 4 paired clients, text-only grant rejected, 3 project grants, Node sandbox, original CSV, 1 live amendment, no lecture content")
  console.log("Intentional stop before code generation. No project acceptance or model-quality claim.")
})
