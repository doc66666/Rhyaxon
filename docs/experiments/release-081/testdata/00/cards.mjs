import {run,device,beacon,log,save,sleep,wait,clients,assert,txt} from './lab.mjs'
import {add,publish,dm,start,view,answer,board,attempt} from './crosslib.mjs'
await run(async()=>{
 let l=await beacon()
 let a=await device('U','主办方',l,'甲公司'),b=await device('V','核对方',l,'乙公司')
 await publish(b,'海风');await sleep(1000);await add(a,b,true)
 await dm(a,b,'测试会议邀请状态，请拒绝本轮待办。');await sleep(1800);await dm(b,a)
 for(const [label,method] of [['stay','simple'],['reopen','joint']]){
   let id=await start(a,label,method,'测试合作流程，请勿启动。'+label,method==='simple'?[[b]]:[[a,'准备审查资料'],[b,'复核登记数据']])
   let invited=await wait(async()=>(await view(b,id))?.Phase==='invited','invite',22000)
   let t=Date.now()
   if(label==='reopen')await dm(b,a)
   let p=b.page,accept=p.locator('[data-co=chatAccept][data-id="'+id+'"]')
   await attempt(label,async()=>{
    await accept.waitFor({state:'visible',timeout:12000})
    log('card-ready',{label,elapsed:Date.now()-t})
   })
   await b.shot('before-'+label);await b.snap('before-'+label)
   let decline=p.locator('[data-co=chatDecline][data-id="'+id+'"]')
   if(await decline.isVisible())await decline.click()
   else await answer(b,id,'decline')
   await sleep(3700)
   await b.shot('after-'+label);await b.snap('after-'+label)
   await board(a,'declined-'+label,id)
   log('declined',{label,sender:(await view(a,id)).Phase,receiver:(await view(b,id)).Phase})
 }
})
