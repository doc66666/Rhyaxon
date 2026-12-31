import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish} from './ui.mjs'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const mode=process.argv[3],other=mode.includes('other')
const first='给二手书摊交付一个 Node.js 现金核算工具。quote.js 导出 quote(n)，每册 18 元，返回总价整数。main.js 从命令行读取本次本数，如 node main.js 3，输出单行 JSON，包含 books 和 total 字段。编写能用 node --test 运行的测试和 README。请在 README 给这套摊位自拟一个独特的中文名称和 8 位摊位编号，后续沿用。'
const second='沿用上次交付的 Node.js 工程，保留 README 里的摊位名称和编号。现在推出满 5 册每册优惠 2 元的活动，更新 quote、命令行、说明和自动测试。原来的 books、total 字段保留，total 表示优惠后应付，再增加 saved 表示节省金额。'
async function collect(x,label){
 const p=x.page
 await finish(x,label,480000)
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
 await invite(a,first,true,[],true);await respond(b,first,true,'initial',100000)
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
