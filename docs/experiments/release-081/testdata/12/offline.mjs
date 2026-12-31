import {createRequire} from 'node:module'
import {fileURLToPath,pathToFileURL} from 'node:url'
import {dirname,join,relative} from 'node:path'
import fs from 'node:fs'
import {createHash} from 'node:crypto'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const root=dirname(fileURLToPath(import.meta.url))
const browser=await chromium.launch({channel:"chrome",headless:true})
const result=[]
try {
for (const r of ['r3','r4']){
 const d=join(root,r)
 const read=f=>JSON.parse(fs.readFileSync(join(d,f+'.json'),'utf8'))
 const before=read('before-cleanup')
 const flow=read('build')
 const token=flow.flow.goal.match(/潮汐[a-f0-9]{6}/)[0]
 for (const name of Object.keys(before).filter(f=>f.startsWith(join(d,'A','work'))&&f.endsWith(token+'\\index.html'))){
  const sha=createHash('sha256').update(fs.readFileSync(name)).digest('hex')
  const source=Object.entries(before).find(([k,v])=>!k.startsWith(join(d,'A','work'))&&v===sha&&flow.msg.text.includes(dirname(k)))
  const p=await browser.newPage({viewport:{width:1200,height:860},offline:true})
  const errors=[],network=[]
  p.on("pageerror",e=>errors.push(e.message))
  p.on('request',req=>{if(/^https?:/.test(req.url()))network.push(req.url())})
  await p.goto(pathToFileURL(name).href)
  const text=await p.locator("body").innerText()
  const tag=source?relative(d,source[0])[0]:'unknown'
  const device=tag==='B'?'云电脑':'云服务器',subject=tag==='B'?'春潮':'秋汐'
  const checks={source:!!source,hashMatches:before[name]===sha,reported:flow.msg.text.toLowerCase().includes(sha),token:text.includes(token),device:text.includes(device),title:text.includes(subject),noExternal:network.length===0,noException:errors.length===0}
  const datum={r,tag,source:source&&relative(d,source[0]),page:relative(d,name),sha,checks,errors,network,pass:Object.values(checks).every(Boolean)}
  await p.screenshot({path:join(d,'offline-'+tag+'.png')})
  result.push(datum)
  await p.close()
 }
}
}finally{await browser.close();fs.writeFileSync(join(root,'offline.json'),JSON.stringify(result,null,2));console.log(result.map(x=>[x.r,x.tag,x.pass,Object.keys(x.checks).filter(k=>!x.checks[k])]))}
