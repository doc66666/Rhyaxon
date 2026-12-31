import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients} from './ui.mjs'
const mode=process.argv[3], joint=mode.startsWith('joint')
const jobs=x=>x['coop.list']||[]
const phase=x=>jobs(x)[0]?.phase
const end=x=>['done','left','stopped','hung','failed'].includes(phase(x))
async function detail(x){
 const p=x.page
 if(!await p.locator('#coMain').isVisible())await p.locator('#privateMessages .co-thread article [data-co=job]').first().click({timeout:10000})
 await p.locator('#coMain').waitFor()
}
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 const c=joint?await device('C','萤火',l,'萤火工作室'):null
 const workers=c?[b,c]:[b]
 for (const x of workers.slice().reverse()){await publish(x);await add(a,x);await dm(x,a)}
 const goal=joint?'请帮我比较两种活动方案在不同人数下的收支。东场每人收款76元，变动成本21元，固定成本2800元。西场每人收款85元，变动成本31元，固定成本2500元。请给出40、75和135人时的利润、两个场地各自的保本人数，解释人数继续增加会不会改变推荐，请交付两份可下载的文件，分别为各人数的利润核算 CSV 及供负责人阅读的 Markdown 建议书。':'请核对两个仓库的结存差异，交付可下载的 CSV。甲仓期初235、进货89、售出153、盘点168，单价12.5元。乙仓期初175、进货55、售出102、盘点132，单价16.25元。列出每仓账面、实盘、差异件数和差异金额，核对净差额和绝对差额合计。'
 if(mode==='jointLate'){await b.down();await sleep(5200);await a.shot('offline')}
 await invite(a,goal,joint,c?[c]:[])
 if(mode==='jointLate'){await sleep(15500);await a.shot('queued');await b.up();await dm(b,a);await sleep(5200);await a.shot('rejoin');if(end(a)){await b.shot('missed');throw Error('late '+phase(a))}}
 await Promise.all(workers.map(x=>x.page.locator('[data-co=chatAccept]').first().waitFor({timeout:85000})))
 await a.shot('offered');await Promise.all(workers.map(x=>x.shot('before')))
 if(mode==='jointReceiver'){
  await respond(b,goal,true,'accept');await sleep(1700)
  await b.down();await sleep(3700);await b.up();await dm(b,a);await sleep(4000);await b.shot('restored')
 }else if(mode==='jointWait'||mode==='invite'){
  await a.down();await sleep(4100);await a.up();await dm(a,b);await sleep(4500);await a.shot('restored')
 }
 if(!end(a)&&!end(b)){
  for (let x of workers)if(!(mode==='jointReceiver'&&x===b))await respond(x,goal,true,'accept')
 }
 if(mode==='during'){
  await wait(()=>phase(a)==='running'||end(a),'before interruption',75000)
  if(phase(a)==='running'){
   await a.shot('running');await a.down();await sleep(22000);await b.shot('while-down')
   await a.up();await dm(a,b);await sleep(2800);await a.shot('restored')
  }
 }
 await wait(()=>end(a)||phase(b)==='hung','watch for convergence',370000,500)
 await sleep(4500)
 for(const x of clients)await x.shot('last')
 log('observed',{all:clients.map(x=>[x.tag,phase(x),jobs(x)[0]?.reason])})
 await detail(a)
 await sleep(900);await a.shot('detail')
 if(phase(a)!=='done')throw Error('origin '+phase(a))
 const links=a.page.locator('#coMain a[download]')
 await links.first().waitFor()
 for(const link of await links.all()){
  const [d]=await Promise.all([a.page.waitForEvent('download'),link.click()])
  const name=d.suggestedFilename();await d.saveAs(join(root,'download-'+name));log('download',{name})
 }

 const versions = a.page.locator('#coMain [data-co=versions]')
 if(await versions.count()){
   await versions.click();await a.shot('versions')
   for(const link of (await links.all()).slice(jobs(a)[0].files?.length||0)){
     const [d]=await Promise.all([a.page.waitForEvent('download'),link.click()])
     await d.saveAs(join(root,'version-'+d.suggestedFilename()));log('version',{name:d.suggestedFilename()})
   }
 }
})
