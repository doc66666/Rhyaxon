import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
const mode=process.argv[3],returning=mode.includes('race'),late=mode.includes('late'),local=mode.includes('local'),control=mode==='control'
const goal1='给社区驿站交付一个能直接运行的 Node.js 快递柜计费工程。拆成柜位状态、费用结算、日终汇总和验收测试几个模块。入口 node main.js 从标准输入读一个 JSON 数组，每项字段为 id、op、box、at，op 为 put 或 get，at 是整分钟，按输入顺序处理。同一 id 只处理第一次。占用时拒绝再存，空柜拒绝取，取件时间早于存件拒绝且保留原件。每次成功取件前 30 分钟免费，超出部分每开始 15 分钟收 2 元，单次封顶 10 元。输出一行 JSON，含未取件数 open、成功取件数 picked、总费用 fee、拒绝次数 rejected，重复上报不计拒绝。请交付源码、使用说明和能直接用 node --test 运行的边界与集成测试。'
const goal2='为车站做一个 Node.js 区间票务工程。按区间库存、订单退款、营收报表拆模块，交付源码、说明和 node --test 可执行的集成测试。入口 node main.js 从标准输入读 JSON 数组，线路 A、B、C、D，每段容量 5。售票记录 {id,op:"buy",from,to,n}，退票记录 {id,op:"refund",order} 只允许整单退一次。每张每段 12 元。记录 id 首次生效，重复忽略。逆向、超售、无效和重复退款拒绝，失败不改变账款和库存。输出单行 JSON，left 为三段余票数组，net 为净收入，rejected 为被拒数。验证跨段、退票后再售以及非法输入。'
const goal3='请交付一个可在 Node.js 上直接运行的社区图书馆借阅结算工程，按库存、借还规则、逾期费、汇总和验收拆分模块。入口 node main.js 读取标准输入一行 JSON 数组，每项字段 id、op、book、user、day。每书只有一本，按顺序处理，id 重试只取第一次。borrow 在书可用且用户在借少于两本时成功，return 限该书当前借出用户，日期不得早于借出日。其他操作都拒绝且状态不变。每次借期 7 天，超期每日 2 元，单次上限 20 元。输出一行 JSON，含在借总数 open、成功归还次数 returned、累计费用 fee 和拒绝数 rejected。包含可读的使用文档、边界用例和 node --test 集成测试。'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 const layout=mode.includes('deep')?[['Y','海云','X'],['Z','白山','Y'],['E','杉林','Z'],['F','青藤','Y'],['G','黄河','F']]:[['Y','海云','X'],['Z','白山','X'],['E','杉林','X'],['G','黄河','X']]
 if(mode.includes('more'))layout.push(['H','滇池','E'])
 for(const [tag,name,via]of layout)all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const views=()=>online().flatMap(k=>(k['/api/flows']||[]).map(f=>({...f,atTag:k.tag})))
 const see=()=>views().map(f=>[f.atTag,f.id,f.phase,f.term,f.coordinator?.slice(-7),f.state])
 const maps=async label=>{log('sampling',{label,tags:online().map(x=>x.tag)});await Promise.all(online().map(z=>graph(z,label).catch(e=>log('map-error',{tag:z.tag,error:String(e).slice(0,110)}))))}
 await sleep(10500);await maps('baseline')
 const source=local?x:all.G,p=source.page,text=mode.includes('rail')?goal2:mode.includes('library')?goal3:goal1
 await p.selectOption('#execScope','project');await p.fill('#input',text);await p.click('#send');log('submit',{text,mode:'project',scenario:mode,tag:source.tag})
 const active=f=>f.phase==='running'&&Object.keys(f.partial||{}).length>=(mode.includes('mid')?Math.ceil(f.steps.length*.45):1)&&Object.keys(f.partial).length<f.steps.length
 const terminal=f=>['failed','cancelled','completed','blocked'].includes(f.phase)
 let victim=null
 const inFlight=f=>active(f)&&f.steps.some(st=>st.node!==f.coordinator&&f.state[st.id]==='running')
 if(mode.includes('hot'))await wait(()=>views().some(f=>inFlight(f)||terminal(f)),'inflight branch',165000,200).catch(()=>{})
 await wait(()=>views().some(f=>active(f)||terminal(f)),'midpoint',350000,200).catch(e=>log('no-midpoint',{note:String(e)}))
 let observed=views().find(active)
 if(observed){
  const m=JSON.parse(readFileSync(join(root,'baseline-G-map.json'))).labels
  victim=clients.find(k=>k.name===m[observed.coordinator])
  if(!victim)for(const k of clients){ const labels=JSON.parse(readFileSync(join(root,'baseline-'+k.tag+'-map.json'))).labels;victim=clients.find(c=>c.name===labels[observed.coordinator]);if(victim)break}
  if(!victim)throw Error('cannot identify coordinator '+JSON.stringify(Object.values(m)))
  log('interrupt',{tag:victim.tag,term:observed.term,view:see(),partial:Object.keys(observed.partial)})
  if(mode.includes('busy')){
   await wait(()=>views().some(f=>active(f)&&Object.values(f.state).includes('running')),'in flight',3000,120).catch(()=>{})
   await sleep(mode.includes("hot")?2400:650);log('cut-sample',{view:see()})
  }
  await victim.down()
  await sleep(5700);await maps('active')
  if(control){
   await sleep(55000);log('baseline-result',{view:see()})
  }else{
   await wait(()=>views().some(f=>f.term>observed.term||terminal(f)),'election',105000,250).catch(e=>log('no-election',{note:String(e)}))
   log('election',{view:see()})
   if(returning){await victim.up();await sleep(4300);await maps('back')}
   if(views().some(f=>f.term>observed.term)){
    await wait(()=>views().some(f=>f.term>observed.term&&terminal(f)),'terminal',550000,500).catch(e=>log('incomplete',{reason:String(e)}))
    await sleep(4500);log('finish',{view:see()})
    if(late){await maps('absent');await victim.up();await sleep(8500);await maps('back')}
    await wait(()=>online().every(k=>k['/api/flows']?.some(f=>f.term>observed.term&&f.phase==='completed')),'sync',55000,500).catch(e=>log('sync-miss',{view:see()}))
   }
  }
 }else{log('no-cut',{view:see()})}
 await sleep(8000);await maps('settled')
 for(const k of online())await k.shot('answer')
 await Promise.all(online().map(async k=>{
  const page=k.page
  try{
   await page.click('#dockTabs [data-value=results]');await sleep(1000);await k.shot('results')
   for(const card of await page.locator('.projectCard').all()){
    await card.click();await sleep(300);await k.shot('project')
    let seq=0
    for(const menu of await page.locator('[data-ui=fileMenu]').all()){
     await menu.click()
     const [d]=await Promise.all([page.waitForEvent('download',{timeout:8000}),page.locator('.fileMenu').getByText('另存为…').click()])
     const path=await menu.locator('..').locator('.listing').getAttribute('title')
     const name=d.suggestedFilename(),file='download-'+k.tag+'-'+(++seq)+'-'+name
     await d.saveAs(join(root,file));log('saved',{tag:k.tag,name,path,file,hash:createHash('sha256').update(readFileSync(join(root,file))).digest('hex')})
    }
    await page.locator('.projectBack').click()
   }
  }catch(e){log('save-error',{tag:k.tag,error:String(e).slice(0,140)})}
 }))
 log('final',{view:see()})
})
