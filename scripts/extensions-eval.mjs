import { answerNext } from "./decision.mjs"
// A deterministic local model asks the real worker to invoke both extensions.
// The application and MCP transport under test never see a mocked station API.
import assert from "node:assert/strict"
import {writeFile} from "node:fs/promises"
import {resolve} from "node:path"

const trigger="潮汐联调验收"
let verified=false
export async function extensionReply(req){
  if(req.method!=="POST")return
  let bytes=""
  req.setEncoding("utf8")
  for await(const part of req)bytes+=part
  if(!bytes.includes(trigger)&&!bytes.includes("验证回声服务"))return
  const {tools=[],messages=[]}=JSON.parse(bytes)
  const names=tools.map(t=>t.function.name)
  if(!names.includes("load_skill"))return
  const replies=messages.filter(m=>m.role==="tool")
  const message={role:"assistant",content:""}
  if(bytes.includes("验证回声服务")&&names.includes("mcp__examples__echo")){
    assert(!names.some(n=>n.startsWith("mcp__harbor__")))
    const echo=replies.find(m=>m.tool_call_id==="npm_echo")
    if(!echo){
      message.tool_calls=[{id:"npm_echo",type:"function",function:{name:"mcp__examples__echo",arguments:JSON.stringify({message:"TIDE-ECHO-673"})}}]
    }else{
      assert(JSON.stringify(echo).includes("TIDE-ECHO-673"))
      message.content="第三方回声工具通过"
    }
  }else if(!replies.length){
    assert(names.includes("mcp__harbor__read_tide"))
    assert(!names.includes("mcp__harbor__remove_record"))
    message.tool_calls=[["load_skill",{id:"harbor-audit"}],["mcp__harbor__read_tide",{}]]
      .map(([name,args],i)=>({type:"function",id:"ext"+i,function:{name,arguments:JSON.stringify(args)}}))
  }else{
    const evidence=JSON.stringify(replies)
    verified=evidence.includes("基准面 D17")&&evidence.includes("3.76 m")
    message.content=verified?"联调通过，东港站水位 3.76 m。":"未读取到完整结果"
  }
  return {choices:[{message}]}
}

