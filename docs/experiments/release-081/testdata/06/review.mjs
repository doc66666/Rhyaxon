import {createRequire} from 'node:module'
import {pathToFileURL,fileURLToPath} from 'node:url'
import {join,dirname} from 'node:path'
import assert from 'node:assert/strict'
const root=dirname(fileURLToPath(import.meta.url))
const {chromium}=createRequire(join(process.cwd(),'package.json'))('playwright-core')
const b=await chromium.launch({channel:'chrome',headless:true})
try {
 for (const width of [1440,820,375]){
  const p=await b.newPage({viewport:{width,height:940}})
  const errors=[]
  p.on('pageerror',e=>errors.push(String(e)))
  await p.goto(pathToFileURL(join(root,'index.html')).href)
  await p.evaluate(async()=>{await Promise.all(Array.from(document.images).map(i=>{i.loading='eager';return i.decode()}))})
  for(const s of await p.locator('summary').all())await s.click()
  const q=await p.evaluate(()=>[document.documentElement.scrollWidth,document.querySelectorAll('details[open]').length,document.images.length])
  assert.deepEqual(q,[width,4,12]);assert.deepEqual(errors,[])
  console.log('OK',...q)
  await p.close()
 }
}finally{await b.close()}
