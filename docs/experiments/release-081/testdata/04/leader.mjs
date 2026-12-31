import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 for(const [tag,name,via]of [['Y','海云','X'],['Z','白山','X'],['E','杉林','Y'],['F','青藤','Z'],['G','黄河','E'],['H','红叶','F']])all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const maps=async label=>{
   log('sampling',{label,tags:online().map(x=>x.tag)})
   await Promise.all(online().map(z=>graph(z,label)))
 }
 await sleep(12500);await maps('baseline')
 log('lighthouse-down');l.stop()
 await x.down()
 await sleep(25200);await maps('isolation')
 const p=all.G.page
 const text='给我做一个市集预算比较，交付可下载的 CSV 和简明结论。场地甲保底费用1800元，收入的8%为抽成，场地乙保底费用900元，抽成20%，抽成都另收。按收入4000、7500、9000、12500分别列出两边总费用、扣费后收入、差额和推荐场地，说明分界点。'
 await p.selectOption('#execScope','plan')
 await p.fill('#input',text);await p.click('#send');log('submit',{text,mode:'plan'})
 await sleep(4900)
 await p.selectOption('#execScope','device');await p.fill('#input','单独问一句，49乘以17等于多少？');await p.click('#send');log('plain')
 await sleep(13500);await all.G.shot('during');await maps('active')
 l.start();log('lighthouse-back');await sleep(2500)
 await x.up()
 await sleep(11000);await maps('back')
 await wait(async()=>await p.locator('.message.reply .chatResults a[download]').count()||all.G['/api/flows']?.some(f=>['failed','blocked','cancelled'].includes(f.phase)),'completion',250000)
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
