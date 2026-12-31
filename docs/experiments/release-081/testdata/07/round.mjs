import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,join,root,clients,save,assert} from './ui.mjs'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const mode=process.argv[3],multi=mode.includes('three'),project=mode.includes('dev'),joint=multi||project||mode.includes('team')
const jobs=x=>x['coop.list']||[]
const goal=project?'给社团交付一个可以直接运行的 Node.js 器材借还小程序，拆分库存模块、命令行入口，附说明和可执行测试。node main.js 从标准输入读取一个 JSON 数组，每条记录为 {id,op,n}，op 取 borrow 或 return，n 是正整数。初始库存 12，借出不能超库存，归还不能超在借量。非法操作整笔拒绝，记录 id 只处理第一次。输出一行 JSON，含现有库存 stock、在借件数 out、拒绝笔数 rejected。':joint?'为社区团购做一份结算材料。苹果进货80箱，每箱成本42元，售出61箱，每箱65元，另报损3箱。梨进货55箱，每箱成本48元，售出49箱，每箱78元，另报损2箱。运费合计235元。交付可下载的结算 CSV 和给负责人的 Markdown 复核说明。逐项列出剩余库存、销售额、售出成本和报损金额，核算扣除报损和运费后的净收益，检查两份文件数据是否一致。':'给书店做一份有下载链接的盘点 CSV，列出账面、实盘、实盘减账面、差异金额。甲店期初150、到货35、售出95、实盘88，单价28元。乙店期初83、到货110、售出74、实盘123，单价16元。写明净差额和绝对差额总计。'
const job=x=>jobs(x).find(j=>j.goal===goal),state=x=>job(x)?.phase
const end=x=>['done','left','stopped','hung','failed','declined'].includes(state(x))
async function detail(x,label){
 let p=x.page
 if(!await p.locator('#coMain').isVisible())await p.locator('#privateMessages .co-thread article').filter({hasText:goal.slice(0,9)}).locator('[data-co=job]').first().click({timeout:9000})
 await p.locator('#coMain').waitFor();await sleep(700);await x.shot(label)
 log('detail',{tag:x.tag,label,body:await p.locator('#coMain').innerText(),actions:await p.locator('#coActions').innerText()})
 let i=0
 for(const link of await p.locator('#coMain a[download]').all()){
   const [d]=await Promise.all([p.waitForEvent('download'),link.click()])
   const name=d.suggestedFilename(),file='download-'+x.tag+'-'+(++i)+'-'+name
   await d.saveAs(join(root,file));log('download',{name,tag:x.tag,file,sha:createHash('sha256').update(readFileSync(join(root,file))).digest('hex')})
 }
}
await run(async()=>{
 const l=await beacon(),a=await device('A','松风',l,'松风事务所'),b=await device('B','溪谷',l,'溪谷工作室')
 const c=multi?await device('C','萤火',l,'萤火工作室'):null
 const peers=c?[b,c]:[b]
 if(mode.includes('plus')){await device('D','木槿',l,b);await device('E','晴岚',l,a)}
 for(const k of peers.slice().reverse()){await publish(k);await add(a,k);await dm(k,a)}
 if(mode.includes("offline")){await b.down();await sleep(4900)}
 await a.shot('start');await invite(a,goal,joint,c?[c]:[],project)
 if(mode.includes("offline")){await sleep(5100);await a.shot('queued');await b.up();await dm(b,a)}
 await Promise.all(peers.map(x=>x.page.locator('[data-co=chatAccept]').first().waitFor({timeout:95000})))
 await a.shot('offered')
 if(mode.includes('extra')){
  await a.page.fill('#coNote','请在结论最后加一行盘点批次号 Q71。')
  await a.page.click('#coActions [data-co=add]');await sleep(3000)
  await a.shot('added');await b.shot('new-note')
 }
 for(const k of peers)await respond(k,goal,true,'accept')
 if(mode.includes('planning')){
  await wait(()=>state(a)==='preparing'||end(a),'in planning',65000,90)
  if(!end(a)){await a.shot('preparing');await a.down();await sleep(5200);await a.up();await dm(a,b);await a.shot('returning')}
 }
 if(mode.includes('receiver')){
   await wait(()=>state(b)==='running'||end(b),'receiver active',100000,100)
   if(!end(b)){await b.shot('executing');await b.down();await sleep(6000);await a.shot('lost-contact');await b.up();await dm(b,a);await b.shot('receiver-back')}
 }
 if(mode.includes('park')){
  await wait(()=>state(a)==='running'||end(a),'start running',95000)
  if(!end(a)){
   await a.page.click('#coActions [data-co=pause]')
   await wait(()=>job(b)?.paused,'pause reached recipient',44000)
   await b.shot('park');await b.down();await sleep(8000);await b.up();await dm(b,a);await sleep(3000)
   log('after-park',{a:state(a),b:state(b),ap:job(a)?.paused,bp:job(b)?.paused})
   await b.shot('parked-return')
   if(!end(a)){await a.page.click('#coActions [data-co=resume]');await a.shot('resumed')}
  }
 }
 if(mode.includes('reboot')){
  await wait(()=>state(a)==='running'||end(a),'start running',75000)
  if(!end(a)){await a.shot('running');await a.down();await sleep(13000);await b.shot('outage');await a.up();await dm(a,b);await sleep(2300);await a.shot('back')}
 }
 await wait(()=>end(a)||state(b)==='hung','settlement',410000,450).catch(e=>log('deadline',{reason:String(e)}))
 await sleep(4800)
 log('outcome',{states:clients.map(x=>[x.tag,state(x),job(x)?.reason]),files:clients.map(x=>[x.tag,job(x)?.files?.length])})
 for(const k of clients)await k.shot('settled')
 for(const k of [a,...peers])await detail(k,'detail').catch(e=>log('detail-error',{tag:k.tag,error:String(e).slice(0,160)}))
})
