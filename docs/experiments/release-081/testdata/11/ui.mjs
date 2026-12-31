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
  const body=op==='model'?{action:'apply',name:model,base:'https://api.openai.com/v1',protocol:'responses',effort:'high',key,save:false}:{op,...props}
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
    const subset=op==='coop.list'?Object.values(v.Jobs||{}).map(j=>({id:j.Spec.ID,mode:j.Spec.Mode,engineering:j.Spec.Project,origin:j.Spec.Origin,me:v.Self,paused:j.Paused,round:j.Spec.Round,notes:j.Notes,by:j.NoteBy,moves:j.Build?.Moves,build:j.Build?.Checks,goal:j.Spec.Goal,parties:j.Spec.Parties,phase:j.Phase,reason:j.Reason,answer:j.Answer,files:j.Files,versions:j.Versions,reports:j.Reports?.map(y=>({state:y.State,version:y.Version,progress:y.Progress,pass:y.Code?.Pass,reason:y.Reason,text:y.Text,code:y.Code?.Tree}))})):op==='/api/flows'?(v.plans||[]).map(p=>({id:p.id,phase:p.phase,goal:p.goal,events:p.events,partial:p.partial,answer:p.answer,steps:p.steps,state:p.state,checks:p.checks,coordinator:p.coordinator,creator:p.creator,deliveries:p.deliveries,term:p.term,changes:p.changes,editable:p.editable,swarm:p.swarm,revision:p.revision,home:p.home,former:p.former,assignments:p.assignments,takeovers:p.takeovers,project:p.project,applied:p.applied,required:p.required,round:p.round,updated:p.updated,paused:p.paused})): {messages:(v.messages||[]).map(m=>({id:m.id,text:m.text,role:m.role,reply:m.replyTo,planId:m.planId,phase:m.planPhase})),usage:v.usage}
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
async function people(x){
 const p=x.page
 await p.click('#scope [data-value="people"]')
 await p.click('#channels [data-ui="people"]')
 await p.waitForSelector('#peopleHub[open]:not([aria-busy])')
}
async function publish(x){
 await people(x)
 const p=x.page
 await p.fill('#people-name',x.name)
 await p.click('[data-person=show]')
 await p.locator('[data-person=hide]').waitFor()
 await p.click('[data-person=close]')
 log('published',{tag:x.tag})
}
async function add(x,y){
 await people(x)
 const p=x.page
 await p.fill('#people-search',y.name)
 await p.locator('#people-rows .person').filter({hasText:y.name}).locator('[data-person=add]').click()
 await p.locator('#privateMessages').waitFor()
 log('added',{tag:x.tag,peer:y.name})
}
async function dm(x,y){
 let p=x.page
 await p.click('#scope [data-value=people]')
 let c=p.locator('#channelsList [data-ui="direct"]')
 let target=c.filter({hasText:y.name})
 if(!await target.count()){await c.first().waitFor();if(await c.count()===1)target=c.first()}
 await target.click()
 await p.waitForSelector('#privateMessages')
 log('open-dm',{tag:x.tag,peer:y.tag})
}
async function invite(x,goal,joint=false,others=[],project=false){
 let p=x.page
 await p.click('.directComposer [data-co=direct]')
 await p.locator('#coGoal').waitFor()
 if(joint)await p.click('.coModes [data-mode=joint]')
 if(project)await p.check('#coProject')
 for(const other of others)await p.locator('.co-person').filter({hasText:other.name}).locator('input[type=checkbox]').check()
 await p.fill('#coGoal',goal)
 await x.shot('request-'+goal.slice(0,3))
 log('submit',{tag:x.tag,goal,joint,project})
 await p.click('#coop [data-co=start]')
}
async function respond(x,goal,yes=true,label='card',timeout=20000){
 const p=x.page,start=Date.now()
 const row=p.locator('#privateMessages .co-thread article').filter({hasText:goal.slice(0,9)})
 let btn=row.locator(yes?'[data-co=chatAccept]':'[data-co=chatDecline]')
 await btn.waitFor({timeout})
 const elapsed=Date.now()-start
 log('card-visible',{tag:x.tag,label,elapsed,inViewport:await btn.evaluate(b=>{const panel=b.closest('#privateMessages');if(!panel)return null;let r=b.getBoundingClientRect(),box=panel.getBoundingClientRect();return r.top>=box.top&&r.bottom<=box.bottom})})
 await x.shot(label)
 await btn.click()
 await btn.waitFor({state:'hidden',timeout:15000})
 log('decision',{tag:x.tag,label,yes})
}
async function finish(x,label,timeout=320000){
 const p=x.page
 await p.locator('#coActions [data-co=reselect]').waitFor({timeout})
 await sleep(650)
 log('result',{tag:x.tag,label,body:await p.locator('#coMain').innerText()})
 await x.shot('out-'+label)
}
async function graph(x,label){
 const p=x.page
 await p.click('#dockTabs [data-value=network]')
 await p.locator('.netMap').waitFor();await sleep(1300)
 save(label+'-'+x.tag+'-map',await p.evaluate(()=>({nodes:[...document.querySelectorAll('.netVertex')].map(v=>v.innerText),summary:document.querySelector('.netTop small')?.innerText,labels:Object.fromEntries([...document.querySelectorAll('.netVertex')].map(v=>[v.dataset.key,v.querySelector('.netLabel b')?.innerText])),pairs:[...document.querySelectorAll('.netWires path')].map(v=>[v.dataset.from||'',v.dataset.to||v.dataset.peer||'',v.getAttribute('class')]),edges:[...document.querySelectorAll('.netWires path')].map(v=>[v.getAttribute('class'),v.textContent,v.getAttribute('d')])})))
 await x.shot(label);await p.click('[data-ui=leaveMap]')
}
export {log,run,beacon,device,people,publish,add,dm,invite,respond,finish,graph,assert,sleep,save,join,root,wait,clients}



async function collect(x,label){
 const p=x.page
 await finish(x,label,900000)
 let i=0
 for(const link of await p.locator('#coMain a[download]').all()){
  const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
  const file=label+'-'+(++i)+'-'+d.suggestedFilename()
  await d.saveAs(join(root,file));log('download',{file,sha:createHash('sha256').update(readFileSync(join(root,file))).digest('hex')})
 }
 log('result-detail',{label,body:await p.locator('#coMain').innerText()})
 return i
}

async function supplement(x,text) {
 const p=x.page
 await p.fill('#coNote',text)
 await p.click('#coActions [data-co=add]')
 log("submitted-note",{tag:x.tag,text})
}
async function thread(x,goal){
 await x.page.locator('#privateMessages .co-thread article').filter({hasText:goal.slice(0,9)}).locator('[data-co=job]').first().click()
 await x.page.locator('#coMain h2').filter({hasText:goal.slice(0,9)}).waitFor()
}
async function leave(x){
 await x.page.click('#coActions [data-co=exit]')
 await x.page.click('dialog.decision[open] button[value=yes]')
 log('withdraw',{tag:x.tag})
}
export {collect,supplement,thread,leave}
