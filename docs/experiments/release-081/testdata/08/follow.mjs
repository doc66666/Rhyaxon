import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish} from './ui.mjs'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const mode=process.argv[3],other=mode.includes('other')
const first='给我做一份自行车修理店的模拟库存表，提供可下载的 CSV。字段为编号、零件、单价、库存，编 12 种不同的零件，编号自拟，单价为整数元，库存为正整数。消息里只报库存总件数就好。'
const second='复核上次交付的库存 CSV。原样保留每行的编号、零件、单价、库存及顺序，在第五列追加金额（单价乘库存），底部加合计行，交付新的 CSV。'
async function collect(x,label){
 const p=x.page
 await finish(x,label,240000)
 let i=0
 for(const link of await p.locator('#coMain a[download]').all()){
  const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
  const file=label+'-'+(++i)+'-'+d.suggestedFilename()
  await d.saveAs(join(root,file));log('download',{file,sha:createHash('sha256').update(readFileSync(join(root,file))).digest('hex')})
 }
 log('result-detail',{label,body:await p.locator('#coMain').innerText()})
 return i
}
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 const c=other?await device('C','萤火',l,'萤火工作室'):b
 for(const k of other?[c,b]:[b]){await publish(k);await add(a,k);await dm(k,a)}
 await invite(a,first);await respond(b,first,true,'initial',45000)
 if(!await collect(a,'original'))return
 const p=a.page
 await p.click('#coActions [data-co=reselect]')
 if(other)await p.locator('.co-person').filter({hasText:c.name}).locator('input[type=checkbox]').check()
 await p.fill('#coGoal',second)
 log('follow',{other,checked:await p.isChecked('#coInherit')})
 await a.shot('follow')
 await p.click('#coop [data-co=start]')
 if(mode.includes('restart')){
   await p.locator('#coMain h2').filter({hasText:second}).waitFor()
   await wait(()=>a['coop.list']?.some(j=>j.goal===second&&j.reports[0]?.state==='invited'),'invited')
   await a.down();await sleep(3800);await a.up();await dm(a,c)
   await p.locator('#privateMessages .co-thread article').filter({hasText:second.slice(0,9)}).locator('[data-co=job]').first().click()
   await a.shot('rejoined')
 }
 await respond(c,second,true,'accept-review',48000)
 await collect(a,'revised')
 await sleep(2500);await c.shot('delivered');await a.shot('finished')
})
