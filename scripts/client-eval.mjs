import { answerNext } from "./decision.mjs"
// Exercise the packaged program from two empty directories and an isolated
// user profile. No provider key, external server, real user state or LAN bind.
import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { once } from "node:events"
import { mkdir, mkdtemp, readdir, writeFile } from "node:fs/promises"
import { createServer } from "node:http"
import { resolve } from "node:path"
import { chromium } from "playwright-core"
import { checkExtensions, extensionReply } from "./extensions-eval.mjs"

const win = process.platform === "win32"
const target = (win ? "windows" : "linux") + "-" + (process.arch === "arm64" ? "arm64" : "amd64")
const bin = resolve(".local/clients", target, win ? "rhyaxon.exe" : "rhyaxon")
const root = await mkdtemp(resolve(".local/clients/test-"))
console.log(root)
const home = resolve(root, "用户")
const cfg = resolve(home, "config")
await mkdir(cfg, { recursive:true })
const api = createServer(async (req,res) => {
  const extension=await extensionReply(req)
  if(extension)return res.end(JSON.stringify(extension))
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
async function start(folder,args=[]) {
  const cwd=resolve(root,folder)
  await mkdir(cwd)
  // A private file in the launch directory must not shadow the packaged UI.
  await mkdir(resolve(cwd,"web"))
  await writeFile(resolve(cwd,"web/index.html"),"unexpected local file")
  server=spawn(bin, ["-port","0",...args], {env,cwd,windowsHide:true,stdio:["ignore","ignore","pipe"]})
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
async function checkSignature(page) {
  const mark = page.locator("header .rx-sign")
  const wave = mark.locator(".sea path").first()
  const frame = () => wave.getAttribute("d")
  assert.equal(await mark.locator(".sea path").count(),3)
  const initial = await frame()
  await page.waitForFunction(d=>document.querySelector("header .sea path").getAttribute("d")!==d,initial)
  for (const reduced of [true,false]) {
    if (reduced) await page.emulateMedia({reducedMotion:"reduce"})
    else await page.click("#motion")
    const paused = await frame()
    await page.waitForTimeout(150)
    assert.equal(await frame(),paused)
    if (reduced) await page.emulateMedia({reducedMotion:"no-preference"})
    else await page.click("#motion")
    await page.waitForFunction(d=>document.querySelector("header .sea path").getAttribute("d")!==d,paused)
  }
}

async function checkHeader(page) {
  // One part for compact, two for Latin + symbol, three for the full signature.
  for (const [width,expected] of [[320,1],[360,2],[375,2],[390,2],[430,2],[480,3],[812,2],[1280,3]]) {
    await page.setViewportSize({width,height:820})
    const result = await page.evaluate(()=>{
      const head=document.querySelector("body > header")
      const svg=head.querySelector(".rx-sign")
      const parts=[".rx-symbol",".rx-latin",".rx-han"].map(s=>svg.querySelector(s))
      const visible=()=>parts.filter(p=>getComputedStyle(p).display!=="none")
      const count=visible().length
      // Exercise controls that normally require a running screen share or chat.
      const buttons=["coopOpen","screenStop","back"].map(id=>document.getElementById(id))
      const states=buttons.map(b=>b.hidden)
      try {
        for (const b of buttons) {
          b.hidden=false
          const bounds=svg.getBoundingClientRect()
          if(visible().some(p=>p.getBoundingClientRect().right>bounds.right+1)) return "clipped"
          for (const el of head.children) {
            if(el.id==="roomHead" || !el.clientWidth) continue
            const box=el.getBoundingClientRect()
            if(Math.abs((box.top+box.bottom-bounds.top-bounds.bottom)/2)>5) return "wrapped"
          }
        }
      } finally { buttons.forEach((b,i)=>b.hidden=states[i]) }
      return count
    })
    assert.equal(result,expected,"header at "+width)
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
  // Exercise local extension discovery with a real stdio session and no external services.
  const manifest=resolve(root,"extensions.json")
  const testCatalog=revision=>writeFile(manifest,JSON.stringify({
    skills:[{id:"tide",revision}],
    mcp:[{id:"clock",command:{path:process.execPath,dir:root,args:["clock.mjs"]},
      tools:[{name:"time",alias:"now",description:"查询时间",capability:"time.convert",delegated:true}]}]
  }))
  await mkdir(resolve(root,"tide"))
  await writeFile(resolve(root,"tide/SKILL.md"),"# 潮位数据整理\n\nPRIVATE-RULES")
  await writeFile(resolve(root,"clock.mjs"),`
    import {createInterface} from "node:readline"
    for await (const line of createInterface({input:process.stdin})){
      const {id,method,params}=JSON.parse(line)
      if(id===undefined)continue
      const result=method==="initialize"
        ? {protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:"clock",version:"1"}}
        : method==="tools/list"
          ? {tools:[{name:"time",description:"查询时间",inputSchema:{type:"object",properties:{}}}]}
          : {}
      console.log(JSON.stringify({jsonrpc:"2.0",id,result}))
    }
  `)
  await testCatalog("v1")
  const second=await start("重启目录",["-extensions",manifest])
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
  await page.locator("#cardIdentity").filter({hasText:"设备 "+node.slice(-6)}).waitFor()
  assert.ok(!(await page.innerText("#cardIdentity")).includes(node))
  await page.locator("#closeStation").tap()
  await page.locator("#coopOpen").waitFor({state:"visible"})
  await checkSignature(page)
  await checkHeader(page)
  await page.setViewportSize({width:390,height:844})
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
  for(const width of [320,390,430]){
    await page.setViewportSize({width,height:844})
    for (const [center,tabs] of [["devices",3],["abilities",4],["memory",3]]) {
      await nav("more")
      await page.locator('.handMenu [data-value="'+center+'"]').tap()
      for(let i=0;i<tabs;i++){
        await page.locator('.hubTabs [data-value="'+i+'"]').tap()
        assert(await page.evaluate(()=>["#dockBody",".hub",".hubTabs"].every(sel=>{
          const el=document.querySelector(sel)
          return el.scrollWidth<=el.clientWidth+1
        })),center+" overflows on tab "+i+" at "+width)
        if(width!==390||center!=="abilities")continue
        if(i===0)assert.equal(await page.locator(".cacheDial b").innerText(),"—")
        if(i===1){
          const ready=page.locator(".hubFocus .hubTags").filter({hasText:"now"})
          await ready.waitFor()
          await answerNext(page)
          await page.locator(".hubFocus").getByText("暂停",{exact:true}).tap()
          await page.locator(".hubFocus").getByText("已暂停",{exact:true}).waitFor()
          await page.locator(".hubFocus").getByText("恢复",{exact:true}).tap()
          await page.locator(".hubFocus").getByText("在线",{exact:true}).waitFor()
          await ready.waitFor()
        }
        if(i===2){
          const skill=page.locator(".hubSkill").filter({hasText:"潮位数据整理"})
          await skill.filter({hasText:"v1"}).waitFor()
          assert(!(await skill.innerText()).includes("PRIVATE-RULES"))
          await testCatalog("v2")
          await page.locator("[data-ui=hubSkills]").tap()
          await skill.filter({hasText:"v2"}).waitFor()
        }
      }
    }
  }
  console.log("OK touch layouts for all centers, MCP pause/resume and skill reload")
  await nav("more")
  await page.locator('.handMenu [data-value="memory"]').tap()
  await page.locator("#memoryUsage").waitFor()
  await page.setViewportSize({width:1280,height:820})
  await page.locator("#handNav").waitFor({state:"hidden"})
  await page.locator("#channels").waitFor()
  await page.locator("#input").waitFor()
  assert.equal(await page.inputValue("#input"),"保留这个草稿")
  await page.fill("#input","你好")
  await page.click("#send")
  await page.locator(".reply .sender .mark .sea").first().waitFor()
  await page.locator(".brand").click()
  await page.locator("#welcome").waitFor()
  await page.locator(".brand").click()
  await page.locator("#thread").waitFor()
  try{await checkExtensions(page,root,start,stop,manifest)}
  catch(e){console.error(await page.locator("body").innerText().then(s=>s.slice(-600)));throw e}
  assert.deepEqual(errors,[])
  console.log("OK touch views, draft continuity and desktop layout")
} finally {
  await browser?.close()
  await stop()
  api.closeAllConnections()
  api.close()
}
