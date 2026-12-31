import {run,device,log,sleep,assert,root,join,readFileSync} from './history-lab.mjs'
import {readdirSync,existsSync} from 'node:fs'
await run(async()=>{
 for(const [tag,label] of [['T1','boxes.csv'],['S','ledger.csv'],['R','pack.js']]){
 let x=await device(tag,tag,null,null)
 let page=x.page
 await page.locator('.message.reply .md').filter({hasText:label}).first().waitFor()
 await sleep(800)
 await x.shot('restored')
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async value=>{window.captured=value}}}))
 const items=page.locator('.message.reply')
 let matches=0,files=0
 for(let i=0;i<await items.count();i++){
  const item=items.nth(i), text=await item.innerText()
  assert(!/[\\/]任务-\d+/.test(text))
  if(!text.includes('axon-'))continue
  await item.locator('[data-act="copy"]').click()
  const copy=await page.evaluate(()=>window.captured)
  for(const f of readdirSync(x.work,{recursive:true}).filter(f=>f.includes('.')&&f.includes('axon-'))){
   const path=join(x.work,f)
   if(text.includes(path)){assert(copy.includes(path));files++}
  }
  for(const s of text.match(/axon-\d+/g)||[]){assert(existsSync(join(x.work,s)));assert(copy.includes(s));matches++}
 }
 log('restored-paths',{tag,matches,files})
 assert(matches>0)
 }
})
