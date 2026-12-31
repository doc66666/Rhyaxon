import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,root,clients,assert} from './ui.mjs'
const books='书店要备货，红书已售31本，余11本，蓝书已售29本，余17本。目标是售后各留36本。请交付补货 CSV，列出两种补货数及合计。'
const cafe='咖啡店要对账，售出24杯拿铁，每杯16元，另售15杯摩卡，每杯18元，优惠35元。给出两种销售额、优惠后合计和一份 Markdown 账单。'
const send=async(x,msg)=>{await x.page.fill('.directComposer textarea',msg);await x.page.click('[data-ui=sendDM]');log('dm',{tag:x.tag,msg})}
const close=async x=>{await x.page.locator('#coop [data-co=close]').first().click();await x.page.locator('#coop').waitFor({state:'hidden'})}
await run(async()=>{
 const l=await beacon(),a=await device('A','木棉',l,'木棉书店'),b=await device('B','松果',l,'松果咖啡')
 await publish(a);await publish(b);await add(a,b);await dm(b,a)
 await Promise.all([invite(a,books),invite(b,cafe)])
 await Promise.all([close(a),close(b)])
 await Promise.all([respond(a,cafe,true,'coffee',65000),respond(b,books,true,'book',65000)])
 await Promise.all([send(a,"周五带蓝色书签"),send(b,"周六送咖啡豆")])
 await sleep(3700)
 for(const x of clients){
   await x.shot('chat')
   log('visibility',{tag:x.tag,info:await x.page.locator('#privateMessages').evaluate(p=>[...p.children].map(e=>[e.innerText.slice(0,22),e.getBoundingClientRect().top,p.getBoundingClientRect().top]))})
 }
 await wait(()=>clients.every(x=>x['coop.list']?.length===2&&x['coop.list'].every(j=>['done','hung','stopped','failed'].includes(j.phase))),'both done',190000)
 for(const x of clients){
   await x.shot('both')
   for(const [i,goal]of [books,cafe].entries()){
    await x.page.locator('#privateMessages article').filter({hasText:goal.slice(0,8)}).locator('[data-co=job]').first().click()
    await sleep(500);await x.shot('finished-'+i)
    log('detail',{tag:x.tag,i,body:await x.page.locator('#coMain').innerText()})
    await close(x)
   }
 }
})
