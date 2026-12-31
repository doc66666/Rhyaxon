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
const key=process.env.RHYAX_API_KEY,exe=process.env.LAB_BIN,light=process.env.LAB_LIGHT,model='deepseek-flash'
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
  const body=op==='model'?{action:'apply',name:model,base:process.env.LAB_BASE,protocol:'chat',effort:'high',key,save:false}:{op,...props}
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
   last.clear()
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
 const last=new Map()
 page.on('response',async r=>{
   let path=new URL(r.url()).pathname;if(!path.startsWith('/api/'))return
   try{
    const req=r.request(),d=(req.headers()['content-type']||'').includes('json')?req.postDataJSON():null,op=d?.op||path
    if(!r.ok()){log('http-error',{tag,op,status:r.status()});return}
    if(['coop.site','plan','desk.choose','desk.takeover','coop.start','coop.trust','coop.accept','coop.decline','coop.add','coop.stop','coop.pause','coop.resume','coop.leave','coop.exit','coop.replace','coop.reselect','pausePlan','resumePlan','contacts.add','contacts.show','chat','editPlan','guidePlan','stopPlan'].includes(op)){
      log('wire',{tag,op,job:d?.id,request:op==='coop.add'||op==='coop.replace'?d.payload:undefined,collab:op==='coop.start'?d.payload:undefined})
    }
    if(!['coop.list','/api/flows','/api/state'].includes(op))return
    const v=await r.json()
    if(!v)return
    const subset=op==='coop.list'?Object.values(v.Jobs||{}).map(j=>({id:j.Spec.ID,mode:j.Spec.Mode,engineering:j.Spec.Project,origin:j.Spec.Origin,me:v.Self,paused:j.Paused,round:j.Spec.Round,notes:j.Notes,by:j.NoteBy,moves:j.Build?.Moves,build:j.Build?.Checks,goal:j.Spec.Goal,parties:j.Spec.Parties,phase:j.Phase,reason:j.Reason,answer:j.Answer,files:j.Files,versions:j.Versions,reports:j.Reports?.map(y=>({state:y.State,version:y.Version,progress:y.Progress,pass:y.Code?.Pass,reason:y.Reason,text:y.Text,code:y.Code?.Tree}))})):op==='/api/flows'?(v.plans||[]).map(p=>({id:p.id,phase:p.phase,goal:p.goal,events:p.events,partial:p.partial,answer:p.answer,steps:p.steps,state:p.state,checks:p.checks,coordinator:p.coordinator,creator:p.creator,localMissing:p.localMissing,unavailable:p.unavailable,deliveries:p.deliveries,term:p.term,changes:p.changes,editable:p.editable,swarm:p.swarm,revision:p.revision,home:p.home,former:p.former,assignments:p.assignments,takeovers:p.takeovers,project:p.project,applied:p.applied,required:p.required,round:p.round,updated:p.updated,paused:p.paused})): {messages:(v.messages||[]).map(m=>({id:m.id,text:m.text,role:m.role,reply:m.replyTo,planId:m.planId,phase:m.planPhase})),deliveries:v.deliveries,usage:v.usage}
    x[op]=subset;if(last.get(op)!==txt(subset)){last.set(op,txt(subset));append('observations',{at:new Date(),tag,op,data:subset})}
   }catch(e){if(!String(e).includes("No resource")&&!String(e).includes("Request"))log("sample-note",{tag,reason:String(e).slice(0,100)})}
 })
 x.shot=async label=>{
   try{
    const n=label+'-'+tag
    const view=await page.evaluate(()=>({text:document.body.innerText,buttons:Array.from(document.querySelectorAll('button,a,[role=button]')).filter(v=>v.getClientRects().length).map(v=>[v.innerText.trim(),v.title,v.disabled,v.getBoundingClientRect().toJSON()]),cards:[...document.querySelectorAll('.co-invite')].map(v=>({text:v.innerText,y:v.getBoundingClientRect().y}))}))
    save(n+'-ui',view)
    await page.screenshot({path:join(root,n+'.png'),timeout:5000})
    log('screenshot',{tag,label})
    return view.text
   }catch(e){log('capture-error',{tag,reason:String(e).slice(0,180)})}
 }
 await page.goto(url,{waitUntil:'domcontentloaded'})
 if(!b){const back=page.getByText('返回工作台',{exact:true}).first();await wait(async()=>await back.isVisible()||await page.locator('#input').isVisible(),'archive');if(await back.isVisible())await back.click()}
 await page.locator('#input').waitFor()
 return x
}
async function run(fn){
 try{await setup();await fn();log('end')}catch(e){log('error',{err:String(e.stack).slice(0,920)});await Promise.all(clients.map(x=>x.page.url().includes('127.0.0.1')&&x.shot('stopped')));process.exitCode=1}
 finally{await browser?.close().catch(()=>{});for(let k of kids.reverse())if(k.exitCode===null&&k.signalCode===null)k.kill()}
}

