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
 await hub.stop()
 await sleep(18000)
 await examine('isolated',leaves)
 await leaves[4].stop();await sleep(18000);await examine('double',leaves.filter(v=>v!==leaves[4]));await leaves[4].start();await hub.start();await sleep(14000)
 await examine('restored',clients);await sleep(52000);await examine('settled',clients)
 await x.page.click('[data-ui=leaveMap]');await sleep(1250);await x.shot('resumed')
})
