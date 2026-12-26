// Physical Android acceptance test on the private teaching network. All model replies
// are local fixtures. Requires a phone showing a blank, unpaired app, not a personal session.
if(!process.argv.includes('--live-lab')) {
 console.log('Use --live-lab on the authorized Windows controller. Optional --capture saves full phone frames, --writer skips reader test.')
 process.exit(0)
}
import {get} from 'node:https'
import {X509Certificate} from 'node:crypto'
const gatewayHost=process.env.RHYAX_LAB_SSH||'rhyaxon-gateway'
const ip=execFileSync('ssh',['-G','--',gatewayHost],{stdio:['ignore','pipe','ignore'],encoding:'utf8'}).match(/^hostname (\S+)/m)[1]
if(!/^\d+\.\d+\.\d+\.\d+$/.test(ip))throw Error("IP config")
const origin='https://'+ip+':49286', ca=readFileSync('.local/tonight-server/mobile.crt')
const cert=new X509Certificate(ca)
async function check(){
  await new Promise((resolve,reject)=>{
    const req=get(origin+'/',{ca,minVersion:'TLSv1.3',timeout:8000},r=>{
      if(r.statusCode!==200||r.socket.getPeerCertificate().fingerprint256!==cert.fingerprint256)return reject(Error('gateway cert'))
      r.resume();r.on('end',resolve)
    })
    req.on('timeout',()=>req.destroy(Error("timeout")));req.on('error',()=>reject(Error("TLS")))
  })
}

