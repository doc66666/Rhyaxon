import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish,collect,supplement,thread,leave} from './ui.mjs'

const one='周五的志愿者晚会，想做一份签到指南',draft='未提交的补充，需保留轮椅入口和志愿者联络方式。'
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 await publish(b);await add(a,b);await dm(b,a)
 const p=a.page
 await invite(a,one)
 await p.fill('#coNote',draft);await a.shot('typing')
 await respond(b,one,false,'decline',30000)
 await p.locator('#coActions [data-co=reselect]').waitFor()
 await a.shot('after-decline')
 const text=await p.locator('#coActions textarea').evaluateAll(nodes=>nodes.map(n=>n.value))
 log('retention',{text})
 if(text.includes(draft)){
    await p.click('#coActions [data-co=reselect]')
    assert.equal(await p.inputValue('#coGoal'),one)
    await p.click('#coHistory button')
    assert.equal(await p.inputValue('#coUnsent'),draft)
    await a.shot('returned');await p.click('#coActions [data-co=discard]')
    await p.locator('#coUnsent').waitFor({state:'hidden'})
    await a.shot('cleared')
 }
})
