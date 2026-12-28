// Two isolated packaged clients over loopback. Both phone contexts use the
// actual HTTPS listener. Ignore only this test process' self-signed certificate.
import assert from "node:assert/strict"
import {spawn} from "node:child_process"
import {once} from "node:events"
import {mkdtemp,mkdir} from "node:fs/promises"
import {createServer} from "node:http"
import {resolve} from "node:path"
import {chromium} from "playwright-core"

const win=process.platform==="win32"
const bin=resolve(process.argv[2]||(".local/clients/"+(win?"windows-amd64/rhyaxon.exe":"linux-amd64/rhyaxon")))
const folder=await mkdtemp(resolve(".local/phone-eval-"))
const running=[]
const server=createServer((req,res)=>{
  req.resume()
  res.setHeader("Content-Type","application/json")
  res.end(JSON.stringify(req.url.endsWith("/models")?{data:[]}:{choices:[{message:{role:"assistant",content:"收到。今天的设备协作按原计划进行。"}}]}))
})
server.listen(0,"127.0.0.1")
await once(server,"listening")
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|HOME$|USERPROFILE$|APPDATA$|LOCALAPPDATA$|XDG_CONFIG_HOME$)/i.test(k)))
async function start(name,gateway){
  const home=resolve(folder,name)
  await mkdir(home)
  const args=gateway?["-gateway","-mobile-listen","127.0.0.1:0"]:[]
  const proc=spawn(bin,["-node","auto","-port","0",...args],{
    env:{...env,HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
      ...(!gateway?{RHYAX_BASE_URL:"http://127.0.0.1:"+server.address().port,RHYAX_MODEL:"offline"}:{})},
    windowsHide:true,stdio:["ignore","ignore","pipe"],cwd:home,
  })
  running.push(proc)
  const url=await new Promise((ok,fail)=>{
    const timer=setTimeout(()=>fail(Error("启动超时")),20000)
    proc.on("error",fail)
    let log=""
    proc.on("exit",()=>{clearTimeout(timer);fail(Error(log))})
    proc.stderr.on("data",b=>{
      log+=b
      const address=log.match(/http:\/\/127\.0\.0\.1:\d+/)
      if(address){clearTimeout(timer);ok(address[0])}
    })
  })
  async function post(path,q){
    const response=await fetch(url+path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(q)})
    if(!response.ok)throw Error(await response.text())
    return response.json()
  }
  return {url,enroll:q=>post("/api/enroll",q),action:(op,q={})=>post("/api/station",{op,...q})}
}
const errors=[]
let browser
try{
  const gateway=await start("gateway",true),pc=await start("pc",false)
  const g=await gateway.enroll({mode:"create"})
  const a=await pc.enroll({mode:"join",invitation:await gateway.action("inviteOwn")})
  if(a.acceptance)await gateway.action("complete",{payload:a.acceptance})
  browser=await chromium.launch({headless:true,...(process.env.RHYAX_BROWSER?{executablePath:process.env.RHYAX_BROWSER}:{channel:"chrome"})})
  const page=await browser.newPage()
  page.setDefaultTimeout(12000)
  page.on("pageerror",e=>errors.push(e.message))
  await page.goto(gateway.url+"/mobile")
  await page.locator("#targets small").waitFor()
  assert.equal(await page.locator("#targets small").count(),1)
  const endpoint=await page.locator("#address").innerText()
  assert.match(endpoint,/^https:\/\/127\.0\.0\.1:\d+$/)
  assert.equal(await page.locator("#qr").evaluate(c=>c.height===c.width&&c.width>100),true)
  async function join(label,write,width,existing){
    if(label){
      await page.locator("#label").fill(label)
      assert.equal(await page.locator("#targets input,#write,#studio").count(),0)
      await page.locator("#issue").click()
    }
    await page.locator("#digits").waitFor()
    const code=await page.locator("#digits").innerText()
    const phone=existing??await browser.newPage({ignoreHTTPSErrors:true,viewport:{width,height:840},isMobile:true,hasTouch:true})
    phone.setDefaultTimeout(15000)
    phone.on("pageerror",e=>errors.push(e.message))
    if(!existing)await phone.goto(endpoint)
    await phone.locator("#pin").fill(code)
    await phone.locator("#pair button").click()
    await phone.locator("#dialog").waitFor()
    assert.equal(await phone.locator("#send").isVisible(),write)
    assert.equal(await phone.evaluate(()=>document.body.scrollWidth<=window.innerWidth),true)
    assert.equal(await page.locator("#digits").innerText(),code)
    return phone
  }
  const reader=await join("工作手机",true,320)
  const writer=await join("",true,390)
  await page.locator("#cancel").click()
  await page.locator("#invite").waitFor()
  await writer.locator("#text").fill("今天的设备协作情况怎么样？")
  await writer.locator("#send button").click()
  for(const phone of [reader,writer]){
    await phone.locator("#messages").getByText("收到。今天的设备协作按原计划进行。").waitFor()
    assert.equal(await phone.evaluate(()=>document.body.scrollWidth<=window.innerWidth),true)
  }
  await writer.screenshot({path:resolve(folder,"phone.png")})
  await reader.locator("#monitor").click()
  await reader.locator("#tasks").waitFor()
  await page.locator("#sessions .row").filter({hasText:"工作手机 ·"}).getByRole("button").click()
  await reader.locator("#pin").waitFor()
  assert.equal(await reader.locator("#messages").innerText(),"")
  await join("临时值班",true,320,reader)
  await reader.locator("#messages").getByText("收到。今天的设备协作按原计划进行。").waitFor()
  assert.equal(await writer.locator("#send").isVisible(),true)
  await writer.locator("#leave").click()
  await writer.locator("#pin").waitFor()
  assert.deepEqual(errors,[])
  console.log("PASS mobile TLS + two phone sessions + remote desk, default owner chat, revocation and logout", folder)
} finally{
  if(browser)await browser.close()
  for(const p of running)if(p.exitCode===null&&p.signalCode===null)p.kill()
  server.close()
}
