import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
const mode=process.argv[3],returning=mode.includes('race'),late=mode.includes('late'),local=mode.includes('local'),control=mode==='control'
const goal1='给社区驿站交付一个能直接运行的 Node.js 快递柜计费工程。拆成柜位状态、费用结算、日终汇总和验收测试几个模块。入口 node main.js 从标准输入读一个 JSON 数组，每项字段为 id、op、box、at，op 为 put 或 get，at 是整分钟，按输入顺序处理。同一 id 只处理第一次。占用时拒绝再存，空柜拒绝取，取件时间早于存件拒绝且保留原件。每次成功取件前 30 分钟免费，超出部分每开始 15 分钟收 2 元，单次封顶 10 元。输出一行 JSON，含未取件数 open、成功取件数 picked、总费用 fee、拒绝次数 rejected，重复上报不计拒绝。请交付源码、使用说明和能直接用 node --test 运行的边界与集成测试。'
const goal2='为车站做一个 Node.js 区间票务工程。按区间库存、订单退款、营收报表拆模块，交付源码、说明和 node --test 可执行的集成测试。入口 node main.js 从标准输入读 JSON 数组，线路 A、B、C、D，每段容量 5。售票记录 {id,op:"buy",from,to,n}，退票记录 {id,op:"refund",order} 只允许整单退一次。每张每段 12 元。记录 id 首次生效，重复忽略。逆向、超售、无效和重复退款拒绝，失败不改变账款和库存。输出单行 JSON，left 为三段余票数组，net 为净收入，rejected 为被拒数。验证跨段、退票后再售以及非法输入。'
const goal3='请交付一个可在 Node.js 上直接运行的社区图书馆借阅结算工程，按库存、借还规则、逾期费、汇总和验收拆分模块。入口 node main.js 读取标准输入一行 JSON 数组，每项字段 id、op、book、user、day。每书只有一本，按顺序处理，id 重试只取第一次。borrow 在书可用且用户在借少于两本时成功，return 限该书当前借出用户，日期不得早于借出日。其他操作都拒绝且状态不变。每次借期 7 天，超期每日 2 元，单次上限 20 元。输出一行 JSON，含在借总数 open、成功归还次数 returned、累计费用 fee 和拒绝数 rejected。包含可读的使用文档、边界用例和 node --test 集成测试。'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组'),p=x.page
 if(!mode.includes('solo')){
  const y=await device('Y','杉林',l,x)
  await device('G','白山',l,y)
 }
 const views=(c=x)=>c['/api/flows']||[], plan=(c=x)=>views(c).find(f=>f.goal===text)
 const messages=()=>x['/api/state']?.messages||[]
 const text=mode.includes('rail')?goal2:mode.includes('library')?goal3:goal1
 const terminal=f=>f&&['failed','cancelled','completed','blocked'].includes(f.phase)
 const say=async(m,t)=>{
  const begin=Date.now()
  await p.selectOption('#execScope',m)
  await p.fill('#input',t);await p.click('#send')
  await wait(async()=>await p.inputValue('#input')==='','composer clear',18000,120)
  log('submit',{tag:x.tag,mode:m,text:t,ms:Date.now()-begin})
 }
 const chat=async t=>{
  const seen=new Set(messages().filter(m=>m.role==='assistant').map(m=>m.id))
  const begin=Date.now()
  await say("device",t)
  const reply=await wait(()=>messages().find(m=>m.role==='assistant'&&!m.planId&&!seen.has(m.id)),'chat in background',150000,200)
  log('chat',{question:t,answer:reply.text,ms:Date.now()-begin})
  await x.shot('chat-'+seen.size)
 }
 const tasks=()=>p.click('#dockTabs [data-value=tasks]')
 const close=()=>p.click('#dock [data-ui=collapse]')
 await sleep(clients.length>1?6500:1100)
 for (const c of clients)await graph(c,'baseline')
 await say('project',text)
 await wait(()=>plan()&&(plan().phase==='running'||terminal(plan())),'started',230000)
 if(terminal(plan()))throw Error('early terminal '+plan().phase)
 await tasks()
 const ctrl=op=>p.locator('[data-plan-control="'+op+'"][data-id="'+plan().id+'"]:visible').first()
 await ctrl('pause').click()
 await wait(()=>plan().paused,'pause',18000)
 log('paused',{id:plan().id,states:plan().state});await x.shot('pause')
 await close()
 await chat('我们另外讨论一件事。周三读书会第一场有17人，第二场有25人，其中3人两场都参加。共有多少位不同的读者？')
 await chat('上条读书会的统计再加上两位只参加第二场的新读者，现在一共多少人？')
 if(!plan().paused) throw Error('pause leaked')
 await x.shot('paused-chat')
 if(mode.includes('solo')){
  await say('plan','继续')
 }else{
  const extra='给刚才的读书会写一份简短的分组建议。45 人，9 人一组，每组各发 2 套材料，请包含总组数和材料总套数。'
  await say('plan',extra)
  await wait(()=>views().find(d=>d.goal===extra),'side plan',30000)
  log('parallel',{id:plan().id,other:views().find(d=>d.goal===extra).id,stillPaused:plan().paused})
  await tasks()
  if(!await ctrl('resume').isVisible())await p.locator('#taskRail [data-ui=task]').filter({hasText:text.slice(0,6)}).first().click()
  await ctrl('resume').click()
  await close()
 }
 await wait(()=>!plan().paused,'resume',25000)
 log('resume',{id:plan().id,states:plan().state})
 await wait(()=>terminal(plan())&&views().every(terminal),'finish',490000)
 await wait(()=>clients.every(c=>plan(c)?.phase===plan().phase&&plan(c)?.deliveries?.['']?.digest===plan().deliveries?.['']?.digest),'sync',55000).catch(e=>log('sync-error',{reason:String(e)}))
 await sleep(5000)
 await tasks();await x.shot("task-final");await close()
 const online=()=>clients
 const see=()=>clients.map(c=>[c.tag,plan(c)?.id,plan(c)?.phase,plan(c)?.term])
 await Promise.all(online().map(c=>graph(c,'settled')))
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
