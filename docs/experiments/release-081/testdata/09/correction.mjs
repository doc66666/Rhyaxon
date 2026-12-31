import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert,finish,collect,supplement,thread,leave} from './ui.mjs'

const later=process.argv[3]==='live'
const task='为社区公益跑筹备处做三份交付。报名.csv 是 12 个队的清单，三列为队号、人数、报名费（元），队号 R01 至 R12，人数是队号数值加 4，原定每人 8 元。物资.csv 三列为队号、水瓶数、毛巾数，每人两瓶水一条毛巾。决算.md 汇总人数、报名费总额、总水瓶和毛巾数，附签到安排。两张表都按队号排序且不加合计行。'
const changes=['报名费统一改为每人 11 元。','改为每人三瓶水。','签到安排写明在南门小广场，签到口令为晨曦-806。']
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室'),c=await device('C','萤火',l,'萤火工作室')
 for(const t of [c,b]){await publish(t);await add(a,t);await dm(t,a)}

 await invite(a,task,true,[c])
 await Promise.all([respond(b,task,true,'first',110000),respond(c,task,true,'second',110000)])
 await Promise.all([thread(b,task),thread(c,task)])
 await wait(()=>a['coop.list']?.some(j=>later?j.phase==='running'&&j.reports.some(r=>r.state==='done'):j.phase==='running'),'running',180000)
 await Promise.all([b,c].map(x=>x.page.locator('#coNote').waitFor({timeout:10000})))
 const p=a.page
 await p.click('#coActions [data-co=pause]')
 await p.locator('#coActions [data-co=resume]').waitFor()
 const users=[a,b,c]
 const available=await Promise.all(users.map(x=>x.page.locator('#coNote').isVisible()))
 log('authors',{available})
 await Promise.all(users.map(x=>x.shot('editing')))
 await Promise.all(users.map((x,i)=>available[i]?supplement(x,changes[i]):null))
 await sleep(1850);await Promise.all(users.map(x=>x.shot('progress')))
 await p.locator('#coMain').getByText(/补充 3 ·/).first().waitFor()
 await supplement(c,'更正刚才的补充。最终报名费以每人 12 元为准，签到点改为北门大厅，口令不变。')
 await p.locator('#coMain').getByText(/补充 4 ·/).first().waitFor()
 await a.shot('ordered');await p.click('#coActions [data-co=resume]')
 await collect(a,'race')
 await sleep(3200)
 await Promise.all(users.map(x=>x.shot('final')))
})
