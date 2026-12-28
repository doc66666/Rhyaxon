import { chromium } from 'playwright-core'
import { spawn } from 'node:child_process'
import { mkdtemp, mkdir } from 'node:fs/promises'
import { resolve,join } from 'node:path'
import { createServer } from 'node:net'
import { once } from 'node:events'
import { setTimeout as wait } from 'node:timers/promises'
import assert from 'node:assert/strict'
const root=await mkdtemp(resolve('.local/lab-ui-')), clients=[]
let browser
async function port(){const s=createServer();s.listen(0,'127.0.0.1');await once(s,'listening');const n=s.address().port;s.close();return n}
async function start(role){
 const home=join(root,role),user=join(home,'Local')
 await mkdir(user,{recursive:true});await mkdir(join(home,"work"))
 const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|HOME$|USERPROFILE$|APPDATA$|LOCALAPPDATA$|XDG_CONFIG_HOME$)/i.test(k)))
 Object.assign(env,{HOME:home,USERPROFILE:home,APPDATA:user,LOCALAPPDATA:user,XDG_CONFIG_HOME:user})
 const p=await port(),url='http://127.0.0.1:'+p
 const exe=resolve('.local/clients/windows-amd64/rhyaxon.exe')
 const ps=spawn(exe,['-gateway','-node','auto','-port',String(p),'-mesh-listen','127.0.0.1:'+await port(),'-state',join(home,'state.json'),'-workspace',join(home,'work'),],{cwd:home,env,windowsHide:true,stdio:['ignore','ignore','pipe']})
 clients.push(ps);ps.stderr.on("data",b=>{const s=String(b);if(!s.includes("127.0.0.1"))console.log(s.replace(/[A-Za-z0-9_=-]{16,}/g,"…").slice(-170))})
 for(let i=0;i<80;i++){if(ps.exitCode!==null)throw Error('exit '+ps.exitCode); if(await fetch(url).then(r=>r.ok).catch(()=>false))break;await wait(125)}
 async function api(path,body){const r=await fetch(url+path,body?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}:{});assert.equal(r.status,200,path);return r.json()}
 return {url,api,post:(op,payload)=>api('/api/station',{op,payload})}
}
try {
 const [a,b,c,d]=await Promise.all(['A','B','C','D'].map(start))
 await a.api('/api/enroll',{mode:'create'})
 for(const peer of [b,c,d]){
  const invitation=await a.post('inviteOwn')
  const res=await peer.api('/api/enroll',{mode:'join',invitation})
  await a.post('complete',res.acceptance)
 }
 for (const [name, peer] of Object.entries({A:a,B:b,C:c,D:d})) {
   const {scan}=await peer.post('profile.review')
   await peer.post('profile.save',{scan,draft:{version:0,name:name+' · 测试设备',role:'联测',tags:['联测']}})
 }
 browser=await chromium.launch({channel:'chrome',headless:true})
 const issues=[]
 async function view(peer){
   const page=await browser.newPage({viewport:{width:1366,height:850},locale:'zh-CN'})
   page.on('pageerror',e=>issues.push(e.message.slice(0,120)))
   await page.goto(peer.url)
   await wait(800)
   if (await page.locator('#station[open]').count()) await page.keyboard.press('Escape')
   await page.click('#dockTabs [data-value="network"]')
   return page
 }
 const [,page]=await Promise.all([view(a),view(b)])
 const graph=page.locator('.netMap')
 const check=async()=>{
  await page.screenshot({path:'.local/subnet-map-test.png'})
  console.log({vertices:await graph.locator('.netVertex').count(),reported:await graph.locator('path.reported').count(),issues})
  assert.equal(await graph.locator('.netVertex').count(),4)
  assert.equal(await graph.locator('path.reported[d]').count(),2)
  assert.equal((await b.post("desk.index")).peers.length,1)
  assert.equal((await b.post('network')).peers.length,1)
  assert.deepEqual(issues,[])
 }
 await graph.locator('path.reported[d]').nth(1).waitFor({state:'attached',timeout:31000}).catch(()=>{})
 await check()
 await graph.locator('.netVertex[data-value^="via-"],.netVertex [data-value^="via-"]').first().click({timeout:3000})
 await graph.getByText('同子网 · 未与本机配对，仅查看连接').waitFor({timeout:3000})
 await wait(33000)
 await check()
 assert.ok((await b.post("network")).peers[0].online)
}finally{await browser?.close();for(const p of clients)if(p.exitCode===null)p.kill()}
