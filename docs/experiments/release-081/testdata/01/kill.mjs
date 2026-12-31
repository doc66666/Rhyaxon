import {readdirSync} from 'node:fs';import {run,device,beacon,log,save,append,sleep,wait,send,track,clients,assert,join,root,readFileSync,txt} from './lab.mjs'
import {maps,attempt} from './crosslib.mjs'
await run(async()=>{
 const light=await beacon()
 let a=await device('R','调度台',light,'桥西'),b=await device('W','物流终端',light,a)
 await sleep(6500)
 const m=await send(a,'plan','只由物流终端完成一次装箱配载优化，车辆载重 12 公斤，每件只有一个，重量与收益分别为 A(6,16)、B(4,12)、C(2,9)、D(5,14)、E(3,11)、F(1,3)。列出最优组合及总收益，用 JavaScript 穷举复核所有组合，实际运行并交付 pack.js 与 best.json。')
 let find=async()=>(await a.flows()).plans.find(p=>p.id===m.planId)
 let first=await wait(async()=>{let p=await find();return p?.steps?.some(t=>t.node===b.id&&p.state[t.id]==='running')&&p},'worker take',70000)
 save('first',first);const check=()=>log('receipts',{files:readdirSync(join(b.folder,'state.json.network','receipts'),{recursive:true}).map(s=>s.split('.').slice(1).join('.'))});check();await sleep(1650);check();await b.snap('accepted');await a.snap('accepted')
 await b.stop();check()
 await a.shot('lost');await sleep(11000);await a.snap('lost')
 await maps(a,'own','off');await a.page.click('[data-ui=leaveMap]')
 await b.start();log('restarted')
 let prev='',finish=Date.now()+105000
 while(Date.now()<finish){
  let p=await find()
  let key=txt([p.phase,p.state,p.events?.at(-1),p.answer,p.paused])
  if(key!==prev){append('history',{at:new Date(),p});log('status',{phase:p.phase,paused:p.paused,state:p.state,last:p.events?.at(-1),answer:p.answer?.slice(0,150)});prev=key}
  if(['completed','cancelled','failed'].includes(p.phase))break
  await sleep(1600)
 }
 await sleep(3300);await a.snap('final');await b.snap('final');await a.shot('after');await b.shot('after')
 await a.page.click('#dockTabs [data-value="tasks"]').catch(()=>{})
 await sleep(1300);await a.shot('status')
})