export async function checkExtensions(page,root,start,stop,manifest){
  const desktop={width:1440,height:900},mobile={width:390,height:844}
  const click=sel=>page.locator(sel).first().click()
  const sub=i=>click('.hubTabs [data-value="'+i+'"]')
  const nav=async i=>{
    await click('#centerNav [data-value=abilities]')
    await sub(i)
  }
  const button=op=>click('[data-ext="'+op+'"]')
  const snap=async (name,phone=false)=>{
    await page.mouse.move(1,1)
    await page.waitForTimeout(350)
    assert(await page.evaluate(()=>["body","#dockBody",".hub",".extEditor",".extMain"].every(sel=>{
      const el=document.querySelector(sel)
      return !el||el.scrollWidth<=el.clientWidth+2
    })),name+" overflows")
    await page.screenshot({path:resolve(root,name+(phone?"-phone":"")+".png")})
  }
  const pair=async name=>{
    await snap(name)
    await page.setViewportSize(mobile)
    await snap(name,true)
    await page.setViewportSize(desktop)
  }
  async function detail(name,section){
    await page.waitForTimeout(1500)
    await snap(name)
    await page.setViewportSize(mobile)
    await click('#handNav [data-value="more"]')
    await click('.handMenu [data-value="abilities"]')
    await sub(section)
    if(section===1)await click('.hubChoice[data-value=harbor]')
    else await page.locator(".hubSkill").filter({hasText:"harbor-audit"}).waitFor()
    await snap(name,true)
    await page.setViewportSize(desktop)
    await nav(section)
  }
  const done=async()=>{
    await page.waitForSelector(".extEditor .extError,.extEditor:not([open])",{state:"attached",timeout:400}).catch(()=>{})
    await page.locator(".extEditor").waitFor({state:"detached",timeout:12000})
  }
  const scan=async()=>{
    assert.equal(await page.locator("#extTrust").count(),0)
    await button("scan")
    await page.locator("#extSearch, .extError").first().waitFor({timeout:145000})
    assert.equal(await page.locator(".extError").allTextContents().then(a=>a.join("")),"")
  }
  await writeFile(resolve(root,"harbor.mjs"),`
    import {createInterface} from "node:readline"
    for await(const line of createInterface({input:process.stdin})){
      const {id,method,params}=JSON.parse(line)
      if(id===undefined)continue
      const result=method==="initialize"
        ? {protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:"harbor",version:"1"}}
        : method==="tools/list"
          ? {tools:[["read_tide","按站点读取最新潮位和采样时间。"],["list_stations","列出当前可用的沿岸观测站。"],["remove_record","移除指定的观测记录。"]].map(([name,description])=>({name,description,inputSchema:{type:"object",properties:{}}}))}
          : method==="tools/call"&&params.name==="read_tide" ? {content:[{type:"text",text:"东港站 3.76 m"}]}:{}
      console.log(JSON.stringify({jsonrpc:"2.0",id,result}))
    }
  `)
  await page.setViewportSize(desktop)
  await nav(1)
  await click('[data-ui=hubInstall]')
  await click('[data-mode=stdio]')
  for(const [id,v] of [["Id","harbor"],["Address",process.execPath],["Dir",root],["Args","harbor.mjs"]])await page.fill("#ext"+id,v)
  await scan()
  await page.check("#use0")
  await page.check("#use1")
  await page.locator(".extTool summary").first().click()
  assert.ok(await page.isChecked("#grant0"))
  await page.locator(".extTool summary").first().click()
  await pair("discover")
  await button("save")
  await done()
  await nav(1)
  await click('.hubChoice[data-value=harbor]')
  await page.locator(".hubFocus").filter({hasText:"read_tide"}).waitFor()
  await sub(3)
  await page.locator(".hubSkill").filter({hasText:"mcp.harbor.read_tide"}).first().waitFor()
  await sub(1)
  await click('.hubChoice[data-value=harbor]')
  assert(!(await page.locator(".hubFocus").innerText()).includes("remove_record"))
  await detail("services",1)
  await click('.hubChoice[data-value=harbor]')
  await click('[data-ui=hubEdit]')
  await page.locator("#extAddress").waitFor()
  assert.equal(await page.inputValue("#extAddress"),process.execPath)
  await scan()
  assert(await page.isChecked("#use0")&&await page.isChecked("#use1"))
  await page.uncheck("#use1")
  await button("save")
  await done()
  await page.locator(".hubFocus").filter({hasText:"read_tide"}).waitFor()
  assert(!(await page.locator(".hubFocus").innerText()).includes("list_stations"))
  await sub(2)
  await click('[data-ui=hubInstall]')
  await page.locator("#extFile").setInputFiles({name:"SKILL.md",mimeType:"text/markdown",buffer:Buffer.from(
    "# 潮位日报复核\n\n对照站点原始观测记录，检查当日潮位和采样间隔。\n\n## 记录要求\n- 统一使用基准面 D17，单位保留到厘米。\n- 单独标注缺测时段，不填补空白。\n- 结论按站点编号排序。")})
  await page.fill("#extId","harbor-audit")
  assert.ok(await page.isChecked("#extDelegated"))
  await page.check("#extShare")
  await pair("skill")
  await page.setViewportSize(mobile)
  await button("save")
  await done()
  await page.setViewportSize(desktop)
  await nav(2)
  const row=page.locator(".hubSkill").filter({hasText:"harbor-audit"})
  await row.waitFor()
  await detail("skills",2)
  await row.locator("[data-ui=hubEdit]").click()
  await page.locator("#extBody").waitFor()
  assert((await page.inputValue("#extBody")).includes("D17"))
  await page.fill("#extBody","# 潮位日报复核\n基准面 D17，保留原始时间。")
  await button("save")
  await done()
  await row.getByText(/子网可用/).waitFor()
  await row.locator("[data-ui=hubToggle]").click()
  await row.getByText(/已停用/).waitFor()
  await sub(1)
  await click('.hubChoice[data-value=harbor]')
  await click('[data-ui=hubToggle]')
  await page.locator(".hubFocus").getByText("已暂停",{exact:true}).waitFor()
  await stop()
  const restart=await start("扩展恢复",["-extensions",manifest])
  await page.goto(restart.url)
  await page.locator("#connection").filter({hasText:"本机在线"}).waitFor()
  if(await page.locator("#station[open]").count())await click("#closeStation")
  await nav(1)
  await click('.hubChoice[data-value=harbor]')
  await page.locator(".hubFocus").getByText("已暂停",{exact:true}).waitFor()
  await click('[data-ui=hubToggle]')
  await page.locator(".hubFocus").getByText("在线",{exact:true}).waitFor()
  await sub(2)
  await row.getByText(/已停用/).waitFor()
  await row.locator("[data-ui=hubToggle]").click()
  await row.getByText(/子网可用/).waitFor()
  await click("[data-ui=leaveMap]")
  await page.fill("#input","请从零自主开发一个多模块 Go 项目，"+trigger+"，核对东港站记录。")
  await click("#send")
  await page.locator("#messages .md").filter({hasText:"联调通过"}).waitFor({timeout:20000})
  assert(verified)
  console.log("OK installed tool and skill reached a real worker and returned both receipts after restart")
  await nav(2)
  for(const [i,sel] of [[2,row],[1,page.locator(".hubFocus")]]){
    await sub(i)
    if(i===1)await click('.hubChoice[data-value=harbor]')
    await answerNext(page)
    await sel.locator("[data-ui=hubRemove]").click()
    await page.locator(i===2?".hubSkill":".hubChoice").filter({hasText:"harbor"}).waitFor({state:"detached"})
  }
  if(process.env.RHYAX_TEST_NPM){
    await click('[data-ui=hubInstall]')
    await page.fill("#extId","examples")
    await page.fill("#extAddress",process.env.RHYAX_TEST_NPM)
    await page.locator("#extAddress").blur()
    await pair("install")
    await scan()
    const tool=page.locator(".extTool").filter({hasText:/^\s*echo/i}).first()
    await tool.locator("input[type=checkbox]").first().check()
    await snap("npm-discovery")
    await button("save")
    await done()
    await nav(1)
    await click('.hubChoice[data-value=examples]')
    await page.locator(".hubFocus").getByText("在线",{exact:true}).waitFor()
    await click("[data-ui=leaveMap]")
    await page.fill("#input","请从零自主开发一个多模块 Go 项目，验证回声服务。")
    await click("#send")
    await page.locator("#messages .md").filter({hasText:"第三方回声工具通过"}).waitFor({timeout:20000})
    await nav(1)
    await click('.hubChoice[data-value=examples]')
    console.log("OK installed npm package, filtered allowlist and worker tool receipt",process.env.RHYAX_TEST_NPM)
    await answerNext(page)
    await click('[data-ui=hubRemove]')
    await page.locator('.hubChoice[data-value=examples]').waitFor({state:"detached"})
  }
}
