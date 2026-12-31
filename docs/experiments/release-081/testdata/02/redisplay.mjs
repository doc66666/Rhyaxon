// Reopen a completed task. Restore the unsaved model configuration only. No inference or task API.
import {spawn,execFileSync} from 'node:child_process'
import {createServer} from 'node:net'
import {join,dirname} from 'node:path'
import {mkdirSync,readFileSync,writeFileSync,copyFileSync,mkdtempSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {createRequire} from 'node:module'
import {createHash} from 'node:crypto'
import assert from 'node:assert/strict'
import {setTimeout as sleep} from 'node:timers/promises'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const root=dirname(fileURLToPath(import.meta.url))
const input=join(root,'chain8','X'), tmp=mkdtempSync(join(root,'readonly-reopen-')),home=join(tmp,'home')
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(RHYAX_|OPENAI_|DEEPSEEK_|LAB_)/i.test(k)))
const vars={...env,USERPROFILE:home,HOME:home,APPDATA:home,LOCALAPPDATA:home}
mkdirSync(home)
const state=join(tmp,'state.json'),work=join(input,'work')
copyFileSync(join(input,'state.json'),state)
execFileSync('pwsh.exe',['-NoProfile','-NonInteractive','-Command',"Copy-Item -Recurse -LiteralPath $env:COPY_INPUT -Destination $env:COPY_TARGET"],{env:{...env,COPY_INPUT:join(input,'state.json.network'),COPY_TARGET:state+'.network'},windowsHide:true})
const hash=p=>createHash('sha256').update(readFileSync(p)).digest('hex')
const bin=process.env.LAB_BIN.endsWith('round8.exe')?'round8':'round9'
const out=join(root,'reopen-'+bin)
mkdirSync(out,{recursive:true})
const server=createServer()
await new Promise(r=>server.listen(0,'127.0.0.1',r))
const port=server.address().port
await new Promise(r=>server.close(r))
const exe=join(root,bin+'.exe')
const node=spawn(exe,['-setup-network','-node','auto','-port',String(port),'-state',state,'-workspace',work,'-mesh-udp','127.0.0.1:0'],{env:vars,cwd:tmp,windowsHide:true,stdio:'ignore'})
let browser
try{
 browser=await chromium.launch({channel:'chrome',headless:true,env})
 const p=await browser.newPage({viewport:{width:1440,height:900},acceptDownloads:true})
 const actions=[],errors=[]
 p.on('pageerror',e=>errors.push(e.message))
 p.on('request',r=>{if(r.method()==='POST')actions.push(new URL(r.url()).pathname)})
 for(let i=0;i<15;i++){try{await p.goto('http://127.0.0.1:'+port,{waitUntil:'domcontentloaded'});break}catch{await sleep(300)}}
 const url='http://127.0.0.1:'+port
 const body={action:'apply',name:'gpt-6.2-sol',base:'https://api.openai.com/v1',protocol:'responses',effort:'high',key:process.env.RHYAX_API_KEY,save:false}
 assert(body.key)
 const r=await fetch(url+'/api/local-model',{method:'POST',headers:{Origin:url,"Content-Type":"application/json","X-Rhyaxon-Local":"settings"},body:JSON.stringify(body)})
 assert.equal(r.status,200)
 await p.reload({waitUntil:'domcontentloaded'})
 await p.getByText('返回工作台',{exact:true}).first().click({timeout:6000})
 const results=p.locator('.message.reply .chatResults a[download]')
 await results.first().waitFor({timeout:16000}).catch(async e=>{ await p.screenshot({path:join(out,'error.png')});throw e })
 await sleep(1700)
 await p.screenshot({path:join(out,'chat.png')})
 const downloads=[]
 for(const a of await results.all()){
  const [d]=await Promise.all([p.waitForEvent('download',{timeout:10000}),a.click()])
  const name=d.suggestedFilename()
  const saved=join(out,downloads.length+'-'+name)
  await d.saveAs(saved)
  const digest=hash(saved)
  assert.equal(digest,hash(join(root,'chain8','download-'+name)))
  downloads.push({name,digest})
 }
 const data={bin,modelConfig:r.status,sha:hash(exe),at:new Date().toISOString(),downloads,errors,actions}
 writeFileSync(join(out,'diff.json'),JSON.stringify(data,null,2))
 console.log(bin,'total',downloads.length,'unique',new Set(downloads.map(f=>f.digest)).size,'page errors',errors.length)
 assert.equal(errors.length,0)
 assert.equal(downloads.length,bin==='round8'?5:4)
 assert.equal(new Set(downloads.map(f=>f.digest)).size,4)
}finally{await browser?.close();node.kill()}
