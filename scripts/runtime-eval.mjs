import { rm,mkdtemp, mkdir,writeFile, readFile,readdir } from 'node:fs/promises'
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { join,resolve } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as delay } from 'node:timers/promises'
// Offline integration suite. A loopback provider scripts the calls, never a paid endpoint.
for(const k of Object.keys(process.env))if(/^(RHYAX|OPENAI|DEEPSEEK|ANTHROPIC|GEMINI|AZURE_OPENAI|GROQ|OPENROUTER)/.test(k))delete process.env[k]
const binary=resolve(process.argv[2] || '.local/desktop-build/app/rhyaxon-node.exe')
const listen=async s=>{s.listen(0,'127.0.0.1');await once(s,'listening');return s.address().port}
async function scenario(tag,go) {
 const ctx=await mkdtemp(join(tmpdir(),'Rhyaxon-check-'))
 const dir=join(ctx,'Work')
 await mkdir(dir)
 const temp=createServer()
 const port=await listen(temp);await new Promise(r=>temp.close(r))
 const url="http://127.0.0.1:"+port
 let script=[], inspect=[], tools=[], reqs=[], executed=false
 const model=createServer(async(req,res)=>{
 if(req.method==="GET")return res.end('{"data":[]}')
 let raw="";for await(const b of req)raw+=b
 const payload=JSON.parse(raw),list=payload.messages??[]
 reqs.push(payload)
 if(tag==="image-rejected"&&raw.includes("image_url")){res.statusCode=400;return res.end('{"error":{"message":"image_url not supported"}}')}
 const answer=msg=>{if(payload.stream){
 res.setHeader("Content-Type","text/event-stream")
 return res.end("data: "+JSON.stringify({choices:[{delta:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]})+"\n\ndata: [DONE]\n\n")}
 res.end(JSON.stringify({choices:[{message:{role:"assistant",...msg},finish_reason:msg.tool_calls?"tool_calls":"stop"}]}))}
 const names=payload.tools?.map(t=>t.function?.name)??[]
 inspect.push(names.includes('dispatch')?'chat':names.includes('write_file')?'worker':'other')
 for(const m of list)if(m.role==='tool'&&!tools.some(t=>t.tool_call_id===m.tool_call_id))tools.push(m)
 const call=([name,args])=>answer({tool_calls:[{index:0,id:tag==="duplicate-id"?"fixed":"op"+reqs.length,type:"function",function:{name,arguments:JSON.stringify(args)}}]})
 if((tag==='strict+attachment'||tag==='task-draft')&&!names.includes("write_file")&&!names.includes("dispatch")) {
   const first=!executed
   executed=false
   return answer({content:JSON.stringify(first?{action:"dispatch",step:"核对输入",summary:"开始核对",assignments:[]}:{action:"done",summary:"已完成核对",assignments:[]})})
 }
 if(names.includes('write_file'))executed=true
 if(names.includes('dispatch')&&script.length)return call(['dispatch',{}])
 if(names.includes('write_file')&&script.length)return call(script.shift())
 if(tag==="resume"&&reqs.length===1)return answer({content:"未完成：请补充资料。"})
 if(tag==="incomplete-heading")return answer({content:"未完成：2 项\n已完成：4 项\n已按要求生成清单。"})
 if(tag==="binary-final")return answer({content:"第二版已写回。"})
 return answer({content:'fixture-'+tag+'-done'})
 })
 const m=await listen(model)
 const proc=spawn(binary,['-state',join(ctx,'state.json'),'-workspace',dir,'-node','auto','-port',String(port)],{windowsHide:true,env:{...process.env,RHYAX_BASE_URL:'http://127.0.0.1:'+m,RHYAX_MODEL:'test'}})
 const post=async(path,body,bin=false)=>{
 const r=await fetch(url+path,{method:'POST',headers:{'Content-Type':bin?'application/octet-stream':'application/json'},body:bin?body:JSON.stringify(body)})
 const b=await r.text()
 if(!r.ok)throw Error(r.status+' '+b.slice(0,110))
 try{return JSON.parse(b)}catch{return b}}
 const upload=async(name,b)=> (await post('/api/attachments?'+new URLSearchParams({name,root:dir}),b,true)).path
 const state=async()=>await(await fetch(url+'/api/state')).json()
 const send=async(text,extra={},calls=[])=>{
   script=calls
   const n=(await state()).messages?.length??0
   await post('/api/command',{op:'chat',text,...extra})
   for(let k=0;k<180;k++){
   await delay(75)
   const s=await state()
   if(s.messages?.length>n&&s.messages.at(-1).role==='assistant'){
    if((tag==='task-draft'||tag==='strict+attachment')&&s.timers?.length&&!s.messages.at(-1).text.includes('已暂停'))continue
    return s
   }
   }
   return await state()
 }
 try{
 for(let n=0;n<100;n++){try{if((await fetch(url)).ok)break}catch{}await delay(80)}
 await post('/api/enroll',{mode:'create'})
 const a=await go({dir,ctx,state,send,post,upload,inspect,tools,reqs,plan:ops=>script=ops})
 const results=tools.map(t=>t.content)
 const reports=JSON.stringify(a)
 const ok=results.every(t=>!t.includes('操作失败')&&!t.includes('未写回'))
 const pass=Boolean(({
 '33MiB':()=>a[0]&&results.length===2&&ok&&results[0].includes('exit 0'),
 'strict+attachment':()=>!reports.includes('允许并行')&&!reports.includes('暂停')&&inspect.filter(k=>k==='worker').length>=2&&a.every(t=>t[0][0][0].includes('已完成')),
 'timer+attachment':()=>reports.includes('timer')&&!inspect.includes('worker'),
 'normal-file-names':()=>Object.values(a).every(x=>x===true),
 direct:()=>inspect.length&&!reports.includes('run_command'),
 keyword:()=>inspect.length>=2&&!reports.includes('当前工作目录是'),
 truncation:()=>results[1]?.includes('1124.txt')&&!results[1].includes('1000.txt')&&results[2]?.includes('start=2')&&results[3]?.includes('TAIL')&&results[4]?.includes('large.txt'),
 'python-modules':()=>ok&&results.length===5&&results[0].includes('git')&&results[3].includes('True')&&results[4].trim().endsWith('3'),
 'task-draft':()=>!reports.includes('允许并行')&&!reports.includes('暂停')&&inspect.includes('worker')&&reports.includes('已完成'),
 'duplicate-id':()=>results.join().includes('part-B'),
 unknown:()=>results[1]==='part-A',
 'image-rejected':()=>reqs.length===2&&JSON.stringify(reqs[1]).includes('帮我分析文件和截图')&&reports.includes('fixture-'),
 context:()=>a.at(-1)[0]&&results.at(-1).includes('收件箱'),
 'binary-update':()=>ok&&results[1]?.includes('已写回'),
 'binary-final':()=>ok&&a.at(-1)?.at(-1)===50,
 'incomplete-heading':()=>!reports.includes('paused')&&a.at(-1)?.length>0,
 resume:()=>a[0]==='paused'&&a[1].at(-1)[0]&&results.at(-1)?.trim().endsWith('66'),
 'external-cwd':()=>ok&&a[1]===77&&a[2]===true&&results[0].includes('已核验'),
 'script-receipt':()=>ok&&a[1]===88&&a[2]===true,
 'missing-output':()=>reports.includes("paused")&&reports.includes("missing.bin")&&!reports.includes("fixture-missing-output-done"),
 'retry-output':()=>a[1]===90&&!reports.includes("paused")&&reports.includes("fixture-retry-output-done"),
 external:()=>a[1]==='42'&&ok&&results[0].trim().endsWith('42'),
 })[tag]())
 if(!pass)process.exitCode=1
 console.log(JSON.stringify({tag,pass,observed:a,calls:inspect,tools:tools.map(t=>[t.content.length,t.content.slice(0,160),t.content.slice(-27)])}))
 }catch(e){process.exitCode=1;console.log(JSON.stringify({tag,pass:false,error:e.message}))}finally{proc.kill();model.closeAllConnections();model.close();if(proc.exitCode==null&&proc.signalCode==null)await once(proc,'close');await rm(ctx,{recursive:true,force:true,maxRetries:5})}
}
const brief=s=>[s.messages?.slice(-1).map(m=>[m.text?.slice(0,95),m.card?.kind,m.failed]),s.tasks?.map(t=>[t.status,t.approval?.reason]),s.timers?.length]
const withFiles=(q,...names)=>[q,"附件已存入本机工作目录",...names].join("\n")


if(!process.argv.includes('--extra')){
await scenario('33MiB',async({upload,dir,send})=>{
 const name=await upload('演示文稿.pptx',Buffer.alloc(33*1024**2,1))
 const s=await send(withFiles('这是什么',name),{attachmentRoot:dir},[['run_command',{command:'python',script:'print(1)'}],['run_command',{command:'python',inputs:[],script:'print(2)'}]])
 return [!!name,brief(s)]
})
await scenario('strict+attachment',async({upload,dir,send})=>{
 const name=await upload('示例.txt',Buffer.from('file'))
 const opts={work:{strict:true,parallel:true}}
 const a=brief(await send(withFiles('帮我详细分析这份资料',name),{attachmentRoot:dir,...opts}))
 const b=brief(await send('帮我详细分析这份资料',opts))
 return [a,b]
})
await scenario('timer+attachment',async({upload,dir,send})=>{
 const name=await upload('示例.txt',Buffer.from('file'))
 return brief(await send(withFiles('每天上午九点读取这份资料',name),{attachmentRoot:dir}))
})
await scenario('normal-file-names',async({upload})=>{
 const out={}
 for(const p of ['tokenizer.py','token用量统计.xlsx','设计方案~副本.docx','实验数据.sqlite','示例.pptx']){
 try{out[p]=!!await upload(p,Buffer.from('demo'))}catch(e){out[p]=e.message}
 }
 return out
})
await scenario('direct',async({send,dir})=>{
 await writeFile(join(dir,'report.xlsx'),Buffer.from([80,75,3,4,0,1,255]))
 return brief(await send('读取文件 report.xlsx'))
})

await scenario('keyword',async({send,dir})=>{
 await writeFile(join(dir,'actual.txt'),'YES')
 return [brief(await send("看看当前目录有哪些文件")),brief(await send("告诉我工作区有多少文件"))]
})
await scenario("truncation",async({send,dir})=>{
 await mkdir(join(dir,'test'))
 for(let i=0;i<125;i++)await writeFile(join(dir,'test','sample'+(1000+i)+'.txt'),'yes')
 await writeFile(join(dir,'large.txt'),'Q'.repeat(526000)+'END')
 await writeFile(join(dir,'one.json'),'["'+'X'.repeat(9700)+'TAIL"]')
 return brief(await send('帮我检查目录并查看文件',{},[
 ['list_files',{path:'test'}],['list_files',{path:'test',start:120}],['read_file',{path:'one.json'}],['read_file',{path:'one.json',start:2}],['search_text',{path:'.',query:'END'}]
 ]))
})
await scenario('python-modules',async({send,dir,ctx})=>{
 const ext=join(ctx,'outside');await mkdir(ext)
 await writeFile(join(ext,'a.txt'),'valid')
 return brief(await send("帮我检查目录并查看文件",{},[
 ['run_command',{command:'python',script:'import importlib.util as u,shutil; print([x for x in ("openpyxl","pptx","pypdf","PIL","zipfile","docx","sqlite3") if u.find_spec(x)]);print([x for x in ("soffice","pdftoppm","git","ffmpeg") if shutil.which(x)])'}],
 ['run_command',{command:'python',script:'print(1)',inputs:[ext]}],
 ['run_command',{command:'python',script:'open("work.dat","wb").write(bytes([255,0,40]))',outputs:['work.dat']}],
 ['run_command',{command:'python',script:'import os;print(os.path.exists("work.dat"))'}],
 ['run_command',{command:'python',inputs:['work.dat'],script:'print(len(open("inputs/work.dat","rb").read()))'}]
 ]))
})
await scenario('task-draft',async({send})=>brief(await send('请开启并行处理，先检查目录再完成任务',{work:{parallel:true}})))


await scenario('duplicate-id',async({send,dir})=>{
 await writeFile(join(dir,'a.txt'),'part-A');await writeFile(join(dir,'b.txt'),'part-B')
 return brief(await send('帮我读取文件 a.txt 和 b.txt',{},[['read_file',{path:'a.txt'}],['read_file',{path:'b.txt'}]]))
})
await scenario('unknown',async({send,dir})=>{
 await writeFile(join(dir,'a.txt'),'part-A')
 return brief(await send('帮我读取文件 a.txt',{},[['inspect_document',{path:'a.txt'}],['read_file',{path:'a.txt'}]]))
})
await scenario('image-rejected',async({send})=>brief(await send('帮我分析文件和截图',{images:['data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=']})))
await scenario('context',async({send,dir,upload,reqs})=>{
 const f=await upload('表格.xlsx',Buffer.from('test'))
 await send(withFiles('这是什么',f),{attachmentRoot:dir})
 await send('再帮我检查目录并读一下刚才那张表格',{},[['run_command',{command:'python',script:'import os;print(os.listdir())'}]])
 return reqs.map(p=>[JSON.stringify(p).includes(f),JSON.stringify(p).includes('表格.xlsx')])
})
await scenario('binary-update',async({send})=>brief(await send('帮我创建文件再更新',{},[['run_command',{command:'python',script:'open("data.bin","wb").write(bytes([255,0,40]))',outputs:['data.bin']}],['run_command',{command:'python',script:'open("data.bin","wb").write(bytes([255,0,50]))',outputs:['data.bin']}]])))

await scenario('binary-final',async({send,dir})=>{
 const s=await send('帮我创建文件并更新到第二版',{},[['run_command',{command:'python',script:'open("data.bin","wb").write(bytes([255,0,40]))',outputs:['data.bin']}],['run_command',{command:'python',script:'open("data.bin","wb").write(bytes([255,0,50]))',outputs:['data.bin']}]])
 const files=await readdir(dir,{recursive:true})
 const f=files.find(x=>x.endsWith('data.bin'))
 return [brief(s),s.tasks?.map(t=>t.status),f,f?Array.from(await readFile(join(dir,f))):null]
})
await scenario('incomplete-heading',async({send,dir})=>{
 const s=await send('帮我创建文件 list.md，写入待办统计并在最后按未完成、已完成的顺序报告统计',{},[['write_file',{path:'list.md',text:'未完成：2 项\n已完成：4 项'}]])
 return [brief(s),s.tasks?.map(t=>t.status),(await readdir(dir,{recursive:true})).filter(x=>x.endsWith('list.md'))]
})
await scenario('resume',async({dir,send,post,upload,reqs,state,plan})=>{
 const f=await upload('样例.bin',Buffer.from([255,0,66]))
 const s=await send(withFiles('帮我读取这份附件',f),{attachmentRoot:dir})
 const t=s.tasks[0]
 if(!t)return brief(s)
 const extra='补充指令检查 2875，请报告最后一个字节'
 await post('/api/command',{op:'steer',request:t.request,text:extra})
 plan([['run_command',{command:'python',script:'import glob;print(open(glob.glob("收件箱/*.bin")[0],"rb").read()[-1])'}]])
 await post('/api/command',{op:'resume',request:t.request,target:t.id})
 for(let i=0;i<120;i++){await delay(75);if(reqs.length>=3 && !(await state()).tasks?.length)break}
 return [t.status,reqs.map(q=>[JSON.stringify(q).includes(extra),JSON.stringify(q).includes(f)]),brief(await state())]
})
await scenario('external',async({ctx,send})=>{
 const ext=join(ctx,'outside');await mkdir(ext)
 const src=join(ext,'input.bin'), dest=join(ext,'result.md')
 await writeFile(src,Buffer.from([255,0,42]))
 const s=await send('帮我读取文件并创建结果文档',{},[
 ['run_command',{command:'python',inputs:[src],script:'print(open("inputs/input.bin","rb").read()[-1])'}],
 ['write_file',{path:dest,text:'42'}]])
 return [brief(s),await readFile(dest,'utf8').catch(()=>null)]
})

}else{
 for(const tag of ['external-cwd','script-receipt'])await scenario(tag,async({send,ctx})=>{
  const out=join(ctx,"指定 目录")
  await mkdir(out)
  const dest=join(out,"图形.png")
  const cmd=tag==='external-cwd'?{cwd:out,command:'python',script:'open("图形.png","wb").write(bytes([255,0,77]))',outputs:['图形.png']}:
  {command:'python',script:'from pathlib import Path\n(Path('+JSON.stringify(out)+')/"图形.png").write_bytes(bytes([255,0,88]))'}
  const s=await send("帮我创建文件 图形.png。交付目录为 "+out+"，核验后回复。",{},[['run_command',cmd]])
  return [brief(s),(await readFile(dest).catch(()=>[])).at(-1),s.deliveries?.some(v=>v.path===dest)]
 })
 for(const tag of ['missing-output','retry-output'])await scenario(tag,async({send,ctx})=>{
  const dest=join(ctx,'missing.bin')
  const calls=[['run_command',{command:'python',outputs:[dest],script:'print(1)'}]]
  if(tag==='retry-output')calls.push(['run_command',{command:'python',outputs:[dest],script:'open('+JSON.stringify(dest)+',"wb").write(bytes([90]))'}])
  const s=await send('帮我创建文件并核对',{},calls)
  return [brief(s),(await readFile(dest).catch(()=>[])).at(-1)]
 })
}
