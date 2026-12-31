// Offline Chat transport drives real native calls, file handoffs and commands.
// Nothing here writes a work product into a node or launches the site for it.
import assert from "node:assert/strict"
import {createHash,randomBytes} from "node:crypto"
import {createServer} from "node:http"
import {once} from "node:events"
import {execFileSync} from "node:child_process"
const ticket=randomBytes(8).toString("hex")
const sha=b=>createHash("sha256").update(b).digest("hex")
const site={"index.html":'<!doctype html><link rel="stylesheet" href="style.css"><a href="article.html">Issue '+ticket+'</a>',"article.html":'<!doctype html><h1>Harbor '+ticket+'</h1>',"style.css":"body{font:17px system-ui;color:#334455} /* "+ticket+" */"}
const accept=[],calls=[],runs=[]
let ids=[],probe,redo=false
const json=o=>({content:JSON.stringify(o)})
const tool=(name,args)=>({content:"",tool_calls:[{id:randomBytes(8).toString("hex"),type:"function",function:{name,arguments:JSON.stringify(args)}}]})
export async function model(q){
 const m=q.messages,content=m.map(v=>v.content).join("\n"),last=m.at(-1)
 if(content.includes("将本子网可承接的工作"))return json({answer:"文档核查"})
 if(content.includes("replyFormat")&&content.includes("FIELD-080")){
  const u=m.findLast(v=>v.role==="user").content
  const spec=JSON.parse(u.slice(u.indexOf("{")).split("\n")[0])
  if(content.includes("COPY-ONLY")){
   if(spec.correction)console.log("copy correction",String(spec.correction).slice(0,100))
   if(spec.stage==="reconcile")return json({answer:"PC-COPY-OK"})
   if(!content.includes(ids[1])&&last.role!=="tool"&&q.tools?.some(t=>t.function.name==="find_nodes"))return tool("find_nodes",{needs:["document.archive"]})
   return json({steps:[{id:"开发",node:ids[1],delivery:"files",check:(spec.assignments?.[ids[1]]||"")+" Studio 制作三份只读文件 COPY-ONLY"}]})
  }
  if(spec.stage==="reconcile"){
   if(spec.workerBlock){console.log("worker block",JSON.stringify(spec.workerBlock).slice(0,120));return json({blocked:"实际评审尚未通过"})}
   if(accept.length!==3)return json({blocked:"尚无手机请求记录"})
   return json({answer:"HANDSET-DELIVERED "+ticket+"\n"+"回传完整性验证 ".repeat(1260)+"完整回执末尾"})
  }
  if(!ids.slice(1,3).every(id=>content.includes(id))&&last.role!=="tool"&&q.tools?.some(t=>t.function.name==="find_nodes"))return tool("find_nodes",{needs:["document.archive"]})
  console.log("roster",ids.map(id=>content.includes(id)),Object.keys(spec),Object.values(spec.assignments||{}),spec.correction)
  const work=i=>spec.assignments?.[ids[i]]||""
  return json({steps:[{id:"开发",node:ids[1],delivery:"files",check:work(1)+" Studio 开发站点，三份文件一并交付"},{id:"评审",node:ids[2],delivery:"verify",depends:["开发"],check:work(2)+" Review 评审站点内容并校验实际摘要"},{id:"部署",node:ids[1],delivery:"action",depends:["开发","评审"],check:work(1)+" Studio 部署测试并由手机请求页面"}]})
 }
 const raw=content.match(/执行环境 (\{[^\n]+?\})。实际操作/g)?.at(-1)
 if(!raw){console.log("other",q.tools?.map(t=>t.function.name).join(",").slice(0,90));return json({answer:"文档核查"})}
 const env=JSON.parse(raw.slice(5,raw.lastIndexOf("。实际操作")))
 const {delivery:kind,inputs}=env
 const who=ids.indexOf(env.executingDevice.node)
 assert.equal(who,kind==="verify"?2:1)
 const stage=m.findLastIndex(v=>v.role==="user")
 const count=m.slice(stage).filter(v=>v.role==="tool").length
 const prev=String(last.content)
 console.log("native",kind,who,count,last.role,count?prev.slice(0,52).replace(/[A-Z]:\\[^\n]*/g,"[local]"):"")
 if(!count)runs.push({kind,who,at:Date.now(),inputs:Object.keys(inputs||{})})
 const up=inputs?.["开发"]
 let program
 if(kind==="files"){
  program="const fs=require('fs');for(const [n,b] of Object.entries("+JSON.stringify(site)+"))fs.writeFileSync(n,b);console.log('CREATED')"
 }else if(kind==="verify"){
  assert.ok(up)
  const hashes=Object.fromEntries(Object.entries(site).map(([k,v])=>[k,sha(v)]))
  program="const fs=require('fs'),crypto=require('crypto');for(const [k,h] of Object.entries("+JSON.stringify(hashes)+")){const b=fs.readFileSync('"+up+"/'+k);require('assert').equal(crypto.createHash('sha256').update(b).digest('hex'),h);console.log(k,h)};"+(redo?"console.log('VERIFIED')":"throw Error('TEST-REVIEW-BLOCK')")
 }else if(kind==="action"){
  assert.ok(up)
  program="const http=require('http'),fs=require('fs'),root='"+up+"/';const s=http.createServer((req,res)=>{const name=req.url==='/'?'index.html':req.url.slice(1);if(!['index.html','article.html','style.css'].includes(name))return res.writeHead(404).end();const b=fs.readFileSync(root+name);res.writeHead(200,{'Content-Length':b.length,'Connection':'close'});res.end(b);console.log(name,b.length)});s.listen(0,'127.0.0.1',()=>{http.get('http://127.0.0.1:"+probe.address().port+"/"+ticket+"/'+s.address().port,r=>{console.log('PROBE',r.statusCode);r.resume();s.close()})});setTimeout(()=>process.exit(1),15000).unref()"
 }else throw Error("unexpected contract "+kind)
 if(count===0)return tool("write_file",{path:"run.cjs",text:program})
 if(count===1)return tool("run_command",{command:"node run.cjs"})
 const passed=prev.includes(kind==="files"?"CREATED":kind==="verify"?"VERIFIED":"PROBE 200")&&prev.includes("exit 0")
 calls.push({kind,who,passed,at:Date.now(),output:prev.split("\n").filter(l=>/^(exit |article\.html|style\.css|index\.html|PROBE |VERIFIED|CREATED|Error: TEST-REVIEW)/.test(l)).slice(0,7)})
 if(!passed)return json({status:"blocked",result:"评审实际未通过，等待补充"})
 return json({status:"done",result:"已实测 "+kind,files:kind==="files"?Object.keys(site):undefined})
}
export async function delivery({pcs,pcIds,send,me,poll,adb,key,record,lab,sub,shutdown,boot}){
 ids=pcIds
 probe=createServer((req,res)=>{
  const [,token,port]=req.url.split("/")
  if(token!==ticket||!/^\d{4,5}$/.test(port))return res.writeHead(400).end()
  let bridged=false
  try{
   adb("reverse","--no-rebind","tcp:"+port,"tcp:"+port);bridged=true
   for(const [name,b] of Object.entries(site)){
    const path=name==="index.html"?"/":"/"+name
    const raw=execFileSync("adb",["shell","-T",'(printf \'GET '+path+' HTTP/1.0\\r\\nHost: localhost\\r\\n\\r\\n\'; sleep 1) | nc -q 2 -w 4 127.0.0.1 '+port+' | base64'],{timeout:6500,windowsHide:true}).toString()
    const response=Buffer.from(raw,"base64").toString()
    const body=response.slice(response.indexOf("\r\n\r\n")+4)
    assert.match(response,/^HTTP\/1\.[01] 200/)
    assert.equal(sha(body),sha(b))
    accept.push({path,status:200,sha256:sha(body),at:Date.now()})
   }
   res.writeHead(200).end()
  }catch(e){console.log("probe failed",e.message.slice(0,120));res.writeHead(500).end()}
  finally{if(bridged)adb("reverse","--remove","tcp:"+port)}
 })
 probe.listen(0,"127.0.0.1");await once(probe,"listening")
 const status=()=>send("status",{device:"local"})
 try{
  const {result:r}=await send("start",{device:"local",kind:"plan",text:"FIELD-080 由 Studio 开发站点，Review 评审，最后由 Studio 部署并验证。",key:key()})
  const state=async test=>poll(async()=>{let v=(await status()).plans[r.id];return v&&test(v)&&v},70)
  const req=m=>({device:"local",node:me.node,id:r.id,coordinator:m.coordinator,term:m.term,revision:m.revision})
  const blocked=await state(v=>v.phase==="blocked"||v.phase==="completed")
  const first=await send("detail",req(blocked))
  console.log("first",blocked.phase,first.task.steps?.map(s=>s.state),first.task.answer?.slice(-80))
  assert.equal(blocked.phase,"blocked");assert.ok(blocked.creator&&blocked.editable&&blocked.resumable)
  const step=Object.keys(blocked.redo)[0]
  assert.equal(first.proofs[step].kind,"verify")
  assert.equal(accept.length,0)
  const edit={...req(blocked),key:key(),text:"复核已交付的三个文件摘要，验证通过后继续部署。",step}
  await assert.rejects(send("redo",{...edit,revision:edit.revision+1}))
  await assert.rejects(send("redo",{...edit,coordinator:"wrong"}))
  redo=true
  await send("redo",edit)
  console.log("PASS review blocked and revision-bound redo")
  // Disconnect while the verifier is running, before the deployment gets
  // a response. The test phone can still issue HTTP outside the app process.
  await shutdown()
  const disconnectedAt=Date.now()
  await poll(()=>calls.some(c=>c.kind==="action"&&c.passed),45)
  await new Promise(resolve=>setTimeout(resolve,1500))
  const reconnectedAt=Date.now()
  send=await boot()
  assert.equal((await send("init")).node,me.node)
  const full=await state(v=>v.phase==="completed"&&!v.pendingFiles&&!v.detailDigest)
  assert.ok(full.revision>blocked.revision)
  assert.ok(disconnectedAt<calls.find(c=>c.kind==="action").at)
  const detail=await send("detail",req(full))
  assert.ok(!full.problem)
  assert.ok(detail.task.answer.endsWith("完整回执末尾"))
  const [sid,d]=Object.entries(detail.proofs).find(([,p])=>p.kind==="files")
  assert.ok(d.saved&&d.digest===Object.values(first.proofs).find(p=>p.kind==="files").digest)
  for(const [name,b] of Object.entries(site)){
   const data={...req(full),step:sid,digest:d.digest,text:name}
   const v=await send("output",data)
   assert.equal(v.text,b);assert.equal(v.sha256,sha(b))
   await assert.rejects(send("output",{...data,text:"../"+name}))
   await assert.rejects(send("output",{...data,digest:"wrong"}))
   const token=key()
   await send("output",{...data,key:token})
   assert.equal(adb("shell","cat",lab+"/"+sub+"/received-"+token),b)
  }
  assert.equal(calls.filter(v=>v.kind==="files").length,1)
  assert.equal(calls.filter(v=>v.kind==="action").length,1)
  assert.equal(accept.length,3)
  const report={task:r.id,term:full.term,round:full.round,disconnectedAt,reconnectedAt,verifiedAt:Date.now(),revision:full.revision,digest:d.digest,files:d.files,bytes:Buffer.byteLength(detail.task.answer),steps:detail.task.steps.map(s=>({state:s.state,name:s.name})),checks:Object.values(detail.proofs).map(d=>[d.kind,d.checks?.length||0])}
  console.log("PASS file retrieval after restart, verified on phone",report.bytes)
  await record("result",report)
  const {readFile}=await import("node:fs/promises")
  const {join}=await import("node:path")
  let summaries=[]
  await poll(async()=>{
   summaries=await Promise.all(pcs.map(async(pc,i)=>{
    const p=(await pc.action("plans")||[]).find(p=>p.goal?.includes("FIELD-080"))
    const folder=Object.values(p?.deliveries||{}).find(x=>x.digest===d.digest)?.folder
    let verified=0
    if(folder)for(const [name,b] of Object.entries(site)){
     assert.equal(sha(await readFile(join(folder,name))),sha(b));verified++
    }
    return {index:i,id:p?.id&&sha("plan\0"+p.id).slice(0,32),phase:p?.phase,revision:p?.revision,term:p?.term??0,round:p?.round??0,files:verified,full:p?.answer?.endsWith("完整回执末尾")}
   }))
   return summaries.every(s=>s.id===r.id&&s.phase==="completed"&&s.files===3&&s.revision===full.revision&&s.term===full.term&&s.round===(full.round??0)&&s.full)
  },65).catch(e=>{console.log("observers",summaries);throw e})
  await record("replicas",summaries)
  console.log("PASS verified signed replicas on",pcs.length,"PC nodes and phone, three files per node, same revision and term")
  if(process.env.HANDSET_LOSS){
   // Only displace our disposable files. Do not clear any receipt or alter a state file.
   const path=await import("node:path"),{rename}=await import("node:fs/promises")
   const read=()=>send("detail",req(full))
   const saved=async()=> (await read()).proofs[sid]
   const original=(await pcs[0].action("plans")).find(x=>x.id&&sha("plan\0"+x.id).slice(0,32)===r.id)
   const directory=Object.values(original.deliveries).find(v=>v.digest===d.digest).folder
   assert.equal(path.dirname(directory),pcs[0].home)
   const tmp=lab+"/"+sub
   const names=adb("shell","find",tmp,"-name","article.html").split("\n").filter(x=>x.includes("/received/"))
   assert.equal(names.length,1)
   const phonePath=names[0].trim()
   assert.ok(phonePath.startsWith(tmp+"/")&&!phonePath.includes("..")&&/^[A-Za-z0-9._/-]+$/.test(phonePath))
   const hash=sha(site["article.html"])
   const evidence={task:r.id,digest:d.digest,hash,before:await saved()}
   const pcFile=join(directory,"article.html")
   assert.equal(sha(await readFile(pcFile)),hash)
   adb("shell","mv",phonePath,phonePath+".held")
   try{
    const v=await read()
    evidence.localLost=v.proofs[sid]
    assert.deepEqual(v.proofs[sid].missing,["article.html"])
    assert.ok(!v.proofs[sid].sourceGone&&!v.state.pendingFiles&&v.state.stamp!==detail.state.stamp)
    await assert.rejects(send("output",{...req(full),step:sid,digest:d.digest,text:"article.html"}))
    assert.equal((await send("output",{...req(full),step:sid,digest:d.digest,text:"index.html"})).sha256,sha(site["index.html"]))
    assert.equal(sha(await readFile(pcFile)),hash)
   }finally{adb("shell","mv",phonePath+".held",phonePath)}
   assert.ok((await saved()).saved)
   console.log("PASS local loss isolated, other file readable, no redownload or broadcast")
   await rename(pcFile,pcFile+".held")
   try{
    evidence.sourceLost=await poll(async()=>{const v=await saved();return v.sourceGone&&v},40)
    assert.ok(evidence.sourceLost.saved)
    assert.equal((await send("output",{...req(full),step:sid,digest:d.digest,text:"article.html"})).sha256,hash)
   }finally{await rename(pcFile+".held",pcFile)}
   evidence.restored=await poll(async()=>{const v=await saved();return !v.sourceGone&&v.saved&&v},40)
   assert.equal(evidence.restored.digest,d.digest)
   assert.equal(sha(await readFile(pcFile)),hash)
   await record("availability",evidence)
   console.log("PASS source loss, surviving phone copy, same digest restored")
  }
  for(const name in site)site[name]+="\n"
  const id=await pcs[0].action("plan",{id:key(),payload:{goal:"FIELD-080 COPY-ONLY Studio 制作站点文件",discover:true}})
  const copyID=sha("plan\0"+id).slice(0,32)
  let lastCopy=""
  const copy=await poll(async()=>{
   const p=(await status()).plans[copyID]
   const stamp=JSON.stringify([p?.phase,p?.pendingFiles,p?.problem])
   if(stamp!==lastCopy){
    const pc=(await pcs[0].action("plans")).find(q=>q.id===id)
    console.log("copy sync",stamp,pc?.phase,pc?.answer?.slice(0,128))
    lastCopy=stamp
   }
   return p?.phase==="completed"&&!p.pendingFiles&&p
  },60)
  assert.ok(!copy.creator)
  const other={...req(copy),id:copyID}
  const proof=await send("detail",other)
  const [stepID,files]=Object.entries(proof.proofs).find(([,p])=>p.kind==="files")
  assert.ok(files.saved&&files.digest!==d.digest)
  for(const [name,b] of Object.entries(site)){
   const raw=await send("output",{...other,step:stepID,digest:files.digest,text:name})
   assert.equal(raw.sha256,sha(b))
   assert.equal(raw.text,b)
  }
  assert.ok(!(await status()).view.messages.some(m=>m.planId===copyID))
  await record("copy",{id:copyID,files:files.files,digest:files.digest,creator:!!copy.creator,phase:copy.phase,term:copy.term,revision:copy.revision})
  console.log("PASS PC-originated file copy on non-creator phone, no foreign conversation")
 }finally{probe.close();await record("execution",{runs,calls,accept})}
}
