// Serve only manifest entries returned to the initiating client. No external requests.
import {chromium} from "playwright-core"
import {readFile,writeFile} from "node:fs/promises"
import {createHash} from "node:crypto"
import {createServer} from "node:http"
import {join,resolve,extname} from "node:path"
import assert from "node:assert/strict"
const root=resolve(process.argv[2]), read=name=>readFile(join(root,name),"utf8")
const manifest=JSON.parse(await read("blog-files.json"))
const site=new Map(),hits=[],errors=[],views=[]
const code=JSON.parse((await read("timeline.jsonl")).split("\n").find(row=>row.includes('"step":"chat-reply"'))).text.match(/晴岚[\dA-F]+/)[0]
for(const f of manifest){
 const rel=f.name.replaceAll("\\","/").match(/(?:^|\/)publish\/(.+)$/)
 if(!rel)continue
 const body=await readFile(f.path)
 assert.equal(createHash("sha256").update(body).digest("hex"),f.sha256)
 site.set("/"+rel[1],body)
}
assert(site.has("/index.html"))
const mime={".html":"text/html",".js":"text/javascript",".css":"text/css",".json":"application/json",".svg":"image/svg+xml",".png":"image/png"}
const server=createServer((req,res)=>{
 let key=decodeURIComponent(new URL(req.url,"http://localhost").pathname)
 if(key.endsWith("/"))key+="index.html"
 const status=site.has(key)?200:404
 hits.push({key,status})
 res.writeHead(status,{"Content-Type":(mime[extname(key)]||"application/octet-stream")+"; charset=utf-8"})
 res.end(site.get(key))
})
await new Promise(r=>server.listen(0,"127.0.0.1",r))
const url="http://127.0.0.1:"+server.address().port
const browser=await chromium.launch({channel:"chrome",headless:true})
try{
 const ctx=await browser.newContext({viewport:{width:1280,height:940}})
 await ctx.route("**/*",route=>new URL(route.request().url()).origin===url?route.continue():route.abort())
 const p=await ctx.newPage()
 p.on("pageerror",e=>errors.push(e.message))
 async function inspect(label){
    const text=await p.locator("body").innerText()
    views.push({label,text})
    await p.screenshot({path:join(root,"blog-check-"+label+".png"),fullPage:true})
    return text
 }
 assert.equal((await p.goto(url)).status(),200)
 const main=await inspect("home")
 assert(main.includes(code))
 const titles=["潮汐笔记","星空手记"]
 for(const title of titles){
   assert(main.includes(title))
   const anchor=p.locator("a").filter({hasText:title}).first()
   const href=await anchor.getAttribute("href",{timeout:3500})
   const article=new URL(href,url)
   assert.equal(article.origin,url)
   assert.equal((await p.goto(article.href)).status(),200)
   const text=await inspect(title)
   assert(text.includes(title)&&text.length>45&&text!==main)
   await p.goto(url)
 }
 for(const q of ["潮汐","不存在的条目"]){
    const b=p.locator('input:not([type=hidden])').first()
    await b.fill(q)
    await b.press("Enter")
    await p.waitForTimeout(300)
    const text=await inspect(q)
    if(q==="潮汐")assert(text.includes(titles[0])&&!text.includes(titles[1]))
    else assert(!titles.some(t=>text.includes(t))&&/无|没|找不到|未找到|未搜索|0 篇/.test(text))
 }
 assert.deepEqual(errors,[])
 console.log("OK",code,views.map(x=>x.label))
}finally{
 await writeFile(join(root,"check-blog.json"),JSON.stringify({code,hits,views,errors},null,2))
 await browser.close()
 server.close()
}
