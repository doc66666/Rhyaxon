// Three independent loopback stations using real pairings and method RPCs.
// No model prompts, host workbench grant or GPU access needed.
import assert from "node:assert/strict"
import { resolve } from "node:path"
import { answerNext } from "./decision.mjs"

export async function enrollDevice(home,client){
    const invitation=await home.post({op:"inviteOwn"})
    const member=await client.post({mode:"join",invitation},"/api/enroll")
    // The current client delivers the acceptance automatically. Do not replay
    // an already consumed receipt. Verify the actual peer before continuing.
    if(member.acceptance && !(await home.post({op:"network"})).peers?.some(p=>p.node===member.node)){
      try { await home.post({op:"complete",payload:member.acceptance}) }
      catch(err){if(!(await home.post({op:"network"})).peers?.some(p=>p.node===member.node))throw err}
    }
    for(let i=0;i<100;i++){
      if((await home.post({op:"network"})).peers?.some(p=>p.node===member.node))return member
      await new Promise(resolve=>setTimeout(resolve,100))
    }
    assert.fail("device did not complete pairing")
  }

export async function checkKnowledge(browser, node, root) {
  const home=await node("author","auto")
  const viewer=await node("reviewer","auto")
  const spare=await node("spare","auto")
  const pages=[],errors=[]
  const account = await home.post({mode:"create"},"/api/enroll")
  const recipient=(await enrollDevice(home,viewer)).node
  await enrollDevice(home,spare)
  for(const [client,name] of [[home,"实验工作站"],[viewer,"审核设备"],[spare,"备用设备"]]) {
    const {scan,draft}=await client.post({op:"profile.review"})
    await client.post({op:"profile.save",payload:{scan,draft:{...draft,name}}})
  }
  await Promise.all([home,viewer,spare].map(client=>client.post({op:"methods.refresh"})))
  const open=async(client,viewport)=>{
    const page=await browser.newPage({viewport,hasTouch:viewport.width<650})
    pages.push(page)
    page.setDefaultTimeout(12000)
    page.on("pageerror",err=>errors.push(err.message))
    await page.goto(client.url)
    if(viewport.width<650){
      await page.click('[data-ui="mobile"][data-value="more"]')
      await page.click('.handMenu [data-value="memory"]')
    }else await page.click('#centerNav [data-value="memory"]')
    await page.waitForSelector(".methodShelf")
    return page
  }
  const editor=".methodEditor[open]"
  const row=".methodRows .methodRow"
  const method={title:"实验报告复核",body:"先写结论，再附带 <em>测温原始读数</em> 和讲义版本。"}
  const action=async(page,op,button=editor+" .extPrimary")=>{
    const request=page.waitForResponse(r=>r.url().endsWith("/api/station") && r.request().postDataJSON().op==="methods."+op)
    await page.click(button)
    const r=await request
    if(!r.ok())assert.fail("methods."+op+" "+r.status()+": "+await r.text())
    return r.json()
  }
  const checkSize=async p=>{
    const dims=await p.evaluate(async()=>{
      const d=document.querySelector("dialog.methodEditor[open]")
      await Promise.allSettled(d.getAnimations().map(animation=>animation.finished))
      return {w:innerWidth,h:innerHeight,body:document.body.scrollWidth,
        content:d.scrollWidth,width:d.clientWidth,bottom:d.getBoundingClientRect().bottom}
    })
    assert(dims.body<=dims.w && dims.content<=dims.width && dims.bottom<=dims.h+1,JSON.stringify(dims))
  }
  try {
    const a=await open(home,{width:1366,height:920}),b=await open(viewer,{width:390,height:844})
    await a.click('[data-ui="methodNew"]')
    assert.equal(await a.locator(editor+' input[name="methodPeer"]').count(),2)
    assert(await a.locator(editor+" .extPrimary").isDisabled())
    await action(a,"preferences","[data-pref]")
    await a.fill("#methodName",method.title)
    await a.fill("#methodTags","测温，报告, 测温")
    await a.fill("#methodBody",method.body)
    await a.check('[name="methodPeer"][value="'+recipient+'"]')
    await checkSize(a)
    await a.screenshot({path:resolve(root,"method-publish.png")})
    await action(a,"publish")
    await a.waitForSelector(row)
    assert.equal(await a.locator(".mfEdge").count(),0)
    await action(b,"refresh","[data-ui=hubReload]")
    await b.waitForSelector(row)
    await spare.post({op:"methods.refresh"})
    const first=(await viewer.flows()).desk
    // Same-owner pairing enables the desk and routing, but does not adopt
    // a shared method or make its body available to an unselected peer.
    const author=first.peers.find(p=>p.node===account.node)
    assert(author?.routes && author.allowed)
    assert.equal(first.methods.length,1)
    const [card]=first.methods
    assert.equal(card.source,account.node)
    assert(!card.adopted && !JSON.stringify(first).includes(method.body))
    assert.equal((await spare.flows()).desk.methods?.length??0,0)
    const input={id:card.id,peer:card.source,payload:{version:card.version}}
    await assert.rejects(spare.post({op:"methods.preview",...input}))
    // Inject one unavailable source response. A failed preview grants nothing.
    const unavailable=route=>route.request().postDataJSON()?.op==="methods.preview"
      ? route.fulfill({status:503,body:"unavailable"}) : route.continue()
    await b.route("**/api/station",unavailable)
    await b.click(row)
    await b.locator(".methodBody").filter({hasText:"暂时无法读取正文"}).waitFor()
    assert(await b.locator(editor+" .extPrimary").isDisabled())
    await b.click(editor+" [data-method-close]")
    await b.unroute("**/api/station",unavailable)
    await action(b,"preview",row)
    await b.locator(".methodBody").filter({hasText:method.body}).waitFor()
    assert.equal(await b.locator(".methodBody em").count(),0)
    await checkSize(b)
    await b.screenshot({path:resolve(root,"method-preview.png")})
    await action(b,"adopt")
    await b.locator(row).filter({hasText:"本机已采用"}).waitFor()
    // A horizontal SVG path has zero intrinsic height despite its stroke.
    await b.locator(".mfEdge.adoption").waitFor({state:"attached"})
    await action(a,"refresh","[data-ui=hubReload]")
    await a.locator(".mfEdge.adoption").waitFor({state:"attached"})
    await a.screenshot({path:resolve(root,"method-adopted.png")})
    await b.click(".mfRow")
    await b.click('.mfDetail [data-ui=methodView]')
    await b.locator(".methodBody").filter({hasText:method.body}).waitFor()
    await answerNext(b)
    await action(b,"forget")
    await b.locator(".mfEdge").waitFor({state:"detached"})
    await action(b,"refresh","[data-ui=hubReload]")
    await b.click(row)
    await b.locator(".methodBody").filter({hasText:method.body}).waitFor()
    await action(b,"adopt")
    await b.locator(".mfEdge.adoption").waitFor({state:"attached"})
    // Only the extra browser tab sees the future. No device clock is changed.
    const later=await open(viewer,{width:390,height:844})
    await action(later,"preview",row)
    await later.locator(".methodBody").filter({hasText:method.body}).waitFor()
    await later.clock.setFixedTime(new Date(card.expiresAt+1))
    await later.locator(editor).waitFor({state:"detached"})
    await later.locator(row).waitFor({state:"detached"})
    assert.equal(await later.locator(".mfEdge,.mfRow").count(),0)
    await later.close()
    await b.click(row)
    await b.locator(".methodBody").filter({hasText:method.body}).waitFor()
    await a.click(row)
    await answerNext(a)
    await action(a,"forget")
    await viewer.post({op:"methods.refresh"})
    await b.locator(editor).waitFor({state:"detached"})
    await b.locator(row).waitFor({state:"detached"})
    assert.equal(await b.locator(".mfEdge,.mfRow").count(),0)
    await assert.rejects(viewer.post({op:"methods.preview",...input}))
    const stale=route=>route.fulfill({status:503,body:"unavailable"})
    await b.route("**/api/flows",stale)
    await b.getByText("暂时无法同步群体记忆",{exact:false}).waitFor()
    assert.equal(await b.locator(".methodRow,.mfEdge,.mfRow").count(),0)
    await b.unroute("**/api/flows",stale)
    await b.waitForSelector(".methodShelf")
    await a.click('#centerNav [data-value="devices"]')
    const phone=a.locator(".hubPhone")
    await phone.waitFor()
    assert.equal(await phone.getAttribute("href"),"/mobile")
    assert.equal(await phone.getAttribute("target"),"_blank")
    assert.equal(await phone.getAttribute("rel"),"noreferrer")
    assert.deepEqual(errors,[])
    console.log("OK selective sharing, preview, desktop/mobile adoption, graph, opt-out, withdrawal, expiry, errors and recovery",root)
  } catch(error) {
    for(const [i,page] of pages.entries())await page.screenshot({path:resolve(root,"method-error-"+i+".png")}).catch(()=>{})
    console.error("Failure captures",root,errors)
    throw error
  } finally {
    for(const page of pages)await page.close()
  }
}
