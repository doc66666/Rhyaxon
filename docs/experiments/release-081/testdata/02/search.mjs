import {run,device,beacon,log,sleep,publish,add,dm,invite,respond,wait} from './ui.mjs'
await run(async()=>{
 let l=await beacon(),a=await device('A','青谷',l,'青谷事务所'),b=await device('B','海风',l,'海风工作室')
 await publish(b);await add(a,b);await dm(b,a)
 await b.page.setViewportSize({width:980,height:630})
 for(let i=1;i<=5;i++){
  let goal='第'+i+'次审阅季度报告，请对照三次活动的现金流和费用明细出具建议。'
  if(i>1)await a.page.click('#coop [data-co=close]')
  let t=Date.now()
  await invite(a,goal)
  let btn=b.page.locator('[data-co=chatAccept]')
  await btn.waitFor({timeout:25000})
  log('arrival',{i,elapsed:Date.now()-t})
  if(i%2===1){
    await b.page.reload({waitUntil:'domcontentloaded'})
    await dm(b,a);t=Date.now()
    await btn.waitFor({timeout:17000})
    log('reopen',{i,elapsed:Date.now()-t})
  }
  const box=b.page.locator('#privateMessages')
  if((await box.innerText()).includes('还没有消息'))throw Error('contradictory placeholder')
  if(i===5){
   const search=b.page.locator('.dmSearch input')
   await search.fill('第5次审阅')
   await btn.waitFor()
   if(await box.locator('.co-thread article').count()!==1)throw Error('filtered card')
   await b.shot('filtered')
   await search.fill('并无此委托')
   await box.getByText('未找到匹配的消息、附件或委托').waitFor()
   await search.fill('')
   await btn.waitFor()
   if(await box.locator('.co-thread article').count()!==5)throw Error('restore history')
   log('filtered-restored',{i})
  }
  await respond(b,goal,false,'refuse'+i)
  await a.page.locator('#coActions [data-co=reselect]').waitFor()
  await b.shot('closed'+i)
 }
})
