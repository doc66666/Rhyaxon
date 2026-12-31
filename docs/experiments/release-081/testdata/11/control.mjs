// Offline controls only. Render exactly the legacy files supplied in the original UI request.
import {createServer} from 'node:http'
import {once} from 'node:events'
import {readFileSync,writeFileSync,mkdtempSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {tmpdir} from 'node:os'
import {createRequire} from 'node:module'
import {spawnSync} from 'node:child_process'
import {join} from 'node:path'
import assert from 'node:assert/strict'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW||'playwright-core')
const D=fileURLToPath(new URL('.',import.meta.url))
const browser=await chromium.launch({channel:'chrome',headless:true})
try{
 for(const name of ['press','shelf']){
  const dir=join(D,name)
  const goal=readFileSync(join(dir,'events.jsonl'),'utf8').trim().split(/\r?\n/).map(JSON.parse).find(x=>x.event==='submit').goal
  const files=Object.fromEntries([...goal.matchAll(/^([\w./-]+\.(?:html|js|css|cjs))(?: 原稿)?\r?\n([^\n]+)/gm)].map(([,f,v])=>[f,v]))
  assert.equal(Object.keys(files).length,4)
  const test=Object.keys(files).find(x=>x.endsWith('.test.cjs'))
  const data={name,files,requests:[],checks:[]}
  const srv=createServer((req,res)=>{
   const key=req.url.startsWith('/'+name+'/')?req.url.slice(name.length+2)||'index.html':''
   const status=Object.hasOwn(files,key)?200:404
   data.requests.push([req.url,status])
   res.writeHead(status,{'Content-Type':(key.endsWith('.css')?'text/css':key.endsWith('.js')?'text/javascript':'text/html')+'; charset=utf-8'})
   res.end(files[key]||'')
  })
  srv.listen(0,'127.0.0.1')
  await once(srv,'listening')
  try{
   const {mkdirSync,rmSync}=await import('node:fs')
   const dir2=mkdtempSync(join(tmpdir(),'rhyax-legacy-'))
   mkdirSync(join(dir2,'lib'))
   try{
    for(const [k,b] of Object.entries(files)){
     assert.ok(!k.includes('..')&&!k.startsWith('/'))
     writeFileSync(join(dir2,k),b)
    }
    const p=spawnSync(process.execPath,['--permission','--allow-fs-read=.','--test','--experimental-test-isolation=none',test],{cwd:dir2,encoding:'utf8',env:{PATH:process.env.PATH,SystemRoot:process.env.SystemRoot}})
    data.node={code:p.status,out:p.stdout,err:p.stderr}
    assert.equal(p.status,0,p.stderr)
   }finally{if(dir2.startsWith(join(tmpdir(),'rhyax-legacy-')))rmSync(dir2,{recursive:true})}
   for(const width of [1366,390]){
    const tab=await browser.newPage({viewport:{width,height:840}})
    await tab.goto('http://127.0.0.1:'+srv.address().port+'/'+name+'/')
    await tab.getByRole('button',{name:name==='press'?'阅读全文':'诗歌'}).click()
    const text=await tab.locator('body').innerText()
    const ok=name==='press'?text.includes('最后一班轮渡'):text.includes('早春')&&!text.includes('雨声')
    data.checks.push({width,text,ok})
    await tab.screenshot({path:join(dir,'control-'+width+'.png')})
    await tab.close()
   }
   console.log(name,data.node.code,data.checks.map(x=>x.ok));writeFileSync(join(dir,'control.json'),JSON.stringify(data,null,2))
  }finally{srv.close()}
 }
}finally{await browser.close()}
