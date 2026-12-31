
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

const http=await import('node:http')
const srv=http.createServer((req,res)=>{
 const name=decodeURIComponent(new URL(req.url,'http://127.0.0.1').pathname)
 const f=join(current,name)
 if(!f.startsWith(current+'\\')||!fs.existsSync(f)||!fs.statSync(f).isFile()){res.writeHead(404);res.end();return}
 const type={'.json':'application/json','.html':'text/html; charset=UTF-8','.css':'text/css','.png':'image/png'}[f.slice(f.lastIndexOf('.'))]
 res.writeHead(200,{'Content-Type':type||'application/octet-stream'})
 res.end(fs.readFileSync(f))
})
await new Promise(resolve=>srv.listen(0,'127.0.0.1',resolve))
try{
results.origin='http://127.0.0.1:'+srv.address().port
await p.goto(results.origin+'/index.html')
await p.waitForSelector('.post-card',{timeout:9000})
for(const [q,n] of [["",2],["春潮",1],["no-matches-49831",0],["秋汐",1],["",2]]){
 const field=p.locator('input').first()
 await field.fill(q);await field.press('Enter')
 await p.waitForTimeout(550)
 const cards=await p.locator('article.post-card:visible').allTextContents()
 const empty=await p.locator("#empty-state").isVisible()
 const img=await p.locator('article img:visible').evaluateAll(ns=>ns.map(n=>n.naturalWidth))
 results.stages.push({q,n,visible:cards.length,empty,img,titles:cards.map(c=>c.trim().slice(0,70))})
 await p.screenshot({path:join(here,"r1","localhost-"+results.stages.length+".png")})
 assert(img.every(n=>n>0));assert.equal(cards.length,n);assert.equal(empty,n===0)
 if(n===1)assert(cards[0].includes(q))
}
assert.deepEqual(results.errors,[])
results.pass=true
}finally{srv.close()}
} finally {fs.writeFileSync(join(here,'r1','http-loopback.json'),JSON.stringify(results,null,2));console.log(results);await b.close()}
