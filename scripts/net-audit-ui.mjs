// Replay the actual peer state transitions in the current workbench renderer.
// This tests presentation. The logs are sampled, not a recording of UI frames.
import { build } from "esbuild"
import { chromium } from "playwright-core"
import { readFile, readdir } from "node:fs/promises"
import { join, basename } from "node:path"

const folders = process.argv.slice(2)
if (!folders.length) throw Error("Supply the network experiment log directories.")
const bundle = await build({
  entryPoints: ["web/src/topology.ts"], bundle: true, format: "iife",
  globalName: "studio", write: false, loader: {".svg": "text"},
})
const browser = await chromium.launch({channel: "chrome", headless: true})
try {
  const page = await browser.newPage()
  await page.addScriptTag({content: bundle.outputFiles[0].text})
  for (const folder of folders) {
    if(folder.endsWith(".log")){
      const views=(await readFile(folder,"utf8")).split(/\r?\n/).filter(x=>x.startsWith("DUMP ")).map(x=>JSON.parse(x.slice(5)))
      if(!views.length)throw Error("Missing projected topology snapshots")
      for(const view of views){
        const actual=await page.evaluate(({peers,rows})=>{
          const root=document.createElement("div")
          const navigation=studio.mapState()
          navigation.layout="detail"
          root.innerHTML=studio.topology({peers,rows,navigation,profiles:new Map(),device:{enabled:true,node:"viewer"},ownCount:peers.length,canUse:()=>false,localName:"本机"})
          const ids=new Set([...root.querySelectorAll(".netVertex")].map(e=>e.getAttribute("data-key")))
          const labels=new Set([...root.querySelectorAll(".netMachine b")].map(e=>e.textContent))
          const links=new Set([...root.querySelectorAll(".netWires path")].map(p=>[p.dataset.from||"",p.dataset.peer||p.dataset.to].sort().join("/")))
          const sameName=rows.map(r=>({...r,name:"工作站"}))
          root.innerHTML=studio.topology({peers,rows:sameName,navigation,profiles:new Map(),device:{enabled:true,node:"viewer"},ownCount:peers.length,canUse:()=>false,localName:"工作站"})
          const duplicates=new Set([...root.querySelectorAll(".netMachine b")].map(e=>e.textContent))
          return {vertices:ids.size,edges:links.size,distinctNames:labels.size,sameNameDistinct:duplicates.size}
        },view)
        console.log(JSON.stringify({run:basename(folder),viewer:view.viewer,...actual}))
        if(actual.vertices!==view.vertices || actual.edges!==view.edges || actual.sameNameDistinct!==view.vertices || actual.distinctNames!==view.vertices)process.exitCode=1
      }
      continue
    }
    const samples = []
    const nodes=(await readdir(folder)).filter(x=>/^\d+\.log$/.test(x)).length
    for (let i = 1; i <= nodes; i++) {
      const log = await readFile(join(folder, i + ".log"), "utf8")
      const pattern = /^(\d+) (\d+) peer (\d+) (\w+) online=(true|false) connected=(true|false)$/gm
      for (const [, t, source, node, route, online, connected] of log.matchAll(pattern)) {
        samples.push({t: Number(t), source, node, route, online: online === "true", connected: connected === "true"})
      }
    }
    if (!samples.length) throw Error("No network observations")
    const report = await page.evaluate(data => {
      function render(peers, rows) {
        const view = document.createElement("div")
        view.innerHTML = studio.topology({
          peers, rows, profiles: new Map(), navigation: studio.mapState(),
          device: {enabled: true, node: "viewer"}, ownCount: peers.length, canUse: () => false, localName: "本机",
        })
        return view
      }
      const broken = []
      for (const peer of data) {
        const view = render([peer], [])
        const tile = view.querySelector(".netMachine[data-value='" + peer.node + "']")
        if (!tile) throw Error("Missing peer tile")
        const wire = view.querySelector("path[data-peer]")
        if (!peer.online && (wire || tile.classList.contains("connected"))) {
          broken.push({t: peer.t, from: peer.source, to: peer.node, tooltip: tile.title, line: wire?.getAttribute("class")})
        }
      }
      // Same two facts, different iteration order. Neither age nor content changes.
      const peers = ["a","b"].map(node => ({node, mapId: node, online:true, route:"direct"}))
      const older = {id:"a", age:10000, links:[{to:"b",route:"offline"}]}
      const newer = {id:"b", age:1000, links:[{to:"a",route:"direct"}]}
      const orders = [[older,newer],[newer,older]].map(order =>
        render(peers, [{id:"viewer"}, ...order]).querySelectorAll(".netWires .reported").length)
      return {changes: data.length, conflicts: broken.length, orders, broken}
    }, samples)
    console.log(JSON.stringify({run: basename(folder), ...report}))
    if (report.conflicts || report.orders.some(n=>n!==1)) process.exitCode=1
  }
} finally {
  await browser.close()
}
