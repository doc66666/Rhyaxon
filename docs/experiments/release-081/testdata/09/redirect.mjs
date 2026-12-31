import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish,collect,supplement,thread,leave} from './ui.mjs'

const goal='为校刊印刷生成可下载的 对账.csv，三列为班号、册数、费用（元），01 至 24 班逐行升序，册数为班号数值加 15，单价为 9 元，每班外加一次 4 元包装费。不加合计行。另交一份 印刷说明.md 写明总册数、总包装费、总额和发放注意事项。'
const update='改成每册 7 元，包装费维持不变。请在印刷说明里标明收货点 青桐楼东门 和批号 QL-219。'
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室'),c=await device('C','萤火',l,'萤火工作室')
 for(const t of [c,b]){await publish(t);await add(a,t);await dm(t,a)}

 const p=a.page
 await invite(a,goal)
 await respond(b,goal,true,'first',40000);await thread(b,goal)
 await wait(()=>a['coop.list']?.some(j=>j.reports[0]?.state==='running'),'worker started',55000)
 await supplement(a,update)
 await p.locator('#coMain').getByText(/QL-219/).first().waitFor()
 await a.shot('amended');await b.shot('before-exit')
 await leave(b)
 await finish(a,'interrupted',45000)
 await p.click('#coActions [data-co=reselect]')
 await p.locator('.co-person').filter({hasText:c.name}).locator('input[type=checkbox]').check()
 assert(await p.isChecked('#coInherit'))
 await a.shot('forward')
 await p.click('#coop [data-co=start]')
 await respond(c,goal,true,'accept',45000)
 await collect(a,'print')
 await sleep(2300);await c.shot('delivered');await b.shot('left')
})
