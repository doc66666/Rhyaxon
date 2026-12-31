import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 for(const [tag,name,via]of [['Y','海云','X'],['Z','白山','Y'],['E','杉林','Z'],['F','青藤','E'],['H','红叶','F'],['I','青山','H'],['G','黄河','I']])all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const maps=async label=>{
   log('sampling',{label,tags:online().map(x=>x.tag)})
   await Promise.all(online().map(z=>graph(z,label)))
 }
 await sleep(12500);await maps('baseline')
 const p=all.G.page
 const text='帮我做一份三家门店的月末盘点复核，给我一份可下载的 CSV 和经营建议。东店期初248、进货119、售出186、实盘178、单价32.5；南店期初190、进货57、售出111、实盘140、单价28；北店期初340、进货65、售出156、实盘247、单价69。分别给出账面、实际、差异件数和差异金额，再汇总净额与绝对金额，解释先查哪家。'
 await p.selectOption('#execScope','swarm')
 await p.fill('#input',text);await p.click('#send');log('submit',{text,mode:'swarm'})
 await wait(()=>all.G['/api/flows']?.length,'started',60000)
 await all.Z.down()
 await sleep(5500);await maps('active')
 await all.Z.up();await sleep(6500)
 await wait(async()=>await p.locator('.message.reply .chatResults a[download]').count()||all.G['/api/flows']?.some(f=>['failed','blocked','cancelled'].includes(f.phase)),'completion',250000)
 await sleep(9500);await maps('back');await all.G.shot('answer')
 for(const link of await p.locator('.message.reply .chatResults a[download]').all()){
   const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
   await d.saveAs(join(root,'initial-'+d.suggestedFilename()));log('initial',{name:d.suggestedFilename()})
 }
 await all.G.down()
 await sleep(4500)
 all.J=await device('J','河畔',l,all.Y)
 await sleep(18000);await maps('late')
 log('withoutOrigin',{state:clients.map(x=>[x.tag,x['/api/flows']?.map(p=>p.phase)])})
 await all.G.up();await sleep(13000);await maps('settled');await all.G.shot('restart')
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
