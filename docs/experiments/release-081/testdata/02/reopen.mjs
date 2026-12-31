import {run,device,beacon,log,sleep,publish,add,dm,invite,respond,wait} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),a=await device('A','青谷',l,'青谷事务所'),b=await device('B','海风',l,'海风工作室')
 await publish(b);await add(a,b)
 await dm(b,a)
 for(let label of ['cold','stay','reopen']){
  const goal=({cold:'请协助复核一份预算',stay:'请帮忙设计门票方案',reopen:'请核对活动执行计划'})[label]+'，整理关键约束、计算过程和风险。'
  if(label!=='cold')await a.page.click('#coop [data-co=close]')
  await invite(a,goal,label==='reopen')
  if(label!=='stay'){
   await sleep(3800)
   await b.page.reload({waitUntil:'domcontentloaded'})
   await dm(b,a)
  }
  let t=Date.now(),r=b.page.locator('[data-co=chatDecline]').first()
  await sleep(1250)
  log('at1250',{label,visible:await r.isVisible(),elapsed:Date.now()-t})
  if(!await r.isVisible())await b.shot(label+'-missing')
  await respond(b,goal,false,label)
  await a.page.locator('#coActions [data-co=reselect]').waitFor()
  await a.shot('responded-'+label)
 }
})
