import { answerNext } from "./decision.mjs"
// Three real mesh processes, fake chat endpoint, synthetic display source.
// Build with scripts/with-mesh.ps1 build first. No credentials or desktop capture.
import { chromium } from "playwright-core"
import { spawn } from "node:child_process"
import { createServer } from "node:http"
import { once } from "node:events"
import { mkdtemp, mkdir, writeFile, readFile, unlink, rmdir } from "node:fs/promises"
import { tmpdir } from "node:os"
import { resolve } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import assert from "node:assert/strict"

const launchStationBrowser = () => chromium.launch({
  ...(process.env.RHYAX_CHROMIUM ? {executablePath:process.env.RHYAX_CHROMIUM} : {channel:"chrome"}),
  headless:true
})
const env = { ...process.env }
const gpu = env.RHYAX_GPU_SMI && env.RHYAX_GPU_UUID
let sensorDir
for (const k of Object.keys(env)) if (/^(RHYAX_|DEEPSEEK_API_KEY)/i.test(k)) delete env[k]
const children = [],
  errors = []
const root = await mkdtemp(resolve(".local/station-"))
const listen = async (server) => {
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return server.address().port
}
let finishRemote, restartCalls = 0, restartPlans = 0
let storeStarted = false,
  resumed = false,
  reviewed = false
const fake = createServer(async (req, res) => {
  if (req.method === "GET" && req.url === "/models") return res.end('{"data":[]}')
  let data = ""
  for await (const chunk of req) data += chunk
  const answer = (content) => res.end(JSON.stringify({ choices: [{ message: { content } }] }))
  if (data.includes("独立验收员")) {
    const turns = JSON.parse(data).messages.filter(m => m.role === "tool").length
    if (turns >= 2) return answer(JSON.stringify({status:"pass", evidence:"独立测得 42"}))
    const [name,args] = turns
      ? ["run_command",{command:"node verify.mjs"}]
      : ["write_file",{path:"verify.mjs",text:"import x from './value.mjs';import assert from 'node:assert/strict';assert.equal(x,42)"}]
    return res.end(JSON.stringify({choices:[{message:{role:"assistant",content:null,tool_calls:[{id:"audit_"+turns,type:"function",function:{name,arguments:JSON.stringify(args)}}]},finish_reason:"tool_calls"}]}))
  }
  if (data.includes("你尚未看到设备")) {
    if (data.includes("备份机") || data.includes("u-")) errors.push("candidates provided before discovery")
    return answer(JSON.stringify({ needs:["document.archive"] }))
  }
  if (data.includes("为协作分工拟一份")) {
    if (data.includes("备份机") || data.includes("fingerprint")) errors.push("unnecessary identity in profile prompt")
    return answer(JSON.stringify({role:"归档", description:"整理需要留存的文件。", tags:["文件归档"]}))
  }
  if (data.includes("将本子网可承接的工作"))
    return answer(JSON.stringify({ answer: "归档" }))
  if (data.includes("你在同一用户的蜂群中负责"))
    return answer(JSON.stringify({ action: "complete", text: data.includes("帮我整理展馆交班摘要") ? "展馆已交班，交接清单已整理" : "展馆已交班" }))
  if (data.includes("本次是离线 Node.js 工程")) {
    const msgs = JSON.parse(data).messages
    if (msgs.at(-1).content.includes("integration"))
      return answer(
        JSON.stringify(
          msgs.at(-1).content.includes("# pass 1")
            ? { answer: "工程已验证" }
            : { blocked: "未通过集成" },
        ),
      )
    return answer(
      JSON.stringify({
        steps: [
          { id: "代码", node: "lab/pad", check: "PROJECT-SRC" },
          { id: "测试", node: "other/studio", depends: ["代码"], check: "PROJECT-TEST" },
        ],
      }),
    )
  }
  if (data.includes("PROJECT-SRC") || data.includes("PROJECT-TEST")) {
    const msgs = JSON.parse(data).messages
    if (msgs.at(-1).role === "tool") return answer("saved")
    const body = data.includes("PROJECT-TEST")
      ? {
          path: "integration.test.mjs",
          text: "import test from 'node:test';import assert from 'node:assert/strict';import x from './value.mjs';test('delivery',()=>assert.equal(x,42))",
        }
      : { path: "value.mjs", text: "export default 42" }
    return res.end(
      JSON.stringify({
        choices: [
          {
            finish_reason: "tool_calls",
            message: {
              role: "assistant",
              tool_calls: [
                {
                  id: "save",
                  type: "function",
                  function: { name: "write_file", arguments: JSON.stringify(body) },
                },
              ],
            },
          },
        ],
      }),
    )
  }
  // Drive the fixture by the current decision envelope. Delivery receives
  // the latest results and ordered amendments without the planning transcript.
  const { messages: msgs, tools } = JSON.parse(data)
  const latest = msgs?.findLast(m => m.role === "user")?.content
  if (typeof latest === "string" && latest.includes('"replyFormat"') && latest.includes('"stage"')) {
    const last = JSON.parse(latest.slice(latest.indexOf("{")).split("\n\n",1)[0])
    if (last.goal === "整理存档清单" || last.goal === "整理上周存档清单") {
      if (last.stage === "reconcile") return answer(JSON.stringify({answer:"清单已整理"}))
      let devices = last.devices
      if (msgs.at(-1).role === "tool") {
        // The runtime verifies referral identities before returning candidates.
        try { devices = JSON.parse(msgs.at(-1).content).devices } catch { devices = [] }
      } else if (!devices?.some(d=>d.capabilityIds?.includes("document.archive")) && tools?.some(t => t.function?.name === "find_nodes")) {
        if (!devices?.length && (latest.includes("备份机") || latest.includes("u-"))) errors.push("candidates provided before discovery")
        return res.end(JSON.stringify({ choices: [{ finish_reason: "tool_calls", message: {
          role: "assistant", tool_calls: [{ id: "archive_lookup", type: "function",
            function: { name: "find_nodes", arguments: JSON.stringify({ needs: ["document.archive"] }) } }],
        } }] }))
      }
      const assigned = devices?.find(d => d.capabilityIds?.includes("document.archive"))
      if (!assigned) return answer(JSON.stringify({blocked:"未找到归档能力"}))
      return answer(JSON.stringify({steps:[{id:"整理",node:assigned.node,delivery:"answer",check:"ARCHIVE-SAMPLE"}]}))
    }
    if (last.goal === "RESTART-ONLY") {
      if (last.stage === "reconcile") {
        return answer(JSON.stringify(last.results?.probe === "remote-once"
          ? { answer: "恢复后已核对" } : { blocked: "缺少恢复结果" }))
      }
      restartPlans++
      return answer(JSON.stringify({ steps: [{ id: "probe", node: "lab/pad", check: "WAIT-RESTART" }] }))
    }
    if (last.stage === "reconcile") {
      reviewed =
        last.goal === "东店核算，交财务复核" &&
        last.results?.核算 === "east = 44" &&
        last.results?.复核 === "verified 44" &&
        last.revision === 2 &&
        last.changes?.some(c => c.revision === 2 && c.origin === "核算" &&
          c.text === "加上 2" && c.affected.includes("复核"))
      return answer(
        JSON.stringify(reviewed ? { answer: "已核对 44" } : { blocked: "未收到复核结果或补充" }),
      )
    }
    return answer(
      JSON.stringify({
        steps: [
          { id: "核算", node: "lab/pad", check: "TRIAL-EAST", depends: [] },
          { id: "复核", node: "other/studio", check: "TRIAL-CHECK", depends: ["核算"] },
        ],
      }),
    )
  }
  if (data.includes("ARCHIVE-SAMPLE")) return answer(JSON.stringify({status:"done",result:"整理完毕"}))
  if (data.includes("WAIT-RESTART")) {
    restartCalls++
    finishRemote = () => answer("remote-once")
    return
  }
  if (data.includes("TRIAL-EAST")) {
    storeStarted = true
    const msgs = JSON.parse(data).messages
    if (!data.includes("加上 2")) return
    resumed =
      msgs[1]?.content.includes("TRIAL-EAST") &&
      msgs.at(-1)?.content.includes("加上 2") &&
      msgs.length === 3
    return answer("east = 44")
  }
  if (data.includes("TRIAL-CHECK"))
    return answer(
      data.includes("east = 44") && data.includes("加上 2") ? "verified 44" : "BLOCKED: missing input",
    )
  if (data.includes("DELTA-42"))
    res.end(JSON.stringify({ choices: [{ message: { content: "修订已送达" } }] }))
  // A single-device contact executes an accepted delegation directly.
  if (JSON.parse(data).messages?.at(-1)?.content === JSON.stringify("帮我整理展馆交班摘要"))
    return answer("展馆已交班，交接清单已整理")
  // Other synthetic workers stay active until the test ends.
})
const model = await listen(fake)
const wait = async (fn) => {
  for (let n = 0; n < 160; n++) {
    if (await fn()) return
    await delay(100)
  }
  throw new Error("condition timed out")
}
async function stationSection(page, section) {
  if (!await page.isVisible("#station")) await page.click("#stationOpen")
  const tasks = section === "planBoard"
  await page.click(tasks ? "#tasksTab" : "#devicesTab")
  if(!tasks){await page.click('#deviceMenu [data-page="'+section+'"]');return}
  const details = page.locator((tasks ? "#taskBoard" : "#deviceBoard")+" #"+section)
  await details.waitFor()
  if (!await details.evaluate(el=>el.open)) await details.locator(":scope > summary").click()
}
async function composePlan(page, mode, goal, extra={}) {
  await page.fill("#input",goal)
  await page.selectOption("#execScope",mode)
  assert.equal(await page.inputValue("#input"),goal)
  assert.ok(!await page.isVisible("#station"))
  const submitted=page.waitForResponse(res=>res.url().endsWith("/api/station") &&
    res.request().postDataJSON()?.op==="plan")
  await page.click("#send")
  const response=await submitted
  assert.deepEqual(response.request().postDataJSON().payload,{goal,discover:true,...extra})
  assert.ok(response.ok(), await response.text())
  await page.waitForFunction(()=>!document.querySelector("#input").value &&
    document.querySelector("#execScope").value==="device")
  assert.ok(!await page.isVisible("#station"))
  return response.json()
}
// Real clients and their UI projections. No network snapshot substitution.
async function checkLiveTopology(browser) {
  const ids=["alpha","bravo","charlie","delta"]
  const peers=[], pages=[], samples=[]
  const nodes=[], ports=[]
  for (const id of ids) {
    const sock=createServer(), port=await listen(sock)
    await new Promise(done=>sock.close(done))
    ports.push(port)
    const host=await node(id,"auto",port)
    const enrollment=peers.length ? {mode:"join", invitation:await peers[0].post({op:"inviteOwn"})} : {mode:"create"}
    await host.post(enrollment,"/api/enroll")
    const {scan,draft}=await host.post({op:"profile.review"})
    await host.post({op:"profile.save",payload:{scan,draft:{...draft,name:id,role:"工作站"}}})
    for (const [i,other] of peers.entries()) {
      if (!(await host.post({op:"network"})).peers.some(x=>x.node===nodes[i])) {
        const key=await host.post({op:"inviteOwn"})
        const payload=await other.post({op:"accept",payload:key})
        await host.post({op:"complete",payload})
      }
      await host.post({op:"list",peer:nodes[i]})
    }
    nodes.push((await host.flows()).node)
    peers.push(host)
  }
  const watch=async host=>{
    const p=await browser.newPage({viewport:{width:1366,height:850}})
    p.on("pageerror",err=>errors.push(err.message))
    await p.goto(host.url)
    await p.click('#dockTabs [data-value="network"]')
    await p.locator(".netMachine.local canvas").waitFor()
    return p
  }
  for (const host of peers) pages.push(await watch(host))
  const counts=async () => Promise.all(peers.map(async (p,i)=>[
    (await p.post({op:"network"})).peers.filter(t=>t.connected).length,
    await pages[i].locator(".netWires path.connected[data-peer]").count()
  ]))
  const capture=async (tag,n)=>{
    let found
    try {
      await wait(async()=> (found=await counts()).every(([actual,drawn])=>actual===n && drawn===n))
    } finally { console.log(tag,JSON.stringify(found)) }
    for(const [i,page] of pages.entries()){
      await page.screenshot({path:resolve(root,tag+"-"+ids[i]+".png")})
    }
  }
  await capture("online",3)
  for(const page of pages.slice(0,3)){
    const map=page.locator(".netMap")
    await map.locator('.netMachine[data-value="'+nodes[3]+'"]').click()
    await map.locator(".netIdentity").filter({hasText:"delta"}).waitFor()
    await map.locator('[data-cam="in"]').click()
    await map.locator('[data-cam="fit"]').filter({hasText:"125%"}).waitFor()
  }
  const refs=await Promise.all(pages.map(p=>p.locator(".netMap").evaluateHandle(m=>
    [...m.querySelectorAll(".netVertex")].map(el=>[el,el.style.left,el.style.top,el.querySelector("canvas")]))))
  const since=Date.now()
  do {
    await delay(1000)
    const sample=await counts()
    assert.ok(sample.every(([a,b])=>a===3 && b===3))
    for(const ref of refs) assert.ok(await ref.evaluate(slots=>slots.length===4 && slots.every(([el,x,y,c])=>
      el.isConnected && el.style.left===x && el.style.top===y && c && c.isConnected)), "portrait or slot changed")
    samples.push({ms:Date.now()-since,counts:sample})
  } while(Date.now()-since<30000)
  console.log("OK stable slots and canvases",samples.length,samples.at(-1).ms)
  await capture("selected",3)
  await pages.pop().close()
  const d=peers.pop(), exited=once(d.proc,"exit")
  d.proc.kill()
  await exited
  await capture("offline",2)
  // The directory may still report a recently reachable peer. Observe
  // beyond the 30 s directory TTL before bringing it back.
  await delay(31000)
  for(const host of peers) {
    const former=(await host.post({op:"network"})).peers.find(p=>p.node===nodes[3])
    assert.ok(former && !former.connected && !former.online, "stopped device still online after TTL")
  }
  await capture("settled",2)
  peers.push(await node(ids[3],"auto",ports[3]))
  for(const peer of nodes.slice(0,3)) await peers[3].post({op:"list",peer})
  pages.push(await watch(peers[3]))
  await capture("rejoined",3)
  for(const p of pages.slice(0,3)){
    assert.equal(await p.locator('.netMap [data-cam="fit"]').innerText(),"125%")
    await p.locator(".netIdentity").filter({hasText:"delta"}).waitFor()
  }
  assert.deepEqual(errors,[])
  await writeFile(resolve(root,"samples.json"),JSON.stringify(samples))
  console.log("OK four live clients, D restart, preserved selection and zoom",root)
}

