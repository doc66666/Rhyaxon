import {createRequire} from 'node:module'
import {writeFile} from 'node:fs/promises'
const {chromium}=createRequire(import.meta.url)(process.env.LAB_PW)
const [url,dir,variant]=process.argv.slice(2)
const browser=await chromium.launch({channel:'chrome',headless:true})
const results=[]
try{
 for(const width of [390,560,561,1366]){
  const page=await browser.newPage({viewport:{width,height:680}})
  const res=await page.goto(url)
  await page.getByRole('button',{name:'诗歌'}).click()
  const text=await page.locator('body').innerText()
  const rows=await page.locator('article').evaluateAll(articles=>articles.map(a=>({title:a.querySelector('h2').innerText,hidden:a.hidden,style:getComputedStyle(a).display,rect:a.getBoundingClientRect().height})))
  const ok=text.includes('早春')&&!text.includes('雨声')
  await page.screenshot({path:dir+'/observe-'+variant+'-'+width+'.png'})
  results.push({width,status:res.status(),text,rows,ok})
  await page.close()
 }
}finally{await browser.close()}
await writeFile(dir+'/observe-'+variant+'.json',JSON.stringify(results,null,2))
console.log(variant,results.map(v=>[v.width,v.ok]))
