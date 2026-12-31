import {run,device,beacon,log,save,sleep,wait,send,assert,join,readFileSync} from './lab.mjs'
import {readdirSync} from 'node:fs'
await run(async()=>{
 const light=await beacon()
 const a=await device('R','调度台',light,'回执组'), w=await device('W','流水终端',light,a)
 await sleep(6000)
 const m=await send(a,'plan','只交给流水终端在自己的任务目录执行一次真实写入验收。用一条 node 命令在当前目录的 tick.log 追加一行 713，保持此命令运行五秒再退出。仅执行一次，最后报告写入后的内容。')
 const plan=async()=>(await a.flows()).plans.find(p=>p.id===m.planId)
 const lines=()=>readdirSync(w.work,{recursive:true}).filter(x=>x.endsWith('tick.log')).flatMap(x=>readFileSync(join(w.work,x),'utf-8').trim().split(/\r?\n/))
 const find=await wait(async()=>lines().includes('713'),'write',90000,150)
 log('written',{lines:lines(),marker:readdirSync(join(w.folder,'state.json.network','receipts'),{recursive:true}).some(x=>x.endsWith('.executing'))})
 await w.stop();await a.snap('lost');await sleep(11500);await w.start()
 await wait(async()=>(await plan())?.answer?.includes('可能已经执行'),'interrupted',65000,1200)
 await sleep(8500);await a.snap('final');await a.shot('final')
 let p=await plan()
 log('effect-check',{lines:lines(),phase:p.phase,answer:p.answer,accepted:p.events.filter(e=>e.endsWith('接手')).length})
 assert.deepEqual(lines(),['713']);assert.equal(p.phase,'blocked')
})
