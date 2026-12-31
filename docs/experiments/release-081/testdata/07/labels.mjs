import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,root,clients,wait,assert} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),a=await device('A','木棉',l,'木棉书店'),b=await device('B','松果',l,'松果咖啡')
 await publish(a);await publish(b);await add(a,b);await dm(b,a)
 await wait(()=>b.page.locator('#channelsList [data-ui="direct"]').filter({hasText:'木棉'}).count(),'show public name',12500).catch(()=>{})
 for(const x of clients){
  await x.shot('contact')
  log('name',{tag:x.tag,title:await x.page.locator('#channelsList [data-ui="direct"]').first().innerText()})
 }
 const goal='整理新品目录，核对两份价格表里的重复条目。'
 await invite(a,goal)
 await respond(b,goal,false,'decline',35000)
 await a.page.locator('#coActions [data-co=reselect]').waitFor({timeout:30000})
 await a.shot('withdrawn');await b.shot('declined')
})
