import {createRequire}from'node:module'
import {readFileSync,writeFileSync,existsSync}from'node:fs'
import {setTimeout as sleep} from 'node:timers/promises'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const target=process.env.RHY_CONTACT_FIXTURE
const browser=await chromium.launch({headless:true,channel:'chrome'})
try {
 for(let t=0;t<80&&!existsSync(target);t++)await sleep(600)
 const urls=JSON.parse(readFileSync(target,'utf8'))
 const page=await browser.newPage({viewport:{width:1400,height:900}})
 await page.goto(urls[0])
 await page.click('#scope [data-value="people"]',{timeout:14000})
 await page.click('#channels [data-ui=people]',{timeout:5000})
 await page.locator('#people-rows .person').filter({hasText:'许青禾'}).waitFor({timeout:10000})
 await page.locator('#people-rows .person').filter({hasText:'林川'}).waitFor({timeout:10000})
 console.log('PASS directory shows both published names')
 await page.screenshot({path:target+'.png'})
 await page.fill('#people-search','林川')
 const row=page.locator('#people-rows .person')
 if(await row.count()!==1)throw Error('ambiguous result')
 await row.locator('[data-person=add]').click()
 await page.locator('#privateMessages').waitFor({timeout:10000})
 await page.locator('#channelsList [data-ui=direct]').filter({hasText:'林川'}).waitFor({timeout:8000})
 console.log('PASS search, add, private room')
} catch(e){console.error(String(e).slice(0,310));process.exitCode=1}
finally{writeFileSync(target+'.done','closed');await browser.close()}
