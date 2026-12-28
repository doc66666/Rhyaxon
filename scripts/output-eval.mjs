// Exercise the compiled desktop client, with disposable identity and an offline model fixture.
import {chromium} from "playwright-core"
import {spawn} from "node:child_process"
import {mkdtemp, mkdir, writeFile, readFile} from "node:fs/promises"
import {createServer} from "node:http"
import {once} from "node:events"
import {resolve} from "node:path"
import assert from "node:assert/strict"
const root=await mkdtemp(resolve(".local","output-"))
const binary=resolve(process.argv[2]||".local/clients/windows-amd64/rhyaxon.exe")
const clean={...process.env}
for (const key of Object.keys(clean))if(/^(RHYAX|OPENAI_|DEEPSEEK_)/i.test(key))delete clean[key]
const listen=async server=>{server.listen(0,"127.0.0.1");await once(server,"listening");return server.address().port}
const temporary=createServer()
const port=await listen(temporary)
await new Promise(done=>temporary.close(done))
const url="http://127.0.0.1:"+port
const errors=[]
const outside=resolve(root,"other","notes.json"),external=resolve(root,"other","交付.md")
await mkdir(resolve(root,"other"))
await writeFile(outside,'{"marker":"verified-input"}')
let hold=true,held=0,requests=0,verified=false,steered=false
const fixture=[
 ["read_file",{path:outside}],
 ["write_file",{path:"index.html",text:'<!doctype html><link rel="stylesheet" href="assets/style.css"><h1>DEMO</h1><script src="app.js"></script>'}],
 ["write_file",{path:"assets/style.css",text:"h1{color:rgb(1,2,3)}"}],
 ["write_file",{path:"app.js",text:'document.querySelector("h1").textContent="READY"'}],
 ["write_file",{path:"README.md",text:"# 项目说明"}],
 ["write_file",{path:external,text:"# 文档"}],
 ["edit_file",{path:external,old:"文档",text:"已修改"}],
]
const model=createServer(async(req,res)=>{
 if(req.method==="GET")return res.end('{"data":[]}')
 let raw=""
 for await(const b of req)raw+=b
 const payload=JSON.parse(raw)
 const list=payload.messages, last=list.at(-1)
 const respond=msg=>{
  if(payload.stream){
   res.setHeader("Content-Type","text/event-stream")
   return res.end("data: "+JSON.stringify({choices:[{delta:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]})+"\n\ndata: [DONE]\n\n")
  }
  res.end(JSON.stringify({choices:[{message:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]}))
 }
 const call=(name,args)=>respond({tool_calls:[{index:0,id:"request_"+(++requests),type:"function",function:{name,arguments:JSON.stringify(args)}}]})
 if(payload.tools?.some(t=>t.function?.name==="dispatch"))return call("dispatch",{})
 if(!payload.tools?.some(t=>t.function?.name==="write_file"))return respond({content:"任务完成"})
 if(hold){held++;return}
 if(raw.includes("外部资料标记602"))steered=true
 const results=list.filter(m=>m.role==="tool")
 if(results.length===1 && !verified){
  if(!results[0].content.includes("verified-input"))errors.push(results[0].content)
  else verified=true
 }
 console.log("worker",results.length,String(last.role==="tool"?last.content:"").slice(0,110))
 if(results.length<fixture.length)return call(...fixture[results.length])
 return respond({content:"已完成。项目文件已写入。"})
})
const modelPort=await listen(model)
const dir=resolve(root,"data")
await mkdir(dir)
const proc=spawn(binary,["-state",resolve(dir,"test.json"),"-workspace",dir,"-node","auto","-port",String(port)],{windowsHide:true,env:{...clean,RHYAX_BASE_URL:"http://127.0.0.1:"+modelPort,RHYAX_MODEL:"test"}})
proc.stderr.on("data",d=>process.stderr.write(d))
const browser=await chromium.launch({channel:"chrome",headless:true})
const p=await browser.newPage({viewport:{width:1330,height:840}})
p.on("pageerror",e=>errors.push(e.message))
p.setDefaultTimeout(12000)
console.log(root)
const capture=async name=>{await p.mouse.move(1,1);await p.waitForTimeout(400);await p.screenshot({path:resolve(root,name+".png")})}
const status=async()=> (await fetch(url+"/api/state")).json()
try{
 for(let n=0;n<100;n++){try{if((await fetch(url)).ok)break}catch{}await new Promise(r=>setTimeout(r,100))}
 const join=await fetch(url+"/api/enroll",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({mode:"create"})})
 assert(join.ok)
 await p.addInitScript(()=>{
   const listeners=[]
   window.testBridge=[]
   window.deliver=data=>listeners.forEach(fn=>fn({data}))
   window.chrome??={}
   window.chrome.webview={
     addEventListener:(name,fn)=>listeners.push(fn),
     postMessage:message=>{
       window.testBridge.push(message)
       if(message==="list-viewers")window.deliver({type:"viewers",apps:["code","terminal","cursor","notepad"]})
     },
   }
 })
 await p.goto(url)
 await p.click("#root")
 assert.match(await p.evaluate(()=>window.testBridge.at(-1)),/^choose-workspace:/)
 await p.click("header [data-act=settings]")
 await p.click('#workform [data-act=chooseWorkspace]')
 await p.evaluate(path=>window.deliver({type:"workspace-picked",path}),outside)
 assert.equal(await p.inputValue('#workform input'),outside)
 await p.keyboard.press("Escape")
 await p.click("#execScope")
 assert.equal(await p.locator("#execScope").evaluate(el=>getComputedStyle(el).appearance),"base-select")
 await capture("picker")
 await p.keyboard.press("Escape")

 const send=async q=>{await p.fill("#input",q);await p.click("#send")}
 await send("请帮我创建一个静态网站，写入 index.html、样式表、脚本和说明，并读取 "+outside+" 后交付到 "+external)
 const tab=id=>p.locator('#dockTabs [data-value="'+id+'"]').click()
 await tab("tasks")
 const control=op=>p.locator('#taskHeader [data-act="'+op+'"]')
 await control("pause").waitFor()
 await capture("controls")
 await control("pause").click()
 await control("resume").waitFor()
 await p.click('#taskHeader [data-ui=details]')
 await p.locator('#flowTitle [data-act=resume]').waitFor()
 await p.fill("#note","外部资料标记602，请把文档保存到指定位置。")
 await p.click("#guide")
 await p.waitForFunction(()=>document.getElementById("note").value==="")
 await capture("guide")
 hold=false
 await p.click('#flowTitle [data-act=resume]')
 await p.click('#closeStation')
 await p.waitForFunction(async()=>{const data=await (await fetch("/api/state")).json();return (data.deliveries?.length||0)>=5 && !data.tasks?.length})
 for(let i=0;i<60 && (await readFile(external,"utf8").catch(()=>""))!=="# 已修改";i++)await p.waitForTimeout(150)
 assert.equal(await readFile(external,"utf8"),"# 已修改")
 assert.equal(verified,true)
 assert.equal(steered,true,"first resumed turn did not include the supplemental instruction")
 await tab("results")
 await p.locator(".projectCard").first().waitFor()
 assert.equal(await p.locator(".outputLine").count(),0)
 await capture("project")
 await p.locator(".projectCard").first().click()
 await p.locator(".outputGroup").first().waitFor()
 await capture("tree")
 const rootFolder=p.locator(".folderBar").filter({hasText:dir})
 await rootFolder.click()
 assert.equal(await p.locator(".outputLine").count(),1)
 await rootFolder.click()
 await p.locator(".outputLine").filter({hasText:"README.md"}).locator(".listing").click({button:"right"})
 await p.locator(".fileMenu button").filter({hasText:"在资源管理器中显示"}).click()
 assert.match(await p.evaluate(()=>window.testBridge.at(-1)),/^locate-output:/)
 const open=name=>p.locator(".outputLine").filter({hasText:name}).locator(".fileAction").first().click()
 await open("README.md")
 await p.locator(".paper h1").filter({hasText:"项目说明"}).waitFor()
 assert.equal(await p.locator('[data-preview=width]').count(),0)
 await p.click('[data-preview=openOutput]')
 await p.locator(".fileMenu button").filter({hasText:"打开方式"}).click()
 await p.locator(".fileMenu button").filter({hasText:"Cursor"}).waitFor()
 await capture("apps")
 await p.locator(".fileMenu button").filter({hasText:"Cursor"}).click()
 assert.match(await p.evaluate(()=>window.testBridge.at(-1)),/^open-with:cursor:/)
 await p.locator(".studioTop b").click({button:"right"})
 await capture("menu")
 await p.keyboard.press("Escape")
 assert.equal(await p.locator("#studio").isVisible(),true)
 await p.click(".docTab button[aria-label^=关闭]")
 await p.locator(".outputGroup").first().waitFor()
 await open("index.html")
 const heading=p.frameLocator(".paper iframe").locator("h1")
 await heading.filter({hasText:"READY"}).waitFor()
 assert.equal(await heading.evaluate(el=>getComputedStyle(el).color),"rgb(1, 2, 3)")
 await capture("html")
 await p.click('[data-preview=close]')
 await p.locator(".outputGroup").first().waitFor()
 assert.equal(await p.locator(".outputLine").count(),5)
 await p.click('#dock [data-ui=collapse]')
 hold=true
 await send("再帮我创建一份网站项目文档并写入文件")
 await tab("tasks")
 await control("cancel").click()
 await p.waitForFunction(async()=>!(await (await fetch("/api/state")).json()).tasks?.length)
 assert.deepEqual(errors,[])
 console.log("PASS pause, guide, resume, cancel, external read/write/edit, output groups, Markdown, HTML+JS+CSS and return navigation")
} catch(err){
 await capture("error")
 const st=await status()
 console.log("last",st.messages?.slice(-2).map(m=>m.text?.slice(0,90)),st.tasks?.map(a=>[a.request,a.status,a.approval?.reason]),{held,errors})
 throw err
} finally{await browser.close();proc.kill();model.closeAllConnections();model.close()}
