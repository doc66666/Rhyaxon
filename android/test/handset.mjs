// Offline checks for the Android WebView. Run from the repository root.
import assert from "node:assert/strict"
import { build } from "esbuild"
import { execFileSync } from "node:child_process"
const apk=process.argv[2]
const assets=apk?JSON.parse(execFileSync("python",["-c",`import sys,zipfile,json,base64
z=zipfile.ZipFile(sys.argv[1])
print(json.dumps({p.split("/")[-1]:base64.b64encode(z.read(p)).decode() for p in z.namelist() if p.startswith("assets/studio/") and p.endswith((".css",".js",".html"))}))`,apk],{maxBuffer:12<<20})):null
import { chromium } from "playwright-core"

const bundle = assets?null:await build({
  entryPoints: ["web/src/handset.ts"], bundle: true, write: false, minify: true,
  loader: { ".svg": "text" }, target: "chrome110", platform: "browser",
})
const browser = await chromium.launch({ channel: "chrome" })
try {
  for (const write of [true, false]) {
    if(process.env.HANDSET_STEADY){
      const {steady}=await import("./steady.mjs")
      await Promise.all([0,1,2,3].map(async i=>{
    const page = await browser.newPage({ viewport: { width: 396, height: 851 }, isMobile: true, hasTouch: true })
    page.setDefaultTimeout(5000)
    const errors = []
    page.on("pageerror", e => errors.push(e.message))
    await page.route("**/*", route => {
      const path = new URL(route.request().url()).pathname
      if(assets&&assets[path.slice(1)])return route.fulfill({body:Buffer.from(assets[path.slice(1)],"base64"),contentType:path.endsWith(".js")?"text/javascript":path.endsWith(".css")?"text/css":"text/html; charset=utf-8"})
      if (path === "/handset.js") return route.fulfill({ body: bundle.outputFiles[0].text, contentType: "text/javascript" })
      if (!/^\/[a-z-]+\.(css|html)$/.test(path)) return route.abort()
      return route.fulfill({ path: "web" + path })
    })
    await page.goto("https://appassets.androidplatform.net/handset.html", { waitUntil: "domcontentloaded", timeout: 20000 })
        await steady(page,process.env.HANDSET_STEADY,i)
        assert.deepEqual(errors,[])
      }))
      console.log("PASS four simultaneous APK views, stable frames and 3-2-3 local links")
      break
    }
    const page = await browser.newPage({ viewport: { width: 396, height: 851 }, isMobile: true, hasTouch: true })
    page.setDefaultTimeout(5000)
    const errors = []
    page.on("pageerror", e => errors.push(e.message))
    await page.route("**/*", route => {
      const path = new URL(route.request().url()).pathname
      if(assets&&assets[path.slice(1)])return route.fulfill({body:Buffer.from(assets[path.slice(1)],"base64"),contentType:path.endsWith(".js")?"text/javascript":path.endsWith(".css")?"text/css":"text/html; charset=utf-8"})
      if (path === "/handset.js") return route.fulfill({ body: bundle.outputFiles[0].text, contentType: "text/javascript" })
      if (!/^\/[a-z-]+\.(css|html)$/.test(path)) return route.abort()
      return route.fulfill({ path: "web" + path })
    })
    await page.goto("https://appassets.androidplatform.net/handset.html", { waitUntil: "domcontentloaded", timeout: 20000 })
    if(process.env.HANDSET_PROJECTION){
      const {projection}=await import("./projection.mjs")
      await projection(page,process.env.HANDSET_PROJECTION)
      assert.deepEqual(errors,[])
      break
    }
    await page.evaluate(write => {
      const channel = new MessageChannel()
      window.requests = []
      let manager={address:"",done:false}
      const cards=["meadow/6dab73c2","harbor/f3439eba"].map(node=>({name:"青禾",invite:{inviter:{node},expiresAt:new Date(Date.now()+84000000).toISOString()},signature:"fixture"}))
      const board={status:"ready",cards},inbox=[],thread=[]
      const jobs={Key:"0",Self:"local11117777",Jobs:{}}
      window.people=(d)=>{
        const {op}=d
        if(op==="show")board.public={...cards[0],name:d.text}
        if(op==="hide")delete board.public
        if(op==="code")board.private={code:"CT1-local-test-only",card:cards[0]}
        if(op==="revoke")delete board.private
        if(op==="lookup")return cards[1]
        if(op==="add"){
          inbox.push({node:d.payload.invite.inviter.node,name:"青禾",online:true,epoch:"epoch1",route:"direct",version:1,sample:{at:Date.now(),directMs:23,relayMs:57}})
          return true
        }
        if(op==="diagnostics")return {pathTrials:13,interactiveRelays:5}
        if(op==="inbox")return inbox
        if(op==="history")return {items:thread,version:inbox[0].version,before:0}
        if(op==="send"){
          inbox[0].version++
          thread.push({id:d.key,text:d.text,at:Date.now(),mine:true,attachments:[{id:d.key+".0",name:"文档.xlsx",bytes:300}]})
          return true
        }
        if(op==="delegate"){
          jobs.Jobs["1"]={Spec:{ID:"1",Round:1,Goal:d.text,Mode:"simple",Origin:d.node,Parties:[{Peer:d.peer}]},Phase:"done",Files:[{Name:"回执.md",Hash:"f".repeat(64),Size:12}],Versions:[{Name:"上轮.md",Hash:"c".repeat(64),Size:9}],Notes:["补充一","补充二"],NoteBy:{1:"former"},Answer:"核对完成",Updated:Date.now(),Reports:[{Graph:[{Name:"本地处理"}]}]}
          return "1"
        }
        if(op==="jobs")return jobs
        if(op==="jobFile")return {sha256:d.digest,text:"回执内容",bytes:12}
        return board
      }
      window.evict=()=>{manager={done:false,address:"192.0.2.1",profile:"after",lastChange:"此设备已被移出子网。"};channel.port1.postMessage("resume")}
      const view = {
        studio: true, entry: [{ id: "b", name: "星舟" }],
        tasks: [{ id: "t", project: true, title: "测试工程", kind: "计划", phase: "已完成", answer: "核对成功", updated: Date.now() }],
      }
      const status = { done: true, network: "测试子网", device: "测试手机", studio: true, write, devices: {local:{id:"local",name:"测试手机",online:true}, a: { id: "a", name: "北辰", online: true } }, view }
      window.activeTask=()=>{
        view.tasks=[{id:"turn",title:"核对清单",kind:"计划",phase:"进行中",revision:8,steps:[{id:"s",name:"比对",identity:"pc",state:"uncertain",status:"未知",deps:[]}]}]
        status.identities={pc:"a"}
        status.plans={turn:{phase:"running",paused:false,control:true,coordinator:"pc",term:3,revision:8,deadline:0,pinned:{s:true}}}
      }
      channel.port1.onmessage = event => {
        const req = JSON.parse(event.data)
        window.requests.push(req)
        let value = status
        if(req.action==="model"){
          if(req.data.op==="apply"){
            const {key,...visible}=req.data.config
            status.model=visible;value=visible
          }else if(req.data.op==="check")value="连接正常"
        }
        if(req.action==="detail")value={task:{...view.tasks[0],answer:"完整内容"},state:status.plans.turn,events:["回执读取中"]}
        if(["pause","resume","stop"].includes(req.action)){
          status.plans.turn.paused=req.action==="pause"
          if(req.action==="stop")status.plans.turn.phase="cancelled"
          value=true
        }
        if(req.action==="pick"){
          const photo=req.data.kind==="photo"
          value=[{device:req.data.device,id:photo?"a".repeat(32):"b".repeat(32),bytes:300,name:photo?"图片.jpg":"文档.xlsx",image:photo}]
        }
        if(req.action==="send"&&req.data.files){
          if(!window.failed){window.failed=true;channel.port1.postMessage(JSON.stringify({id:req.id,error:"模拟回执断开"}));return}
          status.media={test:[{id:req.data.files[0],bytes:300,name:"图片.jpg",image:true}]}
          view.messages=[{role:"user",text:"附图",id:"test",at:Date.now()}]
        }
        if(req.action==="previewLocal")value={text:"<script>安全预览</script>",images:[]}
        if(req.action==="discover")value=[{id:"other",name:"云服务器",via:"北辰"}]
        if(req.action==="entries")value=view.entry
        if(req.action==="people")value=window.people(req.data)
        if(req.action==="pick"&&req.data.device==="qr")value=[window.qr]
        if(req.action==="saveContactFile")value=true
        if(req.action==="status"&&req.data.device==="a")value={...status,view:{...view,messages:[{role:"user",text:"电脑消息"}]}}
        if (req.action === "status"&&!manager.done) value={setupRequired:true}
        if (req.action === "init") value = manager
        if (req.action === "setup") {
          const { op, address, name, code } = req.data
          if (op === "register" && address === "192.0.2.1" && code === "LH1-test") {
            value = { address, done: false }
          } else if (op === "join" && code === "NET1-test" || op === "create" && name === "测试子网") {
            value = { address: "192.0.2.1", mode: op, network: "测试子网", offer: op === "create" ? "NET1-test" : "" }
          } else if(op==="finish"&&name==="测试手机"){
            manager=value={done:true,address:"192.0.2.1",device:name,network:"测试子网",node:"local11117777",active:2,shares:1,
              members:["a11111111","b22222222"].map((Node,i)=>({Node,Name:"北辰",Pin:"pin-"+i,Online:!i,Leader:!i}))}
          } else if(op==="remove"){
            manager.members=manager.members.filter(m=>m.Node!==req.data.peer)
            value=manager
          } else if(op==="renew"){
            manager.offer="NET1-demo-reusable-24h"
            value=manager
          } else if(op==="switch"){
            if(code==="NET1-wait")manager={done:false,pending:true,profile:"waiting",network:"新子网",address:"192.0.2.1",draft:{name:"测试手机"}}
            channel.port1.postMessage(JSON.stringify({id:req.id,error:"验证未完成"}))
            return
          } else if(op==="back"){
            manager=value={done:false,profile:"different",address:"192.0.2.1"}
          } else throw Error("unexpected setup")
        }
        channel.port1.postMessage(JSON.stringify({ id: req.id, value }))
      }
      window.postMessage("studio", "*", [channel.port2])
      channel.port1.postMessage("resume")
    }, write)
    await page.fill("#address", "192.0.2.1")
    await page.fill("#ticket", "LH1-test")
    assert.equal(await page.locator("#pin").count(), 0)
    assert.equal(await page.locator("#change").isVisible(), false)
    await page.click("#next")
    await page.locator("#code").waitFor()
    if (write) {
      await page.fill("#code", "NET1-test")
    } else {
      await page.click("#create")
      await page.fill("#networkName", "测试子网")
    }
    await page.click("#next")
    await page.fill("#handsetName", "测试手机")
    assert.equal(await page.locator("#offerBox").isVisible(), !write)
    assert.equal(await page.evaluate(() => document.body.scrollWidth <= innerWidth), true)
    await page.click("#next")
    await page.locator("#threadTitle").getByText("手机 Rhyax").waitFor()
    assert.equal(await page.locator("#device").innerText(),"本机 · 测试手机")
    await page.click("#device")
    await page.locator("#indirect").getByText("云服务器").waitFor()
    await page.click('[data-ui="choose"][data-value="a"]')
    await page.locator("#threadTitle").getByText("北辰").waitFor()
    await page.getByText("电脑消息").waitFor()
    if(write)await page.fill("#compose","电脑草稿")
    await page.click("#device")
    await page.click('[data-ui="choose"][data-value="local"]')
    await page.locator("#threadTitle").getByText("手机 Rhyax").waitFor()
    assert.equal(await page.getByText("电脑消息").count(),0)
    if(write){
      assert.equal(await page.inputValue("#compose"),"")
      await page.fill("#compose","手机草稿")
      await page.click("#messages .phoneStart")
      await page.click('[data-service="OpenAI"]')
      assert.equal(await page.inputValue("#apiBase"),"https://api.openai.com/v1")
      assert.equal(await page.locator('[data-protocol="responses"]').getAttribute("aria-pressed"),"true")
      await page.fill("#apiKey","offline")
      await page.click("#checkModel")
      await page.getByText("连接正常").waitFor()
      assert.ok(await page.locator("#sheet").evaluate(e=>e.scrollWidth<=e.clientWidth+1))
      await page.click('#phoneModel button[type="submit"]')
      await page.locator("#sheet").waitFor({state:"hidden"})
      await page.click("#threadTitle .phoneEdit")
      assert.equal(await page.inputValue("#apiKey"),"")
      await page.click('[data-ui="close"]')
      assert.equal(await page.inputValue("#compose"),"手机草稿")
      await page.click("#device")
      await page.click('[data-ui="choose"][data-value="a"]')
      await page.getByText("电脑消息").waitFor()
      assert.equal(await page.inputValue("#compose"),"电脑草稿")
      await page.click("#device")
      await page.click('[data-ui="choose"][data-value="local"]')
      await page.locator("#threadTitle").getByText("手机 Rhyax").waitFor()
      assert.equal(await page.inputValue("#compose"),"手机草稿")
    }
    await page.locator("#composer").waitFor({state:write?"visible":"hidden"})
    assert.equal(await page.locator("#composer").isVisible(), write)
    assert.deepEqual(await page.evaluate(() => window.requests.filter(x => x.action === "setup").map(x => x.data.op)), ["register", write ? "join" : "create", "finish"])
    if (write) {
      await page.click("#photo")
      await page.click("#filePick")
      await page.locator("#draftFiles").getByText("文档.xlsx").waitFor()
      for(const width of [320,360,396]){
        await page.setViewportSize({width,height:800})
        assert.ok(await page.locator("#composer .actions").evaluate(e=>e.scrollWidth<=e.clientWidth+1))
        for(const id of ["photo","filePick","send","mode"]){
          assert.ok(await page.locator("#"+id).isVisible())
          assert.ok(await page.locator("#"+id+" svg").count()>0)
        }
      }
      if(process.env.HANDSET_SHOTS){
        await page.locator("#toast").waitFor({state:"hidden"})
        await page.screenshot({path:process.env.HANDSET_SHOTS+"/attachments.png"})
      }
      await page.click("#device")
      await page.click('[data-ui="choose"][data-value="a"]')
      await page.getByText("电脑消息").waitFor()
      assert.equal(await page.locator("#draftFiles").isVisible(),false)
      await page.click("#device")
      await page.click('[data-ui="choose"][data-value="local"]')
      await page.locator("#draftFiles").getByText("图片.jpg").waitFor()
      await page.click('[aria-label="移除 文档.xlsx"]')
      await page.fill("#compose","")
      await page.click("#send")
      await page.getByText("模拟回执断开").waitFor()
      await page.locator("#draftFiles").getByText("图片.jpg").waitFor()
      await page.click("#send")
      await page.click('[data-ui="showMedia"]')
      await page.getByText("<script>安全预览</script>").waitFor()
      await page.click('[data-ui="close"]')
      const sends=await page.evaluate(()=>window.requests.filter(r=>r.action==="send").map(r=>r.data))
      assert.deepEqual(sends[0],sends[1])
      assert.deepEqual(sends[1].files,["a".repeat(32)])
      assert.equal(sends[1].device,"local")
      assert.equal(await page.locator("#draftFiles").isVisible(),false)
      console.log("PASS picker, remove, draft isolation, attachment-only, retry idempotency, safe preview")
      for (const mode of ["device", "plan", "swarm", "project"]) {
        const text = "核对记录 " + mode
        const action = mode === "device" ? "send" : "start"
        await page.fill("#compose", text)
        await page.click("#mode")
        if(mode==="swarm")await page.click('[data-ui="swarmPicker"]')
        await page.click(mode === "swarm" ? '[data-ui="swarmEntry"]' : '[data-ui="modeSet"][data-value="' + mode + '"]')
        await page.click("#send")
        await page.waitForFunction(text => window.requests.some(r => r.data.text === text), text)
        const req = await page.evaluate(text => window.requests.find(r => r.data.text === text), text)
        assert.equal(req.action, action)
        assert.equal(req.data.device, "local")
        assert.equal(req.data.kind, action === "start" ? mode : undefined)
        assert.equal(req.data.peer, mode === "swarm" ? "b" : undefined)
        if (action === "start") await page.locator("#work").waitFor()
        await page.click('#handNav [data-value="chat"]')
      }
      await page.click("#mode")
      await page.click('[data-ui="projects"]')
    } else {
      await page.click('#handNav [data-value="tasks"]')
    }
    await page.locator('[data-ui="task"]').getByText("测试工程").click()
    await page.getByText("核对成功").waitFor()
    assert.equal(await page.locator('#pick,[data-ui="edit"],[data-ui="command"],[data-ui="adopt"],[data-ui="stop"]').count(), 0)
    const ops = await page.evaluate(() => window.requests.map(r => r.action).filter(a => !["init", "status", "setup","model","discover","entries","previewLocal","pick","discard"].includes(a)))
    assert.deepEqual(ops, write ? ["send","send","send", "start", "start", "start"] : [])
    assert.equal(await page.evaluate(() => document.body.scrollWidth <= innerWidth), true)
    if(write){
      await page.evaluate(()=>window.activeTask())
      await page.click('#handNav [data-value="chat"]')
      await page.click('#planPeek [data-ui="task"]')
      await page.getByText("完整内容").waitFor()
      await page.getByText("不限时",{exact:false}).waitFor()
      await page.locator(".stepDetail").getByText("等待核实回执 · 已指定设备",{exact:false}).waitFor()
      if(process.env.HANDSET_SHOTS){
        await page.locator("#toast").waitFor({state:"hidden"})
        await page.screenshot({path:process.env.HANDSET_SHOTS+"/task.png"})
      }
      await page.click('[data-ui="pause"]')
      await page.click('[data-ui="resume"]')
      await page.click('[data-ui="pause"]',{trial:true})
      await page.click('[data-ui="stop"]')
      await page.click('[data-ui="confirmStop"]')
      await page.getByText("已终止",{exact:true}).waitFor()
      const ops=await page.evaluate(()=>window.requests.filter(r=>["resume","stop","pause"].includes(r.action)))
      assert.deepEqual(ops.map(r=>r.action),["pause","resume","stop"])
      assert.ok(ops.every(({data})=>data.id==="turn"&&data.term===3&&data.revision===8))
      console.log("PASS lifecycle, plan controls, no default deadline, pinned, uncertain and full result")
      const tap=op=>page.click('#userNetwork [data-user="'+op+'"]')
      const snapPeople=async name=>{
        assert.ok(await page.locator("#dmMain").evaluate(n=>n.scrollWidth<=n.clientWidth))
        if(process.env.HANDSET_SHOTS)await page.screenshot({path:process.env.HANDSET_SHOTS+"/"+name+".png"})
      }
      await page.click("#users")
      await page.click("#userNetwork nav [data-user=discover]")
      await page.locator("#dmCards .dmRow").last().waitFor()
      await snapPeople("discover060")
      await page.fill("#dmSearch","f3439eba")
      assert.equal(await page.locator("#dmCards .dmRow").count(),1)
      await page.click("#userNetwork nav [data-user=mine]")
      await tap("show")
      await tap("hide")
      await tap("code")
      await page.waitForSelector("#dmQR")
      await page.evaluate(()=>window.qr=document.querySelector("#dmQR").toDataURL())
      await tap("revoke")
      await page.waitForSelector("#dmQR",{state:"detached"})
      await page.click("#userNetwork nav [data-user=lookup]")
      await page.fill("#dmTicket","NET1-wrong")
      await tap("check")
      await page.locator("#dmNote").getByText(/CT1/).waitFor()
      await tap("scan")
      await page.locator("#dmCards .dmRow").waitFor()
      assert.ok(await page.evaluate(()=>!window.requests.some(r=>r.action==="people"&&r.data.op==="add")))
      await tap("add")
      await page.locator("#dmTimeline").getByText(/这是你们的私聊/).waitFor()
      await page.fill("#dmText","下周的方案请查收。")
      await tap("file")
      await page.locator("#dmFiles").getByText("文档.xlsx").waitFor()
      await tap("send")
      await page.locator("#dmTimeline").getByText("文档.xlsx").waitFor()
      await snapPeople("private060")
      await tap("save")
      await page.getByText("已保存附件").waitFor()
      await tap("label")
      await page.getByText(/路径测量 13/).waitFor()
      await page.getByText(/直连 23 ms/).waitFor()
      await tap("back")
      await tap("delegate")
      await page.fill("#dmGoal","核对方案")
      await tap("assign")
      await page.getByText("核对完成").waitFor()
      const actions=await page.evaluate(()=>window.requests.filter(r=>r.action==="people").map(r=>r.data))
      assert.ok(actions.every(a=>a.node==="local11117777"))
      assert.ok(actions.filter(a=>a.op==="send"||a.op==="delegate").every(a=>a.peer==="harbor/f3439eba"&&a.epoch==="epoch1"))
      assert.equal(actions.filter(a=>a.op==="lookup").length,1)
      await page.setViewportSize({width:320,height:640})
      await snapPeople("delegate080")
      await page.getByText(/原协作者 · 补充二/).waitFor()
      await page.locator('[data-user="job:preview"]').last().click()
      await page.getByText(/回执内容/).waitFor()
      assert.equal((await page.evaluate(()=>window.requests.find(r=>r.data?.op==="jobFile").data)).text,"上轮.md")
      await tap("job:close")
      await tap("job:nextForm")
      await page.locator("[data-edit]").fill("检查上轮文件")
      await tap("job:inherit")
      await page.getByText("✓ 继承上轮资料").waitFor()
      await snapPeople("inherit080")
      console.log("PASS 080 authored notes, historical file binding, next round and unsent draft")
      await tap("back")
      await tap("openJob")
      await tap("job:nextForm")
      assert.equal(await page.locator("[data-edit]").inputValue(),"检查上轮文件")
      await tap("back")
      await page.setViewportSize({width:396,height:851})
      await tap("back")
      await tap("back")
      console.log("PASS 060 lookup, QR image round trip, contact binding, private files and delegate")
    }
    await page.click('#handNav [data-value="more"]')
    if(write){
      await page.click('[data-ui="settings"]')
      await page.locator("#manageNet").waitFor()
      const snap=async name=>{
        await page.waitForTimeout(240)
        assert.ok(await page.evaluate(()=>document.querySelector("#sheet").scrollWidth<=innerWidth))
        if(process.env.HANDSET_SHOTS)await page.screenshot({path:process.env.HANDSET_SHOTS+"/"+name+".png"})
      }
      await snap("members052")
      await page.click('#manageNet [data-value="leave"]')
      await page.getByText("2 项进行中的任务",{exact:false}).waitFor()
      await snap("leave052")
      await page.click('[data-ui="netCancel"]')
      assert.equal(await page.evaluate(()=>window.requests.filter(r=>r.data.op==="leave").length),0)
      await page.click('#manageNet [data-value="b22222222"]')
      await page.click('#changeNetwork [type="submit"]')
      await page.locator("#manageNet").waitFor()
      assert.deepEqual(await page.evaluate(()=>window.requests.find(r=>r.data.op==="remove").data),
        {op:"remove",device:"local11117777",peer:"b22222222",pin:"pin-1"})
      await page.click('#manageNet [data-value="renew"]')
      await page.click('#changeNetwork [type="submit"]')
      await page.locator("#netCode").waitFor()
      await page.click('#manageNet [data-value="switch"]')
      await page.fill("#newTicket","NET1-invalid")
      await page.click('#changeNetwork [type="submit"]')
      await page.locator("#netMessage").getByText("验证未完成").waitFor()
      assert.equal(await page.inputValue("#newTicket"),"NET1-invalid")
      await page.fill("#newTicket","NET1-wait")
      await page.click('#changeNetwork [type="submit"]')
      await page.getByText("等待入网回执",{exact:true}).waitFor()
      await page.click("#change")
      await page.click('#changeNetwork [type="submit"]')
      await page.locator("#code").waitFor()
      await page.fill("#code","NET1-test")
      await page.click("#next")
      await page.fill("#handsetName","测试手机")
      await page.click("#next")
      await page.locator("#threadTitle").getByText("手机 Rhyax").waitFor()
      console.log("PASS 052 cancel, full identity and pin on duplicate names, renew, invalid and committed pending switch, abandon, rejoin")
      await page.click('#handNav [data-value="more"]')
      await page.click('[data-ui="settings"]')
      await page.locator("#manageNet").waitFor()
    }
    await page.evaluate(()=>window.evict())
    await page.getByText("此设备已被移出子网。").waitFor()
    assert.ok(await page.locator("#connection").evaluate(e=>e.clientWidth>=document.getElementById("onboard").clientWidth-1))
    assert.equal(await page.locator("#sheet").isVisible(),false)
    assert.equal(await page.locator("#shell").isVisible(),false)
    assert.equal(await page.locator("#messages").innerText(),"")
    assert.equal(await page.locator("#code").isVisible(),true)
    if(write&&process.env.HANDSET_SHOTS)await page.screenshot({path:process.env.HANDSET_SHOTS+"/removed052.png"})
    console.log("PASS passive removal from "+(write?"management":"workbench"))
    assert.deepEqual(errors, [])
    await page.close()
    console.log("PASS Android", write ? "chat, plan, swarm and project results" : "browse only")
  }
} finally {
  await browser.close()
}
