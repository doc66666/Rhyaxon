import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 for(const [tag,name,via]of [['Y','海云','X'],['Z','白山','X'],['E','杉林','Y'],['F','青藤','Z'],['G','黄河','E'],['H','红叶','F'],['J','竹海','G'],['K','星光','H']])all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const maps=async label=>{
   log('sampling',{label,tags:online().map(x=>x.tag)})
   await Promise.all(online().map(z=>graph(z,label)))
 }
 await sleep(12500);await maps('baseline')
 log('lighthouse-down');l.stop()
 await Promise.all([all.Y.down(),all.Z.down()])
 await sleep(10500);await maps('isolation')
 const p=x.page
 const text='请核算阅览室三类图书的借阅情况。文学馆藏420册外借153册，历史馆藏260册外借107册，技术馆藏350册外借148册。给出每类在架数量和借出率，核对合计，按借出率排名。交付可下载的 CSV。'
 await p.selectOption('#execScope','swarm')
 await p.fill('#input',text);await p.click('#send');log('submit',{text,mode:'swarm'})
 await sleep(4900)
 await p.selectOption('#execScope','device');await p.fill('#input','单独问一句，49乘以17等于多少？');await p.click('#send');log('plain')
 await sleep(13500);await x.shot('during')
 l.start();log('lighthouse-back');await sleep(2500)
 await all.Y.up();await all.Z.up()
 await sleep(11000);await maps('back')
 await wait(async()=>await p.locator('.message.reply .chatResults a[download]').count()||x['/api/flows']?.some(f=>['failed','blocked','cancelled'].includes(f.phase)),'completion',250000)
 await sleep(12500);await maps('settled');await x.shot('answer')
 for(const link of await p.locator('.message.reply .chatResults a[download]').all()){
   const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
   await d.saveAs(join(root,'download-'+d.suggestedFilename()));log('download',{name:d.suggestedFilename()})
 }
 log('fluency',{status:clients.map(k=>[k.tag,k['/api/flows']?.map(f=>f.phase)])})
})
