import {run,device,log,sleep,wait,join,root} from './ui.mjs'
import {execFileSync} from 'node:child_process'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
await run(async()=>{
 execFileSync("python",["-c","from shutil import copytree;import sys;copytree(sys.argv[1],sys.argv[2])",join(root,"..",process.argv[3]),join(root,"A")],{windowsHide:true})
 const a=await device('A','松风',null,'archive'),p=a.page
 await p.click('#scope [data-value=people]')
 await p.locator('#channelsList [data-ui=direct]').first().click()
 await p.locator('#privateMessages [data-co=job]').first().click()
 const links=p.locator('#coMain a[download]'),toggle=p.locator('#coMain [data-co=versions]')
 await toggle.waitFor()
 const count=await links.count()
 await toggle.click();await sleep(650)
 log('expanded',{count,expanded:await links.count(),label:await toggle.innerText()})
 await a.shot('expanded')
 let i=0
 for(const link of await links.all()){
  const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
  const file='saved-'+(++i)+'-'+d.suggestedFilename()
  await d.saveAs(join(root,file))
  log('download',{file,sha:createHash('sha256').update(readFileSync(join(root,file))).digest('hex')})
 }
 await p.locator('#coMain [data-co=preview]').last().click()
 await p.locator('[data-preview=close]').waitFor();await a.shot('preview')
 await p.click('[data-preview=close]');await sleep(900);await a.shot('closed')
 const back=await p.locator('#coop').isVisible()
 log('returned',{back,links:back?await links.count():0})
 if(back){await toggle.click();await sleep(250);log('collapsed',{count:await links.count()})}
})
