// Independent of the partner service. Feed only projected records to the client component.
import { strict as assert } from "node:assert"
import { build } from "esbuild"
import { chromium } from "playwright-core"

const bundle = await build({
  stdin: {
    contents: `import {MemoryFlow} from "./web/src/memory-flow"
      const diagram = new MemoryFlow()
      window.project = (items, peers=[]) => diagram.sync(
        document.querySelector("#memoryFlow"), items, {peers}, "b", "B", false)`,
    resolveDir: process.cwd(),
  },
  write:false, bundle:true, loader:{".svg":"text"}, target:"es2022",
})
const browser = await chromium.launch({channel:"chrome",headless:true})
try {
  const page = await browser.newPage({viewport:{width:1050,height:720}})
  page.setDefaultTimeout(4500)
  const errors = []
  page.on("pageerror", e => errors.push(e.message))
  await page.setContent('<main id="shell"><section id="memoryFlow"></section></main>')
  for (const name of ["style","station","shell"]) await page.addStyleTag({path:"web/"+name+".css"})
  await page.addStyleTag({content:"#shell{display:block;width:100%;padding:15px}"})
  await page.addScriptTag({content:bundle.outputFiles[0].text})
  const project = (rows,peers) => page.evaluate(([list,p]) => window.project(list,p), [rows,peers ?? []])
  const rows = [
    {id:"1",source:"a",adoptedBy:["b","c","d"],summary:"<em>原样显示</em>",lastUsed:10,
      hops:[{from:"a",to:"b"},{from:"b",to:"c"},{from:"b",to:"d"}]},
    {id:"2",source:"a",adoptedBy:["b"],summary:"仅采用",lastUsed:20},
  ]
  await project(rows)
  assert.equal(await page.locator(".mfEdge").count(),3)
  assert.equal(await page.locator(".mfRow em").count(),0)
  const edge = page.locator(".mfEdge").first()
  await edge.focus()
  await page.keyboard.press("Enter")
  assert.equal(await page.locator(".mfRow").count(),2)
  await page.locator(".mfRow").last().click()
  assert.equal(await page.locator(".adoption:not(.muted)").count(),1)
  assert.equal(await page.locator(".beam").count(),0)
  await page.click('[data-mf="back"]')
  await page.locator(".mfRow").first().click()
  assert.equal(await page.locator(".mfHop").count(),3)
  assert.equal(await page.locator(".mfEdge .beam").count(),3)
  await page.emulateMedia({reducedMotion:"reduce"})
  assert.equal(await page.locator(".beam:visible").count(),0)
  await page.setViewportSize({width:390,height:844})
  await page.locator(".mfNode").last().click()
  assert.equal(await page.locator(".mfRow").count(),1)
  assert(await page.evaluate(()=>document.body.scrollWidth<=innerWidth))
  await project([{...rows[0],hops:[{from:"a",to:"b"},{from:"b",to:"a"}]}])
  assert.equal(await page.locator(".mfEdge").count(),2)
  await project([], [{node:"a",routes:true,hints:["温度读取"]}])
  assert.match(await edge.getAttribute("aria-label"),/→ B/)
  await page.click(".mfRow")
  await project([], [{node:"a",routes:false,hints:["温度读取"]}])
  assert.equal(await page.locator(".mfNode,.mfEdge,.mfHop").count(),0)
  assert.doesNotMatch(await page.locator("#memoryFlow").innerText(),/温度读取/)
  assert.deepEqual(errors,[])
  console.log("OK memory propagation, scoped relations, branching, cycles, motion, mobile and withdrawal")
} finally {
  await browser.close()
}
