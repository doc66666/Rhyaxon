import fs from 'node:fs'
import {spawn,execFileSync} from 'node:child_process'
import {createServer} from 'node:net'
import {createSocket} from 'node:dgram'
import {join,resolve,dirname} from 'node:path'
import {mkdirSync,writeFileSync,appendFileSync,existsSync,readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {createRequire} from 'node:module'
import {createHash,randomBytes} from 'node:crypto'
import assert from 'node:assert/strict'
import {setTimeout as sleep} from 'node:timers/promises'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const key='local-unused-key',exe=process.env.LAB_BIN,light=process.env.LAB_LIGHT,model='deepseek-flash'
delete process.env.RHYAX_API_KEY
const root=join(dirname(fileURLToPath(import.meta.url)),process.argv[2])
mkdirSync(root,{recursive:true})
const clients=[],kids=[],env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|LAB_)/i.test(k)))
const hash=b=>createHash('sha256').update(b).digest('hex')
assert.equal(hash(readFileSync(exe)),readFileSync(exe+'.sha','utf8').trim())
const txt=o=>JSON.stringify(o).replaceAll(key,'[redacted]').replace(/(?:CT1-|sk-)[\w-.=]{15,}/g,'[private]')
function log(event,x={}){const t=txt({at:new Date(),event,...x});appendFileSync(join(root,'events.jsonl'),t+'\n');console.log(t.slice(0,390))}
function save(f,x){writeFileSync(join(root,f+'.json'),txt(x))}
function append(f,x){appendFileSync(join(root,f+'.jsonl'),txt(x)+'\n')}
const wait=async(fn,why,ms=30000,tick=350)=>{let stop=Date.now()+ms;do{const v=await fn();if(v)return v;await sleep(tick)}while(Date.now()<stop);throw Error('timeout '+why)}
const port=async()=>{const s=createServer();await new Promise(r=>s.listen(0,'127.0.0.1',r));const p=s.address().port;await new Promise(r=>s.close(r));return p}
function launch(program,args,folder,file,variables=env){
 let p=spawn(program,args,{env:variables,windowsHide:true,cwd:folder,stdio:['ignore','pipe','pipe']})
 kids.push(p);for(let stream of [p.stdout,p.stderr])stream.on('data',b=>appendFileSync(join(folder,file+'.log'),b))
 log('spawn',{file,pid:p.pid});return p
}
let browser
async function setup(){
 log("build",{model,effort:'high',sha256:hash(readFileSync(exe)),light:hash(readFileSync(light))})
 browser=await chromium.launch({channel:'chrome',headless:true,env})
}
// Choose a loopback port usable for BOTH protocols before starting any client.
async function dualPort(){
 for(let n=0;n<30;n++){
  const p=await port(),u=createSocket('udp4')
  const ok=await new Promise(r=>{u.once('error',()=>r(false));u.bind(p,'127.0.0.1',()=>r(true))})
  try{u.close()}catch{}
  if(ok)return p
 }
 throw Error("no TCP/UDP port available")
}
async function beacon(id='L'){
 const state=join(root,id+'.server')
 const address='127.0.0.1:'+await dualPort()
 const action=(op,...args)=>execFileSync(light,['-state',state,op,...args],{cwd:root,env,windowsHide:true}).toString().trim()
 action('-init',address)
 const ticket=action('-invite')
 let proc
 const start=()=>{proc=launch(light,['-state',state,'-listen',address],root,id)}
 start();await sleep(350);assert.equal(proc.exitCode,null,"lighthouse startup")
 return {address,ticket,start,stop:()=>proc.kill()}
}

