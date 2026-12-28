// Two clean, disposable clients. Only the first has the approved material.
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { resolve } from "node:path"
import { answerNext } from "./decision.mjs"

export async function pairLab(home,viewer) {
  const first = await home.post({mode:"create"},"/api/enroll")
  const invitation = await home.post({op:"inviteOwn"})
  const other = await viewer.post({mode:"join",invitation},"/api/enroll")
  await home.post({op:"complete",payload:other.acceptance})
  for (const [client,peer,name] of [[home,other.node,"实验工作站"],[viewer,first.node,"复核设备"]]) {
    const {scan,draft} = await client.post({op:"profile.review"})
    await client.post({op:"profile.save",payload:{scan,draft:{...draft,name}}})
    await client.post({op:"desk.allow",peer})
  }
  const a = await home.flows(), b = await viewer.flows()
  assert.notEqual(a.node,b.node)
  assert.equal(a.desk.peers[0].node,b.node)
  assert.equal(b.desk.peers[0].node,a.node)
  console.log("OK own-device enrollment, distinct identities, reciprocal workbench grants")
}

export async function checkLab(browser,home,viewer,root,control) {
  const source = (await home.flows()).node, other = (await viewer.flows()).node
  const rpc = (action,fields={})=>viewer.post({op:"desk.lab",peer:source,payload:{action,...fields}})
  const get = ()=>rpc("status")
  const local = ()=>home.post({op:"lab07.status"})
  const grant = enabled=>home.post({op:enabled?"desk.labAllow":"desk.labRevoke",peer:other})
  const unchanged = await viewer.post({op:"lab07.status"})
  assert.equal(unchanged.ready,false)
  const pages=[], errors=[]
  try {
    for(const c of [home,viewer]) {
      const page=await browser.newPage({viewport:c===home?{width:1366,height:920}:{width:390,height:844}})
      pages.push(page)
      page.setDefaultTimeout(15000)
      page.on("pageerror",e=>errors.push(e.message))
      await page.goto(c.url)
      await page.click("#stationOpen")
      await page.click("#devicesTab")
      await page.click("#labPanel summary")
    }
    const [a,b]=pages
    const see = (page,selector,hasText)=>page.locator(selector).filter({hasText}).first().waitFor()
    await a.click("#reviewStart")
    await see(a,"#reportSummary","S3（20 秒）告警")
    await see(a,"#labRows li","未满连续")
    await see(a,"#labRows li","未满足")
    await see(a,"#labCompare","推断")
    await assert.rejects(get())
    await answerNext(a)
    await a.click("[data-review-grant]")
    await see(a,"[data-review-grant]","撤回接续")
    const initial=await get()
    assert.equal(initial.digest,(await local()).digest)
    assert.ok(initial.version)
    assert.deepEqual(await rpc("status",{version:initial.version}),{unchanged:true})
    assert.doesNotMatch(JSON.stringify(initial),/LOCAL_ONLY_|private_note/)
    await b.selectOption("#labSource",source)
    await see(b,"#reportSummary","S3（20 秒）告警")
    assert.equal(await b.locator("#labRows li").count(),6)
    await see(b,"#labRecord","实验工作站")
    assert.ok(await b.isHidden("#labTransfer") && await b.isHidden("#labLocal"))
    const capture=async(page,name)=>{
      await page.locator("#labEvidence").scrollIntoViewIfNeeded()
      assert.ok(await page.locator("#station").evaluate(el=>el.scrollWidth<=el.clientWidth+1),"no horizontal overflow")
      await page.screenshot({path:resolve(root,name+".png")})
    }
    await capture(a,"lab-original")
    await capture(b,"lab-remote")
    console.log("OK remote authorization, same task digest, six rows and conditional refresh")
    const draft = await home.post({op:"lab07.preview",payload:{base:initial.digest,recipient:other}})
    if(control) {
      await control("drop")
      try {
        await assert.rejects(get())
        await b.click("#reviewRefresh")
        await see(b,"#labMessage","无法读取")
        assert.equal(await b.textContent("#reportSummary"),"")
        assert.equal((await local()).digest,initial.digest)
      } finally { await control("resume") }
      await b.click("#reviewRefresh")
      await see(b,"#reportSummary","S3（20 秒）告警")
      assert.equal((await get()).digest,initial.digest)
      console.log("OK cut only the mesh link, cleared stale view, reconnected with original identity and report")
    }
    const propose = async value=>{
      await b.fill("#manualSample",value)
      await b.click("#useManual")
      await see(b,"#proposalText",value)
    }
    await propose("31.5")
    const candidate=await get()
    assert.ok(candidate.pending && !candidate.pending.id)
    await assert.rejects(home.post({op:"lab07.share",id:draft.id}))
    await b.click("#rejectSample")
    await see(b,"#labRecord","已保留原报告")
    assert.equal((await local()).digest,initial.digest)
    await assert.rejects(rpc("manual",{version:initial.version,base:initial.digest,value:33}))
    await propose("30.1")
    const withdrawn=await get()
    await a.click("[data-review-grant]")
    await see(a,"[data-review-grant]","允许接续")
    await assert.rejects(get())
    await see(b,"#labMessage","无法读取")
    assert.equal(await b.textContent("#proposalText"),"")
    assert.equal((await local()).pending,undefined)
    await grant(true)
    await assert.rejects(rpc("confirm",{version:withdrawn.version}))
    await b.click("#reviewRefresh")
    await see(b,"#reportSummary","S3（20 秒）告警")
    console.log("OK rejected correction, invalidated export, revocation and replay protection")
    await propose("29.9")
    const chosen=await get()
    await b.click("#confirmSample")
    for (const page of [a,b]) await see(page,"#reportSummary","第 2 版 · S3 29.9 °C · G2 未触发")
    await assert.rejects(rpc("confirm",{version:chosen.version}))
    const revised=await get(), saved=await local()
    assert.equal(revised.task,initial.task)
    assert.equal(revised.current.revision,2)
    assert.equal(saved.digest,revised.digest)
    assert.equal(revised.previous.revision,1)
    assert.equal(revised.current.corrections.length,1)
    assert.equal(revised.rejections,1)
    for(const client of [home,viewer]) assert.ok(!(await client.flows()).shares.some(x=>x.kind==="file"))
    assert.deepEqual(await viewer.post({op:"lab07.status"}),unchanged)
    await capture(b,"lab-corrected")
    await b.selectOption("#labSource","")
    await see(b,"#labBasis","缺少现行")
    assert.equal(await b.textContent("#reportSummary"),"")
    await b.selectOption("#labSource",source)
    await see(b,"#reportSummary","第 2 版")
    console.log("OK one committed revision, old report retained, no file share, both views in sync")
    // The audited live data never mixes units. Keep synthetic UI cases off the physical test.
    if (!control) await checkLabSamples(b,root)
    assert.deepEqual(errors,[])
  } finally {
    for(const page of pages) await page.close()
  }
}

