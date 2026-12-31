import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish} from './ui.mjs'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const mode=process.argv[3],other=mode.includes('other')
const first='为社区读书会准备一份模拟义卖台账。交付两份可下载文件，一份 CSV 是 10 笔不同订单的编号、书名、数量、单价（元），书目和数据自拟，数量和单价为正整数；另一份 Markdown 用于志愿者交班，写明如何处理收款和当日未领书。'
const second='接着上轮的义卖台账和交班文档做决算。订单 CSV 原有四列内容和顺序原样保留，第五列加实收金额，金额为数量乘单价，不加汇总行。再把实收总金额和卖出册数写进交班文档，保留原有处理办法。交付更新后的 CSV 和 Markdown。'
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
 await invite(a,first,true);await respond(b,first,true,'initial',100000)
 if(!await collect(a,'original'))return
 const p=a.page
 await p.click('#coActions [data-co=reselect]')
 if(other)await p.locator('.co-person').filter({hasText:b.name}).locator('input[type=checkbox]').uncheck()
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
 await respond(c,second,true,'accept-review',100000)
 await collect(a,'revised')
 await sleep(2500);await c.shot('delivered');await a.shot('finished')
})
