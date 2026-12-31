import {run,device,beacon,log,sleep,graph,clients,wait} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),mode=process.argv[3]||'device',a=await device('X','青石',l,'港湾工作室')
 if(mode!=='device'){
  let b=await device('Y','云海',l,a,'数据处理','数据清洗、计算、编程与报表',['数据','node'])
  let c=await device('Z','远山',l,mode==='plan'?b:a,'质量核验','核对资料与测试程序',['测试','数据','node'])
  const d=await device('W','浅滩',l,b)
  const e=await device('E','飞鸟',l,c,'财务分析','财务分析与对账',['数据','财务'])
  await device('F','山峰',l,d)
  await device('G','雨林',l,e)
  await sleep(14500)
  await Promise.all(clients.map(x=>graph(x,'network')))
 }
 const p=a.page
 const goals={device:'我想知道活动最便宜的用车方案。共 117 位乘客，19 座每辆 470 元，33 座每辆 750 元，47 座每辆 1080 元，每种最多 3 辆，总车数不能超过 5 辆。总价相同选空座少的。请给我最优和次优两种方案，并交付包含全部可行组合的 CSV，方便我自己复核。',plan:'帮我做采购审计。三家仓库的期初、入库、出库、实盘数量分别为 北仓(125,18,36,106)、南仓(90,42,21,112)、西仓(37,33,58,11)。每件成本分别是12.8、23.5、46元。我要可下载的明细表和一份可直接发给经理的简短报告，说明各仓账实差异、净损益及绝对差异金额，并做交叉复核。',swarm:'周末集市三家门店合并对账。东店卖出120件，每件25元，退货8件，成本每件10元，固定费240元。西店90件，单价32元，退5件，成本14元，固定费300元。南店147件，单价18元，退17件，成本7元，固定费180元。退货都能重新售卖，不计退货成本。平台按各店实收的3%收取手续费。三店共担920元推广费，按各店实收比例分摊，保留到分，尾差给南店。我要一份可下载的三店利润明细CSV，核对合计，并在回复中比较各店利润和利润率的排名，说明销量冠军是不是利润冠军。'}
 async function submit(m,text){
   if(m!=='device'||await p.locator('#execScope').inputValue()!=='device'){
     const s=p.locator('#execScope')
     await s.waitFor();await s.selectOption(m)
     if(await s.inputValue()!==m)throw Error('mode')
   }
   await p.fill('#input',text);await p.click('#send')
   log('chat',{m,text})
 }
 await submit(mode,goals[mode]);await sleep(3900);await a.shot('sent')
 if(mode!=='device')await submit('device','这条只需要回答 37 乘 23 是多少。')
 let prev='',last=Date.now()
 for(let i=0;i<520;i++){
  await sleep(1900)
  let result=(await p.locator('.message.reply').allInnerTexts()).join('\n')
  if(result!==prev){prev=result;last=Date.now();log('answer',{result:result.slice(-2400)})}
  if(Date.now()-last>12500&&prev&&/明细|可行组合|表格|[.](csv|xlsx|md)|失败|遇到阻碍|无法|未完成/.test(prev))break
 }
 if(!/明细|可行组合|表格|[.](csv|xlsx|md)|失败|遇到阻碍|无法|未完成/.test(prev)) log('observation-ended',{})
 await a.shot('final')
 if(mode!=='device')await Promise.all(clients.map(x=>graph(x,'after')))
 await p.click('#dockTabs [data-value=tasks]');await sleep(1300);await a.shot('task')
})
