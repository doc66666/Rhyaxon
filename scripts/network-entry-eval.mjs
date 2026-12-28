// Four independent desktops use one reusable lighthouse code and one subnet
// invitation. Keep the test code private and revoke it after the run.
import {chromium} from "playwright-core"
import {spawn} from "node:child_process"
import {mkdir,readFile,stat} from "node:fs/promises"
import {createServer} from "node:http"
import {once} from "node:events"
import {resolve} from "node:path"
import assert from "node:assert/strict"
const [bin,ip,secrets,dir]=process.argv.slice(2)
const ticket=(await readFile(secrets,"utf8")).trim().split(/\s+/)[0]
assert(ticket.startsWith("LH1-"))
const root=resolve(dir)
const clients=new Set()
let calls=0
const mock=createServer(async(req,res)=>{
 if(req.method==="GET")return res.end('{"data":[]}')
 let raw=""
 for await(const b of req)raw+=b
 if(raw.includes("NET1-")||raw.includes("LH1-")||raw.includes("identity.json"))throw Error("leaked secrets to model")
 const msg={role:"assistant",content:JSON.stringify({role:"研发",description:"负责本机的开发与验证",tags:["开发","测试"],capabilityIds:[]})}
 calls++
 if(JSON.parse(raw).stream){
  res.setHeader("Content-Type","text/event-stream")
  res.end("data: "+JSON.stringify({choices:[{delta:msg,finish_reason:"stop"}]})+"\n\ndata: [DONE]\n\n")
 }else res.end(JSON.stringify({choices:[{message:msg,finish_reason:"stop"}]}))
})
mock.listen(0,"127.0.0.1")
await once(mock,"listening")
const browser=await chromium.launch({channel:"chrome",headless:true})
const faults=[]
const start=async id=>{
 const d=resolve(root,id)
 await mkdir(d,{recursive:true})
 const proc=spawn(resolve(bin),["-setup-network","-node","auto","-port","0","-state",resolve(d,"state.json"),"-workspace",d,"-mesh-udp","0.0.0.0:0","-mesh-udp6","[::]:0"],{windowsHide:true,env:{...process.env,RHYAXON_WINDOW:"1"}})
 clients.add(proc)
 proc.stderr.on("data",()=>{})
 const url=await new Promise((ok,fail)=>{
  const timer=setTimeout(()=>fail(Error("node timeout")),30000)
  proc.stdout.on("data",s=>{const u=String(s).match(/READY (http:\/\/127\.0\.0\.1:\d+\/)/);if(u){clearTimeout(timer);ok(u[1])}})
  proc.once("exit",()=>{clearTimeout(timer);fail(Error("could not launch desktop node"))})
 })
 const p=await browser.newPage({viewport:{width:1170,height:810}})
 p.setDefaultTimeout(19000)
 p.on("pageerror",e=>faults.push(e.message.slice(0,90)))
 const stop=async()=>{await p.close();proc.stdin.end();if(proc.exitCode===null)await once(proc,"exit");clients.delete(proc)}
 await p.goto(url)
 const visible=async sel=>{
  try{await p.locator(sel).waitFor()}catch{throw Error(id+" missing "+sel+" "+(await p.locator("#note").textContent({timeout:1000}).catch(()=>"-")).slice(0,130))}
 }
 const shot=async name=>{await p.waitForTimeout(350);await p.screenshot({path:resolve(root,name+".png"),fullPage:true,maskColor:"#30343b",mask:[p.locator("#value:visible"),p.locator("#ticket:visible"),p.locator("#code:visible")]})}
 const station=async op=>(await p.request.fetch(url+(op?"api/station":"api/flows"),op?{method:"POST",data:{op}}:{})).json()
 return {id,p,url,stop,visible,shot,station}
}
const register=async c=>{
 const {p,url,id,visible,shot}=c
 await visible("#address")
 assert.equal((await p.request.get(url+"api/flows")).status(),404)
 assert.equal((await p.request.post(url+"api/enroll",{data:{mode:"create"}})).status(),404)
 assert.equal((await p.request.post(url+"api/setup",{data:{op:"status"}})).status(),403)
 await assert.rejects(stat(resolve(root,id,"state.json.network/identity.json")))
 if(id==="A")await shot("01-register")
 await p.fill("#address",ip)
 await p.fill("#ticket",ticket)
 await p.click("#lighthouseForm button")
 await visible("#service")
 await p.reload()
 await visible("#service")
 await assert.rejects(stat(resolve(root,id,"state.json.network/identity.json")))
 await p.selectOption("#service","custom")
 await p.fill("#base","http://127.0.0.1:"+mock.address().port)
 await p.fill("#model","profile-test")
 await p.click("#provider .primary")
 await visible("#join")
 console.log(id,"registered, no identity before network, model configured")
}
const profile=async c=>{
 const {p,id,visible}=c
 await visible("#deviceName")
 await p.fill("#deviceName",id+" 设备")
 await p.click("#scan")
 await visible("#role")
 assert.equal(await p.inputValue("#role"),"研发")
 if(id==="A"){await p.click("#scan");await p.locator("#scan:enabled").waitFor();await c.shot("03-profile")}
 await p.fill("#role","测试成员")
 await p.click("#finish")
}
try{
 let a=await start("A")
 await register(a)
 await a.shot("02-network")
 await a.p.fill("#networkName","潮生测试组")
 await a.p.click("#choose")
 await a.visible("#value")
 const netCode=await a.p.innerText("#value")
 assert(netCode.startsWith("NET1-"))
 await profile(a)
 await a.visible("#stationOpen")
 assert.equal((await a.station()).resources.displayName,"A 设备")
 await a.p.goto(a.url+"setup")
 await a.visible("#value")
 await a.shot("04-manage")
 await a.stop()
 console.log("issuer offline")
 let b=await start("B")
 await register(b)
 await b.p.click("#join")
 await b.p.fill("#code","wrong")
 await b.p.click("#choose")
 await b.visible("#note.error")
 await b.p.fill("#code",netCode)
 await b.p.click("#choose")
 await profile(b)
 await b.p.getByText("正在等待发出邀请",{exact:false}).waitFor()
 await b.stop()
 console.log("invitation read while issuer offline, restarting both")
 a=await start("A")
 await a.visible("#stationOpen")
 b=await start("B")
 await b.visible("#stationOpen")
 const verify=async(c,target)=>{
  const station=await c.station()
  assert(station.networkSetup&&station.managed&&!station.pendingReceipt)
  assert.equal(station.resources.displayName,c.id+" 设备")
  let peer
  for(let i=0;i<25;i++){
   peer=(await c.station("peers")).find(p=>p.displayName===target+" 设备")
   if(peer?.online&&peer?.displayName===target+" 设备")break
   await c.p.waitForTimeout(800)
  }
  assert(peer?.online&&peer?.displayName===target+" 设备","peer offline or name not propagated "+JSON.stringify([peer?.online,peer?.displayName]))
  console.log(c.id,"verified peer",peer.displayName)
 }
 await verify(a,"B")
 await verify(b,"A")
 await a.stop()
 a=await start("A")
 await a.visible("#stationOpen")
 await a.p.goto(a.url+"setup")
 await a.visible("#value")
 assert((await a.p.innerText("#value"))===netCode,"invitation changed on restart")
 assert((await a.p.innerText("#until")).includes("重复使用"))
 const pair=await Promise.all(["C","D"].map(async id=>{
   const c=await start(id)
   await register(c)
   await c.p.click("#join")
   await c.p.fill("#code",netCode)
   await c.p.click("#choose")
   await c.visible("#deviceName")
   return c
 }))
 await Promise.all(pair.map(profile))
 await Promise.all(pair.map(c=>c.visible("#stationOpen")))
 await Promise.all([b,...pair].flatMap(c=>[verify(c,"A"),verify(a,c.id)]))
 await a.p.reload()
 await a.visible("#value")
 assert((await a.p.innerText("#value"))===netCode,"joining a device consumed the code")
 await a.shot("05-reused")
 await a.p.click("#renew")
 await a.p.locator("#renew:enabled").waitFor()
 assert((await a.p.innerText("#value"))!==netCode,"renew did not rotate the code")
 await a.p.click("#revoke")
 await a.p.locator("#valid").waitFor({state:"hidden"})
 await Promise.all([b,...pair].map(c=>verify(a,c.id)))
 assert.equal(calls,5)
 assert.deepEqual(faults,[])
 console.log("PASS 4 clients, 1 lighthouse code, 1 subnet code, offline recovery, concurrent joins, names, rotation and revocation. Local model fixture.")
}finally{for(const c of clients)c.stdin.end();await browser.close();mock.closeAllConnections();mock.close()}
