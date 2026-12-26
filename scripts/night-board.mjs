// Produce public classroom cards from the self-contained board, never from a live client.
import { chromium } from "playwright-core"
import assert from "node:assert/strict"
import { mkdir, copyFile, readFile } from "node:fs/promises"
import { resolve, join } from "node:path"
import { pathToFileURL } from "node:url"
const target=resolve(".local/night-ops/teaching")
const src=resolve("lab/night/board.html")
await mkdir(target,{recursive:true})
await copyFile(src,join(target,"board.html"))
const browser=await chromium.launch(process.env.RHYAX_BROWSER?{executablePath:process.env.RHYAX_BROWSER}:{channel:"chrome"})
try {
  const csv=(await readFile("lab/night/engineering/public/replay.csv","utf8")).trim().split(/\r?\n/).slice(0,6).join("\n")
  for(const [label,width,height] of [["wide",1600,900],["phone",390,844]]){
    const page=await browser.newPage({viewport:{width,height},offline:true})
    page.setDefaultTimeout(4000)
    await page.goto(pathToFileURL(src).href)
    assert.equal(await page.locator("pre").innerText(),csv)
    const shot=n=>page.screenshot({path:join(target,label+"-"+n+".png"),fullPage:true})
    for(let n=1;n<=6;n++){
      const current=page.locator("section:visible")
      assert.equal(await current.count(),1)
      assert.equal(await current.locator("small").innerText().then(s=>+s.slice(0,2)),n)
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
      await shot(n)
      const btn=current.locator("button")
      if(await btn.count()){
        if(n===5)assert.equal(await current.locator("dd.mask").innerText(),"?")
        await btn.click()
        await page.evaluate(()=>window.scrollTo(0,0))
        if(n===5)assert.equal(await current.locator("dd").last().innerText(),"1")
        await shot(n+"-more")
        await btn.click()
      }
      if(n<6)await page.keyboard.press("ArrowRight")
    }
    await page.keyboard.press("ArrowLeft")
    assert.equal(await page.locator("section:visible dd.mask").innerText(),"?")
    console.log("OK",label,"6 cards and 3 reveals")
    await page.close()
  }
}finally{await browser.close()}
