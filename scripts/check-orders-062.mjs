// Verify the *received* publishing output in an independent offline browser.
import {chromium} from "playwright-core"
import {readFile,writeFile} from "node:fs/promises"
import {createHash} from "node:crypto"
import {pathToFileURL} from "node:url"
import {join,resolve} from "node:path"
import assert from "node:assert/strict"
const root=resolve(process.argv[2])
const read=name=>readFile(join(root,name),"utf8")
const files=JSON.parse(await read("orders-files.json"))
const pageFile=files.find(f=>/(^|[\\/])publish[\\/]index\.html$/i.test(f.name))
assert(pageFile,"publishing artifact missing")
const sha256=createHash("sha256").update(await readFile(pageFile.path)).digest("hex")
assert.equal(sha256,pageFile.sha256)
const code=JSON.parse((await read("timeline.jsonl")).split("\n").find(row=>row.includes('"step":"chat-reply"'))).text.match(/晴岚[\dA-F]+/)[0]
const browser=await chromium.launch({channel:"chrome",headless:true})
try{
 const ctx=await browser.newContext({offline:true,viewport:{width:1280,height:900}})
 const p=await ctx.newPage(),errors=[],states=[]
 p.on("pageerror",e=>errors.push(e.message))
 await p.goto(pathToFileURL(pageFile.path).href)
 const displayed=()=>p.locator("body").innerText()
 const initial=await displayed()
 for(const value of [code,"220","105","115"])assert(initial.includes(value),value)
 const capture=async(label)=>{
    await p.screenshot({path:join(root,"check-"+label+".png"),fullPage:true})
    states.push({label,text:await displayed()})
 }
 await capture("all")
 for(const [region,net] of [["东区",105],["西区",115]]){
   const choice=p.getByRole("option",{name:region,exact:true})
   if(await choice.count())await choice.locator("..").selectOption({label:region})
   else await p.getByRole("button",{name:region,exact:true}).first().click({timeout:4000})
   await p.waitForTimeout(250)
   await capture(region)
   assert(states.at(-1).text.includes(String(net)))
   assert.notEqual(states.at(-1).text,states.at(-2).text)
 }
 assert.deepEqual(errors,[])
 await writeFile(join(root,"check-orders.json"),JSON.stringify({code,sha256,states,errors},null,2))
 console.log("OK",code,sha256,states.map(s=>s.label))
}finally{await browser.close()}