import {spawn,execFileSync} from 'node:child_process'
import {once} from 'node:events'
import {randomUUID} from 'node:crypto'
import {setTimeout as sleep} from 'node:timers/promises'
import {readFileSync,mkdirSync,mkdtempSync,writeFileSync} from 'node:fs'
import {resolve,join} from 'node:path'
import {createServer} from 'node:http'
const isolated=mkdtempSync(resolve('.local/redmi-qa-'))
const lighthouse=resolve('.local/tonight-server/lighthouse.json')
const bin=resolve('.local/clients/windows-amd64/rhyaxon.exe')
const code=cert.fingerprint256.replaceAll(':','')
const children=[],registered=[],phones=[]
const lessons=JSON.parse(readFileSync('lab/night/learning/prompts.json','utf-8'))
const message='TCP-P8-ACK-4521'
const answer='联调回执 · 电脑已收到 P8 的问题。'
const evidence='N2 第 4 页 · 第二段到达时，4321 起的字节还没收到，所以累计 ACK 是 4321。'
let gateway,A,B,existed,seen=false,queries=0,got=false
const ensure=(b,m)=>{if(!b)throw Error(m)}
const capture=[]
const log=(...a)=>{capture.push({time:new Date().toISOString(),event:a.join(" ")});console.log(...a)}
const wait=async (test,what,timeout=25000)=>{
 const t=Date.now()
 do{const r=await test();if(r)return r;await sleep(260)}while(Date.now()-t<timeout)
 throw Error("Wait: "+what)
}
function remote(script,values={}){
 const py=String.raw`import json,urllib.request as u
base='http://127.0.0.1:47931'
def req(path,q):
 r=u.Request(base+path,headers={'Content-Type':'application/json','Origin':base},data=json.dumps(q).encode())
 with u.urlopen(r,timeout=15) as resp:return json.load(resp)
def a(op,**kw):return req('/api/station',dict(op=op,**kw))
def m(action,**kw):return req('/api/mobile-admin',dict(action=action,**kw))
def ret(obj):print(json.dumps(obj))
`+'d=json.loads('+JSON.stringify(JSON.stringify(values))+')\n'+script
 try{
  return JSON.parse(execFileSync("ssh",['-oBatchMode=yes','-oConnectTimeout=8','-oForwardAgent=no','--',gatewayHost,'python3 -'],{encoding:'utf8',input:py,timeout:32000,windowsHide:true,stdio:['pipe','pipe','pipe']}))
 }catch{throw Error('gateway operation failed at '+script.split('\n')[0].slice(0,30))}
}
function signed(){
 const r=remote("s=m('status')\nret([s['gateway'],s['fingerprint'],a('desk.index')['node'],list(s['devices']),bool(s.get('code')),len(s.get('phones') or [])])")
 ensure(r[0]&&r[1]===code&&!r[4],'gateway mismatch or pending grant')
 gateway=r[2];existed=r[3]
}
function issue(write){
 const r=remote("s=m('status')\nassert not s.get('code') and s['fingerprint']==d['cert']\nnew={v['name']:k for k,v in s['devices'].items() if k not in d['old']}\nassert len(new)==2 and set(new)==set(d['expected'])\nt=m('invite',name='Android',devices=[new[x] for x in d['expected'][:2 if d['write'] else 1]],write=d['write'],studio=True)\nret([t['invite']['id'],t['code']])",{write,cert:code,old:existed,expected:[A.name,B.name]})
 phones.push(r[0]);return r
}
function revoke(id){
 return remote("s=m('status')\nif (s.get('invite') or {}).get('id')==d['id']:m('cancel')\np=m('revoke',id=d['id'])\nret(not any(x['id']==d['id'] for x in (p.get('phones') or [])))",{id})
}
const fake=createServer(async(req,res)=>{
 res.setHeader("Content-Type","application/json")
 if(req.method!=="POST")return res.end('{"data":[]}')
 let raw=""
 req.setEncoding("utf8")
 for await(const x of req)raw+=x
 const q=JSON.parse(raw)
 const all=JSON.stringify(q.messages), last=q.messages.findLast(m=>m.role==='user')?.content||""
 let content="测试通信"
 if(all.includes("将本子网可承接的工作"))content=JSON.stringify({answer:"课程资料核查"})
 else if(all.includes("你在同一用户的蜂群中负责")||last.includes('"swarm"')){
  if(!seen){
   seen=true;content=JSON.stringify({action:"gather",text:"查找课件原始记录",requests:[{kind:"consult",node:B.id,requires:{material:B.material},question:"例题 P8 到达次序"}]})
  }else{
   got=last.includes("L 4201/120、R 4441/80、M 4321/120")
   await sleep(14500)
   content=JSON.stringify({action:"complete",text:got?evidence:"未能获得课件"})
  }
 }else if(all.includes(message)){queries++;content=answer}
 res.end(JSON.stringify({choices:[{message:{role:'assistant',content},finish_reason:"stop"}]}))
})
async function laptop(role,inv){
 const home=join(isolated,role)
 mkdirSync(home,{recursive:true})
 const guides=join(home,'guides')
 mkdirSync(guides)
 execFileSync('python',['-I','-c',"import sys,zipfile,pathlib\nwith zipfile.ZipFile(sys.argv[1]) as z:\n for f in ['course.md','guides.json','profile.json']: (pathlib.Path(sys.argv[2])/f).write_bytes(z.read('Lab/campus/'+f))",resolve('.local/tonight/Rhyaxon-'+role+'-x64.zip'),guides],{windowsHide:true})
 const profile=JSON.parse(readFileSync(join(guides,'profile.json'),'utf8'))
 const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>/^(SystemRoot|Path|PATHEXT|ComSpec|windir|SystemDrive|ProgramFiles(\(x86\))?|ProgramData|PROCESSOR_ARCHITECTURE|NUMBER_OF_PROCESSORS)$/i.test(k)))
 Object.assign(env,{HOME:home,USERPROFILE:home,LOCALAPPDATA:home,TEMP:home,TMP:home,APPDATA:home,NO_PROXY:"127.0.0.1,localhost",RHYAX_BASE_URL:"http://127.0.0.1:"+fake.address().port,RHYAX_MODEL:"phone-offline"})
 const p=spawn(bin,['-node','auto','-port','0','-guides',join(guides,'guides.json'),'-mesh-lighthouse',lighthouse,'-mesh-udp','0.0.0.0:0'],{env,cwd:home,windowsHide:true,stdio:['ignore','ignore','pipe']})
 children.push(p)
 let out=""
 p.stderr.on('data',b=>{out=(out+b).slice(-3000)})
 const url=await wait(()=>out.match(/http:\/\/127\.0\.0\.1:\d+/)?.[0],"start "+role,17000)
 const api=async(path,q)=>{
  const r=await fetch(url+path,{redirect:"error",signal:AbortSignal.timeout(28000),...(q?{method:"POST",body:JSON.stringify(q),headers:{"Content-Type":"application/json",Origin:url}}:{})})
  ensure(r.ok,(q?.op||path)+' '+r.status);return r.json()
 }
 const op=(op,body={})=>api('/api/station',{op,...body})
 const {node:id,acceptance}=await api('/api/enroll',{mode:'join',invitation:inv})
 const {scan,draft}=await op("profile.review")
 const name=role==="A"?"实验电脑 A":"课件电脑 B"
 await op("profile.save",{payload:{scan,draft:{version:0,name,role:profile.role,description:profile.description,tags:profile.tags,tools:[]}}})
 return {id,acceptance,api,op,name,material:profile.material}
}
async function setup(){
 signed()
 fake.listen(0,"127.0.0.1");await once(fake,'listening')
 A=await laptop("A",remote("ret(a('inviteOwn'))"))
 await A.op("desk.allow",{peer:gateway})
 registered.push(A.id)
 remote("a('complete',payload=d['ack'])\na('desk.allow',peer=d['pc'])\nret(True)",{ack:A.acceptance,pc:A.id})
 B=await laptop("B",await A.op("inviteOwn"))
 await A.op("complete",{payload:B.acceptance})
 const second=remote("ret(a('accept',payload=d['inv']))",{inv:await B.op("inviteOwn")})
 await B.op("complete",{payload:second})
 registered.push(B.id)
 await B.op("desk.allow",{peer:gateway})
 remote("a('desk.allow',peer=d['pc'])\nret(True)",{pc:B.id})
 for(const pc of [A,B])await pc.op("profile",{peer:gateway,tags:['教学']})
 await B.op("allowSwarm",{peer:A.id,devices:[],material:B.material})
 const route=(await A.op("network")).peers.find(p=>p.node===gateway)?.route
 log("Two Windows processes paired; Linux route",route)
 await wait(async()=>{
   const named=remote("for pc in d['pcs']:a('refreshPeer',peer=pc)\ns=m('status')\nret(sorted([v['name'] for k,v in s['devices'].items() if k not in d['old']])==sorted(d['expected']))",{pcs:[A.id,B.id],expected:[A.name,B.name],old:existed})
   return named
 },'device labels',20000)
}
const adb=resolve('.local/android-lab/platform-tools/adb.exe')
const list=execFileSync(adb,['devices','-l'],{encoding:'utf8'}).split(/\r?\n/).filter(x=>/^\w+\s+device\s/.test(x))
ensure(list.length===1,'one authorized lab phone required')
const serial=list[0].split(/\s/)[0]
function bridge(...args) {
 try{return execFileSync(adb,['-s',serial,...args],{stdio:['ignore','pipe','pipe'],timeout:11000,maxBuffer:12e6,windowsHide:true})}
 catch{throw Error('adb command failed')}
}
function focus(){ensure(bridge('shell','dumpsys window | grep mCurrentFocus').toString().includes("io.rhyaxon.mobile/"),"app not focused")}
function readUi(){
 focus()
 const ui=bridge('exec-out','uiautomator','dump','/dev/tty').toString()
 const nodes=[...ui.matchAll(/<node [^>]+/g)].map(x=>x[0]).filter(x=>x.includes('package="io.rhyaxon.mobile"'))
 const app=nodes.join('\n')
 const find=id=>nodes.find(x=>x.includes('resource-id="'+id+'"')||x.includes('resource-id="io.rhyaxon.mobile:id/'+id+'"'))
 const content=id=>find(id)?.match(/ text="([^"]*)"/)?.[1]||""
 return {app,find,content}
}
async function screen(what,ok,ms=25000) {
 return wait(async()=>{
  const u=readUi()
  if(ok(u))return u
  if(/证书验证|连接中断|配对码无效|未取得授权|当前设备没有/.test(u.content("status")))throw Error('app: '+u.content("status").slice(0,24))
  return null
 },what,ms)
}
async function tap(u,id){
 focus()
 const bounds=u.find(id)?.match(/bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"/)
 ensure(bounds,'missing control '+id)
 const [l,t,r,b]=bounds.slice(1).map(Number)
 const resp=bridge('shell','input','tap',String((l+r)>>1),String((t+b)>>1)).toString()
 ensure(!/Exception|Error/.test(resp),'touch not accepted')
 await sleep(550)
}
async function input(u,id,text){
 await tap(u,id)
 focus()
 ensure(/^[a-zA-Z0-9-]+$/.test(text),'ASCII only')
 bridge('shell','input','text',text)
 await sleep(350)
}
function shot(name){
 if(!process.argv.includes('--capture'))return
 focus()
 const out=bridge('exec-out','screencap','-p')
 focus()
 ensure(out.length>6000&&out[1]===80,'screen not available')
 writeFileSync(join(isolated,name+'.png'),out)
}
function label(u,name){
 const attr=key=>key+'="'+name+'"'
 return u.app.split('\n').find(x=>x.includes(attr('text'))||x.includes(attr('content-desc')))
}
async function press(u,name){
 const item=label(u,name)
 ensure(item,'missing button '+name)
 await tap({find:()=>item},name)
}
async function pair(write){
 const p=await screen('pairing form',v=>v.find('pin'))
 ensure(!/\d/.test(p.content('pin'))||p.content('pin').includes("12 位"),'existing code')
 const [id,pin]=issue(write)
 ensure(/^[0-9]{12}$/.test(pin),'otp')
 await input(p,'pin',pin)
 focus()
 bridge("shell","input","keyevent","66")
 const u=await screen('desktop view',v=>v.find('device')&&v.app.includes('设备对话')&&(!write||v.app.includes("已同步")))
 ensure(!!u.find("send")===write,'role mismatch')
 ensure(!u.app.includes('基础授权')&&!u.app.includes('需升级'),'workbench projection unavailable')
 log('PASS pair and sync',write?'write':'read-only')
 return id
}
async function choose(u,name){
 if(u.content("device").includes(name))return u
 await tap(u,'device')
 const menu=await screen('device list',v=>label(v,name))
 await press(menu,name)
 return screen('select '+name,v=>v.content('device').includes(name)&&v.app.includes('已同步')&&v.find('compose'))
}
async function exercise(){
 await check()
 const first=await screen('waiting for APK',v=>v.find('pin'))
 ensure(!first.find('compose'),'unexpected paired session')
 shot('start')
 await setup()
 if(!process.argv.includes('--writer')){
  const rid=await pair(false)
  ensure(revoke(rid),'reader revoke')
  await screen('clear on revoke',u=>u.find('pin')&&!u.find('messages'))
  log('PASS reader revoked')
 }
 const writer=await pair(true)
 let u=await choose(await screen('composer',v=>v.find('compose')),A.name)
 await input(u,'compose',message)
 await tap(await screen('send control',v=>v.find('send')),'send')
 const arrived=await screen('return on real screen',v=>v.app.includes(answer))
 ensure(queries===1,'duplicate model reply')
 log('PASS Android > gateway > Windows > phone')
 shot('response')
 if(!process.argv.includes('--writer')){
  focus()
  bridge('shell','am','force-stop','io.rhyaxon.mobile')
  bridge('shell','am','start','-W','-n','io.rhyaxon.mobile/.MainActivity')
  const restored=await screen('restore session',v=>v.find("device")&&v.app.includes("已同步"))
  u=await choose(restored,A.name)
  ensure(u.app.includes(answer)&&queries===1,'lost receipt or resubmission after reopen')
  log('PASS cold restart and receipt')
 }else u=arrived
 u=await choose(u,B.name)
 ensure(!u.app.includes(answer),'A message leaked to B')
 if(!process.argv.includes('--writer')){
  await input(u,'compose','B-draft')
  u=await choose(await screen('draft B',v=>v.content('compose')==='B-draft'),A.name)
  ensure(!u.app.includes('B-draft'),'draft visible on A')
  u=await choose(u,B.name)
  ensure(u.content('compose')==='B-draft','draft not restored')
 }
 u=await choose(u,A.name)
 log('PASS device switch')
 await press(u,'设备')
 const net=await screen('device map',v=>v.app.includes('子网互联'))
 shot('devices')
 await press(net,'任务')
 const id=await A.op('plan',{id:randomUUID(),payload:{goal:lessons.swarm,peers:[B.id],swarm:true,entry:B.id,project:false,discover:false}})
 const task=await screen('published task',v=>v.app.includes('蜂群')&&v.app.includes('P8'))
 const taskText=task.app.split('\n').find(x=>x.includes('P8'))
 await tap({find:()=>taskText},'select task')
 await screen('task diagram',v=>v.app.includes('任务流程')&&v.app.includes('适应画布'))
 shot('progress')
 const job=await wait(async()=>{const j=(await A.op('plans')||[]).find(x=>x.id===id);if(["failed","blocked","cancelled"].includes(j?.phase))throw Error("swarm "+j.phase);return j?.phase==="completed"&&j},'win task',39000)
 ensure(got&&job.answer===evidence,'actual course material not received')
 await screen('completed task',v=>v.app.includes('已完成'))
 shot('result')
 log('PASS Windows handoff, on-device graph and result',job.steps.length,'steps')
 ensure(revoke(writer),'revoke')
 await screen('clear on revoke',v=>v.find('pin'))
 log('PASS server verified disconnect')
}
try{await exercise();log('PASS native Android end-to-end')}
catch(e){
 process.exitCode=1;log("FAILED",e.message.replaceAll(origin,'[gateway]').replace(/[a-zA-Z0-9_-]{19,}/g,'[redacted]').slice(0,130))
 try{log('last status',readUi().content("status").slice(0,42))}catch{}
}finally{
 for(const id of phones)try{ensure(revoke(id),'revoke');log('grant cleared')}catch{log('WARNING check mobile grant');process.exitCode=1}
 for(const id of registered){
   try{remote("a('desk.revoke',peer=d['pc'])\nret(True)",{pc:id});log('gateway desk access revoked')}catch{log('WARNING check desktop access');process.exitCode=1}
   try{await (A?.id===id?A:B).op('desk.revoke',{peer:gateway})}catch{}
 }
 for(const p of children)if(p.exitCode==null)p.kill()
 fake.closeAllConnections()
 fake.close()
 writeFileSync(join(isolated,'events.json'),JSON.stringify(capture,null,2))
 console.log('Local evidence',isolated)
}
