import {run,device,beacon,log,sleep,publish,add,dm,invite,respond,finish,clients,join,root} from './ui.mjs'
await run(async()=>{
 const project=process.argv[3]==='project'
 const l=await beacon(),a=await device('A','青谷',l,'青谷事务所'),b=await device('B','海风',l,'海风工作室')
 const c=project?null:await device('C','山雀',l,'山雀社区')
 const d=await device('D','星河',l,b)
 await publish(b);if(c)await publish(c)
 await add(a,b)
 if(c)await add(a,c)
 await dm(a,b)
 const p=a.page
 await p.fill('#privateRoom textarea','你好，请留意接下来这份协作邀请。')
 await p.click('#privateRoom [data-ui=sendDM]')
 await dm(b,a);await b.page.locator('#privateMessages').getByText('你好，请留意接下来这份协作邀请。').waitFor()
 if(c)await dm(c,a)
 const goal=project?'做一个可以离线使用的运费核算包。Node.js 标准库，入口运单.js 导出 freight(grams,zone)，以分为单位返回运费。首重含1000克，同城800分、异地1200分；每增加不足或满500克分别加200分、350分。克数必须是正整数，区域只接受“同城”和“异地”，非法输入抛异常。需要源码、简明使用说明及自动化测试，拿到文件后可以直接运行 node --test。':'请做社区展会的预算决策。场地租金3600元，票价68元，平台费按每张实售票收取3元，每人材料费17元，另有固定赞助1500元。容纳上限180人。比较实售42、96和150人时的净利润，算出保本人数，再考虑赞助取消且材料价格上涨20%的情况。给出两种情况下能否办展的建议和可复核的计算过程。'
 await invite(a,goal,true,c?[c]:[],project)
 await Promise.all((c?[b,c]:[b]).map(x=>respond(x,goal,true,'approval',100000)))
 await finish(a,project?'project':'budget',370000)
 await Promise.all(clients.map(x=>x.shot('terminal')))
 const files=p.locator('#coMain a[download]')
 for(let link of await files.all()){
   const get=p.waitForEvent('download',{timeout:12000});await link.click()
   const d=await get;let name=d.suggestedFilename().replace(/[\/\\:]/g,'_')
   await d.saveAs(join(root,'download-'+name));log('download',{name})
 }
})
