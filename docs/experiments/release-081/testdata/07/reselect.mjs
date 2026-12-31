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
 const c=true?await device('C','萤火',l,'萤火工作室'):null
 const peers=c?[b,c]:[b]
 if(mode.includes('plus')){await device('D','木槿',l,b);await device('E','晴岚',l,a)}
 for(const k of peers.slice().reverse()){await publish(k);await add(a,k);await dm(k,a)}

 await invite(a,goal)
 await respond(b,goal,false,'decline',45000)
 await a.page.locator('#coActions [data-co=reselect]').waitFor({timeout:40000})
 await a.shot('first-ended')
 await a.page.click('#coActions [data-co=reselect]')
 await a.page.locator('.co-person').filter({hasText:c.name}).locator('input[type=checkbox]').check()
 await a.shot('replacement')
 await a.page.click('#coop [data-co=start]')
 await respond(c,goal,true,'new-invite',49000)
 await wait(()=>jobs(a).some(j=>j.phase==='done'&&j.round===2),'finish2',140000)
 await sleep(3800)
 for(const x of clients)await x.shot('final')
 for(const x of [a,c])await detail(x,'delivered')
})
