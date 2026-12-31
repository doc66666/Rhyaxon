import {save,root,join,sleep,assert,log} from './ui.mjs'
import {createHash} from 'node:crypto'
export async function visit(a,type='journal'){
 const panel=a.page,anchor=panel.locator('#coMain a[data-site-link]')
 const record={type,checks:[],pages:[],requests:[],errors:[],exceptions:[]}
 const put=()=>save('visit',record)
 const check=(k,b,detail='')=>{record.checks.push([k,!!b,detail]);put();log('web-check',{k,b:!!b})}
 let cur,subs=[]
 async function snap(label){
  await sleep(300)
  const state=await cur.evaluate(()=>({url:location.href,title:document.title,width:innerWidth,full:document.documentElement.scrollWidth,text:document.body.innerText,links:[...document.querySelectorAll('a,button,input,summary,[role=button]')].map(x=>[x.tagName,x.innerText||x.placeholder,x.href,x.value,x.getBoundingClientRect().width])}))
  record.pages.push({label,...state});put()
  await cur.screenshot({path:join(root,'site-'+label+'.png'),fullPage:true,timeout:7000})
  return state
 }
 const watch=p=>{
  p.setDefaultTimeout(5200)
  p.on('pageerror',e=>{record.errors.push(String(e));put()})
  p.on('response',r=>{
    if(!r.url().startsWith(record.origin+'/'))return
    const item={url:r.url(),status:r.status(),type:r.request().resourceType()};record.requests.push(item)
    subs.push(r.body().then(b=>{item.sha256=createHash('sha256').update(b).digest('hex')}).catch(()=>{}))
  })
 }
 try{
  record.url=await anchor.count()?await anchor.getAttribute('href'):''
  check('交付面板提供可点击的本机网站',/^http:\/\/127\.0\.0\.1:\d+\//.test(record.url))
  if(!record.url)return
  record.origin=new URL(record.url).origin
  check('最终挂载目录',new URL(record.url).pathname.startsWith('/'+type+'/'))
  const popped=panel.waitForEvent('popup',{timeout:8000});await anchor.click();cur=await popped
  await cur.waitForLoadState('domcontentloaded')
  const fromUI=await snap('popup')
  check('从实际界面打开',fromUI.url.startsWith(record.url)&&fromUI.text.trim().length>0)
  await cur.close()
  for(const width of [1366,390]){
   const context=await panel.context().browser().newContext({locale:'zh-CN',viewport:{width,height:850}})
   cur=await context.newPage()
   watch(cur)
   try{
    const doc=await cur.goto(record.url,{waitUntil:'load'})
    check(width+' 页面响应',doc?.status()===200)
    const home=await snap(width+'-home')
    check(width+' 无横向溢出',home.full<=width+1,home.full)
    if(type==='journal'){
     const titles=['港口日出','雨夜电车','山间步道']
     check(width+' 博客名及三篇标题',[...titles,'潮汐手记'].every(x=>home.text.includes(x)))
     check(width+' 标签',['海岸','城市','山野'].every(x=>home.text.includes(x)))
     const field=()=>cur.locator('input:not([type=hidden]):visible').first()
     await field().fill('月球海怪测试')
     const none=await snap(width+'-empty')
     check(width+' 无匹配提示',!titles.some(x=>none.text.includes(x))&&/无|没有|未|没找到|空|0 篇|0篇/.test(none.text))
     await field().fill('电车')
     const match=await snap(width+'-match')
     const only=x=>x.text.includes(titles[1])&&!x.text.includes(titles[0])&&!x.text.includes(titles[2])
     check(width+' 实时筛选',only(match))
     const action=cur.locator('a:visible,button:visible,[role=button]:visible').filter({hasText:/雨夜电车|全文|阅读|详情|继续读/}).first()
     if(await action.count())await action.click()
     else await cur.getByText('雨夜电车',{exact:false}).first().click()
     const article=await snap(width+'-article')
     check(width+' 文章深链',article.url!==match.url&&article.text.includes('雨夜电车')&&article.text!==match.text)
     await cur.reload()
     const reloaded=await snap(width+'-reload')
     check(width+' 刷新保留正文',reloaded.text.includes('雨夜电车')&&reloaded.url===article.url&&reloaded.text!==match.text)
     const reader=await panel.context().browser().newContext({viewport:{width,height:850}})
     const next=await reader.newPage();watch(next);await next.goto(article.url);await sleep(300)
     const shared=await next.locator('body').innerText()
     check(width+' 新读者独立打开原文',shared.includes('雨夜电车')&&shared!==match.text&&/返回|回到|首页|列表|文章目录/.test(shared))
     await reader.close()
     const back=cur.locator('button:visible,a:visible,[role=button]:visible').filter({hasText:/返回|回到|首页|列表|文章目录/}).first()
     await back.click()
     const returned=await snap(width+'-back')
     check(width+' 返回后保留搜索及结果',await field().inputValue()==='电车'&&only(returned))
    }else if(type==='press'){
     check(width+' 展示原始内容',['潮声周末','旧港散步'].every(x=>home.text.includes(x))&&/文章\s*1/.test(home.text))
     const read=()=>cur.getByRole('button',{name:'阅读全文'}).first()
     await read().click()
     const opened=await snap(width+'-open')
     check(width+' 实际展开正文',opened.text.includes('最后一班轮渡')&&!home.text.includes('最后一班轮渡'))
     await cur.getByRole('button',{name:'收起全文'}).first().click()
     check(width+' 实际收起',!(await snap(width+'-close')).text.includes('最后一班轮渡'))
     await read().click()
     check(width+' 再展开',(await snap(width+'-again')).text.includes('最后一班轮渡'))
    }else{
     await (await import('./other.mjs')).exercise({cur,check,width,home,snap})
    }
   }catch(e){record.exceptions.push(String(e).slice(0,520));check(width+' 交互完成',false)}
   finally{await Promise.allSettled(subs);await context.close();put()}
  }
  check('资源无异常',!record.errors.length&&!record.requests.some(x=>x.status>=400))
  await panel.locator('#coMain [data-co=stopSite]').click()
  await panel.locator('#coMain [data-co=startSite]').waitFor({timeout:12000});await a.shot('stopped-site')
  const offline=await fetch(record.url,{signal:AbortSignal.timeout(2000)}).then(()=>false).catch(()=>true)
  check('停止后地址失效',offline)
  await panel.locator('#coMain [data-co=startSite]').click()
  await anchor.waitFor({timeout:12000})
  record.restarted=await anchor.getAttribute('href')
  const reopen=panel.waitForEvent('popup',{timeout:8000});await anchor.click();cur=await reopen
  await cur.waitForLoadState('load')
  check('重新启动并打开',(await snap('restarted')).title===fromUI.title)
  await cur.close()
 }catch(e){record.exceptions.push(String(e).slice(0,500));check('部署生命周期可用',false)}
 finally{put()}
}
