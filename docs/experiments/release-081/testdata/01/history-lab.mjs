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
const key=process.env.RHYAX_API_KEY,exe=process.env.LAB_BIN,light=process.env.LAB_LIGHT,model='gpt-6.2-sol'
delete process.env.RHYAX_API_KEY
const root=join(dirname(fileURLToPath(import.meta.url)),process.argv[2])
mkdirSync(root,{recursive:true})
const clients=[],kids=[],env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|LAB_)/i.test(k)))
const hash=b=>createHash('sha256').update(b).digest('hex')
assert.equal(hash(readFileSync(exe)),'a18124d4bd83fd01e97cd47680c4bff9846e605e9b94505aae5fd8330c1442cf')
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
async function beacon(id='L'){
 const state=join(root,id+'.server')
 const address='127.0.0.1:'+await port()
 const action=(op,...args)=>execFileSync(light,['-state',state,op,...args],{cwd:root,env,windowsHide:true}).toString().trim()
 action('-init',address)
 const ticket=action('-invite')
 let proc
 const start=()=>{proc=launch(light,['-state',state,'-listen',address],root,id)}
 start();await sleep(350)
 return {address,ticket,start,stop:()=>proc.kill()}
}
async function device(tag,name,b,group,role='分析与复核',view=true){
 const batch=({T1:'hub',S:'single',R:'crash2'})[tag],folder=join(root,'..',batch,tag), work=join(folder,'work'),home=join(folder,'home')
 for(let p of [folder,home,work])mkdirSync(p,{recursive:true})
 const vars={...env,USERPROFILE:home,HOME:home,APPDATA:home,LOCALAPPDATA:home}
 const p=await port(),url='http://127.0.0.1:'+p
 const x={tag,name,url,folder,work,id:JSON.parse(readFileSync(join(root,'..',batch,(tag==='T1'?'answer-':'final-')+tag+'.json'),'utf-8')).flows.node}
 const api=x.api=async(path,body)=>{
  const r=await fetch(url+path,{redirect:"error",headers:{Origin:url,"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},method:body?"POST":"GET",body:body&&JSON.stringify(body),signal:AbortSignal.timeout(55000)})
  if(!r.ok)throw Error(path+' '+(body?.op||"")+" "+r.status+" "+(path.includes('model')?"config error":(await r.text()).slice(0,175)))
  const t=await r.text();return t?JSON.parse(t):{}
 }
 const setup=(op,params)=>api('/api/setup',{op,...params})
 x.st=()=>api('/api/state');x.flows=()=>api('/api/flows');x.post=(op,args)=>api('/api/station',{op,...args});x.co=()=>x.post('coop.list');x.net=()=>x.post('network')
 x.start=async()=>{
  x.proc=launch(exe,['-setup-network','-node','auto','-port',String(p),'-state',join(folder,'state.json'),'-workspace',work,'-mesh-udp','127.0.0.1:0'],folder,tag,vars)
  await wait(()=>fetch(url).then(r=>r.ok).catch(()=>false),'boot '+tag)
  if(!x.id)await setup('register',{address:b.address,code:b.ticket})
  await api('/api/local-model',{action:'apply',name:model,base:'https://api.openai.com/v1',protocol:'responses',effort:'high',key,save:false})
  if(!x.id){
   if(typeof group==='string')x.code=(await setup('create',{name:group})).offer
   else await setup('join',{code:group.code})
   let v=await setup('finish',{draft:{name,role,description:'可开发和实际运行 Node.js 项目、处理数据与验收',tags:['node','coding','web','数据分析']}})
   if(!v.done)v=await wait(async()=>{const d=await setup('status');return d.done&&d},'finish '+tag)
   x.id=v.node
  }else {assert((await setup('status')).done);assert.equal((await x.flows()).node,x.id)}
  let state=await x.st();assert.equal(resolve(state.workspace),work);assert.equal(state.model,model)
  log('online',{tag,name,id:x.id})
  if(view){
   if(!x.page){
    x.page=await browser.newPage({viewport:{width:1440,height:900},locale:'zh-CN'})
    x.page.setDefaultTimeout(10000)
    x.page.on('pageerror',e=>log('js-error',{tag,error:e.message}))
    x.page.on('response',r=>{if(r.status()>=400&&r.url().includes('/api/'))log('http-error',{tag,path:new URL(r.url()).pathname,status:r.status()})})
   }
   await x.page.goto(url,{waitUntil:'domcontentloaded'});await x.page.locator('#input').waitFor({state:'visible'})
  }
 }
 x.stop=async()=>{let q=x.proc;if(q.exitCode===null&&q.signalCode===null)await new Promise(r=>{q.once('exit',r);q.kill()});log("offline",{tag})}
 x.snap=async(label)=>{
  const [s,f,n,c]=await Promise.all([x.st(),x.flows(),x.net(),x.co()])
  save(label+'-'+tag,{state:{messages:s.messages,tasks:s.tasks,usage:s.usage,model:s.model},flows:f,network:n,coop:c})
  return {s,f,n,c}
 }
 x.shot=async(label)=>{
  let page=x.page
  if(!page)return
  await page.screenshot({animations:'disabled',path:join(root,label+'-'+tag+'.png')})
  const dom=await page.evaluate(()=>{
    let visible=e=>e.checkVisibility()&&e.getBoundingClientRect().width>0
    let box=e=>{const {x,y,width,height}=e.getBoundingClientRect();return [x,y,width,height].map(Math.round)}
    const find=q=>[...document.querySelectorAll(q)].filter(visible)
    return {size:[innerWidth,innerHeight],text:document.body.innerText,controls:find('button,[role=tab],.netNode,.step,.person').map(e=>[e.id||e.className,e.innerText,e.title,e.disabled,box(e)]),over:find('button,dialog,.netMap,.co-person,.bubble,#channels,#coMain,#privateRoom,#taskBoard').filter(e=>e.scrollWidth>e.clientWidth+3).map(e=>[e.id||e.className,e.scrollWidth,e.clientWidth])}
  })
  save(label+'-'+tag+'-ui',dom)
  return dom
 }
 clients.push(x);await x.start();return x
}
async function close(){await browser?.close().catch(()=>{});for(let k of kids.reverse())if(k.exitCode===null&&k.signalCode===null)k.kill()}
async function run(fn){try{await setup();await fn();log("end")}catch(e){log('error',{error:String(e.stack).slice(0,750)});for(let x of clients)await x.shot("error").catch(()=>{});process.exitCode=1}finally{await close()}}
async function send(x,mode,text){
 const p=x.page
 await p.selectOption('#execScope',mode)
 await p.fill('#input',text)
 log('send',{tag:x.tag,mode,text})
 await p.click('#send')
 return wait(async()=>((await x.st()).messages||[]).find(m=>m.text===text&&m.role==='user'),'stored '+mode,32000)
}
async function track(x,m,label,ms=900000){
 let prev=''
 return wait(async()=>{
  const st=await x.st(),rep=st.messages.find(y=>y.replyTo===m.id)
  const plan=m.planId&&(await x.flows()).plans?.find(y=>y.id===m.planId)
  const row={phase:plan?.phase,state:plan?.state,attempt:plan?.round,eventText:plan?.events?.at(-1),reply:rep?.text,failed:rep?.failed}
  if(txt(row)!==prev){prev=txt(row);append(label,{at:new Date(),plan,rep});log('change',{label,...row})}
  if(rep&&(!m.planId||['failed','completed','cancelled','blocked'].includes(plan?.phase))){await x.snap(label);return {rep,plan}}
 },'result '+label,ms,1100)
}
export {run,device,beacon,log,txt,save,append,sleep,wait,send,track,clients,hash,root,assert,join,readFileSync,randomBytes}
