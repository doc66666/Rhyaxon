// Exercise the production renderer with deterministic snapshots. The station
// suite separately covers real mesh receipts, permissions and steering.
import assert from "node:assert/strict"
import { resolve } from "node:path"

export async function checkTaskMap(browser, node, root) {
  const base = await node("harbor")
  const snapshot = await base.flows()
  const stamp = Date.now()
  snapshot.resources.displayName = "北辰"
  const choice = ["北辰","云仓","长桥","星舟","远山"]
  const plan = (id, goal, steps, updated) => ({
    id, goal, updated, phase:"running", round:1, revision:1, coordinator:snapshot.node,
    steps:steps.map(([id,n,,depends])=>({id,node:"lab/"+["harbor","archive","worker","book","render"][n],depends,check:goal})),
    assignments:Object.fromEntries(steps.map(([id,n])=>[id,{name:choice[n],version:1}])),
    state:Object.fromEntries(steps.map(([id,,state])=>[id,state])),
    partial:{}, events:[], answer:""
  })
  const order = plan("demo-plan","汇总华东三家门店的生鲜日结",[
    ["整理订单",0,"completed",[]],["核对库存",1,"completed",["整理订单"]],
    ["计算运费",2,"running",["整理订单"]],["核对退款",3,"completed",["整理订单"]],
    ["汇总成本",4,"waiting",["核对库存","计算运费","核对退款"]],
    ["生成报表",0,"queued",["汇总成本"]],["差额复核",3,"queued",["汇总成本"]],
    ["交付日结",0,"queued",["生成报表","差额复核"]]
  ],stamp)
  Object.assign(order,{round:2,revision:2,required:{"计算运费":2},applied:{"计算运费":1},
    changes:[{revision:2,action:"delivery",text:"列出汇总差异",affected:null},
      {revision:2,action:"redo",text:"重算运费",affected:["计算运费"]}],
    takeovers:[{step:"计算运费",from:"lab/edge",to:"lab/worker",at:stamp,revision:2,reason:"望潮断开，长桥接手"}]})
  const swarm = plan("demo-swarm","核对冷链仓库温度异常",[
    ["1",0,"completed",[]],["1.h",1,"completed",["1"]],
    ["1.h.1",2,"running",["1.h"]],["1.h.2",4,"running",["1.h"]]
  ],stamp-1000)
  swarm.swarm = true
  snapshot.plans = [order,swarm]
  const joint = {
    Spec:{ID:"demo-joint",Origin:snapshot.node,Mode:"joint",Project:true,Round:2,Goal:"联合编制台风过境后的港区复运方案",Parties:[
      {Peer:snapshot.node,Role:"整理航线",Depends:[]},
      {Peer:"远港/pc",Role:"核对泊位",Depends:[0]},
      {Peer:"南岸/pc",Role:"查询水位",Depends:[0]},
      {Peer:"岛桥/pc",Role:"安排复运",Depends:[1,2]}
    ]},
    Phase:"running",Reports:["done","running","running","bound"].map(State=>({State})),
    Updated:stamp-2000,Build:{Missing:{2:stamp},Moves:[]},Child:""
  }
  const direct = {
    Spec:{ID:"demo-one",Origin:"海岬/pc",Mode:"simple",Round:1,Goal:"复查冷链温度异常",Parties:[{Peer:snapshot.node}]},
    Phase:"running",Reports:[{State:"running",Progress:{Steps:4,Active:2,Done:2}}],Updated:stamp-3000,Child:""
  }
  let version = 1
  const errors = []
  const page = await browser.newPage({viewport:{width:1440,height:900}})
  page.setDefaultTimeout(8500)
  page.on("pageerror",err=>{errors.push(err.message);console.error(err.message)})
  await page.route("**/api/flows",r=>r.fulfill({json:snapshot}))
  await page.route("**/api/station",route=>{
    const body=route.request().postDataJSON()
    if(body.op!=="coop.list")return route.continue()
    return route.fulfill({json:body.payload?.Text===String(version) ? false : {
      Key:String(version), Self:snapshot.node, Jobs:{"demo-joint":joint,"demo-one":direct}
    }})
  })
  const graph = page.locator("#miniGraph")
  const choose = text=>page.locator("#taskRail button").filter({hasText:text}).click()
  const count = async n => page.waitForFunction(n=>document.querySelectorAll("#miniGraph .wireMotion.tide + path.conducting").length===n,n)
  const capture = async name=>{
    await page.mouse.move(1,1)
    await page.waitForTimeout(220)
    await page.screenshot({path:resolve(root,"task-"+name+".png")})
  }
  const checkFit = async () => {
    const valid = await graph.evaluate(g=>{
      const rect=g.getBoundingClientRect()
      const boxes=[...g.querySelectorAll(".step")].map(b=>b.getBoundingClientRect())
      return boxes.every((b,i)=>b.left>=rect.left-1 && b.right<=rect.right+1 && b.top>=rect.top-1 &&
        b.bottom<=rect.bottom+1 && boxes.slice(i+1).every(c=>c.left>=b.right || c.top>=b.bottom || c.right<=b.left || c.bottom<=b.top))
    })
    assert.ok(valid,"steps should fit and remain distinct")
  }
  await page.goto(base.url)
  await page.click('#dockTabs [data-value="tasks"]')
  await graph.locator(".step").first().waitFor()
  const history = await page.locator('#planHistory [data-plan="demo-plan"]').textContent()
  assert.match(history,/同步范围\s*仅最终汇总/)
  assert.match(history,/同步范围\s*计算运费/)
  await page.evaluate(()=>document.fonts.ready)
  assert.ok(await page.locator("#dockBody").evaluate(el=>el.clientHeight > innerHeight * 0.7))
  await count(1)
  await capture("plan")
  await checkFit()
  assert.match(await graph.innerText(),/返工中/)
  await choose(swarm.goal)
  await count(2)
  await capture("swarm")
  const strand = graph.locator(".wireMotion.tide").first()
  assert.equal(await strand.locator("path").count(),5)
  assert.equal(await graph.locator(".wireMotion.spark").count(),0)
  const start = await strand.locator("path").last().getAttribute("d")
  await page.waitForFunction(d=>{
    const p=document.querySelector("#miniGraph .wireMotion.tide")?.querySelector("path:last-child")
    return p?.getAttribute("d") && p.getAttribute("d")!==d
  },start)
  await page.emulateMedia({reducedMotion:"reduce"})
  assert.equal(await strand.evaluate(e=>getComputedStyle(e).display),"none")
  assert.equal(await graph.locator(".conducting:visible").count(),2)
  await page.emulateMedia({reducedMotion:"no-preference"})
  await page.click("#motion")
  assert.equal(await graph.locator(".wireMotion:visible").count(),0)
  await page.click("#motion")
  swarm.paused=true
  swarm.updated++
  await count(0)
  assert.match(await graph.innerText(),/已暂停/)
  swarm.paused=false
  swarm.steps.push({id:"1.h.r",node:snapshot.node,depends:["1.h.1","1.h.2"],check:"核对测温记录"})
  Object.assign(swarm.state,{"1.h.1":"completed","1.h.2":"completed","1.h.r":"running"})
  swarm.updated++
  await graph.locator(".step").filter({hasText:"汇合处理"}).waitFor()
  await count(2)
  await capture("join")
  await graph.locator(".step").filter({hasText:"汇合处理"}).click()
  await page.locator("#handoff").filter({hasText:"核对测温记录"}).waitFor()
  assert.equal(await page.locator("#diagram .wireMotion.tide").count(),2)
  await page.click("#closeStation")
  await choose(joint.Spec.Goal)
  await count(1)
  await capture("joint")
  assert.match(await graph.innerText(),/连接中断/)
  await graph.locator(".step").filter({hasText:"远港"}).click()
  await page.locator('#coMain [aria-current="step"][data-slot="1"]').waitFor()
  await page.click('#coMain [data-co="graph"]')
  joint.Build.Missing={}
  version++
  joint.Updated++
  await count(2)
  joint.Paused=true
  version++
  joint.Updated++
  await count(0)
  await choose(direct.Spec.Goal)
  await count(1)
  assert.match(await graph.innerText(),/2 项并行/)
  assert.equal(await graph.locator(".subnetPoint").count(),2)
  await capture("delegate")
  await graph.locator('[aria-label="放大"]').click()
  assert.notEqual(await graph.locator('[aria-label="适应画布"]').innerText(),"100%")
  const box=await graph.boundingBox()
  const before = await graph.locator(".graph").evaluate(e=>e.style.transform)
  await page.mouse.move(box.x+50,box.y+50)
  await page.mouse.down()
  await page.mouse.move(box.x+90,box.y+70,{steps:4})
  await page.mouse.up()
  assert.notEqual(before,await graph.locator(".graph").evaluate(e=>e.style.transform))
  await graph.locator('[aria-label="适应画布"]').click()
  await checkFit()
  direct.Child=swarm.id
  swarm.parent=direct.Spec.ID
  direct.Updated++
  version++
  await page.locator("#taskHeader button").filter({hasText:"本子网执行"}).click()
  await graph.locator(".step").filter({hasText:"汇合处理"}).waitFor()
  await page.locator("#taskHeader button").filter({hasText:"全局协作"}).click()
  await count(1)
  direct.Phase="done"
  delete direct.Reports[0].Progress
  direct.Reports[0].State="done"
  direct.Updated++
  version++
  await count(0)
  await choose(order.goal)
  for (const [width,height] of [[1024,768],[390,844],[320,680]]) {
    await page.setViewportSize({width,height})
    if (width<=390) await page.locator('#handNav [data-value="tasks"]').click()
    await capture(String(width))
    await checkFit()
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth))
  }
  assert.deepEqual(errors,[])
  await page.close()
  console.log("OK task map: travelling waves, swarm fork/join, subnet loss, pause, recovery, handoff, zoom and mobile",root)
}
