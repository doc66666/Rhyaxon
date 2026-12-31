import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish,collect,supplement,thread,leave} from './ui.mjs'
const alt=process.argv[3]==='other'
const left=alt?'云帆638':'青柠714',right=alt?'星野815':'松鹤362'
const goal=(id,price)=>id+' 书展结算。做一个可下载的 结算.csv，三列分别是展位编号、售出册数、应收金额（元）。展位编号由本场代号加连字符和两位流水号组成，01 至 18 共 18 行，每个展位售出量等于流水号的数值，原定每册 '+price+' 元。不加汇总行，另交一份 交班.md 写清本场代号、计费规则和合计收入。'
const x=goal(left,17),y=goal(right,13)
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 await publish(b);await add(a,b);await dm(b,a)
 const p=a.page
 const focus=async g=>{await p.locator('#coHistory button').filter({hasText:g.slice(0,7)}).click();await p.locator('#coMain h2').filter({hasText:g.slice(0,7)}).waitFor()}
 await invite(a,x)
 await p.locator('#coMain h2').filter({hasText:left}).waitFor()
 await p.click('#coop [data-co=close]')
 await invite(a,y)
 await respond(b,x,true,'left')
 await respond(b,y,true,'right')
 await wait(()=>a['coop.list']?.length===2&&a['coop.list'].every(j=>j.phase==='running'),'both running',50000)
 await focus(x)
 await p.click('#coActions [data-co=pause]');await p.waitForSelector('#coActions [data-co=resume]')
 await supplement(a,'改价，统一按每册 21 元重算，交班写明批次 HJ-750。')
 await p.locator('#coNote').filter({visible:true}).waitFor()
 await a.shot('paused')
 await focus(y)
 await supplement(a,'改价，统一按每册 16 元重算，交班写明批次 NX-932。')
 await b.shot('parallel')
 await collect(a,'right')
 await focus(x)
 await a.shot('before-resume')
 await p.click('#coActions [data-co=resume]')
 await collect(a,'left')
 await sleep(2600)
 await b.shot('inbox')
})
