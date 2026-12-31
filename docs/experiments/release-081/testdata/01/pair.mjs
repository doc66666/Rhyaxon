import {run,device,beacon,log,save,sleep,wait,send,track,assert,join,root,readFileSync} from './lab.mjs'
import {maps,attempt} from './crosslib.mjs'
await run(async()=>{
 let l=await beacon(),x=await device('P','集成主机',l,'开发组')
 const text=JSON.parse(readFileSync(join(root,'..','solo1','events.jsonl'),'utf8').split('\n').find(s=>s.includes('"mode":"project"'))).text
 await sleep(2000)
 await send(x,'device','今天这批业务统一用代号青屿b5ca6d，金额单位是分。只回代号。').then(m=>track(x,m,'pre'))
 async function project(label){
  const p=x.page
  await p.selectOption('#execScope','project')
  await p.fill('#input',text)
  let res=p.waitForResponse(r=>r.url().endsWith('/api/station')&&r.request().postDataJSON()?.op==='plan')
  await p.click('#send')
  let r=await res,s=await r.text()
  log('project',{label,status:r.status(),body:s.slice(0,200),req:r.request().postDataJSON()})
  await sleep(850);await x.shot(label);await x.snap(label)
  log('draft',{label,mode:await p.locator('#execScope').inputValue(),retained:await p.inputValue('#input')===text})
  if(r.ok()){
   let m=await wait(async()=>(await x.st()).messages.findLast(m=>m.planId&&m.text===text),'paired project recorded')
   return track(x,m,label+'-end')
  }
 }
 let solo=await project('idle')
 if(solo)return
 let y=await device('Q','研发节点',l,x)
 await sleep(8500);await x.snap('paired')
 let q=project('paired-submit')
 await sleep(3200);await y.shot('paired-worker')
 let r=await q
 if(!r)return
 await sleep(1500);await x.shot('result')
 await x.snap('final');await y.snap('final')
})