async function node(id, owner = "lab", meshPort) {
  const tmp = createServer(),
    port = await listen(tmp)
  await new Promise((done) => tmp.close(done))
  const dir = resolve(root, id)
  await mkdir(dir, { recursive: true })
  const extra = []
  if (gpu && id === "pc") {
    sensorDir ??= await mkdtemp(resolve(tmpdir(), "rhyax-sensor-"))
    const config = resolve(sensorDir, "extensions.json")
    const sensors = [{ driver: "nvidia-smi", path: process.env.RHYAX_GPU_SMI, uuid: process.env.RHYAX_GPU_UUID }]
    await writeFile(config, JSON.stringify({ sensors }), { mode: 0o600, flag: "wx" })
    extra.push("-extensions", config)
  }
  const proc = spawn(
    resolve(process.env.RHYAX_EVAL_BINARY || (process.argv.includes("--client")
      ? ".local/clients/" + (process.platform === "win32" ? "windows-amd64/rhyaxon.exe" :
        "linux-" + (process.arch === "arm64" ? "arm64" : "amd64") + "/rhyaxon")
       : ".local/rhyax-mesh.exe")),
    [
      "-state",
      resolve(dir, "node.json"),
      "-port",
      String(port),
      "-node",
      owner === "auto" ? "auto" : owner + "/" + id,
      "-workspace",
      dir,
      ...(id === "pc" ? ["-guides", resolve("docs/plan/lab/guides.json")] : []),
      ...(process.argv.includes("--lan") ? ["-mesh-listen","lan","-mesh-udp","0.0.0.0:0"] : []),
      ...(meshPort ? ["-mesh-listen","127.0.0.1:"+meshPort,"-mesh-udp","127.0.0.1:"+meshPort] : []),
      ...extra,
    ],
    {
      windowsHide: true,
      env: { ...env, RHYAX_BASE_URL: "http://127.0.0.1:" + model, RHYAX_MODEL: "fixture" },
      stdio: "ignore",
    },
  )
  children.push(proc)
  const url = "http://127.0.0.1:" + port
  await wait(() =>
    fetch(url + (owner === "auto" ? "/" : "/api/state"))
      .then((r) => r.ok)
      .catch(() => false),
  )
  if (extra.length) await unlink(extra[1])
  const post = async (data, path = "/api/station", bin = false) => {
    const r = await fetch(url + path, {
      method: "POST",
      headers: { "Content-Type": bin ? "application/octet-stream" : "application/json" },
      body: bin ? data : JSON.stringify(data),
    })
    if (!r.ok) throw new Error(await r.text())
    return data.op === "receive" ? Buffer.from(await r.arrayBuffer()) : r.json()
  }
  return { url, post, proc, flows: async () => await (await fetch(url + "/api/flows")).json() }
}
// Run with --client --own-work against an installed build and local model fixture.
async function checkWindows(browser) {
  const a=await node("win1","auto"), b=await node("win2","auto")
  await a.post({mode:"create"},"/api/enroll")
  const invitation=await a.post({op:"inviteOwn"})
  await b.post({mode:"join",invitation},"/api/enroll")
  const A=await a.flows(),B=await b.flows()
  const errors=[]
  const [viewer,source]=await Promise.all([a,b].map(async n=>{
    const p=await browser.newPage({viewport:{width:1320,height:840}})
    p.setDefaultTimeout(16000)
    p.on("pageerror",e=>errors.push(e.message))
    await p.addInitScript(()=>{
      window.captureCount=0
      navigator.mediaDevices.getDisplayMedia=async()=>{
        window.captureCount++
        const c=document.createElement('canvas'),draw=c.getContext("2d")
        c.width=640;c.height=360
        setInterval(()=>{draw.fillStyle="#4470bc";draw.fillRect(0,0,c.width,c.height);draw.fillStyle="white";draw.font="24px sans-serif";draw.fillText("Window "+Date.now(),80,180)},100)
        return c.captureStream(10)
      }
    })
    await p.goto(n.url)
    await p.click("#stationOpen")
    await p.click("#devicesTab")
    await p.click('#deviceMenu [data-page="sharing"]')
    return p
  }))
  try{
    await viewer.click("#viewWindow")
    await source.waitForSelector("[data-accept-window]")
    assert.equal(await source.evaluate(()=>window.captureCount),0)
    await source.click("[data-deny-window]")
    await viewer.waitForFunction(()=>document.querySelector("#viewWindow").textContent==="查看对方窗口")
    await source.click("#readyWindow")
    await source.waitForSelector("#screenStop")
    assert(!(await b.flows()).shares?.some(g=>g.kind==="screen"))
    for(let i=0;i<2;i++){
      await viewer.click("#viewWindow")
      await viewer.waitForFunction(()=>document.querySelector("#windowPreview img")?.naturalWidth===640,null,{timeout:35000})
      await viewer.screenshot({path:resolve(root,"window-viewer.png")})
      if(i===0){
        await viewer.click("#viewWindow")
        await wait(async()=>!(await b.flows()).shares?.some(g=>g.kind==="screen"))
        await source.waitForFunction(()=>document.querySelector("#screenStop").textContent.includes("停止授权"))
      }else{
        await source.click("#readyWindow")
        await viewer.waitForFunction(()=>!document.querySelector("#windowPreview img"))
      }
    }
    assert.equal(await source.evaluate(()=>window.captureCount),1)
    assert.equal(await viewer.evaluate(()=>window.captureCount),0)
    assert.deepEqual(errors,[])
    console.log("PASS own-device requests, rejection, standby without grant, 2 JPEG sessions, stop at either end",root)
  }catch(e){
    for (const [i,p] of [viewer,source].entries()) {
      console.log(i,await p.locator("#sharing").innerText(),await p.locator("#stationStatus").textContent(),errors)
      await p.screenshot({path:resolve(root,"window-"+i+".png")})
    }
    console.log("screen test",root)
    throw e
  }
}
async function checkAutomaticWork() {
  assert.ok(process.argv.includes("--client"))
  const a=await node("one","auto"), b=await node("two","auto")
  await a.post({mode:"create"},"/api/enroll")
  const inv=await a.post({op:"inviteOwn"})
  if(process.argv.includes("--lan")){
    assert.ok(inv.inviter.addresses.some(addr=>/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(addr)),
      "LAN test requires a private IPv4 route")
    assert.ok(!inv.inviter.addresses.some(addr=>/^(127\.|0\.0\.0\.0:)/.test(addr)))
  }
  const pair=await b.post({mode:"join",invitation:inv},"/api/enroll")
  assert.ok(!pair.acceptance)
  const B=await b.flows()
  for (const item of [await a.flows(),B]){
    assert.ok(item.resources.profileVersion>0)
    assert.ok(item.desk.peers.some(p=>p.allowed&&p.chat&&p.routes&&p.embedding))
  }
  console.log('OK two clean install profiles, auto workspace, chat, routing and embeddings')
  let list
  await wait(async()=>{list=await a.post({op:"list",peer:B.node});return list.some(g=>g.automatic&&g.project)})
  console.log("OK autonomous work options",list.map(x=>[x.kind,!!x.project,!!x.automatic]))
  for(const kind of ['plan','swarm']) assert.ok(list.some(x=>x.automatic&&x.kind===kind&&!x.project))
  await b.post({op:"work.pause"})
  assert.equal((await a.post({op:"list",peer:B.node})).filter(x=>x.automatic).length,0)
  await b.post({op:"work.resume"})
  assert.ok((await a.post({op:"list",peer:B.node})).some(x=>x.automatic&&x.project))
  console.log('OK pause and resume without additional grants')
}
async function checkEnrollment(browser) {
  // Two first-start stations use the same loopback model fixture. No model
  // calls, device aliases or preconfigured membership are needed for enrollment.
  const primary = await node("primary","auto")
  const joiner = await node("joiner","auto")
  const first = await browser.newPage({viewport:{width:1060,height:820}})
  const other = await browser.newPage({viewport:{width:412,height:850}})
  for (const page of [first, other]) {
    page.setDefaultTimeout(12000)
    page.on("pageerror", e => errors.push(e.message))
  }
  // A slow initial scan must not overwrite input made on a fast browser.
  let releaseReview
  const pending = new Promise(resolve => { releaseReview = resolve })
  await first.route("**/api/station", async route => {
    if (route.request().postDataJSON()?.op === "profile.review") await pending
    await route.continue()
  })
  await first.goto(primary.url)
  await first.locator(".enrollment .rx-sign .rx-han").waitFor()
  const packaged=process.argv.includes("--client")
  const base=packaged?1:0
  await first.screenshot({path:resolve(root,"first-launch.png")})
  let creates=0,flowReads=0
  await first.route("**/api/enroll",async route=>{
    creates++
    const response=await route.fetch()
    assert.ok(response.ok())
    await route.abort()
  })
  await first.route("**/api/flows",route=>++flowReads===2?route.abort():route.continue())
  await first.click("#create")
  if(packaged){
    await first.waitForSelector("#firstCard")
    assert.ok(!await first.isVisible("#station"))
    await first.click("#firstCard")
  }
  await first.waitForSelector("#cardName")
  assert.equal(creates,1)
  assert.ok(flowReads>=3)
  assert.equal(await first.isDisabled("#cardName"),true)
  releaseReview()
  await first.fill("#cardName","制作台")
  await first.fill("#cardRole","音频制作")
  await first.fill("#cardTags","剪辑 混音")
  await first.click("#scanCard")
  await first.locator("#cardStatus").filter({hasText:"已重新扫描"}).waitFor()
  assert.equal(await first.inputValue("#cardName"),"制作台")
  await first.click("#saveCard")
  await first.locator("#cardStatus").filter({hasText:"v"+(base+1)}).waitFor()
  await first.click("#deviceMenu [data-page=pair]")
  await first.click("#inviteOwn")
  await wait(async()=> (await first.inputValue("#pairData")).length > 0)
  await first.click("#cancelInvite")
  await wait(async()=> (await first.inputValue("#pairData"))==="")
  await first.click("#inviteOwn")
  await wait(async()=> (await first.inputValue("#pairData")).length>0)
  await other.goto(joiner.url)
  await other.locator(".enrollment .rx-sign .rx-symbol").waitFor()
  // Round-trip actual signed credentials as images, never upload the image.
  const scan=async(from,to,target)=>{
    await from.locator(".pairTools:visible [data-show]").click()
    const url=await from.locator(".pairTools canvas:visible").evaluate(c=>c.toDataURL())
    await to.locator(".pairTools:visible input[type=file]").setInputFiles({name:"code.png",mimeType:"image/png",buffer:Buffer.from(url.split(",")[1],"base64")})
    await wait(async()=> (await to.inputValue(target)).length>0)
    await from.locator(".pairTools:visible [data-show]").click()
  }
  await other.screenshot({path:resolve(root,"phone-width.png")})
  assert.ok(!await other.isVisible("#join"))
  await other.fill("#invitation",JSON.stringify({accepter:{node:"other"}}))
  assert.match(await other.innerText("#status"),/回执/)
  assert.equal(await other.isDisabled("#create"),true)
  await other.click("#resetInvite")
  const expired={...JSON.parse(await first.inputValue("#pairData")),expiresAt:"2000-01-01T00:00:00Z"}
  await other.fill("#invitation",JSON.stringify(expired))
  assert.match(await other.innerText("#status"),/过期/)
  assert.ok(!await other.isVisible("#join"))
  await other.click("#resetInvite")
  await scan(first,other,"#invitation")
  await other.waitForSelector("#preview")
  assert.ok(!await other.isVisible("#choices [data-save]"))
  assert.ok(!await other.isVisible("#choices [data-show]"))
  await other.locator("#choices input[type=file]").setInputFiles({name:"bad.json",mimeType:"application/json",buffer:Buffer.from("{}")})
  await other.getByText(/无法识别/).waitFor()
  assert.ok(!await other.isVisible("#join"))
  assert.equal(await other.inputValue("#invitation"),"")
  const file=first.waitForEvent("download")
  await first.click("#pair [data-save]")
  const inviteFile=await file
  await other.locator("#choices").evaluate((el,text)=>{
    const dataTransfer=new DataTransfer()
    dataTransfer.items.add(new File([text],"invite.rhyaxon"))
    el.dispatchEvent(new DragEvent("drop",{dataTransfer,bubbles:true,cancelable:true}))
  },await readFile(await inviteFile.path(),"utf8"))
  await wait(async()=> (await other.inputValue("#invitation")).length>0)
  assert.equal(await other.inputValue("#invitation"),await first.inputValue("#pairData"))
  await other.waitForSelector("#join")
  assert.equal(await other.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),true)
  await other.screenshot({path:resolve(root,"confirm-device.png")})
  await other.click("#join")
  if(packaged){
    await other.waitForSelector("#firstCard")
    assert.ok(!await other.isVisible("#station"))
    await other.click("#firstCard")
  }
  await other.waitForSelector("#cardName")
  assert.equal(await other.locator("#receipt").count(),0)
  await wait(async()=> (await primary.post({op:"network"})).peers.length === 1)
  assert.equal(await first.inputValue("#pairData"),await readFile(await inviteFile.path(),"utf8"))
  await first.click("#cancelInvite")
  await wait(async()=> (await first.inputValue("#pairData"))==="")
  await other.fill("#cardName","备份机")
  await other.fill("#cardDescription","帮忙整理要留存的文件")
  await other.fill("#cardTags","历史备份")
  await answerNext(other)
  await other.click("#suggestCard")
  await other.waitForSelector("#cardProposal")
  assert.equal(await other.inputValue("#cardRole"),"")
  assert.equal((await joiner.flows()).resources.profileVersion ?? 0,base)
  await other.click("#applyProposal")
  assert.equal(await other.inputValue("#cardName"),"备份机")
  assert.equal(await other.inputValue("#cardRole"),"归档")
  assert.equal(await other.inputValue("#cardTags"),"历史备份 文件归档")
  assert.equal((await joiner.flows()).resources.profileVersion ?? 0,base)
  await other.click("#saveCard")
  await other.locator("#cardStatus").filter({hasText:"v"+(base+1)}).waitFor()
  const l=await primary.flows(), r=await joiner.flows()
  assert.equal(l.resources.subject,r.resources.subject)
  assert.notEqual(l.node,r.node)
  assert.notEqual(l.resources.fingerprint,r.resources.fingerprint)
  assert.deepEqual(l.resources.tags,["剪辑","混音"])
  assert.equal(r.resources.role,"归档")
  assert.deepEqual(r.resources.tags,["历史备份","文件归档"])
  assert.deepEqual(r.shares,[])
  // The two endpoints share a trusted device but have never paired with each other.
  const desk = await node("referral","auto")
  const own = await primary.post({op:"inviteOwn"})
  const enrolled = await desk.post({mode:"join",invitation:own},"/api/enroll")
  assert.ok(!enrolled.acceptance)
  const review=await desk.post({op:"profile.review"})
  await desk.post({op:"profile.save",payload:{scan:review.scan,draft:review.draft}})
  assert.equal((await desk.post({op:"network"})).peers.length,1)
  const initialDesk=(await desk.flows()).desk
  assert.equal(initialDesk.choice.node,l.node)
  await desk.post({op:"desk.choose",peer:enrolled.node,afterSeq:initialDesk.choice.version})
  const pendingId=await desk.post({op:"plan",payload:{goal:"整理上周存档清单",discover:true}})
  const referralPlan=async()=> (await desk.flows()).plans.find(p=>p.id===pendingId)
  await wait(async()=> (await referralPlan())?.phase==="completed")
  assert.equal((await referralPlan()).steps[0].node,r.node)
  assert.equal((await primary.post({op:"network"})).stats.workBytes,0)
  assert.equal((await desk.post({op:"network"})).peers.length,2)
  console.log("OK same-subnet automatic referral and execution, no extra pairing or grant")
  await desk.post({op:"desk.choose",peer:l.node,afterSeq:(await desk.flows()).desk.choice.version})
  await wait(async()=> (await primary.flows()).desk.choice.node===l.node && (await primary.flows()).desk.choice.version>initialDesk.choice.version)
  await first.click("#closeStation")
  const archiveID=await composePlan(first,"plan","整理存档清单")
  await wait(async()=> ((await primary.flows()).plans ?? []).some(p=>p.id===archiveID && p.phase==="completed" && p.steps[0].node===r.node))
  console.log("OK goal-only discovery and completed assignment without a second prompt")
  await other.fill("#cardName","冷备")
  await other.click("#saveCard")
  await other.locator("#cardStatus").filter({hasText:"v"+(base+2)}).waitFor()
  for(const page of [first,other]){
    await stationSection(page,"vectorSettings")
    await page.locator("#embeddingInfo").filter({hasText:"基础检索"}).waitFor()
    if(await page.isVisible("#gpuLocal")){
      assert.equal(await page.inputValue("#gpuDevice"),"auto")
      await answerNext(page,false)
      await page.click("#gpuSetup")
      const settings=(await (page===first?primary:joiner).flows()).desk.vectors
      assert(!settings.gpu&&!settings.installing)
    }
    const paired=(await (page===first?primary:joiner).flows()).desk.peers
    assert.ok(paired.some(p=>p.allowed&&p.embedding&&p.routes&&p.chat))
    assert.equal(await page.locator('[data-vector-peer],[data-desk-grant],[data-chat-peer],[data-route-peer]').count(),0)
    assert.equal(await page.isVisible("#allowProject"),false)
    await page.keyboard.press("Escape")
  }
  console.log("OK paired workspaces, chat, GPU and routes active without per-device prompts")
  await first.click('[data-ui="desk"][data-value="'+r.node+'"]')
  await first.waitForSelector("#deskText")
  assert.equal(await first.isVisible("#input"),false)
  await first.locator("#deskStatus").filter({hasText:"仅在"}).waitFor()
  await first.fill("#deskText","5秒后提醒我核对库位 Q-17")
  await first.click("#deskSubmit")
  await first.click('[data-ui="deskConfirm"]')
  await wait(async()=> (await primary.flows()).desk.notices?.some(n=>n.source===r.node))
  await first.click('[data-ui="local"]')
  const deskSize = first.viewportSize()
  await first.setViewportSize({width:390,height:844})
  await first.click('#handNav [data-value="inbox"].unread')
  await first.locator('[data-ui="inboxFilter"][data-value="timer"]').click()
  await first.locator('#dockBody [data-ui="deskResult"]').first().click()
  await first.locator("#runBody").filter({hasText:"Q-17"}).waitFor()
  await first.click('[data-ui="deskQuote"]')
  await first.locator("#deskQuote").filter({hasText:"Q-17"}).waitFor()
  assert.equal(await first.isDisabled("#deskMode"),true)
  await first.locator("#deskStatus").filter({hasText:"仅在"}).waitFor()
  await first.fill("#deskText","请记录这次核对结果")
  const quoted=first.waitForRequest(req=>req.url().endsWith("/api/station")&&req.postDataJSON()?.op==="desk.send")
  await first.click("#deskSubmit")
  const sent=(await quoted).postDataJSON()
  assert.equal(sent.peer,r.node)
  assert.equal(sent.payload.run,(await primary.flows()).desk.notices.find(n=>n.source===r.node).id)
  await first.waitForSelector("#deskQuote",{state:"hidden"})
  assert.equal(await first.isDisabled("#deskMode"),false)
  await first.click('#handNav [data-value="network"]')
  await first.click('.netMap [data-ui="node"][data-value="'+r.node+'"]')
  await first.click('.netMap [data-ui="desk"][data-value="'+r.node+'"]')
  await first.waitForSelector("#deskText")
  await first.setViewportSize(deskSize)
  await first.locator("#channels").waitFor()
  await first.locator("#deskText").waitFor()
  assert.equal(await first.isVisible(".netMap"), false)
  console.log("OK mobile notice, quoted follow-up and direct device navigation")
  await first.click('[data-ui="nodes"][data-value="'+r.node+'"]')
  await first.locator("#schedule").filter({hasText:"暂无共享的定时任务"}).waitFor()
  assert.equal(await first.isVisible("#deskText"),false)
  assert.equal(await first.isVisible("#input"),false)
  await first.click('[data-ui="deskManage"]')
  await first.locator("#deskPermissions").filter({hasText:"冷备"}).waitFor()
  assert.ok((await first.locator(`#leader option[value="${r.node}"]`).textContent()).includes("冷备"))
  await first.selectOption("#leader",r.node)
  await first.waitForFunction(id=>document.querySelector("#leader option:checked")?.disabled===false && document.querySelector("#leader").value===id,r.node)
  await first.click("#saveLeader")
  await wait(async()=> (await primary.flows()).desk.choice.node===r.node)
  await wait(async()=> (await joiner.flows()).desk.choice.node===r.node)
  assert.equal((await primary.flows()).plans.find(p=>p.goal==="整理存档清单").coordinator,l.node)
  assert.equal((await referralPlan()).coordinator,enrolled.node)
  await first.locator("#deskSettings #backupRow").waitFor({state:"hidden"})
  assert.equal(await first.inputValue("#leader"),r.node)
  await primary.post({op:"desk.choose",peer:l.node,afterSeq:(await primary.flows()).desk.choice.version})
  await first.waitForSelector("#projectBackup")
  assert.equal(await first.inputValue("#projectBackup"),"")
  await first.selectOption("#projectBackup",r.node)
  assert.equal(await first.inputValue("#projectBackup"),r.node)
  assert.ok((await first.locator("#projectBackup option:checked").textContent()).includes("冷备"))
  // Wait for both eligible computers. A discovery update may arrive between
  // the peer connection and the corresponding execution profile.
  await first.waitForFunction(()=>document.querySelectorAll("#projectBackup option:not(:disabled)").length===4)
  const captureBackup=async () => first.locator("#projectBackup").evaluate(el=>({
    selected:el.value, options:Array.from(el.options,o=>({id:o.value,disabled:o.disabled}))
  }))
  const before=await captureBackup()
  assert.equal(before.selected,r.node)
  assert.ok(before.options.some(o=>o.id===l.node))
  let observed
  const hold=async route=>{
    const response=await route.fetch()
    const body=await response.json()
    const peer=body.desk.peers.find(p=>p.node===r.node)
    peer.executable=false
    observed={version:body.desk.choice.version,allowed:peer.allowed,executable:peer.executable}
    await route.fulfill({response,json:body})
  }
  await first.route("**/api/flows",hold)
  await first.waitForFunction(id=>document.querySelector("#projectBackup option:checked")?.disabled &&
    document.querySelector("#projectBackup").value===id,r.node)
  const cold=await captureBackup()
  assert.equal(cold.selected,r.node)
  await first.unroute("**/api/flows",hold)
  await first.waitForFunction(id=>document.querySelector("#projectBackup option:checked")?.disabled===false &&
    document.querySelector("#projectBackup").value===id,r.node)
  const restored=await captureBackup()
  assert.equal(restored.selected,r.node)
  console.log("OK standby retained",JSON.stringify({before,cold,observed,restored}))
  await first.click("#closeStation")
  await first.click('[data-ui="local"]')
  // Fail this submission at the HTTP boundary to inspect the backup choice
  // and ensure a failed project start leaves the user's draft editable.
  const intercept=route=>route.request().postDataJSON()?.op==="plan"
    ? route.fulfill({status:409,body:"测试设备暂时繁忙"}) : route.fallback()
  await first.route("**/api/station", intercept)
  const goal="用 Node.js 按库位汇总余量"
  await first.fill("#input",goal)
  await first.selectOption("#execScope","project")
  const submitted=first.waitForResponse(res=>res.url().endsWith("/api/station")&&res.request().postDataJSON()?.op==="plan")
  await first.click("#send")
  const failed=await submitted
  assert.equal(failed.status(),409)
  assert.deepEqual(failed.request().postDataJSON().payload,{goal,discover:true,project:true,backup:r.node})
  console.log("OK standby payload",failed.request().postDataJSON().payload.backup)
  await first.unroute("**/api/station",intercept)
  await first.locator("#send:enabled").waitFor()
  assert.equal(await first.inputValue("#input"),goal)
  assert.equal(await first.inputValue("#execScope"),"project")
  await first.selectOption("#execScope","device")
  await first.fill("#input","")
  console.log("OK selected project backup and draft preserved after a rejected submission")
  console.log("OK owner workspace, remote reminder, cross-device notice, quote and read-only observation")
  // Only primary is paired with the outside account. First open on the
  // replica happens after the sender has actually exited.
  const sender=await node("harbor","guest")
  await primary.post({op:"complete",payload:await sender.post({op:"accept",payload:await primary.post({op:"invite"})})})
  const publisher=await browser.newPage({viewport:{width:1200,height:810}})
  publisher.setDefaultTimeout(15000)
  publisher.on("pageerror",e=>errors.push(e.message))
  await publisher.goto(sender.url)
  await publisher.click('#scope [data-value="people"]')
  await publisher.click('#channelsList [data-ui=direct]')
  await publisher.setInputFiles("#dmPicker", {name:"场馆交班单.txt",mimeType:"text/plain",buffer:Buffer.from("东厅已清场，钥匙编号 H-271。")})
  await publisher.fill("#privateRoom textarea","已发交班单，请核实钥匙编号。")
  await publisher.click('#privateRoom [data-ui=sendDM]')
  await publisher.locator('[data-delivery="sent"]').waitFor()
  await publisher.close()
  const quit=once(sender.proc,"exit")
  sender.proc.kill()
  await quit
  await wait(async()=> (await joiner.post({op:"network"})).mirrors?.some(m=>m.subject==="guest"&&m.incoming===1))
  assert.equal((await joiner.post({op:"network"})).peers.length,2)
  await other.goto(joiner.url)
  await other.click(".mobileNav")
  await other.click('#scope [data-value="people"]')
  await other.click('#channelsList [data-ui=direct]')
  await other.locator("#privateRoom .sharedFile").click()
  await other.locator("#studio .source").waitFor()
  assert.match(await other.inputValue("#studio .source"),/H-271/)
  await other.screenshot({path:resolve(root,"chat-offline-preview.png")})
  await other.click("[data-preview=close]")
  await other.fill("#privateRoom textarea","已核实 H-271，已登记。")
  await other.click('#privateRoom [data-ui=sendDM]')
  await other.locator('[data-delivery="out"]').waitFor()
  await other.screenshot({path:resolve(root,"chat-synced-phone.png")})
  await first.click('#scope [data-value="people"]')
  await first.click('#channelsList [data-ui="direct"][data-value="guest/harbor"]')
  await first.locator('#privateRoom .chatText').filter({hasText:"已登记"}).waitFor()
  await first.screenshot({path:resolve(root,"chat-synced-desktop.png")})
  console.log("OK independent chat sync, owner-only contact, offline first preview and queued reply through original pairing")
  await other.close()
  await first.close()
  const stopped = once(joiner.proc,"exit")
  joiner.proc.kill()
  await stopped
  const restart = await node("joiner","auto")
  const saved=await restart.flows()
  assert.equal(saved.node,r.node)
  assert.equal(saved.resources.displayName,"冷备")
  assert.equal(saved.resources.profileVersion,base+2)
  assert.equal((await restart.post({op:"network"})).peers.length,2)
  console.log("OK new subnet, own-device invitation, draft rescan, profile suggestion, versioned confirmation and restart")

}
let browser
async function checkDeviceChange(browser) {
  const n=await node("gpu","auto")
  await n.post({mode:"create"},"/api/enroll")
  const page=await browser.newPage()
  page.on("pageerror",e=>errors.push(e.message))
  page.setDefaultTimeout(12000)
  await page.goto(n.url)
  await stationSection(page,"vectorSettings")
  await page.click("#gpuScan")
  const card=page.locator('#gpuDevice option:not([value=auto])').first()
  await card.waitFor({state:"attached"})
  const uuid=await card.getAttribute("value")
  try {
    await page.click("#gpuToggle")
    const ready=()=>page.locator("#gpuHealth").filter({hasText:"显卡已就绪"}).waitFor({timeout:45000})
    await ready()
    await page.selectOption("#gpuDevice",uuid)
    await page.click("#applyGPU")
    await page.waitForFunction(uuid=>document.querySelector("#gpuDevice").dataset.saved===uuid,uuid)
    await ready()
    assert.equal((await n.flows()).desk.vectors.selected,uuid)
    assert.doesNotMatch(await page.locator("#stationStatus").innerText(),/正在/)
    await page.screenshot({path:resolve(root,"gpu.png")})
    await page.selectOption("#gpuDevice","auto")
    await page.click("#applyGPU")
    await page.waitForFunction(()=>document.querySelector("#gpuDevice").dataset.saved==="auto")
    await ready()
    assert.doesNotMatch(await page.locator("#stationStatus").innerText(),/正在/)
    assert.deepEqual(errors,[])
    console.log("PASS auto, explicit device, auto",root)
  }catch(e){console.log(await page.locator("#embeddingInfo").textContent(),await page.locator("#stationStatus").textContent());throw e}
  finally{await n.post({op:"embedding.stop"})}
}

