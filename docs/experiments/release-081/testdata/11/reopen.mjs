// Terminal case only. Restart its existing workstation offline and use the public UI.
import {spawn} from 'node:child_process'
import {createServer} from 'node:net'
import {createRequire} from 'node:module'
import {writeFileSync,readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {join,dirname} from 'node:path'
import {createHash} from 'node:crypto'
import assert from 'node:assert/strict'
import {setTimeout as sleep} from 'node:timers/promises'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const root=dirname(fileURLToPath(import.meta.url)),d=join(root,process.argv[2]),folder=join(d,'A'),home=join(folder,'home')
const prev=JSON.parse(readFileSync(join(d,'visit.json'))),job=JSON.parse(readFileSync(join(d,'records.json'))).A
assert.equal(job.phase,'done')
const exe=join(root,'h.exe')
const s=createServer()
await new Promise(r=>s.listen(0,'127.0.0.1',r))
const port=s.address().port
await new Promise(r=>s.close(r))
const url='http://127.0.0.1:'+port
const env={...Object.fromEntries(Object.entries(process.env).filter(([k])=>/^(?:SystemRoot|ComSpec|Temp|Tmp|Path|UserName|ProgramFiles.*|WinDir)$/i.test(k))),USERPROFILE:home,HOME:home,APPDATA:home,LOCALAPPDATA:home}
const kid=spawn(exe,['-setup-network','-node','auto','-port',String(port),'-state',join(folder,'state.json'),'-workspace',join(folder,'work'),'-mesh-udp','127.0.0.1:0'],{env,windowsHide:true,cwd:folder,stdio:'ignore'})
let browser,page
const report={start:new Date().toISOString(),offline:true,old:prev.restarted,sha:createHash('sha256').update(readFileSync(exe)).digest('hex'),passed:false}
try{
 browser=await chromium.launch({channel:'chrome',headless:true})
 page=await browser.newPage({viewport:{width:1440,height:900}})
 page.setDefaultTimeout(17000)
 for(let i=0;i<50&&!await fetch(url).then(r=>r.ok).catch(()=>false);i++)await sleep(250)
 if(process.env.RHYAX_API_KEY){
  const result=await fetch(url+'/api/local-model',{method:'POST',headers:{Origin:url,'Content-Type':'application/json','X-Rhyaxon-Local':'settings'},body:JSON.stringify({action:'apply',name:'gpt-6.2-sol',base:'https://api.openai.com/v1',protocol:'responses',effort:'high',key:process.env.RHYAX_API_KEY,save:false})})
  report.modelConfig=result.status
  assert.ok(result.ok)
 }
 await page.goto(url,{waitUntil:'domcontentloaded'})
 const back=page.getByText("返回工作台",{exact:true}).first()
 await page.locator('#home:visible,#input:visible').first().waitFor()
 if(await back.isVisible())await back.click()
 await page.click('#scope [data-value=people]')
 await page.locator('#channelsList [data-ui="direct"]').first().click()
 await page.locator('#privateMessages .co-thread article').filter({hasText:job.goal.slice(0,9)}).locator('[data-co=job]').first().click()
 const panel=page.locator('#coMain')
 const btn=panel.locator('[data-co=startSite]')
 await btn.waitFor()
 assert.equal(await panel.locator('[data-site-link]').count(),0)
 await page.screenshot({path:join(d,'reopen-before.png')})
 await btn.click()
 const link=panel.locator('a[data-site-link]')
 await link.waitFor()
 report.restored=await link.getAttribute('href')
 const popup=page.waitForEvent('popup')
 await link.click()
 const reader=await popup
 await reader.waitForLoadState('load')
 report.title=await reader.title()
 report.text=await reader.locator('body').innerText()
 assert.equal(report.title,prev.pages[0].title)
 assert.equal(report.text,prev.pages[0].text)
 await reader.screenshot({path:join(d,'reopen-content.png')})
 await reader.close()
 await panel.locator('[data-co=stopSite]').click()
 await btn.waitFor()
 report.passed=true
}catch(err){
 report.error=String(err).slice(0,380)
 await page?.screenshot({path:join(d,'reopen-error.png')}).catch(()=>{})
 process.exitCode=1
}finally{
 report.end=new Date().toISOString()
 writeFileSync(join(d,'reopen.json'),JSON.stringify(report,null,2))
 console.log(report.passed,report.error||report.title)
 await browser?.close()
 kid.kill()
}
