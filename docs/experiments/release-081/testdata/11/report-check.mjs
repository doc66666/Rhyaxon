import {createRequire} from 'node:module'
import {fileURLToPath} from 'node:url'
import {dirname,join} from 'node:path'
import {writeFileSync} from 'node:fs'
const d=dirname(fileURLToPath(import.meta.url))
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const browser=await chromium.launch({channel:'chrome',headless:true})
try{
 for(const width of [390,1440]){
  const page=await browser.newPage({viewport:{width,height:920}})
  await page.goto(new URL('./index.html',import.meta.url).href)
  const out=await page.evaluate(async()=>{
   const imgs=[...document.images]
   await Promise.all(imgs.map(i=>{i.loading='eager';return i.decode()}))
   return {title:document.title,images:imgs.length,width:innerWidth,full:document.documentElement.scrollWidth,broken:[...document.querySelectorAll('a[href^="#"]')].filter(a=>!document.querySelector(a.hash)).length}
  })
  console.log(out)
  if(out.full!==width||out.broken)process.exitCode=1
  await page.close()
 }
}finally{await browser.close()}
