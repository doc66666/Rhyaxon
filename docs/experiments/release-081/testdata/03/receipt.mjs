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
 const goal=joint?'请帮我比较两种活动方案在不同人数下的收支。东场每人收款76元，变动成本21元，固定成本2800元。西场每人收款85元，变动成本31元，固定成本2500元。请给出40、75和135人时的利润、两个场地各自的保本人数，解释人数继续增加会不会改变推荐，并给一份可下载的 Markdown 结论。':'请核对两个仓库的结存差异，交付可下载的 CSV。甲仓期初235、进货89、售出153、盘点168，单价12.5元。乙仓期初175、进货55、售出102、盘点132，单价16.25元。列出每仓账面、实盘、差异件数和差异金额，核对净差额和绝对差额合计。'
 if(mode==='offline'){await b.down();await sleep(5200);await a.shot('offline')}
 await invite(a,goal,joint,c?[c]:[])
 if(mode==='offline'){await sleep(5500);await a.shot('queued');await b.up();await dm(b,a)}
 await Promise.all(workers.map(x=>x.page.locator('[data-co=chatAccept]').first().waitFor({timeout:85000})))
 await a.shot('offered');await Promise.all(workers.map(x=>x.shot('before')))

 await c.down()
 await respond(b,goal,false,'decline')
 await sleep(7100);await a.shot('cancelled')
 await a.down();await sleep(3100);await a.up();await dm(a,b);await sleep(2400);await c.up();await dm(c,a)
 for (let t of [2,6,12,18]){
  await sleep(t*1000)
  await c.shot('return-'+t)
  log('reconnect',{all:clients.map(x=>[x.tag,phase(x),jobs(x)[0]?.reason]),accept:await c.page.locator('[data-co=chatAccept]:visible').count()})
  if(end(c))break
 }
 if(!end(c))throw Error('stale recipient '+phase(c))
})
