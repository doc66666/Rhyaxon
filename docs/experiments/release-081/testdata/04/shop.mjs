import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 for(const [tag,name,via]of [['Y','海云','X'],['Z','白山','X'],['E','杉林','Y'],['F','青藤','Y'],['G','黄河','F']])all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const maps=async label=>{
   log('sampling',{label,tags:online().map(x=>x.tag)})
   await Promise.all(online().map(z=>graph(z,label)))
 }
 await sleep(12500);await maps('baseline')
 const p=all.G.page
 const text='小店需要一套能复核的退货结算材料。期初A货30件、B货12件，售价分别80和125元，单位成本分别45和70元。流水依次为订单01买A货8件、订单02买B货7件，重复上报订单01，退货R1退01中的3件，重复上报R1，R2试图再退01中的6件，03要买B货9件，最后04买A货5件。只接受整笔有效交易，退货按原价，退回库存，同一单号不重复记账。请交付能独立运行的 Node.js .mjs 结算程序、一份每笔处理状态和余额可核查的流水 CSV，以及店长用的 Markdown 日结。说明两个品种结余、净收入、毛利、被拒交易及原因，并实际验证程序与日结一致。'
 await p.selectOption('#execScope','plan')
 await p.fill('#input',text);await p.click('#send');log('submit',{text,mode:'plan'})
 await wait(()=>x['/api/flows']?.some(f=>['planning','running'].includes(f.phase)),'remote accepted',60000)
 const victim=process.argv[3]==='boss'?x:all.G
 log('interrupt',{tag:victim.tag,view:x['/api/flows'].map(f=>[f.id,f.phase])})
 await victim.down()
 await sleep(22500);await maps('active')
 await victim.up()
 await sleep(11000);await maps('back')
 await wait(async()=>await p.locator('.message.reply .chatResults a[download]').count()||x['/api/flows']?.some(f=>['failed','cancelled'].includes(f.phase)),'completion',330000).catch(e=>log('incomplete',{reason:String(e)}))
 await sleep(12500);await maps('settled');await all.G.shot('answer')
 for(const link of await p.locator('.message.reply .chatResults a[download]').all()){
   const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
   await d.saveAs(join(root,'download-'+d.suggestedFilename()));log('download',{name:d.suggestedFilename()})
 }
 await wait(()=>clients.every(k=>k['/api/flows']?.some(f=>f.phase==='completed')),'sync',75000).catch(e=>log('incomplete',{reason:String(e)}))
 await Promise.all(clients.map(async k=>{
  const page=k.page
  await page.click('#dockTabs [data-value=results]')
  await sleep(1300);await k.shot('results')
  for(const card of await page.locator('.projectCard').all()){
   await card.click();await sleep(300);await k.shot('project')
   for(const menu of await page.locator('[data-ui=fileMenu]').all()){
     await menu.click()
     const [d]=await Promise.all([page.waitForEvent('download',{timeout:8000}),page.locator('.fileMenu').getByText('另存为…').click()])
     await d.saveAs(join(root,'download-'+k.tag+'-'+d.suggestedFilename()));log('saved',{tag:k.tag,name:d.suggestedFilename()})
   }
   await page.locator('.projectBack').click()
  }
 }))
 log('fluency',{status:clients.map(k=>[k.tag,k['/api/flows']?.map(f=>f.phase)])})
})