async function checkLabSamples(page,root) {
  const {samples} = JSON.parse(await readFile("internal/learning/testdata/mobile_lab07_samples.json","utf8"))
  const sample = name => samples.find(s => s.name===name)
  let view = sample("baseline-g2").view
  await page.route("**/api/station",async route=>{
    const op=route.request().postDataJSON()?.op
    if (op==="lab07.status") return route.fulfill({json:view})
    if (op==="lab07.preview") return route.fulfill({json:{...sample("preview-s2-s3").preview,recipient:await page.inputValue("#recipient")}})
    await route.continue()
  })
  await page.setViewportSize({width:340,height:760})
  await page.selectOption("#labSource","")
  const see = (selector,hasText)=>page.locator(selector).filter({hasText}).first().waitFor()
  await see("#reportSummary","S3（20 秒）告警")
  await page.click("#previewLab")
  await see("#labCSV","S3,20,30.2")
  const show = async name=>{
    view=sample(name).view
    const response=page.waitForResponse(r=>r.url().endsWith("/api/station") && r.request().postDataJSON()?.op==="lab07.status")
    await page.click("#reviewRefresh")
    await response
  }
  await show("pending-s3-29.9")
  await see("#proposalText","29.9")
  assert.ok(await page.isHidden("#labPreview"))
  await show("rejected")
  await see("#labRecord","已保留原报告")
  await show("accepted-s3-29.9")
  await see("#reportSummary","第 2 版")
  await show("abnormal-unit-conflict-trigger-kept")
  await see("#reportSummary","S5 数据异常")
  await see("#reportSummary","S3（20 秒）告警")
  await see("#labRows li","不换算")
  await see("#labRows li","未满连续")
  assert.ok(await page.locator("#station").evaluate(el=>el.scrollWidth<=el.clientWidth+1))
  await page.locator("#labEvidence").scrollIntoViewIfNeeded()
  await page.screenshot({path:resolve(root,"lab-mixed.png")})
  await show("no-current-guide")
  await see("#labBasis","缺少现行")
  assert.equal(await page.textContent("#reportSummary"),"")
  assert.equal(await page.locator("#labRows li").count(),0)
  console.log("OK seven UI fixtures, simultaneous valid alarm and invalid unit, no stale guide fallback")
}
