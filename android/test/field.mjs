// Only disposable identities and local mock model traffic. No production tokens.
import assert from "node:assert/strict"
import {writeFile,mkdir} from "node:fs/promises"
import {resolve} from "node:path"
const root=resolve(process.env.HANDSET_EVIDENCE||".local/android-lab/061-field")
const record=(name,v)=>writeFile(resolve(root,name+".json"),JSON.stringify(v,null,2))
let pcIds=[]
export {model} from "./delivery.mjs"
const visible=n=>{
 const peers=n.peers.filter(p=>p.mapId).map(({mapId,connected,online,route,lastHelper,viaAt,displayName,legacy})=>({mapId,connected,online,route,lastHelper,viaAt,displayName,legacy}))
 const rows=n.topology||[]
 const vertices=new Set(rows.flatMap(r=>[r.id,...(r.links||[]).map(e=>e.to)]))
 const activity=peers.filter(p=>p.online&&p.connected&&["direct","relay"].includes(p.route)).map(p=>[rows[0]?.id,p.mapId,p.route])
 return {peers,topology:rows,activity,paired:peers.length,vertices:[...vertices],at:Date.now()}
}
export async function field({pc,boot,shutdown,poll,address,code,key,lab,sub,adb,folder,server}){
 await mkdir(root,{recursive:true})
 const a=await pc("Harbor")
 const net=await a.setup("create",{name:"验收"})
 await a.finish()
 let send=await boot()
 await send("init")
 await send("setup",{op:"register",address,code})
 await send("setup",{op:"join",code:net.offer})
 let me=await send("setup",{op:"finish",name:"测试手机"})
 if(me.waiting||me.pending)me=await send("setup",{op:"retry"})
 assert.ok(me.done)
 const b=await pc("Studio"),d=await pc("Review")
 for(const p of [b,d]){
   await p.setup("join",{code:net.offer})
   assert.ok((await p.finish()).done)
 }
 const pcs=[a,b,d]
 const count=Number(process.env.HANDSET_SIZE||4)
 for(let i=4;i<count;i++){
  const pcExtra=await pc("Observer"+i)
  await pcExtra.setup("join",{code:net.offer})
  assert.ok((await pcExtra.finish()).done)
  pcs.push(pcExtra)
 }
 pcIds=await Promise.all(pcs.map(async p=>(await p.state()).node))
 const current=await send("status",{device:"local"})
 const self=current.capacity[Object.keys(current.identities).find(x=>current.identities[x]==="local")]
 assert.ok(self&&self.slots===0&&!self.queueable&&!self.unlimited&&!self.dispatch)
 const desk=await poll(async()=>{const p=(await a.state()).desk.peers.find(t=>t.node===me.node);return p?.online&&p.allowed&&p})
 assert.equal(desk.executable,false)
 const choice=(await a.state()).desk.choice
 await assert.rejects(a.action("desk.choose",{peer:me.node,afterSeq:choice.version}),/station desk.choose (4|5)/)
 await assert.rejects(a.action("desk.send",{peer:me.node,payload:{key:key(),text:"PHONE-081-EXECUTE-CHECK"}}),/station desk.send (4|5)/)
 assert.equal((await a.state()).desk.choice.node,choice.node)
 assert.ok(!(await send("status",{device:"local"})).view.messages?.some(m=>m.text.includes("PHONE-081-EXECUTE-CHECK")))
 console.log("PASS reject selection and desk.send on authorized online handset")
 await record("eligibility",{platform:"android",local:{slots:self.slots,unlimited:self.unlimited,dispatch:self.dispatch,queueable:self.queueable},desk:{online:desk.online,allowed:desk.allowed,executable:desk.executable}})
 console.log("PASS online authorized phone non-executable on both ends")
 const panel=async()=>(await send("panel",{device:"local",kind:"devices"})).result
 const capture=async()=>{
   const start=Date.now()
   const [phone,...desks]=await Promise.all([panel(),...pcs.map(p=>p.action("network",{id:"visible"}))])
   const end=Date.now()
   const views=[phone,...desks].map(visible)
   return {phone,start,end,views}
 }
 if(process.env.HANDSET_LOCALITY){
  for(const p of [b,d])await a.action("refreshPeer",{peer:(await p.state()).node})
  const {locality}=await import("./locality.mjs")
  return locality({pcs,pcIds,poll,send,key,record})
 }
 if(process.env.HANDSET_RECONNECT){
  assert.equal(count,4)
  for(const p of [b,d])await a.action("refreshPeer",{peer:(await p.state()).node})
  const live=async()=>Promise.all(pcs.map(async p=>visible(await p.action("network",{id:"visible"}))))
  const complete=(views,ids)=>views.every(v=>{
   const from=v.topology[0].id
   const targets=ids.filter(id=>id!==from)
   return v.activity.length===targets.length&&targets.every(id=>v.activity.some(([x,y])=>x===from&&y===id))
  })
  // Give automatic bridge repair the opportunity to link the three
  // leaves before a phone selection changes the topology.
  await poll(async()=>{
   const desks=await live()
   return desks[1].activity.some(([,to])=>to===desks[2].topology[0].id)
  },32).catch(()=>{})
  let previous
  const before=await poll(async()=>{
   previous=(await capture()).views
   if(complete(previous,previous.map(v=>v.topology[0].id)))return previous
   for(const p of await send("discover"))await send("select",{id:p.id})
  },42).catch(()=>{console.log("precondition",previous.map(v=>[v.paired,v.activity.length]));throw Error("expected complete graph before disconnect")})
  const ids=before.map(v=>v.topology[0].id)
  assert.equal(new Set(ids).size,4)
  await record("connected",before)
  await shutdown()
  const offline=await poll(async()=>{
   const views=await live()
   return complete(views,ids.slice(1))&&views
  },80)
  await record("disconnected",offline)
  send=await boot()
  assert.equal((await send("init")).node,me.node)
  const returned=await poll(async()=>{
   const {views}=await capture()
   return complete(views,ids)&&views
  },80)
  await record("rejoined",returned)
  console.log("PASS real phone stop and restart, same identity, three Windows nodes each 3-2-3 active links")
  return
 }
 let last
 await poll(async()=>{
   last=await capture()
   return last.views.every(v=>v.vertices.length===count&&v.topology.length===count&&v.activity.length>0)&&
    last.views[0].paired<count-1&&last.views.every(v=>v.activity.every(([from,to,route])=>last.views.some(w=>w.activity.some(([x,y,r])=>x===to&&y===from&&r===route))))
 },48).catch(()=>{console.log("views",last.views.map(v=>[v.paired,v.vertices.length,v.topology.length]));throw Error("sparse graph failed")})
 const {phone,start,end,views}=last
 assert.equal(phone.topology[0].id,phone.mapId)
 assert.equal(new Set(views.map(v=>v.topology[0].id)).size,count)
 assert.ok(views.every(v=>v.vertices.every(id=>views[0].vertices.includes(id))))
 // Save the actual Android projection with profile details limited to lab names.
 const safe={...phone,profile:{displayName:"测试手机"},peers:phone.peers.map(p=>({...p,profile:{displayName:p.displayName}}))}
 await record("observation",{start,end,views,phone:safe})
 console.log("PASS sparse observers",end-start,"ms",views.map(v=>[v.paired,v.vertices.length,v.activity.length]))
 if(!process.env.HANDSET_DELIVERY)return
 for(const p of [b,d])await a.action("refreshPeer",{peer:(await p.state()).node})
 const {delivery}=await import("./delivery.mjs")
 await delivery({pcs,pcIds,send,me,poll,adb,key,record,lab,sub,shutdown,boot})
}
