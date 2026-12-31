import {run,device,beacon,log,save,sleep,wait,send,track,clients,assert,join,root,readFileSync,txt} from './lab.mjs'
import {add,publish,maps,dm,start,view,monitor,answer,board,attempt} from './crosslib.mjs'
await run(async()=>{
 let l=await beacon()
 const hub=await device('T0','集散中心',l,'江岸小组')
 const leaves=[]
 for(let i=1;i<=9;i++)leaves.push(await device('T'+i,'工作站'+['零','甲','乙','丙','丁','戊','己','庚','辛','壬'][i],l,hub))
 const examine=async(label,list)=>{
  log('inspect',{label})
  for(let offset=0;offset<list.length;offset+=4)await Promise.all(list.slice(offset,offset+4).map(x=>attempt(label+x.tag,()=>maps(x,'own',label))))
 }
 await sleep(14500)
 await examine('star',clients)
 const x=leaves[0]
 await x.page.click('[data-ui=leaveMap]')
 const m=await send(x,'plan','仅由工作站壬执行一次独立清点，按箱码去重，不要分给别的设备。批次 A 有 01、03、09、11，批次 B 有 03、04、09，批次 C 有 00、01、04、10。交付按箱码排序的 boxes.csv，列明每一箱所在批次，报告总箱数、跨批次数和无重复的箱码。')
 const id=m.planId
 await wait(async()=>{
  let v=(await hub.flows()).plans.find(p=>p.id===id)
  if(v)log('leader',{phase:v.phase,id,steps:v.steps?.map(s=>s.node),event:v.events?.at(-1)})
  return v&&['completed','blocked','failed','cancelled'].includes(v.phase)
 },'terminal',180000,3500).catch(e=>log('timeout',{error:e.message}))
 await sleep(4200)
 await x.shot('answer')
 await x.snap('answer');await hub.snap('answer')
 await examine('after',clients)
 await hub.stop()
 await sleep(18000)
 await examine('isolated',[leaves[0],leaves[4],leaves[8]])
 await hub.start();await sleep(14000)
 await examine('restored',clients)
 await x.page.click('[data-ui=leaveMap]');await sleep(1250);await x.shot('resumed')
})
