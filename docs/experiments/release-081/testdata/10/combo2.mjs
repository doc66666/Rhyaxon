import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish,collect,supplement,thread,leave} from './ui.mjs'

const task='开发一个 Node.js 社区剧场结算工具，窗口每天上报全价票数和学生票数。node main.js 3 2 这样的调用只输出一行 JSON，有 adult、student、total 三个整数字段。整数元，全价票 46，学生票 22，合计十张及以上整单减 30。非负整数才有效，否则退出码 2。需要独立定价模块、命令行入口、中文使用说明、可用 node --test 自动跑的单元与命令行测试，覆盖边界、优惠、非法输入。'
const note='票价有变，学生票改为 19 元。促销门槛不变，优惠改为 25 元。说明、实现和测试同步更新。'
const mode='shared'
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室'),c=await device('C','萤火',l,'萤火工作室')
 for(const t of [c,b]){await publish(t);await add(a,t);await dm(t,a)}

 await invite(a,task,true,[],true)
 await respond(b,task,true,'first',120000)
 await thread(b,task)
 const p=a.page
 const early=mode==='early'
 const progress=p.locator('#coMain .co-step').filter({has:p.locator('header strong').filter({hasText:b.name})})
 const branch=progress.locator('small').filter({hasText:early?/第 \d+ 次开发/:/第 \d+ 次开发 · [1-9]\d* 个文件/})
 const win=await Promise.race([branch.first().waitFor({timeout:220000}).then(()=>true),p.locator('#coActions [data-co=reselect]').waitFor({timeout:220000}).then(()=>false)])
 if(!win){await collect(a,'early-finish');return}
 log('checkpoint',{text:await progress.innerText()})
 await a.shot('checkpoint')
 if(mode==='shared'){
   await Promise.all([supplement(b,'票价有变，学生票改为 19 元，说明和测试同步修改。'),supplement(a,'促销门槛不变，优惠改为 25 元，说明和测试同步修改。')])
   await p.locator('#coMain').getByText(/学生票改为 19 元/).first().waitFor();await b.shot('amended')
   await b.down()
   await supplement(a,'发票要求有变，满十张及以上减免暂改为 26 元，其他票价保持上一条修订，实际折扣以票房的最后通知为准。')
   await a.shot('changed-offline')
   await sleep(15500)
   await b.up()
   await dm(b,a)
   await thread(b,task)
   await b.page.locator('#coMain').getByText(/减免暂改为 26 元/).first().waitFor({timeout:75000})
   await b.shot('updated-after-restart')
   await leave(b)
 }else await Promise.all([leave(b),supplement(a,note)])
 await p.locator('#coSlots select').waitFor({timeout:15000})
 await a.shot('handover')
 const opts=await p.locator('#coSlots option').allTextContents()
 log('choices',{opts})
 assert.equal(opts.length,2)
 await p.selectOption('#coSlots select',{index:1})
 await p.click('#coSlots [data-co=replace]')
 await respond(c,task,true,'successor',70000)
 await thread(c,task)
 await c.shot('inherited')
 await c.page.locator('#coNote').waitFor({timeout:25000})
 await supplement(c,'接手后核对了剧场最后的通知，满十张及以上的优惠最终改为 28 元，覆盖 25 元和 26 元两份旧通知，票价保持前面的调整。另外票房统计需要 adult 和 student 分别返回两种票的原始张数，不是金额，只有 total 是优惠后的总价。')
 await p.locator('#coMain').getByText(/优惠最终改为 28 元/).first().waitFor({timeout:25000})
 await a.shot('new-price')
 await collect(a,'stage')
 await sleep(2300)
 await Promise.all([c.shot('final'),b.shot('former'),a.shot('result')])
})