async function send(x,mode,text,label){
 const p=x.page
 await p.selectOption('#execScope',mode)
 await p.fill('#input',text)
 log('send',{tag:x.tag,mode,text})
 await p.click('#send')
 await x.shot(label+'-sent')
 const m=await wait(()=>x['/api/state']?.messages.find(m=>m.text===text&&m.role==='user'),'user message',42000)
 let prev=''
 const r=await wait(async()=>{
  const flow=x['/api/flows']?.find(f=>f.id===m.planId)
  const msg=x['/api/state']?.messages.find(y=>y.reply===m.id)
  const info={phase:flow?.phase,state:flow?.state,stepEvent:flow?.events?.at(-1),msg:msg?.text?.slice(0,240)}
  if(txt(info)!==prev){prev=txt(info);log("progress",{label,...info})}
  if(msg&&['completed','failed','cancelled','blocked'].includes(flow?.phase))return {flow,msg}
 },'task '+label,1200000,750)
 log("finish",{label,id:m.planId,phase:r.flow.phase,reply:r.msg.text})
 save(label,r)
 await x.shot(label+'-answer')
 const t=p.locator('button[data-files-toggle]').last()
 if(await t.count()&&await t.isVisible()){
  await t.click()
  await x.shot(label+'-open')
  log("file-group",{label,count:await p.locator('.chatResults [data-ui=chatOutput]:visible').count()})
  await t.click()
 }
 return r
}
async function observe(label){
 await sleep(7500)
 await Promise.all(clients.map(x=>x.shot(label)))
 for(let x of clients)save(label+'-'+x.tag+'-flows',x['/api/flows']||[])
}
await run(async()=>{
 const lighthouse=await beacon()
 const a=await device('A','笔记本',lighthouse,'独立工作组','项目统筹','协调工程、交付和复核',['node','web','测试'])
 const b=await device('B','云电脑',lighthouse,a,'前端开发','网页开发及站点打包、清理',['node','web','开发'])
 const c=await device('C','云服务器',lighthouse,a,'部署运维','站点发布、检查和清理',['node','web','部署'])
 const token='潮汐'+randomBytes(3).toString('hex')
 await observe('ready')
 const first=await send(a,'plan',`给摄影博客做两种极简离线发布页，代号「${token}」。云电脑做春潮页，云服务器做秋汐页，各自在自己工作区以代号命名的目录里放一个自包含的 index.html 和一份校验清单，均含代号和设备名。不需要图片，分别实测并返回两端绝对路径与首页 SHA256。`,'build')
 await observe('distributed')
 const inventory={}
 for(const tag of ['A','B','C']){
  const cwd=join(root,tag,'work')
  for(const f of fs.readdirSync(cwd,{recursive:true})){
   const path=join(cwd,f)
   if(fs.statSync(path).isFile())inventory[path]=hash(readFileSync(path))
  }
 }
 save('before-cleanup',inventory)
 if(first.flow.phase!=='completed')throw Error("initial project not completed")
 const second=await send(a,'swarm',`把刚才摄影博客在两台远端留下的演示目录都清理掉。让每台在自己那边核对代号、执行和复查，仅限本次两个同名演示目录，别动本机，也别删其他文件。汇总每台清理前后的检查结果。`,'cleanup')
 await observe('after')
 log('results',{statuses:[first.flow.phase,second.flow.phase],token})
})
