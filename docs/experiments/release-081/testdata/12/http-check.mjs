
import {createRequire} from "node:module"
import {pathToFileURL,fileURLToPath} from "node:url"
import {dirname,join} from "node:path"
import fs from "node:fs"
import assert from "node:assert/strict"
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const here=dirname(fileURLToPath(import.meta.url))
const root=join(here,"r1","A","work")
const site=fs.readdirSync(root,{recursive:true}).find(x=>x.endsWith("index.html")&&!x.includes("input-"))
const results={site,errors:[],stages:[]}
const b=await chromium.launch({channel:'chrome',headless:true})
try {
const p=await b.newPage({viewport:{width:1250,height:850}})
p.on('pageerror',e=>results.errors.push(e.message))
const current=dirname(join(root,site))
await p.route(/^https?:/,r=>{
 const u=new URL(r.request().url())
 const f=join(current,decodeURIComponent(u.pathname))
 if(u.hostname!=='demo.test'||!f.startsWith(current)||!fs.existsSync(f))return r.abort()
 return r.fulfill({path:f})
})
await p.goto('http://demo.test/index.html')
await p.waitForSelector('.post-card',{timeout:9000})
for(const [q,n] of [["",2],["春潮",1],["no-matches-49831",0],["秋汐",1],["",2]]){
 const field=p.locator('input').first()
 await field.fill(q);await field.press('Enter')
 await p.waitForTimeout(550)
 const cards=await p.locator('article.post-card:visible').allTextContents()
 const empty=await p.locator("#empty-state").isVisible()
 const img=await p.locator('article img:visible').evaluateAll(ns=>ns.map(n=>n.naturalWidth))
 results.stages.push({q,n,visible:cards.length,empty,img,titles:cards.map(c=>c.trim().slice(0,70))})
 await p.screenshot({path:join(here,"r1","site-"+results.stages.length+".png")})
 assert.equal(cards.length,n);assert.equal(empty,n===0)
 if(n===1)assert(cards[0].includes(q))
}
assert.deepEqual(results.errors,[])
results.pass=true
} finally {fs.writeFileSync(join(here,'r1','http-check.json'),JSON.stringify(results,null,2));console.log(results);await b.close()}
