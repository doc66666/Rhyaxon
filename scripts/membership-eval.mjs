import {chromium} from 'playwright-core'
import {spawn,execFileSync} from 'node:child_process'
import {createServer} from 'node:net'
import {createServer as http} from 'node:http'
import {mkdtempSync,mkdirSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join,resolve} from 'node:path'
import {once} from 'node:events'
import {setTimeout as wait} from 'node:timers/promises'
import assert from 'node:assert/strict'

const data=mkdtempSync(join(tmpdir(),'rhyaxon-member-'))
const screenshots=resolve(process.env.CAPTURE||'../screens')
mkdirSync(screenshots,{recursive:true})
const exe=resolve(process.env.NODE_EXE||'../node.exe'),hub=resolve(process.env.LIGHT_EXE||'../hub.exe')
const children=[], problems=[]
const browser=await chromium.launch({executablePath:process.env.EDGE||join(process.env['ProgramFiles(x86)'],'Microsoft','Edge','Application','msedge.exe'),headless:true})
const start=(bin,args)=>{
 const child=spawn(bin,args,{windowsHide:true,env:{...process.env,RHYAXON_WINDOW:'1'}})
 children.push(child)
 child.stderr.on('data',b=>{if(b.toString().includes('failed'))console.error('service error')})
 return child
}
const fixture=http((q,r)=>{r.setHeader('Content-Type','application/json');r.end('{"data":[]}')})
fixture.listen(0,'127.0.0.1')
await once(fixture,'listening')
async function beacon(name){
 const s=createServer().listen(0,'127.0.0.1')
 await once(s,'listening')
 const address='127.0.0.1:'+s.address().port
 s.close();await once(s,'close')
 const args=['-state',join(data,name)]
 const cmd=opts=>execFileSync(hub,[...args,...opts],{encoding:'utf8',stdio:['ignore','pipe','pipe'],windowsHide:true}).trim()
 cmd(['-init',address])
 const code=cmd(['-invite'])
 start(hub,[...args,'-listen',address])
 await wait(500)
 return {address,code}
}
async function pageFor(name,light,code){
 const profile=join(data,name)
 mkdirSync(profile)
 mkdirSync(join(profile,'Workspace'))
 const child=start(exe,['-setup-network','-node','auto','-port','0','-state',join(profile,'state.json'),'-workspace',join(profile,'Workspace')])
 const ready=await Promise.race([once(child.stdout,'data').then(([b])=>b.toString().trim()),once(child,'exit').then(()=>''),wait(18000,'',{ref:false})])
 assert(ready.startsWith('READY '),'node startup')
 const page=await browser.newPage({viewport:{width:1270,height:870},colorScheme:'dark'})
 page.setDefaultTimeout(15000)
 page.on('pageerror',e=>problems.push(e.message))
 const setup=ready.slice(6)+'setup'
 const send=(path,body)=>page.evaluate(async ([path,body])=>{
  const r=await fetch(path,{method:'POST',headers:{'Content-Type':'application/json','X-Rhyaxon-Local':'settings'},body:JSON.stringify(body)})
  if(!r.ok)throw new Error(await r.text())
  return r.json()
 },[path,body])
 const api=(op,opt)=>send('/api/setup',{op,...opt})
 await page.goto(setup)
 await api('register',light)
 await send('/api/local-model',{action:'apply',base:'http://127.0.0.1:'+fixture.address().port+'/v1',name:'fixture',protocol:'chat',effort:'high',save:false})
 await api(code?'join':'create',code?{code}:{name:name+'的子网'})
 const result=await api('finish',{draft:{name,role:'资料整理',description:'整理已有内容',tags:['文本']}})
 assert(result.done,'enrollment incomplete')
 await page.goto(setup)
 await page.waitForSelector('#manage')
 return {page,api,setup,offer:result.offer}
}
async function snap(page,title){
 await wait(420)
 const mask=await page.locator('dialog[open]').count()?[]:[page.locator('#value:visible')]
 await page.screenshot({path:join(screenshots,title+'.png'),mask,maskColor:'#282b2f'})
}
try{
 const l1=await beacon('l1'),l2=await beacon('l2')
 const a=await pageFor('工作站',l1),b=await pageFor('笔记本',l1,a.offer),c=await pageFor('备用',l1)
 await a.page.reload()
 await a.page.waitForSelector('#members button')
 await snap(a.page,'01-members')
 await a.page.click('#members button');await a.page.click('#stay')
 assert.equal((await a.api('status')).members.length,1)
 console.log('PASS real client enrollment, device list and cancel')
 const p=b.page
 await p.click('#switchNetwork')
 await p.fill('#newCode','invalid')
 await p.click('#confirmChange')
 await p.waitForFunction(()=>document.querySelector('#changeError').textContent)
 assert((await b.api('status')).done)
 await p.fill('#newCode',c.offer)
 await p.click('#confirmChange')
 await p.waitForURL(b.setup.slice(0,-5))
 let state=await b.api('status')
 assert.equal(state.device,'笔记本')
 assert.equal(state.network,'备用的子网')
 console.log('PASS invalid and then valid switch, network changed with name retained')
 await p.goto(b.setup)
 await p.click('#switchLight')
 await snap(p,'02-replace')
 await p.fill('#newHost',l2.address);await p.fill('#newCode',l2.code)
 await p.click('#confirmChange')
 await p.waitForFunction(addr=>document.querySelector('#current').textContent===addr,l2.address)
 assert.equal((await b.api('status')).node,state.node)
 console.log('PASS hot lighthouse replacement retained node ID')
 await p.setViewportSize({width:770,height:680})
 await p.click('#leaveNetwork');assert(!(await p.innerText('#impact')).includes('项共享'));await snap(p,'03-leave')
 await p.click('#confirmChange');await p.waitForSelector('#network')
 assert.equal((await b.api('status')).done,false)
 await p.reload();await p.waitForSelector('#network')
 console.log('PASS narrow view exit and reload')
 const d=await pageFor('平板',l1,a.offer)
 await a.page.reload()
 await d.page.goto(d.setup.slice(0,-5));await d.page.waitForURL(d.setup.slice(0,-5))
 await a.page.waitForFunction(()=>document.querySelectorAll('#members button').length===1)
 await a.page.click('#members button')
 await a.page.click('#confirmChange')
 await d.page.waitForURL(d.setup)
 await d.page.waitForSelector('#network')
 assert.equal((await d.api('status')).done,false)
 assert.deepEqual(problems,[])
 console.log('PASS real removal, remote UI returned to selection, no page errors')
}finally{
 await browser.close()
 fixture.close()
 for(const c of children)c.stdin.end()
 await wait(600)
 for(const c of children)if(c.exitCode===null)c.kill()
 await wait(300)
 rmSync(data,{recursive:true,force:true,maxRetries:4})
}