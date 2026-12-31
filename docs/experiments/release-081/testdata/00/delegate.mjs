import {run,device,beacon,log,save,sleep,wait,clients,assert,join,root,readFileSync,txt} from './lab.mjs'
import {add,publish,maps,dm,start,view,monitor,answer,board,attempt} from './crosslib.mjs'
await run(async()=>{
 let l=await beacon()
 const a=await device('J','委托方主机',l,'月台社'),b=await device('K','个人工作站',l,'星桥社')
 const c=await device('L1','协作网关',l,'栈桥社'),d=await device('L2','分析部',l,c)
 const f=await device('J2','委托方副机',l,a)
 await publish(b,'星桥');await publish(c,'栈桥')
 await sleep(1800)
 await add(a,b,true);await add(a,c,true)
 const goal='请制作可复用的离线 Node.js 核算工具。三笔数据为甲+130、乙+290、甲-10；请交付实际可下载的 calc.cjs 和 totals.json 两个文件。脚本必须可运行，按人汇总并输出 JSON，执行后报告实测的总额和两人各自金额。'
 const jobs=[]
 for(let [label,x] of [['single',b],['multi',c]]){
  await attempt('start-'+label,async()=>{
   await dm(a,x,'关于本周结算，请看接下来的委托。')
   const p=a.page
   await p.click('.directComposer [data-co=direct]')
   await p.waitForSelector('#coPeople input[type=checkbox]:not(:disabled):checked',{state:'attached'})
   await p.fill('#coGoal',goal)
   await a.shot('request-'+label)
   const sent=p.waitForResponse(r=>r.url().endsWith('/api/station')&&r.request().postDataJSON()?.op==='coop.start')
   await p.click('#coop [data-co=start]')
   const res=await sent;assert(res.ok())
   let id=await res.json()
   log('request',{id,goal,label,peer:x.tag})
   let promise=monitor([a,x],id,label,350000)
   jobs.push({id,x,label,promise})
   await wait(async()=>(await view(x,id))?.Phase==='invited','consent',45000)
   await dm(x,a)
   await x.shot('invited')
   const acc=x.page.locator('[data-co=chatAccept][data-id="'+id+'"]')
   if(await acc.isVisible()){
    await acc.click();log('accepted-chat',{label})
   }else{log('no-chat-card',{label});await answer(x,id)}
  })
 }
 await sleep(3200)
 await Promise.all([a,b,c,d,f].map(x=>attempt('net-'+x.tag,()=>maps(x,'people','running'))))
 await Promise.all(jobs.map(j=>j.promise))
 for(const j of jobs){
  let result=await view(a,j.id)
  log('delivered',{label:j.label,phase:result.Phase,files:result.Files,attachments:result.Attachments,answer:result.Answer.slice(0,220)})
  for(const client of [a,j.x])await attempt('board-'+j.label+client.tag,()=>board(client,'done-'+j.label,j.id))
 }
 for(let x of clients)await x.snap('final')
})
