import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,assert,collect,supplement,thread} from './ui.mjs'
const goal='为小书店开发 Node.js 快递报价工具。node main.js 2350 far vip 表示正整数克、区域 near 或 far、会员 vip 或普通 std。首重一千克以内近区 8 元、远区 15 元，超出每满或不足五百克近区加 3 元、远区加 6 元。会员总额打九折，金额四舍五入到整数元。唯一输出一行 JSON，steps 是续重档数，base 是未折扣的总价，pay 是折后总价。非法、缺少或多余参数退出 2。分开写定价模块、入口、中文说明和覆盖边界的 node --test 测试。'
const update='新合同刚到，只调整远区续重为每档 7 元，首重不动。会员优惠改成仅对续重部分打八折，最后总价四舍五入。文档和验算同步调整。'
const later='最后核对过了，会员只对续重打八折是对的。再给所有区域加封顶，最终支付最多 55 元，base 和 steps 保留原本含义。交付前也请实际运行 node main.js 2350 far vip 核对，并记录输出。'
const mode=process.argv[3]||'late'
await run(async()=>{
 const l=await beacon(),a=await device('A','落木',l,'书店运营'),b=await device('B','青果',l,'物流协作')
 await publish(b);await add(a,b);await dm(b,a)
 await invite(a,goal,true,[],true)
 await respond(b,goal,true,'accept',110000);await thread(b,goal)
 const p=a.page
 await wait(()=>a['coop.list']?.some(j=>j.phase==='running'&&j.reports[1].state==='running'),'running remote',180000)
 await a.shot('started');await b.shot('executing')
 if(mode==='restart'){
    await b.down()
    await supplement(a,update)
    await sleep(17000)
    await a.shot('during-outage')
    await b.up()
    await b.shot('returned')
 }else await supplement(a,update)
 await p.locator('#coMain').getByText(/补充 1 ·/).first().waitFor({timeout:60000})
 if(mode==='late'){
   await wait(()=>a['coop.list']?.some(j=>j.phase==='review'),'first review',240000)
   await a.shot('first-review')
 }
 await supplement(a,later)
 await p.locator('#coMain').getByText(/补充 2 ·/).first().waitFor({timeout:45000})
 await a.shot('final-order')
 await collect(a,'delivery')
 await sleep(3000);await a.shot('closed');await b.shot('closed')
})