async function checkDesktopFiles(browser){
  const a=await node("pc"), b=await node("pad")
  await a.post({op:"complete",payload:await b.post({op:"accept",payload:await a.post({op:"invite"})})})
  const name="课程项目 · 总结.md",data=Buffer.from("# 课程项目\n测试记录")
  const sender=await browser.newPage(),receiver=await browser.newPage()
  for(const [page,n] of [[sender,a],[receiver,b]]){
    page.setDefaultTimeout(12000)
    page.on("pageerror",e=>errors.push(e.message))
    await page.goto(n.url)
    await page.click('#dockTabs [data-value="transfers"]')
  }
  await answerNext(sender)
  const choice=sender.waitForEvent("filechooser")
  await sender.selectOption("#transferTo","lab/pad")
  await (await choice).setFiles({name,mimeType:"text/markdown",buffer:data})
  await sender.locator("#dockBody [data-ui=revoke]").first().waitFor().catch(async err=>{console.log(await sender.locator("#dockBody").innerText(),errors);throw err})
  const received=receiver.locator("#dockBody .lineItem").filter({hasText:name})
  await received.locator('[data-ui=save]').waitFor()
  await receiver.screenshot({path:resolve(root,"inbox.png")})
  const [download]=await Promise.all([receiver.waitForEvent("download"),received.locator("[data-ui=save]").click()])
  assert.equal(download.suggestedFilename(),name)
  assert.deepEqual(await readFile(await download.path()),data)
  await assert.rejects(a.post(data,"/api/station/file?peer=lab%2Fpad&name=..%2Fbad.txt",true))
  const zip=Buffer.concat([Buffer.from([80,75,5,6]),Buffer.alloc(18)])
  const legacy=await a.post(zip,"/api/station/file?peer=lab%2Fpad",true)
  const button=receiver.locator("#dockBody [data-ui=save]").filter({visible:true})
  await receiver.waitForFunction(()=>document.querySelectorAll("#dockBody [data-ui=save]").length===2)
  const older=button.and(receiver.locator('[data-value*="'+legacy.id+'"]'))
  const [fallback]=await Promise.all([receiver.waitForEvent("download"),older.click()])
  assert.match(fallback.suggestedFilename(),/^收件-\d{6}\.zip$/)
  assert.deepEqual(errors,[])
  console.log("PASS new filename, verified bytes, unsafe path rejection and legacy zip",root)
}

