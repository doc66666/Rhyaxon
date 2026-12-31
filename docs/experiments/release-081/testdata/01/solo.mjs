import {run,device,beacon,log,save,append,sleep,wait,send,track,clients,hash,root,assert,join,readFileSync,randomBytes} from './lab.mjs'
await run(async()=>{
 let S=await device('S','孤帆工作站',await beacon(),'单机工作室')
 await sleep(1700)
 await S.snap('before')
 let code='青屿'+randomBytes(3).toString('hex')
 const runOne=async(mode,text,id)=>{
  try{
   let m=await send(S,mode,text)
   await S.shot('sent-'+id)
   const r=await track(S,m,id)
   log('finished',{id,reply:r.rep.id,failed:r.rep.failed})
  }catch(e){log('exception',{id,error:e.message});await S.shot('err-'+id)}
 }
 await runOne('device','今天这批业务统一用代号'+code+'，金额单位是分。只回代号。','context')
 const work=[]
 for(const [mode,prompt,name] of [
  ['plan','按之前约定的代号和单位，完成订单核账。流水为 T1甲店收1250，T2乙店收830，T1甲店收1250（重复导入），T3甲店退240，T4乙店收99后整笔撤销。交付 ledger.csv 与 review.md，列出去重、撤销和退款后的分店净额与总额，用独立方法复核并报告代号、数字。','reconcile'],
  ['swarm','用之前业务代号制作独立排班审计。当天同一工位甲08:40至10:25、乙10:10至11:00、丙11:00至12:15、丁12:40至13:00，按左闭右开。列出冲突分钟数、合并后总使用分钟和空挡，交付含代号的 schedule.json 和可离线复算的 JavaScript，实际执行并报告结果。','schedule'],
  ['project','用 Node.js 标准库实现计费模块，沿用先前代号与单位。每单前30分钟免费，之后每满或不足15分钟加125，单笔封顶600。交付可 require 的 fee.cjs 导出函数 fee(minutes)，附 node:test 测试和 README.md，演示 0、30、31、45、46、90、91、120，负数和小数必须拒绝，实际测试后报告。','billing']
 ]){
   work.push(runOne(mode,prompt,name));await sleep(3800)
 }
 work.push(runOne('device','其他任务继续，不要改变它们。只答本批业务代号和 37×19 的积。','parallel'))
 await sleep(2300);await S.snap('concurrent');await S.shot('concurrent')
 await Promise.allSettled(work)
 await S.page.reload();await sleep(2300);await S.shot('reload');await S.snap('reload')
 await runOne('device','按之前几项已完成的实际结果，列出订单净额、工位使用分钟数，以及46分钟的计费。无需更改文件。','follow')
 await S.shot('final');await S.snap('final')
})