async function device(tag,name,b,group,role="日常办公",description="处理文档和数据，开发与测试",tags=['文档','数据','node']) {
 const folder=join(root,tag),work=join(folder,'work'),home=join(folder,'home')
 for(const d of [folder,work,home])mkdirSync(d,{recursive:true})
 const vars={...env,USERPROFILE:home,HOME:home,APPDATA:home,LOCALAPPDATA:home}
 const url='http://127.0.0.1:'+await port()
 const open=()=>launch(exe,['-setup-network','-node','auto','-port',new URL(url).port,'-state',join(folder,'state.json'),'-workspace',work,'-mesh-udp','127.0.0.1:0'],folder,tag,vars)
 let proc=open()
 await wait(()=>fetch(url).then(r=>r.ok).catch(()=>false),'boot '+tag)
 // Only these operations are available for setup. No capability to post task requests.
 const configure=async(op,props={})=>{
  assert(['register','model','create','join','finish','status','renew'].includes(op))
  const body=op==='model'?{action:'apply',name:model,base:'http://127.0.0.1:1/v1',protocol:'chat',effort:'high',key,save:false}:{op,...props}
  const r=await fetch(url+(op==='model'?'/api/local-model':'/api/setup'),{method:'POST',headers:{Origin:url,"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},body:JSON.stringify(body)})
  log('configuration',{tag,op,status:r.status})
  if(!r.ok)throw Error(op+' '+r.status)
  return r.json()
 }
 let offer,draft
 if(b!==null){
 await configure('register',{address:b.address,code:b.ticket})
 await configure('model')
 if(typeof group==='string')offer=(await configure('create',{name:group})).offer
 else await configure('join',{code:await group.offer()})
 draft={name,role,description,tags}
 let done=await configure('finish',{draft})
 if(!done.done)await wait(async()=>(await configure('status')).done,'setup')
 }else await configure('model')
 const page=await browser.newPage({viewport:{width:1440,height:900},locale:'zh-CN'})
 const x={tag,name,page,extra:async()=>{const p=await page.context().newPage();p.setDefaultTimeout(15000);await p.goto(url,{waitUntil:'domcontentloaded'});await p.waitForSelector('#input');return p},offer:async()=>offer||=(await configure('renew')).offer}
 log('ready',{tag,draft,via:typeof group==='string'?group:group.tag})
 x.down=async()=>{
   if(proc.exitCode!==null||proc.signalCode!==null)throw Error('already stopped')
   log('down',{tag})
   const exit=new Promise(r=>proc.once('exit',r));proc.kill();await exit
   await page.goto('about:blank')
 }
 x.up=async()=>{
   proc=open()
   await wait(()=>fetch(url).then(r=>r.ok).catch(()=>false),'reopen '+tag)
   await configure('model')

   await page.goto(url,{waitUntil:'domcontentloaded'})
   const back=page.getByText('返回工作台',{exact:true}).first()
   await wait(async()=>await back.isVisible()||await page.locator('#input').isVisible(),'startup')
   if(await back.isVisible())await back.click()
   await page.locator('#input').waitFor()
   log('up',{tag})
 }
 clients.push(x)
 page.setDefaultTimeout(15000)
 page.on('pageerror',e=>log('js-error',{tag,error:e.message}))

 await page.goto(url,{waitUntil:'domcontentloaded'})
 if(!b){const back=page.getByText('返回工作台',{exact:true}).first();await wait(async()=>await back.isVisible()||await page.locator('#input').isVisible(),'archive');if(await back.isVisible())await back.click()}
 await page.locator('#input').waitFor()
 return x
}
async function run(fn){
 try{await setup();await fn();log('end')}catch(e){log('error',{err:String(e.stack).slice(0,920)});await Promise.all(clients.map(x=>x.page.url().includes('127.0.0.1')&&x.shot('stopped')));process.exitCode=1}
 finally{await browser?.close().catch(()=>{});for(let k of kids.reverse())if(k.exitCode===null&&k.signalCode===null)k.kill()}
}
await run(async()=>{
 const l=await beacon(),a=await device('A','晨星',l,'测试星网')
 for(const [tag,name] of [['B','长风'],['C','清源'],['D','晚照']])await device(tag,name,l,a)
 const open=async x=>{
  const {page,tag}=x
  await page.locator('#dockTabs [data-value="network"]').click()
  await page.locator('.networkLines[data-count="3"]').waitFor({timeout:35000})
  await page.locator('.netVertex canvas').first().waitFor()
  await page.locator('[data-cam=in]').click()
 }
 await Promise.all(clients.map(open))
 await sleep(2200)
 const start=async({page,tag})=>page.evaluate(()=>{
   const get=s=>document.querySelector(s),all=s=>[...document.querySelectorAll(s)]
   const main='.networkLines',nodes='.netVertex tide-mark',paths='.netWires>path',t0=performance.now()
   let prev=get(main),lastC=all(nodes+' canvas'),lastP=all(paths),old='',last=''
   let m=window.measure={frames:0,remount:0,missingFrames:0,replacedCanvases:0,replacedEdges:0,changes:[],samples:[]}
   function tick(){
    const elapsed=Math.round(performance.now()-t0),curr=get(main),c=all(nodes+' canvas'),p=all(paths),n=all(nodes).length
    if(curr!==prev)m.remount++
    const missing=n-c.length
    if(missing||!n)m.missingFrames++
    m.frames++
    m.replacedCanvases+=lastC.filter(e=>!e.isConnected).length
    m.replacedEdges+=lastP.filter(e=>!e.isConnected).length
    const status=JSON.stringify([n,missing,p.length,get('[data-cam=fit]')?.textContent,...all('.netMachine').map(e=>e.title)])
    if(status!==old||prev!==curr){m.changes.push({elapsed,remount:prev!==curr,status:JSON.parse(status)});old=status}
    const data=all('.netWires>path title').map(t=>t.textContent)
    if(JSON.stringify(data)!==last){m.samples.push({elapsed,data});last=JSON.stringify(data)}
    prev=curr;lastC=c;lastP=p
    requestAnimationFrame(tick)
   }
   tick()
 })

 const observers=clients.slice(0,3),d=clients[3]
 const selected=async({page})=>page.locator('.netMachine').filter({hasText:d.name}).click()
 await Promise.all(observers.map(selected))
 await sleep(2000)
 await Promise.all(observers.map(start))
 const check=async(phase,need)=>Promise.all(observers.map(async({page,tag})=>{
   await wait(async()=>page.evaluate(({name,need})=>{
     const buttons=[...document.querySelectorAll('.netMachine')]
     const b=buttons.find(b=>b.innerText.includes(name))
     if(!b)return false
     const wire=[...document.querySelectorAll('.netWires>path[data-peer]')].find(p=>p.dataset.peer===b.dataset.value)
     return b.classList.contains("connected")===need && !!wire?.classList.contains("connected")===need
   },{name:d.name,need}),phase+tag,65000)
   const state=await page.evaluate(()=>({data:document.querySelector(".netMap")?.innerText,zoom:document.querySelector('[data-cam=fit]')?.textContent,selected:document.querySelector('.netMachine[aria-pressed=true] b')?.innerText,live:document.querySelectorAll('.netWires>path.connected').length}))
   log("phase",{phase,tag,...state})
   await page.screenshot({path:join(root,phase+'-'+tag+'.png')})
   assert.equal(state.selected,d.name)
   assert.equal(state.zoom,'125%')
 }))
 await check('online',true)
 await d.down()
 await check('offline',false)
 await d.up()
 await check('restored',true)
 await sleep(3500)
 for(const {page,tag} of observers){
  const stats=await page.evaluate(()=>window.measure)
  save(tag+'-sample',stats)
  log('data',{tag,...stats,changes:stats.changes.length,samples:stats.samples.length})
  assert.equal(stats.remount,0)
  assert.equal(stats.missingFrames,0)
  assert.equal(stats.replacedCanvases,0)
 }
})
