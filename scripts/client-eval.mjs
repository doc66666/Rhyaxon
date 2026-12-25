// Exercise the packaged program from two empty directories and an isolated
// user profile. No provider key, external server, real user state or LAN bind.
import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { once } from "node:events"
import { mkdir, mkdtemp, readdir, writeFile } from "node:fs/promises"
import { createServer } from "node:http"
import { resolve } from "node:path"
import { chromium } from "playwright-core"

const win = process.platform === "win32"
const target = (win ? "windows" : "linux") + "-" + (process.arch === "arm64" ? "arm64" : "amd64")
const bin = resolve(".local/clients", target, win ? "rhyaxon.exe" : "rhyaxon")
const root = await mkdtemp(resolve(".local/clients/test-"))
console.log(root)
const home = resolve(root, "用户")
const cfg = resolve(home, "config")
await mkdir(cfg, { recursive:true })
const api = createServer((req,res) => {
  res.setHeader("Content-Type","application/json")
  res.end(JSON.stringify(req.url.endsWith("/models") ? {data:[]} :
    {choices:[{message:{role:"assistant",content:"已收到"}}]}))
})
api.listen(0,"127.0.0.1")
await once(api,"listening")
const env = Object.fromEntries(Object.entries(process.env).filter(([k]) =>
  !/^(RHYAX_|OPENAI_|DEEPSEEK_|HOME$|USERPROFILE$|APPDATA$|LOCALAPPDATA$|XDG_CONFIG_HOME$)/i.test(k)))
Object.assign(env, {
  HOME:home, USERPROFILE:home, APPDATA:cfg, LOCALAPPDATA:cfg, XDG_CONFIG_HOME:cfg,
  RHYAX_BASE_URL:"http://127.0.0.1:"+api.address().port, RHYAX_MODEL:"offline",
})
let server, browser
async function start(folder) {
  const cwd=resolve(root,folder)
  await mkdir(cwd)
  // A private file in the launch directory must not shadow the packaged UI.
  await mkdir(resolve(cwd,"web"))
  await writeFile(resolve(cwd,"web/index.html"),"unexpected local file")
  server=spawn(bin, ["-port","0"], {env,cwd,windowsHide:true,stdio:["ignore","ignore","pipe"]})
  const url=await new Promise((accept,reject)=>{
    const timeout=setTimeout(()=>reject(Error("startup timeout")),30000)
    let log=""
    server.on("error",reject)
    server.on("exit",()=>{clearTimeout(timeout);reject(Error(log))})
    server.stderr.on("data",data=>{
      log+=data
      const found=log.match(/http:\/\/127\.0\.0\.1:\d+\s/)
      if (found) { clearTimeout(timeout);accept(found[0].trim()) }
    })
  })
  const info=cmd=>JSON.parse(execFileSync(bin,[cmd,"-port",new URL(url).port,"-json"],
    {env,cwd,windowsHide:true,timeout:12000,encoding:"utf8"}))
  return {url,info,cwd}
}
async function stop(){
  if (server && server.exitCode===null && server.signalCode===null) {
    const exit=once(server,"exit")
    server.kill("SIGTERM")
    await exit
  }
}
try {
  const first=await start("启动目录")
  assert.equal(first.info("status").setup,true)
  for(const path of ["/","/enroll.js","/beacons.svg","/station.css"]){
    const r=await fetch(first.url+path)
    assert.ok(r.ok,path)
    await r.arrayBuffer()
  }
  assert.equal((await fetch(first.url+"/app.js")).status,404)
  const enrollment=await fetch(first.url+"/api/enroll",{
    method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify({mode:"create"}),
  })
  if (!enrollment.ok) throw Error(await enrollment.text())
  const node=(await enrollment.json()).node
  assert.ok(node)
  assert.equal(first.info("status").node,node)
  assert.deepEqual(await readdir(first.cwd),["web"])
  await stop()
  const second=await start("重启目录")
  const status=second.info("status")
  assert.equal(status.node,node)
  assert.equal(status.mesh,true)
  assert.equal(status.paired,0)
  assert.deepEqual(second.info("tasks"),[])
  assert.deepEqual(second.info("logs"),[])
  assert.equal((await fetch(second.url+"/api/console/tasks",{headers:{origin:"https://example.invalid"}})).status,403)
  assert.equal((await fetch(second.url+"/api/console/unknown")).status,404)
  assert.equal((await fetch(second.url+"/web/index.html")).status,404)
  assert.equal((await fetch(second.url+"/api/state").then(r=>r.json())).workspace,resolve(home,"Rhyaxon","Workspace"))
  console.log("OK packaged enrollment, restart, workspace, local-only CLI")
  browser=await chromium.launch({headless:true,...(process.env.RHYAX_BROWSER?
    {executablePath:process.env.RHYAX_BROWSER}:{channel:"chrome"})})
  const errors=[]
  const page=await browser.newPage({viewport:{width:390,height:844},isMobile:true,hasTouch:true})
  page.on("pageerror",e=>errors.push(e.message))
  page.setDefaultTimeout(10000)
  await page.goto(second.url)
  await page.locator("#connection").filter({hasText:"本机在线"}).waitFor()
  await page.locator("#cardIdentity").filter({hasText:node}).waitFor()
  await page.locator("#closeStation").tap()
  const nav=name=>page.locator('#handNav [data-value="'+name+'"]').tap()
  await page.fill("#input","保留这个草稿")
  for(const width of [320,390,430]){
    await page.setViewportSize({width,height:800})
    for(const name of ["network","tasks","inbox","more","chat"]){
      await nav(name)
      assert.equal(await page.locator("#handNav [aria-current=page]").getAttribute("data-value"),name)
      assert.equal(await page.isVisible("#input"),name==="chat")
      assert.equal(await page.isVisible("#dockBody"),name!=="chat")
      assert.ok(await page.evaluate(()=>["body > header","#handNav","#dockBody"].every(s=>{
        const el=document.querySelector(s)
        return !el.clientWidth||el.scrollWidth<=el.clientWidth+1
      })),name+" overflows at "+width)
      if(width===390)await page.screenshot({path:resolve(root,name+".png")})
    }
    assert.equal(await page.inputValue("#input"),"保留这个草稿")
  }
  await nav("more")
  await page.locator('.handMenu [data-value="memory"]').tap()
  await page.locator("#memoryUsage").waitFor()
  await page.setViewportSize({width:1280,height:820})
  await page.locator("#handNav").waitFor({state:"hidden"})
  await page.locator("#channels").waitFor()
  await page.locator("#input").waitFor()
  assert.equal(await page.inputValue("#input"),"保留这个草稿")
  assert.deepEqual(errors,[])
  console.log("OK touch views, draft continuity and desktop layout")
} finally {
  await browser?.close()
  await stop()
  api.closeAllConnections()
  api.close()
}
