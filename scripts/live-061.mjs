import {spawn} from 'node:child_process'
import {resolve} from 'node:path'
import {mkdtemp,mkdir,writeFile,appendFile} from 'node:fs/promises'
import {setTimeout as delay} from 'node:timers/promises'
import {createServer} from 'node:net'
import {createHash} from 'node:crypto'
import assert from 'node:assert/strict'
const root=await mkdtemp(resolve(process.argv[2],'trial-'))
console.log(root)
const children=[]
const goal=process.env.RHYAX_TEST_GOAL||"本机开发博客网站，云电脑进行评价，云服务器部署"
async function station(i,name,primary){
 const dir=resolve(root,''+i),work=resolve(dir,'work')
 await mkdir(work,{recursive:true})
 const sock=createServer()
 await new Promise(r=>sock.listen(0,'127.0.0.1',r))
 const port=sock.address().port
 await new Promise(r=>sock.close(r))
 const url='http://127.0.0.1:'+port
 const p=spawn(process.env.RHYAX_EVAL_BINARY,['-node','auto','-state',resolve(dir,'node.json'),'-workspace',work,'-port',''+port,'-mesh-udp','127.0.0.1:0'],{cwd:dir,windowsHide:true,stdio:['ignore','ignore','pipe']})
 children.push(p)
 p.stderr.on('data',b=>appendFile(resolve(dir,'process.log'),b))
 for(let n=0;;n++){
   if(await fetch(url+'/').then(r=>r.ok).catch(()=>false)) break
   if(n>=100||p.exitCode!=null)throw Error('start '+dir)
   await delay(150)
 }
 async function post(q,path='/api/station'){
  const r=await fetch(url+path,{method:'POST',headers:{'Content-Type':'application/json',Origin:url},body:JSON.stringify(q)})
  if(!r.ok)throw Error(q.op+' '+r.status+' '+(await r.text()).slice(0,220))
  return r.json()
 }
 const flows=async()=>await(await fetch(url+'/api/flows')).json()
 const {node}=await post(primary?{mode:'join',invitation:await primary.post({op:'inviteOwn'})}:{mode:'create'},'/api/enroll')
 const {scan,draft}=await post({op:'profile.review'})
 draft.name=name
 await post({op:'profile.save',payload:{scan,draft}})
 console.log(i,name,node)
 return {node,flows,post,dir}
}
try{
 const a=await station(0,'4060笔记本')
 const b=await station(1,'云电脑',a),c=await station(2,'云服务器',a),d=await station(3,'手机模拟节点',a)
 const group=[a,b,c,d]
 async function snapshot(suffix){
  for(const x of group)await writeFile(resolve(x.dir,suffix+'.json'),JSON.stringify({network:await x.post({op:'network'}),flows:await x.flows()},null,2))
 }
 await a.post({op:'desk.choose',peer:c.node,afterSeq:(await a.flows()).desk.choice.version})
 await delay(2000)
 await snapshot('before')
 if(process.argv.includes('--submit')){
   assert(process.env.RHYAX_API_KEY)
   const id=await a.post({op:'plan',payload:{goal,discover:true}})
   console.log('submitted',id)
   let last='',plan
   for(;;){
    await delay(1500)
    plan=(await c.flows()).plans.find(p=>p.id===id)
    if(plan&&last!==JSON.stringify(plan)){
      last=JSON.stringify(plan)
      await appendFile(resolve(root,'events.jsonl'),JSON.stringify({at:new Date(),plan})+'\n')
      console.log(new Date(),plan.phase,plan.state,plan.events?.at(-1)?.slice(0,160))
    }
    if(['done','completed','failed','cancelled'].includes(plan?.phase)||plan?.phase==='blocked'&&plan.answer)break
   }
   for(let i=0;i<60;i++){
    await delay(1000)
    const copy=(await a.flows()).plans.find(p=>p.id===id)
    if(copy?.phase===plan.phase&&copy.answer===plan.answer&&!copy.detailDigest&&Object.values(copy.deliveries||{}).every(d=>!d.digest||d.folder))break
   }
   await snapshot('after')
   console.log(plan?.phase,plan?.answer?.slice(0,360))
   const urls=new Set(plan?.answer?.match(/https?:\/\/(?:127\.0\.0\.1|localhost):\d+[/a-zA-Z0-9._-]*/g))
   for(const u of urls){
     const r=await fetch(u,{redirect:'error',signal:AbortSignal.timeout(6000)}),b=Buffer.from(await r.arrayBuffer())
     assert.equal(r.status,200)
     assert(b.length>0)
     const evidence={url:u,status:r.status,bytes:b.length,sha256:createHash('sha256').update(b).digest('hex'),title:b.toString().match(/<title>(.*?)<\/title>/i)?.[1]}
     console.log(evidence)
     await appendFile(resolve(root,'http.jsonl'),JSON.stringify(evidence)+'\n')
   }
   assert.equal((await a.flows()).plans.find(p=>p.id===id)?.answer,plan?.answer)
   assert.equal(plan?.phase,"completed")
   assert(plan?.answer&&Object.keys(plan.deliveries||{}).length)
   const replica=(await a.flows()).plans.find(p=>p.id===id)
   assert.deepEqual(replica.partial,plan.partial)
   for(const [step,d] of Object.entries(plan.deliveries)){
     if(d.digest)assert(replica.deliveries[step].folder&&replica.deliveries[step].digest===d.digest)
   }
   assert(urls.size>0,"delivery has no testable local URL")
 }
}finally{for(const p of children)p.kill()}
