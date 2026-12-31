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
 await p.click('#coActions [data-co=reselect]')
 await p.fill('#coGoal','沿用现有 Node.js 工程，增加一列 available 表示能否继续借出，原有规则不变。')
 await a.shot('edited')
 await p.click('#coop [data-co=start]')
 await sleep(3000)
 log('continued',{notice:await p.innerText('#coNotice'),composer:await p.locator('#coGoal').isVisible(),header:await p.innerText('#coMain h2')})
 await a.shot('requested')
})