async function exerciseStation() {
  const a = await node("pc"),
    b = await node("pad")
  const inv = await a.post({ op: "invite" })
  const acceptance = await b.post({ op: "accept", payload: inv })
  await a.post({ op: "complete", payload: acceptance })
  assert.equal((await a.post({ op: "peers" }))[0].online, true)
  console.log("OK paired devices")
  assert.deepEqual(
    (await a.post({ op: "capabilities" })).map((v) => v.name),
    [...(gpu ? ["device.read"] : []), "learning.search", "mesh.peers"],
  )
  assert.deepEqual(
    (await b.post({ op: "capabilities" })).map((v) => v.name),
    ["mesh.peers"],
  )
  const search = {
    op: "read",
    payload: {
      provider: "learning",
      capability: "learning.search",
      version: 1,
      arguments: {
        collection: "lab-07",
        current: "G2",
        compare: ["G1"],
        text: "为什么两组报警结论不同？",
      },
    },
  }
  assert.deepEqual(
    (await a.post(search)).result.sources.map((s) => s.source),
    ["G2/2.1", "G1/2.1"],
  )
  await assert.rejects(() => b.post(search))
  await assert.rejects(() => b.post({ ...search, peer: "lab/pc" }))
  console.log("OK local guide citations, catalog and paired device isolation")
  assert.equal((await b.post({ op: "match", needs: {} })).length, 0)
  const profile = await a.post({ op: "profile", peer: "lab/pad", tags: ["开发", "build"] })
  const ranked = await b.post({ op: "match", needs: { cpu: 1, tags: ["开发"], tools: ["git"] } })
  assert.equal(ranked[0].node, "lab/pc")
  assert.ok(ranked[0].fingerprint)
  assert.equal((await b.post({ op: "match", needs: { tags: ["unavailable"] } })).length, 0)
  await a.post({ op: "revoke", id: profile.id })
  assert.equal((await b.post({ op: "match", needs: {} })).length, 0)
  console.log("OK scoped profiles, resource filters and revoke")
  await a.post({ op: "chat", text: "后台处理 #aa 一号任务" }, "/api/command")
  await a.post({ op: "chat", text: "后台处理 #bb 二号任务" }, "/api/command")
  await wait(async () => (await a.flows()).flows?.filter((t) => t.phase === "running").length === 2)
  const [task, other] = (await a.flows()).flows
  const peer = "lab/pc"
  const share = await a.post({ op: "share", peer: "lab/pad", task: task.taskId })
  const list = await b.post({ op: "list", peer })
  assert.equal(list.length, 1)
  const before = await b.post({ op: "flow", peer, share })
  const input = {
    taskId: task.taskId,
    stepId: "task",
    attemptId: before.steps[0].attemptId,
    expectedRevision: before.revision,
    planVersion: before.planVersion,
    operationId: "op-1",
    kind: "guide",
    data: "DELTA-42",
  }
  await assert.rejects(() => b.post({ op: "annotate", peer, share, intent: input }))
  input.kind = "note"
  await b.post({ op: "annotate", peer, share, intent: input })
  await b.post({ op: "annotate", peer, share, intent: input })
  const marked = await b.post({ op: "flow", peer, share })
  assert.equal(marked.marks.length, 1)
  const delta = await b.post({ op: "events", peer, share, afterSeq: before.seq })
  assert.equal(delta.cursor.afterSeq, marked.seq)
  assert.deepEqual(
    delta.events.map((e) => [e.taskId, e.kind]),
    [[task.taskId, "note"]],
  )
  const gap = await b.post({ op: "events", peer, share, afterSeq: marked.seq + 1 })
  assert.equal(gap.snapshot.seq, marked.seq)
  assert.equal(gap.snapshot.marks.length, 1)
  const grant = await a.post({ op: "share", peer: "lab/pad", task: task.taskId, guide: true })
  await assert.rejects(() => b.post({ op: "flow", peer, share }))
  await assert.rejects(() => b.post({ op: "events", peer, share, afterSeq: before.seq }))
  console.log(
    "OK task isolation, event delta, snapshot fallback, idempotent notes, revoked and denied grants",
  )
  const data = Buffer.alloc(520000, 97)
  const file = await a.post(data, "/api/station/file?peer=lab%2Fpad", true)
  assert.deepEqual(await b.post({ op: "receive", peer, share: file }), data)
  assert.deepEqual(await b.post({ op: "receive", peer, share: file }), data)
  await a.post({ op: "revoke", id: file.id })
  console.log("OK multi-chunk file and duplicate receipt")
  browser = await launchStationBrowser()
  const pages = []
  for (const [node, width] of [
    [a, 1210],
    [b, 390],
  ]) {
    const page = await browser.newPage({ viewport: { width, height: 820 } })
    page.setDefaultTimeout(12000)
    page.on("pageerror", (e) => errors.push(e.message))
    page.on("console", (msg) => {
      if (msg.text().includes("Content Security Policy")) errors.push(msg.text())
    })
    // Only the test page supplies the synthetic chooser.
    await page.addInitScript(() => {
      if (location.href === "about:blank") return
      Object.defineProperty(navigator.mediaDevices, "getDisplayMedia", {
        value: async () => {
          const canvas = document.createElement("canvas")
          canvas.width = 480
          canvas.height = 270
          const ctx = canvas.getContext("2d")
          setInterval(() => {
            ctx.fillStyle = "#202938"
            ctx.fillRect(0, 0, 480, 270)
            ctx.fillStyle = "white"
            ctx.font = "24px sans-serif"
            ctx.fillText("Test window · " + Date.now(), 24, 80)
          }, 150)
          return canvas.captureStream(4)
        },
      })
    })
    await page.goto(node.url, { waitUntil: "domcontentloaded" })
    await page.click("#stationOpen")
    await page.locator("#diagram button").first().waitFor()
    assert.ok(await page.locator("#station").evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
    await page.waitForTimeout(350)
    await page.screenshot({ path: resolve(root, node === a ? "wide.png" : "phone.png") })
    pages.push(page)
  }
  const [left, right] = pages
  await right.fill("#note", "DELTA-42")
  await right.click("#guide")
  await wait(
    async () => (await a.flows()).flows.find((f) => f.taskId === task.taskId).phase === "completed",
  )
  assert.equal((await a.flows()).flows.find((f) => f.taskId === other.taskId).phase, "running")
  console.log("OK cross-node GUI guidance and task completion")
  await left.click("#devicesTab")
  await right.click("#devicesTab")
  await left.click("#deviceMenu [data-page=labPanel]")
  if (gpu) {
    await left.selectOption("#probePoint", "gpu-core")
    assert.ok(await left.isHidden("#toggleProbe"))
    assert.ok(await left.isDisabled("#useProbe"))
    await left.click("#readProbe")
    await left.locator("#probeValue").filter({ hasText: /显卡核心温度.*\d+ °C/ }).waitFor()
    await left.selectOption("#probePoint", "S3")
    assert.equal(await left.textContent("#probeValue"), "")
    console.log("OK physical GPU UI, fresh reading, isolated from simulated corrections")
  }
  await left.click("#toggleProbe")
  await left.click("#readProbe")
  await left.locator("#probeValue").filter({ hasText: "29.9" }).waitFor()
  await left.selectOption("#probePoint", "S5")
  await left.click("#toggleProbe")
  await left.locator("#probeInfo").filter({ hasText: "lab07.S5" }).waitFor()
  await left.click("#readProbe")
  await left.locator("#probeValue").filter({ hasText: "31.4" }).waitFor()
  assert.ok(await left.isDisabled("#useProbe"))
  await left.selectOption("#probePoint", "S3")
  await left.locator("#probeInfo").filter({ hasText: "lab07.S3" }).waitFor()
  await left.click("#reviewStart")
  await left.locator("#reportSummary").filter({ hasText: "S3（20 秒）告警" }).waitFor()
  await left.click("#previewLab")
  await left.locator("#labCSV").filter({ hasText: "S3,20,30.2" }).waitFor()
  assert.equal(
    await left.locator("#labCSV").textContent(),
    "sample_id,elapsed_s,temp_c\nS2,10,30.0\nS3,20,30.2\n",
  )
  const initial = await a.post({ op: "lab07.status" })
  const draft = await a.post({
    op: "lab07.preview",
    payload: { base: initial.digest, recipient: "lab/pad" },
  })
  await left.click("#useProbe")
  await left.locator("#proposalText").filter({ hasText: "29.9" }).waitFor()
  assert.ok(await left.locator("#labPreview").isHidden())
  await assert.rejects(() => a.post({ op: "lab07.share", id: draft.id }))
  await left.click("#confirmSample")
  await left.locator("#reportSummary").filter({ hasText: "第 2 版 · S3 29.9 °C · G2 未触发" }).waitFor()
  await left.click("#previewLab")
  await left.locator("#labCSV").filter({ hasText: "S3,20,29.9" }).waitFor()
  assert.ok(!(await a.flows()).shares.some((x) => x.kind === "file"))
  await left.click("#deviceMenu [data-page=sharing]")
  await assert.rejects(() => a.post({ op: "lab07.share", id: draft.id }))
  const revised = await a.post({ op: "lab07.status" })
  const updated = await a.post({
    op: "lab07.preview",
    payload: { base: revised.digest, recipient: "lab/pad" },
  })
  const approved = await a.post({ op: "lab07.share", id: updated.id })
  await assert.rejects(() => a.post({ op: "lab07.share", id: updated.id }))
  assert.equal(
    (await b.post({ op: "receive", peer, share: approved })).toString(),
    "sample_id,elapsed_s,temp_c\nS2,10,30.0\nS3,20,29.9\n",
  )
  await a.post({ op: "revoke", id: approved.id })
  console.log(
    "OK probe, version comparison, stale preview denial, explicit two-row delivery and replay denial",
  )
  await stationSection(left,"sharing")
  const manageSkill=(op,version)=>left.evaluate(async ({op,version})=>{
    const r=await fetch("/api/extensions",{method:"POST",headers:{"Content-Type":"application/json","X-Rhyaxon-Settings":"extensions"},
      body:JSON.stringify({op,spec:{kind:"skill",id:"harbor-review",version,body:"# 潮汐复核\nLOCAL-RULE",delegated:true,shareDescription:true}})})
    if(!r.ok)throw Error(await r.text())
  },{op,version})
  await manageSkill("save",0)
  const skillTag=(await a.post({op:"extensions.options"})).find(v=>v.startsWith("skill.harbor-review."))
  const local=await a.flows()
  await a.post({op:"allowPlan", peer:await left.inputValue("#recipient"),tags:[skillTag],devices:[local.resources.devices.find(d=>d.sample==="lab07.S3"||!d.sample).ref],material:local.resources.material,peerReads:true})
  await stationSection(left,"accessBoard")
  const scoped = left.locator("#grants .row").filter({ hasText: "可直取" })
  await scoped.locator("button[data-withdraw]").filter({ hasText: "lab07.S3" }).click()
  await scoped.locator("button[data-withdraw]").waitFor({ state: "detached" })
  const remaining = (await b.post({ op: "list", peer })).find((s) => s.kind === "plan")
  assert.ok(remaining.profile.peerReads && remaining.profile.material)
  assert.equal(remaining.profile.devices?.length ?? 0, 0)
  assert.ok(remaining.profile.tags.includes(skillTag))
  assert.ok(!JSON.stringify(remaining).includes("LOCAL-RULE"))
  await manageSkill("remove",Number(skillTag.split(".v").at(-1)))
  const revoked=(await b.post({op:"list",peer})).find(s=>s.id===remaining.id)
  assert(!revoked.profile.tags.includes(skillTag)&&!revoked.profile.skills?.some(h=>h.tag===skillTag))
  console.log("OK per-grant skill selection, private rules and live revocation across paired devices")
  await scoped.locator(".revokeGrant").click()
  await scoped.waitFor({ state: "detached" })
  console.log("OK two sample points, opt-in direct reads, selective withdrawal and plan revocation")
  await a.post({op:"allowSwarm",peer:await left.inputValue("#recipient")})
  const swarmGrant = left.locator("#grants .row").filter({ hasText: "蜂群协作" })
  await swarmGrant.waitFor()
  await right.waitForResponse(async res=>res.url().endsWith("/api/station") &&
    res.request().postDataJSON()?.op==="network" && res.ok() &&
    (await res.json()).peers.some(p=>p.node===peer && p.shares?.some(s=>s.kind==="swarm")))
  await right.click("#closeStation")
  await right.selectOption("#execScope","project")
  // Main composer leaves the entry to the scheduler. Only a specific device desk pins it.
  const swarmID=await composePlan(right,"swarm","为科技展写一句交班语",{swarm:true})
  await stationSection(right,"planBoard")
  await right.locator("#planHistory article").filter({ hasText: "展馆已交班" }).waitFor()
  await wait(async () => (await b.flows()).plans.some((p) => p.id===swarmID && p.swarm && !p.project && p.phase === "completed"))
  await swarmGrant.locator(".revokeGrant").click()
  await swarmGrant.waitFor({ state: "detached" })
  await right.click("#devicesTab")
  console.log("OK swarm grant, mode isolation, admission, delivery and revocation")
  await stationSection(left,"sharing")
  await stationSection(right,"accessBoard")
  await left.click("#shareScreen")
  const img = right.locator("#screens img")
  await img.waitFor()
  await right.waitForFunction(() => document.querySelector("#screens img")?.naturalWidth === 480)
  await left.click("#shareScreen")
  await img.waitFor({ state: "detached" })
  await wait(async () => !(await a.flows()).shares.some((s) => s.kind === "screen"))
  await left.click("#closeStation")
  await right.click("#closeStation")
  const clickUI = (op, v) =>
    left
      .locator('[data-ui="' + op + '"]' + (v ? '[data-value="' + v + '"]' : ""))
      .first()
      .click()
  // A section shortcut must open its own page. Switching pages keeps unsaved edits.
  await left.click("#schedule [data-ui=timers]")
  await left.locator(".settings [data-section=timers]").waitFor()
  const section = (name) => left.click('.settings [data-act=settingTab][data-id="' + name + '"]')
  await section("general")
  await left.fill("#workform input", "unsaved-workspace")
  await section("history")
  assert.equal(await left.isVisible("#workform"), false)
  await section("general")
  assert.equal(await left.inputValue("#workform input"), "unsaved-workspace")
  await left.keyboard.press("Escape")
  await clickUI("center", "devices")
  await left.locator('.hubChoice[data-value="lab/pad"]').click()
  await left.locator('.hubFocus [data-ui=nodes][data-value="lab/pad"]').waitFor()
  await clickUI("hubSection", "1")
  const sensor = left.locator(".hubSensor").filter({hasText:"lab07.S3"})
  const reading = left.waitForResponse(r=>r.url().endsWith("/api/station") &&
    r.request().postDataJSON()?.op==="probe.sample")
  await sensor.locator("[data-ui=hubCheck]").click()
  await sensor.locator("[data-ui=hubSample]").click()
  const response = await reading
  assert.equal(response.status(),200,await response.text())
  await sensor.locator("div:nth-of-type(2) b").filter({hasText:"29.9"}).waitFor()
  await clickUI("hubSection", "2")
  await left.locator(".hub [data-ui=pair]").waitFor()
  await clickUI("center", "abilities")
  await left.locator(".cacheDial").waitFor()
  await clickUI("hubSection", "1")
  await left.locator(".hub .hubEmpty,.hub .hubChoice").first().waitFor()
  await clickUI("hubSection", "2")
  await left.locator(".hubSkill").first().waitFor()
  await clickUI("hubSection", "3")
  await left.locator(".hubSkill").filter({hasText:"learning.search"}).waitFor()
  await clickUI("center", "memory")
  await clickUI("hubSection", "2")
  await left.locator(".hub [data-ui=review]").waitFor()
  await clickUI("hubSection", "0")
  console.log("OK device profiles, probe and sharing, model, MCP, skills, directory and memory centers")
  await left.locator("#guideText").fill("为什么两组报警结论不同？")
  await left.locator("#guideText").press("Enter")
  await left.locator("#citations").filter({ hasText: "G2/2.1" }).waitFor()
  await clickUI("collapse")
  await clickUI("nodes", "lab/pad")
  assert.match(await left.locator("#schedule").innerText(), /对方未共享日程/)
  assert.equal(await left.locator("#center textarea:visible").count(), 0)
  await left.locator(".taskRef").first().click()
  await left.locator("#miniGraph .step").first().waitFor()
  await clickUI("collapse")
  assert.doesNotMatch(await left.innerText("#channelsView"), /"action"\s*:|\b[PS]-[a-f0-9]{10,}|【peer\/|\bAxons?\b/i)
  await left.screenshot({ path: resolve(root, "conversation.png") })
  await clickUI("local")
  await left.fill("#input", "保留这份草稿")
  await clickUI("startLocal")
  await clickUI("enlarge")
  await left.locator("#bigScreen video").waitFor()
  await clickUI("exitScreen")
  await clickUI("stopLocal")
  console.log("OK guide search, read-only conversation, task focus and private display preview")

  const c = await node("studio", "other")
  const request = await a.post({ op: "invite" })
  await a.post({ op: "complete", payload: await c.post({ op: "accept", payload: request }) })
  await clickUI("scope", "people")
  await clickUI("direct", "other/studio")
  const dm = left.locator("#privateRoom textarea")
  assert.equal(await dm.isEnabled(), true)
  const remote = await browser.newPage({ viewport: { width: 390, height: 820 } })
  remote.setDefaultTimeout(15000)
  remote.on("pageerror", e => errors.push(e.message))
  await remote.goto(c.url)
  await remote.click(".mobileNav")
  await remote.click('#scope [data-value="people"]')
  await left.setInputFiles("#dmPicker", [
    {name:"展馆交接清单.txt", mimeType:"text/plain", buffer:Buffer.from("北展厅 · 17:30 清场，18:00 交接。")},
  ])
  await dm.evaluate(input=>{
    const data = new DataTransfer()
    const png=Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="),x=>x.charCodeAt(0))
    data.items.add(new File([png],"展厅照片.png",{type:"image/png"}))
    input.dispatchEvent(new ClipboardEvent("paste",{clipboardData:data,bubbles:true,cancelable:true}))
  })

  await dm.fill("展馆闭馆后，能帮我核对一下今天的交接清单吗？")
  await clickUI("nodes","other/studio")
  assert.equal(await left.locator("#center textarea:visible").count(),0)
  await clickUI("direct","other/studio")
  assert.match(await dm.inputValue(),/交接清单/)
  assert.equal(await left.locator("#dmFiles button").count(),2)
  await dm.press("Enter")
  await remote.locator(".dmUnread").waitFor()
  await remote.click('#channelsList [data-ui="direct"][data-value="lab/pc"]')
  await remote.locator(".sharedFile").first().waitFor()
  await left.locator('[data-delivery="sent"]').waitFor()
  assert.equal((await c.post({op:"list",peer})).filter(x=>x.kind==="file").length,0)
  await remote.locator("#privateRoom .sharedFile").first().click()
  await remote.locator("#studio .source").waitFor()
  assert.match(await remote.inputValue("#studio .source"),/17:30/)
  await remote.click("[data-preview=close]")
  await remote.locator("#privateRoom .sharedFile").last().click()
  await remote.locator("#studio img").waitFor()
  await remote.click("[data-preview=close]")
  const query=remote.getByRole("searchbox",{name:"查找消息、附件或委托"})
  await query.fill("没有这样的消息")
  assert.equal(await remote.locator("#privateMessages .chatText").count(),0)
  await query.fill("交接清单")
  await remote.locator('[data-ui="dmQuote"]').first().click()
  assert.match(await remote.innerText("#dmQuote"),/交接清单/)
  await remote.fill("#privateRoom textarea","收到了。我核对北展厅和设备归还记录，整理好发你。")
  await remote.click('#privateRoom [data-ui="sendDM"]')
  await left.locator("#privateMessages .chatText").filter({hasText:"北展厅"}).waitFor()
  await remote.locator('[data-delivery="sent"]').waitFor()
  assert.match(await left.locator("#privateMessages .quotedLine").last().innerText(),/交接清单/)
  const wire=(await a.post({op:"network"})).transfers
  assert.ok(wire.some(item=>item.direction==="发送" && item.bytes===item.total && item.status==="已完成"))
  await left.screenshot({path:resolve(root,"chat-desktop.png")})
  await remote.screenshot({path:resolve(root,"chat-mobile.png")})
  assert.ok(await remote.locator("#privateRoom").evaluate(e=>e.scrollWidth<=e.clientWidth+1))
  console.log("OK paired private chat, draft, offline-ready text and image attachments, delivery and mobile reply")
  await left.click("#privateRoom [data-co=direct]")
  assert.ok(await left.isChecked("#coPeople input[type=checkbox]:not(:disabled)"))
  assert.equal(await left.isVisible("#coProject"), false)
  await left.click(`.coModes [data-mode="joint"]`)
  await left.check("#coProject")
  await left.click(`.coModes [data-mode="simple"]`)
  assert.equal(await left.isVisible("#coProject"), false)
  await left.fill("#coGoal", "帮我整理展馆交班摘要")
  await left.click("#coMain [data-co=start]")
  await remote.locator("#coopOpen i:not([hidden])").waitFor()
  await remote.locator("#privateRoom [data-co=chatAccept]").click()
  await remote.locator("#privateRoom [data-co=chatAccept]").waitFor({state:"detached"})
  assert.equal(await remote.locator("#coop[open]").count(),0)
  await remote.locator("#privateRoom [data-co=job]").first().click()
  try{ await left.locator("#coMain [data-co=preview]").first().waitFor() }catch(error){
    console.log("delegation status",await left.locator("#coMain").innerText(),await remote.locator("#coMain").innerText())
    throw error
  }
  assert.match(await left.locator("#coMain").innerText(), /展馆已交班，交接清单已整理/)
  await remote.locator("#coMain [data-co=attach]").waitFor()
  assert.ok(await remote.locator("#coop").evaluate(e=>e.scrollWidth <= e.clientWidth + 1))
  const photo = remote.waitForEvent("filechooser")
  await answerNext(remote)
  await remote.click("#coMain [data-co=attach]")
  await (await photo).setFiles({
    name: "receipt.png", mimeType: "image/png",
    buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=", "base64")
  })
  await left.click("#coMain [data-co=fetch]")
  await left.locator("#studio img").first().waitFor()
  await left.click("[data-preview=close]")
  await left.locator("#coop[open] #coMain").filter({hasText:"展馆已交班"}).waitFor()
  await left.click("#coop [data-co=close]")
  await remote.click("#coop [data-co=profile]")
  await remote.fill("#coManual", "展馆值班")
  assert.equal(await remote.locator("#coAllow").count(),0)
  await remote.click("#coMain [data-co=settings]")
  await remote.locator("#coNotice").filter({hasText:"已保存"}).waitFor()
  const settings = await c.post({ op:"coop.list" })
  assert.equal(settings.Profile.Manual, "展馆值班")
  assert.equal(settings.Auto?.length || 0,0)
  assert.equal(await c.post({ op:"coop.list", payload:{ Text:settings.Key } }), false)
  await remote.click("#coop [data-co=close]")
  await remote.click(".mobileNav")
  await remote.click('#channelsList [data-ui="nodes"][data-value="lab/pc"]')
  await remote.locator("#channelsView .chatText").filter({hasText:"展馆已交班"}).waitFor()
  assert.doesNotMatch(await remote.innerText("#channelsView"),/北展厅和设备/)
  assert.ok(await remote.locator("#channelsView").evaluate(e=>e.scrollWidth<=e.clientWidth+1))
  await remote.screenshot({path:resolve(root,"node-mobile.png")})
  await remote.close()
  // A changing list must keep a draft and the selected successor intact.
  // Wire-level approval, actual transfers and replay are covered in TestCoopRelay.
  const relay = await browser.newPage({ viewport: {width:390,height:820} })
  relay.setDefaultTimeout(15000)
  let swap, updates=0
  await relay.route("**/api/station", async route => {
    const req = route.request()
    const body = req.method()==="POST" ? req.postDataJSON() : {}
    if (body.op==="coop.replace") {
      swap=body
      return route.fulfill({json:true})
    }
    if (body.op!=="coop.list") return route.continue()
    const parties=["lab/pc",swap?"new/desk":"old/desk","busy/desk"].map(Peer=>({Peer,Role:"工程开发"}))
    const j={
      Spec:{ID:"demo",Project:true,Mode:"joint",Round:1,Origin:"lab/pc",Goal:"工程接续",Parties:parties},
      Phase:"running",Updated:++updates,Reports:[{State:"bound"},{State:swap?"invited":"left"},{State:"running"}],
      Build:{Moves:swap?[{From:"old/desk",To:"new/desk",Slot:1,Files:1}]:[]}
    }
    const previous={Spec:{...j.Spec,ID:"prior",Project:false,Goal:"上次结算"},Phase:"done",Updated:0,
      Reports:[{State:"done"},{State:"done"},{State:"done"}],Files:[{Name:"单据.csv",Size:32}],Versions:[{Name:"旧稿.csv",Size:16}],
      Requested:[{Peer:"busy/desk",Preference:"核算"}]}
    return route.fulfill({json:{Self:"lab/pc",Key:String(updates),Jobs:{demo:j,prior:previous},
      Peers:["old/tablet","busy/desk","new/desk"].map(Peer=>({Peer,Owner:Peer.split("/")[0]}))}})
  })
  await relay.goto(a.url)
  await relay.click("#coopOpen")
  await relay.locator("#coSlots select").waitFor()
  assert.equal(await relay.locator("#coSlots option").count(),2)
  await relay.fill("#coNote","保留追加草稿")
  await relay.selectOption("#coSlots select","new/desk")
  const revision=updates
  await wait(()=>updates>revision)
  assert.equal(await relay.inputValue("#coSlots select"),"new/desk")
  await relay.click("#coSlots [data-co=replace]")
  await relay.locator("#coMain").filter({hasText:"保留 1 个文件"}).waitFor()
  assert.equal(swap.id,"demo")
  assert.deepEqual(swap.payload,{Text:"old/desk",Parties:[{Peer:"new/desk"}]})
  assert.equal(await relay.inputValue("#coNote"),"保留追加草稿")
  assert.ok(await relay.locator("#coop").evaluate(e=>e.scrollWidth<=e.clientWidth+1))
  await relay.click('#coHistory [data-id=prior]')
  await relay.click('#coMain [data-co=versions]')
  assert.equal(await relay.locator("#coMain a[download]").count(),2)
  await relay.click('#coMain [data-co=versions]')
  assert.equal(await relay.locator("#coMain a[download]").count(),1)
  await relay.click('#coActions [data-co=reselect]')
  assert.equal(await relay.inputValue('#coPeople [data-own=yes] select'),"auto")
  assert.equal(await relay.inputValue('#coPeople [data-peer="busy/desk"] select'),"prefer")
  assert.equal(await relay.inputValue('#coPeople [data-peer="busy/desk"] input[type=text]'),"核算")
  await relay.click('#coHistory [data-id=demo]')
  assert.equal(await relay.inputValue("#coNote"),"保留追加草稿")
  await relay.close()
  console.log("OK revision toggle, original assignment choice and independent drafts")
  console.log("OK replacement selection, owner filtering, handoff, retained draft")
  const receipt = (await c.flows()).shares.find(s => s.kind === "file" && s.peer === "lab/pc")
  await c.post({ op: "revoke", id: receipt.id })
  await left.locator("#privateRoom [data-co=job]").waitFor()
  console.log("OK direct subnet invitation, mobile consent, file receipt and preview")
  const picker = left.waitForEvent("filechooser")
  await clickUI("offer", "other/studio")
  await (
    await picker
  ).setFiles({ name: "note.txt", mimeType: "text/plain", buffer: Buffer.from("hello") })
  await wait(async () => (await c.post({ op: "list", peer })).some((s) => s.kind === "file"))
  await clickUI("nodes", "other/studio")
  assert.equal(await left.locator("#center textarea:visible").count(), 0)
  await left.locator("#channelsView .chatText").filter({hasText:"展馆已交班"}).waitFor()
  assert.equal(await left.locator("#channelsView .chatText").filter({hasText:"展馆已交班"}).count(),1)
  await left.locator("#notice").waitFor({state:"hidden"})
  await left.screenshot({path:resolve(root,"node-desktop.png")})
  await left.locator("#channelsView .taskRef").first().click()
  await left.locator("#taskHeader [data-co=job]").waitFor()
  await clickUI("collapse")
  await clickUI("split")
  assert.equal(await left.locator("#channelsView .scrollChat").count(), 2)
  await clickUI("focus", "lab/pad")
  await left.locator(".taskRef").first().waitFor()
  await clickUI("focus", "other/studio")
  await clickUI("split")
  await clickUI("tab", "network")
  await clickUI("map", "people")
  assert.match(await left.locator(".networkLines").innerText(), /other/)
  await left.locator("#notice").waitFor({ state: "hidden" })
  await left.screenshot({ path: resolve(root, "network.png") })
  const incoming = await c.post(Buffer.from("<h1>OK</h1>"), "/api/station/file?peer=lab%2Fpc", true)
  await clickUI("tab", "transfers")
  await left.locator("#dockBody [data-ui=receive]").filter({ hasText: "接收并预览" }).waitFor()
  await clickUI("receive")
  await left.locator("#studio textarea").waitFor()
  assert.equal(await left.locator("#studio textarea").inputValue(), "<h1>OK</h1>")
  await left.click("[data-preview=close]")
  await clickUI("tab","transfers")
  await left.locator("#dockBody").filter({ hasText: "校验通过" }).waitFor()
  await c.post({ op: "revoke", id: incoming.id })
  await left.locator("#dockBody [data-ui=receive]").waitFor({ state: "detached" })
  const zip = Buffer.concat([Buffer.from([80, 75, 5, 6]), Buffer.alloc(18)])
  const archive = await c.post(zip, "/api/station/file?peer=lab%2Fpc", true)
  const [download] = await Promise.all([left.waitForEvent("download"), clickUI("save")])
  assert.match(download.suggestedFilename(), /^收件-\d{6}\.zip$/)
  const chunks = []
  for await (const chunk of await download.createReadStream()) chunks.push(chunk)
  assert.deepEqual(Buffer.concat(chunks), zip)
  await left.locator("#dockBody").filter({ hasText: download.suggestedFilename() }).waitFor()
  await c.post({ op: "revoke", id: archive.id })
  await left.locator("#dockBody [data-ui=save]").waitFor({ state: "detached" })
  await clickUI("scope", "own")
  await clickUI("local")
  assert.equal(await left.inputValue("#input"), "保留这份草稿")
  await stationSection(right,"sharing")
  await right.selectOption("#recipient", peer)
  await b.post({op:"allowPlan",peer,tags:["东店"]})
  await stationSection(right,"accessBoard")
  await right.locator("#grants").filter({ hasText: "文本协作" }).waitFor()
  await right.click("#closeStation")
  await c.post({ op: "allowPlan", peer, tags: ["财务"] })
  // These legacy fixture accounts intentionally span two owners. The chat
  // composer auto-discovers only our own subnet, so pin this pair via the API.
  const found=await a.post({op:"discover",payload:{kind:"plan",tags:["东店"]}})
  assert.ok(found.hints.some(h=>h.node==="lab/pad" && h.status==="ready"))
  const participants=["lab/pad","other/studio"]
  const sinanID=await a.post({op:"plan",payload:{goal:"东店核算，交财务复核",peers:participants}})
  await wait(() => storeStarted)
  const sinanPlan = (await a.flows()).plans.find((p) => p.id===sinanID)
  assert.deepEqual(sinanPlan.steps.map(step=>step.node),participants)
  await stationSection(left,"sharing")
  await left.selectOption("#recipient", "lab/pad")
  await left.locator("#shareFlow option").filter({ hasText: "司南 · 东店核算" }).waitFor({ state: "attached" })
  await left.selectOption("#shareFlow", sinanPlan.id)
  await left.click("#publishFlow")
  assert.equal(await left.locator("dialog.decision[open]").count(),0)
  await right.click("#stationOpen")
  await right.locator("#flowList button").filter({ hasText: "东店核算" }).click()
  await right.locator("#diagram .step").filter({ hasText: "核算" }).click()
  const workerName=(await b.flows()).resources.displayName || "本机"
  await right.locator("#handoff p").filter({hasText:"执行设备"}).filter({hasText:workerName}).waitFor()
  await right.fill("#note", "加上 2")
  await right.locator("#diagram .step").filter({ hasText: "核算" }).click()
  assert.equal(await right.inputValue("#note"), "加上 2")
  await right.click("#guide")
  await right.locator("#diagram .step").filter({ hasText: "复核" }).click()
  await right.locator("#handoff").filter({ hasText: "east = 44" }).waitFor()
  await right.locator("#extendStep").waitFor()
  assert.match(await right.locator("#handoff").innerText(), /来自 核算/)
  await right.screenshot({ path: resolve(root, "shared-plan.png") })
  await right.click("#closeStation")
  assert.equal((await a.flows()).plans.find((p) => p.id === sinanPlan.id).changes[0].author, "lab/pad")
  console.log("OK remote graph selection, handoff projection, authorized change via coordinator")
  await stationSection(left,"planBoard")
  await left.locator("#planHistory").filter({ hasText: "已核对 44" }).waitFor()
  assert.ok(resumed && reviewed)
  assert.equal(await left.locator("#planHistory b").filter({ hasText: "已交付 v2" }).count(), 2)
  await left.locator("#planHistory [data-inspect]").last().click()
  await left.locator("#handoff").filter({ hasText: "east = 44" }).waitFor()
  await left.click("#closeStation")
  await clickUI("tab", "tasks")
  await left.locator(".taskRail button").filter({ hasText: "东店核算" }).click()
  await left.locator("#miniGraph .step").filter({ hasText: "复核" }).click()
  await left.locator("#selection").filter({ hasText: "复核" }).waitFor()
  await left.locator("#handoff").filter({ hasText: "verified 44" }).waitFor()
  await left.click("#closeStation")
  await clickUI("collapse")
  assert.equal(await left.inputValue("#input"), "保留这份草稿")
  await left.locator("#messages").filter({ hasText: "已核对 44" }).waitFor()
  await left.screenshot({ path: resolve(root, "plan.png") })
  console.log(
    "OK Sinan grant, live P2P steering, resumed worker and coordinator, handoff, graph and chat draft",
  )
  await stationSection(right,"sharing")
  await right.selectOption("#recipient", peer)
  await b.post({op:"allowProject",peer})
  await stationSection(right,"accessBoard")
  await right.locator("#grants").filter({hasText:"工程协作"}).waitFor()
  assert.equal(await right.locator("#allowProject,#allowPlan,#allowSwarm").count(),0)
  await right.click("#closeStation")
  await c.post({ op: "allowProject", peer, tags: ["测试"] })
  await assert.rejects(()=>a.post({op:"plan",payload:{goal:"检查跨用户自动发现范围",project:true,discover:true,peers:participants}}))
  const projectID=await a.post({op:"plan",payload:{goal:"联调工程交付",project:true,peers:participants}})
  await stationSection(left,"planBoard")
  await left.locator("#planHistory").filter({ hasText: "工程已验证" }).waitFor()
  await left.locator("#planHistory summary").filter({ hasText: "node --test exit 0" }).waitFor()
  assert.deepEqual((await a.flows()).plans.find(p=>p.id===projectID).steps.map(s=>s.node),participants)
  await left.click("#closeStation")
  assert.equal(await left.inputValue("#input"), "保留这份草稿")
  console.log("OK project grants, cross-device files, sandbox and integration evidence")
  await left
    .locator("#documents")
    .setInputFiles({ name: "report.txt", mimeType: "text/plain", buffer: Buffer.from("附件测试") })
  await left.click("#send")
  await left.locator("[data-act=recentFile]").last().click()
  assert.equal(await left.locator("#studio textarea").inputValue(), "附件测试")
  await left.locator("#studio .cursorInfo").waitFor()
  await left.locator("#studio textarea").press("Control+End")
  await left.locator("#studio .cursorInfo").filter({hasText:"列 5"}).waitFor()
  await left.click("[data-preview=close]")
  console.log("OK local attachment submit and reopen from chat")
  console.log("OK cross-subnet identity, scoped attachments, revoke and draft isolation")
  // Kill only this fixture's coordinator while a paired worker is busy.
  // Reopen its actual state directory and continue from the browser.
  await b.post({ op: "allowPlan", peer, tags: ["核对"] })
  const planID = await a.post({ op: "plan", payload: { goal: "RESTART-ONLY", peers: ["lab/pad"] } })
  await wait(() => !!finishRemote)
  await left.goto("about:blank")
  const exited = once(a.proc, "exit")
  a.proc.kill()
  await exited
  finishRemote()
  const recovered = await node("pc")
  const pending = (await recovered.flows()).plans.find((p) => p.id === planID)
  assert.equal(pending?.resumable, true)
  assert.equal(pending?.state.probe, "uncertain")
  await left.goto(recovered.url, { waitUntil: "domcontentloaded" })
  await stationSection(left,"planBoard")
  await left.locator("#planHistory article").filter({hasText:"RESTART-ONLY"}).locator("[data-resume]").click()
  await left.locator("#planHistory").filter({ hasText: "恢复后已核对" }).waitFor()
  assert.equal((await recovered.flows()).plans.find((p) => p.id === planID)?.phase, "completed")
  assert.equal(restartPlans, 1)
  assert.equal(restartCalls, 1)
  console.log("OK coordinator process restart, browser resume and no duplicate work")
  await checkEnrollment(browser)
  assert.deepEqual(errors, [])
  console.log("OK read-only preview, stop and revocation", root)
}
try {
  if(process.argv.includes("--gpu-switch")){
    browser=await launchStationBrowser()
    await checkDeviceChange(browser)
  } else if(process.argv.includes("--windows")){
    browser=await launchStationBrowser()
    await checkWindows(browser)
  } else if(process.argv.includes("--files")){
    browser=await launchStationBrowser()
    await checkDesktopFiles(browser)
  } else if (process.argv.includes("--own-work")) {
    await checkAutomaticWork()
  } else if (process.argv.includes("--knowledge")) {
    const { checkKnowledge } = await import("./knowledge-eval.mjs")
    browser = await launchStationBrowser()
    await checkKnowledge(browser,node,root)
  } else if (process.argv.includes("--lab")) {
    const { pairLab,checkLab } = await import("./lab-resume-eval.mjs")
    browser = await launchStationBrowser()
    const a=await node("pc","auto"), b=await node("reviewer","auto")
    await pairLab(a,b)
    await checkLab(browser,a,b,root)
    console.log("OK lab continuation",root)
  } else if (process.argv.includes("--enrollment")) {
    browser = await launchStationBrowser()
    await checkEnrollment(browser)
    assert.deepEqual(errors,[])
    console.log("OK owner sync and enrollment",root)
  } else if (process.argv.includes("--task-map")) {
    const { checkTaskMap } = await import("./task-map-eval.mjs")
    browser = await launchStationBrowser()
    await checkTaskMap(browser, node, root)
  } else if (process.argv.includes("--live-topology")) {
    browser = await launchStationBrowser()
    await checkLiveTopology(browser)
  } else if (process.argv.includes("--topology")) {
    const { checkTopology } = await import("./topology-eval.mjs")
    browser = await launchStationBrowser()
    await checkTopology(browser, node, root)
  } else await exerciseStation()
} finally {
  await browser?.close()
  for (const child of children) child.kill()
  fake.closeAllConnections()
  fake.close()
  if (sensorDir) {
    await unlink(resolve(sensorDir, "extensions.json")).catch((e) => { if (e.code !== "ENOENT") throw e })
    await rmdir(sensorDir)
  }
}
