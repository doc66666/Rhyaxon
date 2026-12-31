import {run,device,beacon,log,save,sleep,wait,clients,assert} from './lab.mjs'
import {add,publish,maps,dm,start,view,monitor,answer,board,attempt} from './crosslib.mjs'
await run(async()=>{
 const l=await beacon()
 const a=await device('A','青谷总台',l,'青谷工作室')
 const b=await device('B','海岬一号',l,'海岬小组')
 const c=await device('C','山雀主机',l,'山雀事务所')
 const d=await device('D','海岬二号',l,b)
 const all=[a,b,c,d]
 for(let x of [b,c])await publish(x,x===b?'海岬用户':'山雀用户')
 await sleep(1200)
 await attempt('ui-add',()=>add(a,b,true))
 if(!(await a.co()).Peers?.some(p=>p.Peer===b.id))await add(a,b)
 await add(a,c)
 await sleep(2700)
 const jobs=[]
 await attempt('simple',async()=>{
  await b.post('coop.trust',{peer:a.id,payload:{Text:'allow'}})
  let id=await start(a,'simple','simple','请独立核算活动人次。早场107人，午场92人，晚场81人，早午都来23人，早晚都来12人，午晚都来14人，三场都来6人。交付去重总人数、只来一场的人数、至少两场的人数，各附可复核算式。',[[b]])
  jobs.push({id,label:'simple',nodes:[a,b],promise:monitor([a,b],id,'simple')})
 })
 await attempt('joint',async()=>{
  let id=await start(a,'joint','joint','联合完成社区书包采购审核。现有本金10000元，原价每包78元，满100包全部九折，运费固定260元，须保留700元。按整数包求最多数量和剩余现金，验证再买一个不可行，同时测算供货量上限120包时结果，最终给出两方案的对照和推荐。',[[a,'汇总两种方案，独立校验所有数字并推荐'],[b,'计算没有供货上限时的最大数量和边界'],[c,'核算120包上限，算最终开销和余额']])
  jobs.push({id,label:'joint',nodes:[a,b,c],promise:monitor([a,b,c],id,'joint')})
  await Promise.all([answer(b,id),answer(c,id)])
 })
 await attempt('cross-code',async()=>{
  let id=await start(a,'code','joint','联合开发一个可离线运行的 Node.js CommonJS 库，只用标准库。根目录 merge.js 命名导出 merge(ranges) 合并形如 [[1,3],[3,5]] 的无序闭区间，相交或端点相同合并，间隔一个整数不合并，不修改输入，空数组返回 []，倒置区间抛 RangeError。用 node --test 验证交付。',[[a,'实现 merge.js 并编写简短使用文档'],[c,'独立编写 merge.test.js，覆盖包含、重叠、无序、端点相同、空输入、倒置和输入不变']],true)
  jobs.push({id,label:'code',nodes:[a,c],promise:monitor([a,c],id,'code')})
  await answer(c,id)
 })
 for(let x of [a,b,c])await attempt('dm-'+x.tag,async()=>{
  let t= x===a?'请核对今天的交接附件，回传编号。':x===b?'已收到，核对码 ZQ-728。':x===c?'独立通道，仅山雀可见 6C27。':''
  await dm(x,x===a?b:a,t,x===a?{name:'交接单 12-31.txt',body:'交接码 ZQ-728。保留原文件名。'}:null)
  await x.shot('messages')
 })
 await Promise.all(all.map(x=>attempt('map'+x.tag,()=>maps(x,'people','people'))))
 await Promise.all(all.map(x=>attempt('map-own'+x.tag,()=>maps(x,'own','subnet'))))
 for(let j of jobs)await attempt('run-board'+j.label,()=>board(j.nodes[0],'during-'+j.label,j.id))
 await Promise.all(jobs.map(j=>j.promise))
 for(let j of jobs)await Promise.all(j.nodes.map(x=>attempt('end-board'+j.label,()=>board(x,'end-'+j.label,j.id))))
 for(let x of all)await x.snap('final')
})
