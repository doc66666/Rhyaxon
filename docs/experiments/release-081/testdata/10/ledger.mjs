import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,assert,collect,supplement,thread} from './ui.mjs'
const goal='开发城市共享单车的 Node.js 离线结算工具。客户执行 node main.js 23:50 00:10 vip，两个时间为严格 24 小时 HH:mm，结束早于开始表示次日，相同时间按 0 分钟。第三个参数为 vip 或 std。前 10 分钟免费，之后每开始的 15 分钟收费 180 分，vip 免费一次收费档，单次封顶 1200 分。唯一输出一行 JSON，minutes 是实际分钟数，units 是扣除免费分钟后、会员减免前的计费档数，cents 是最终应付分数。参数不合法或数量不对退出 2。分别交付可复用计费模块、命令行入口、中文 README 和覆盖跨夜与边界的 node --test 测试。'
const changes=['运营确认全天免前 12 分钟，原来的 10 分钟作废。','财务调整每档单价为 210 分，单次封顶 980 分。','会员规则改为减免两档，units 的统计口径不变，应付不能为负。']
await run(async()=>{
 const l=await beacon(),a=await device('A','行远',l,'运营中心'),b=await device('B','砚秋',l,'财务中心'),c=await device('C','星辰',l,'会员部')
 for(const t of [c,b]){await publish(t);await add(a,t);await dm(t,a)}
 await invite(a,goal,true,[c],true)
 await Promise.all([respond(b,goal,true,'accept',115000),respond(c,goal,true,'accept',115000)])
 await Promise.all([thread(b,goal),thread(c,goal)])
 await Promise.all([a,b,c].map(x=>x.page.locator('#coNote').waitFor({timeout:115000})))
 await wait(()=>a['coop.list']?.some(j=>j.phase==='running'&&j.reports.some(r=>Object.keys(r.code||{}).length)),'initial code',180000)
 await a.shot('started')
 await Promise.all([a,b,c].map((x,i)=>supplement(x,changes[i])))
 await a.page.locator('#coMain').getByText(/补充 3 ·/).first().waitFor({timeout:30000})
 await a.shot('amended')
 await collect(a,'delivery')
 await sleep(2800)
 await Promise.all([a,b,c].map(x=>x.shot('final')))
})
