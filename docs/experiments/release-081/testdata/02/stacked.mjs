import {run,device,beacon,log,sleep,publish,add,dm,invite,respond,finish,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),a=await device('A','青谷',l,'青谷事务所'),b=await device('B','海风',l,'海风工作室')
 await publish(b);await add(a,b)
 const goal='请帮我核对市集结算单。甲售出 18 件单价 16.8 元，退了 2 件。乙售出 9 件单价 29.9 元，使用了整单减 18 元券。平台按每店实收的 2.5% 收费，四舍五入到分。我要一份可以下载的结算明细 CSV 和两店最终到账总额。'
 const old='昨日对账请先审核，门店退货单与现金收支明细稍后补发。'
 await dm(b,a)
 await invite(a,old)
 const both=b.page.locator('#privateMessages .co-invite')
 await both.first().waitFor()
 await a.page.click('#coop [data-co=close]')
 await invite(a,goal)
 await both.nth(1).waitFor()
 await b.page.reload({waitUntil:'domcontentloaded'})
 await dm(b,a)
 await both.nth(1).waitFor()
 await b.shot('stacked')
 await respond(b,old,false,'first')
 await b.shot('one-left')
 if(await both.count()!==1)throw Error('wrong remaining card count')

 log('checkpoint',{visible:await b.page.locator('[data-co=chatAccept]').isVisible()})
 await respond(b,goal,true,'opened')
 await finish(a,'settlement')
 const p=a.page
 const files=p.locator('#coMain a[download]')
 for(let link of await files.all()){
   const get=p.waitForEvent('download',{timeout:12000});await link.click()
   const d=await get;let name=d.suggestedFilename().replace(/[\/\\:]/g,'_')
   await d.saveAs(join(root,'download-'+name));log('download',{name})
 }
 await a.shot('downloaded');await b.shot('received')
})
