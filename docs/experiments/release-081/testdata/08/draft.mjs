import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait} from './ui.mjs'
const one='周五的报告，先梳理订单明细',two='周一的会议，帮我看看场地安排'
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 await publish(b);await add(a,b);await dm(b,a)
 const p=a.page,open=async goal=>{await p.locator('#coHistory button').filter({hasText:goal}).click();await p.locator('#coMain h2').filter({hasText:goal}).waitFor()}
 await invite(a,one)
 await p.fill('#coNote','订单编号脱敏后展示。')
 await a.shot('one')
 await p.click('#coop [data-co=new]')
 await p.fill('#coGoal',two);await p.locator('#coPeople .co-person').filter({hasText:b.name}).locator('input[type=checkbox]').check()
 await p.click('#coop [data-co=start]')
 await p.fill('#coNote','场地需要能容纳五十人。')
 await open(one)
 const read=async(label)=>{await sleep(350);log('draft',{label,text:await p.inputValue('#coNote')});await a.shot(label)}
 await read('back-to-first')
 await p.click('#coActions [data-co=pause]');await p.locator('#coActions [data-co=resume]').waitFor()
 await read('paused');await open(two);await read('second')
 await p.fill('#coNote','场地需要能容纳五十人。');await p.click('#coActions [data-co=add]')
 await wait(()=>a['coop.list']?.some(j=>j.goal===two&&j.notes?.length),'note persisted')
 await read('sent');await open(one);await read('still-first')
 await p.click('#coActions [data-co=resume]');await p.locator('#coActions [data-co=pause]').waitFor()
 await read('resumed')
 await sleep(3000);await b.shot('both')
 await respond(b,two,false,'decline-two',32000)
 await respond(b,one,false,'decline-one',32000)
 await sleep(4500);await a.shot('closed');await b.shot('closed')
})
