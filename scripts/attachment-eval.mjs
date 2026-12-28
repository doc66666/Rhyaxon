// Exercise the compiled desktop client, with disposable identity and an offline model fixture.
import {chromium} from "playwright-core"
import {spawn} from "node:child_process"
import {mkdtemp, mkdir, writeFile, readFile} from "node:fs/promises"
import {createServer} from "node:http"
import {once} from "node:events"
import {resolve} from "node:path"
import assert from "node:assert/strict"
const root=await mkdtemp(resolve(".local","assets-"))
const binary=resolve(process.argv[2]||".local/clients/windows-amd64/rhyaxon.exe")
const clean={...process.env}
for (const key of Object.keys(clean))if(/^(RHYAX|OPENAI_|DEEPSEEK_)/i.test(key))delete clean[key]
const listen=async server=>{server.listen(0,"127.0.0.1");await once(server,"listening");return server.address().port}
const temporary=createServer()
const port=await listen(temporary)
await new Promise(done=>temporary.close(done))
const url="http://127.0.0.1:"+port
const errors=[]

const source=resolve(process.argv[3]), file=await readFile(source)
const dest=resolve(root,"result.xlsx")
let requests=0, done=false
const script=String.raw`
from pathlib import Path
import zipfile,xml.etree.ElementTree as et
p=next(Path("收件箱").glob("*.xlsx"))
with zipfile.ZipFile(p) as z:
    book=et.fromstring(z.read("xl/workbook.xml"))
    names=[i.attrib["name"] for i in book.findall(".//{*}sheet")]
    rows=et.fromstring(z.read("xl/worksheets/sheet1.xml")).findall(".//{*}row")
    strings=["".join(a.itertext()) for a in et.fromstring(z.read("xl/sharedStrings.xml"))]
    def text(row,ref):
        cell=row.find("./{*}c[@r='"+ref+"']")
        val=cell.findtext("{*}v")
        return strings[int(val)] if cell.get("t")=="s" else val
    assert "竞赛认定清单" in names[0] and text(rows[1],"B2")=="竞赛名称" and text(rows[2],"A3")=="1"
    print(len(names),len(rows),len(p.read_bytes()),"B2 and A3 verified")
Path("copy.xlsx").write_bytes(p.read_bytes())
p.write_bytes(b"temporary")
`
const slides=process.argv[4]?resolve(process.argv[4]):null
const reject=process.argv.includes("--reject-image")
let sawImage=false
const inspectDeck=String.raw`
from pathlib import Path
from zipfile import ZipFile
from xml.etree import ElementTree as E
with ZipFile(next(Path("inputs").glob("*.pptx"))) as z:
    text=E.fromstring(z.read("ppt/slides/slide1.xml"))
    chart=E.fromstring(z.read("ppt/charts/chart1.xml"))
    page=E.fromstring(z.read("ppt/slides/slide2.xml"))
    print(text.find(".//{*}t").text,[v.text for v in chart.findall(".//{*}v")])
    assert page.find(".//{*}pic") is not None and page.find(".//{*}t") is None
    Path("slide2.png").write_bytes(z.read("ppt/media/image1.png"))
`
const fixture=[
 ["run_command",{command:"python",script,outputs:["copy.xlsx"]}],
 ["copy_file",{source:"copy.xlsx",path:dest}],
 ["run_command",{command:"node",inputs:[dest],script:'console.log(require("fs").statSync("inputs/result.xlsx").size)'}]
]
if(slides)fixture.push(["run_command",{command:"python",inputs:[slides],script:inspectDeck,images:["slide2.png"]}])
const model=createServer(async(req,res)=>{
 if(req.method==="GET")return res.end('{"data":[]}')
 let raw=""
 for await(const b of req)raw+=b
 const payload=JSON.parse(raw)
 const list=payload.messages, last=list.at(-1)
 const respond=msg=>{
  if(payload.stream){
   res.setHeader("Content-Type","text/event-stream")
   return res.end("data: "+JSON.stringify({choices:[{delta:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]})+"\n\ndata: [DONE]\n\n")
  }
  res.end(JSON.stringify({choices:[{message:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]}))
 }
 const call=(name,args)=>respond({tool_calls:[{index:0,id:"request_"+(++requests),type:"function",function:{name,arguments:JSON.stringify(args)}}]})
 if(payload.tools?.some(t=>t.function?.name==="dispatch"))return call("dispatch",{})
 if(!payload.tools?.some(t=>t.function?.name==="write_file"))return respond({content:"任务完成"})

 if(!raw.includes("原始字节副本")||!raw.includes("copy_file")) errors.push("missing instructions or schema")
 const results=list.filter(m=>m.role==="tool")
 if(results.length<fixture.length)return call(...fixture[results.length])
 if(slides){
   if(raw.includes("data:image/png;base64,iVBOR")){
     if(sawImage)errors.push("repeated image")
     sawImage=true
     if(reject){res.statusCode=400;return res.end('{"error":{"message":"image_url not supported"}}')}
   }
   if(!sawImage)errors.push("missing original image request")
   if(!results[3].content.includes("303")||!results[3].content.includes("AXON-VISUAL"))errors.push("missing chart or slide text")
   if(reject){
     if(/image_url|data:image\//.test(raw))errors.push("unsupported image repeated after rejection")
     if(!list.some(m=>m.role==="user"&&typeof m.content==="string"&&/未接收图片/.test(m.content)&&m.content.includes("不能声称看过图片")))errors.push("no warning about unobserved image")
   }
 }
 const report=results.map(r=>r.content.slice(0,150))
 console.log(report)
 if(!results[0].content.includes("1 66 "+file.length+" B2 and A3 verified")||!report[2].includes(String(file.length)))errors.push("byte access failed")
 done=true
 return respond({content:"已读取原件并交付。"})
})
const modelPort=await listen(model)
const dir=resolve(root,"data")
await mkdir(dir)
const proc=spawn(binary,["-state",resolve(dir,"test.json"),"-workspace",dir,"-node","auto","-port",String(port)],{windowsHide:true,env:{...clean,RHYAX_BASE_URL:"http://127.0.0.1:"+modelPort,RHYAX_MODEL:"test"}})
proc.stderr.on("data",d=>process.stderr.write(d))
const browser=await chromium.launch({channel:"chrome",headless:true})
const p=await browser.newPage({viewport:{width:1330,height:840}})
p.on("pageerror",e=>errors.push(e.message))
p.setDefaultTimeout(12000)
console.log(root)
const capture=async name=>{await p.mouse.move(1,1);await p.waitForTimeout(400);await p.screenshot({path:resolve(root,name+".png")})}
const status=async()=> (await fetch(url+"/api/state")).json()
try{
 for(let n=0;n<100;n++){try{if((await fetch(url)).ok)break}catch{}await new Promise(r=>setTimeout(r,100))}
 const join=await fetch(url+"/api/enroll",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({mode:"create"})})
 assert(join.ok)

 await p.goto(url)
 await p.setInputFiles("#documents",{name:"中文样本.xlsx",mimeType:"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",buffer:file})
 await p.fill("#input","这是什么")
 await p.click("#send")
 for(let i=0;i<300&&!done;i++)await p.waitForTimeout(250)
 const st=await status()
 if(!done)console.log(st.messages?.slice(-2),st.tasks?.map(a=>a.status),requests)
 assert(done)
 assert.deepEqual(errors,[])
 if(slides) console.log("PASS PPTX text, chart data and picture-only page",reject?"image rejected, text preserved":"image in provider request")
 assert.deepEqual(await readFile(dest),file)
 const receipt=st.messages.find(m=>m.text?.includes("收件箱/"))
 assert.deepEqual(await readFile(resolve(dir,receipt.text.split("\n").at(-1))),file)
 console.log("PASS attachment routing, Python XML, binary output, external copy, Node re-read, unchanged original")
} finally{await browser.close();proc.kill();model.closeAllConnections();model.close()}
