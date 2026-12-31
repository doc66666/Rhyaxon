import {run,device,beacon,log,save,append,sleep,wait,send,track,assert,clients,txt} from './lab.mjs'
import {maps,attempt} from './crosslib.mjs'
await run(async()=>{
 const light=await beacon()
 const a=await device('N1','总账台',light,'河西财务组')
 let live=[a],collecting=true,iteration=0
 const samples=async()=>{
   while(collecting){
     let nodes=live.slice()
     let obs=await Promise.all(nodes.map(async x=>{
       try{
        let [n,f]=await Promise.all([x.net(),x.flows()])
        return {tag:x.tag,peers:(n.peers||[]).map(({node,displayName,online,route,connected,tier,directFamily,via})=>({node,displayName,online,route,connected,tier,directFamily,via})),stats:n.stats,leader:f.desk?.choice?.node,plans:f.plans?.map(p=>[p.id,p.phase,p.paused])}
       }catch{return {tag:x.tag,unavailable:true}}
     }))
     append('observers',{at:new Date(),i:iteration++,obs})
     await sleep(1300)
   }
 }
 const scans=samples()
 const snapshot=async(label)=>{
  log('topology',{label,live:live.map(x=>x.tag)})
  await Promise.all(live.map(x=>attempt(label+x.tag,()=>maps(x,'own',label))))
 }
 async function join(t,n,x){
  if(!x.code)x.code=(await x.api('/api/setup',{op:'renew'})).offer
  assert(x.code)
  let y=await device(t,n,light,x)
  live.push(y)
  return y
 }
 try{
  let b=await join('N2','华北复核站',a)
  let c=await join('N3','编制台',b)
  let d=await join('N4','复核站',c)
  let e=await join('N5','复核站',d)
  await sleep(10000);await snapshot('chain')
  let f=await join('N6','合同与合规校验工作台第六号',b),g=await join('N7','独立对账台',b)
  await sleep(14500);await snapshot('branch')
  let list=(await a.flows()).desk
  save('choices',list)
  await a.page.click('[data-ui=leaveMap]');await a.page.locator('#input').waitFor();let inbound=a.page.waitForRequest(r=>r.url().endsWith('/api/station')&&r.postDataJSON()?.op==='plan');
  let original=await send(a,'plan','核算三笔不同币种的应付款，人民币为本位币。第一笔 135.40 美元按 7.21，第二笔 89.50 欧元按 7.80，第三笔人民币退回 12.51 元。逐笔按分四舍五入再合计。总账台负责生成每笔明细 CSV，华北复核站独立复算并交付 Markdown 差异报告，说明和先合计再舍入的差异，均需实际文件。')
  const sent=(await inbound).postDataJSON();let replay=await a.api('/api/station',sent);log('replay',{id:original.planId,replay});
  let result=track(a,original,'currency',520000)
  await attempt('wait-running',()=>wait(async()=>{let p=(await a.flows()).plans.find(p=>p.id===original.planId);return ['running','completed','blocked'].includes(p?.phase)},'plan start',65000))
  await attempt('pause',async()=>{await a.post('pausePlan',{id:original.planId});log('pause');await sleep(1800);await a.shot('paused');await a.snap('paused')})
  let chat=await send(a,'device','不修改任何任务。只回复 59 加 87 的和。')
  let chatting=track(a,chat,'aside')
  live=live.filter(x=>x!==c)
  await c.stop()
  await sleep(9000);await snapshot('lost9')
  await attempt('resume',async()=>{await a.post('resumePlan',{id:original.planId});log('resume')})
  await sleep(16000);await snapshot('lost28')
  await c.start();live.push(c)
  await sleep(14500);await snapshot('heal')
  light.stop();log('lighthouse-down')
  await sleep(8500);await snapshot('dark')
  light.start();log('lighthouse-up')
  await sleep(18000);await snapshot('relit')
  await Promise.all([result,chatting])
  await a.page.click('[data-ui=leaveMap]');await sleep(800);await a.shot('conversation')
  for(let x of live)await x.snap('final')
 }finally{collecting=false;await scans}
})
