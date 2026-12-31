import {log,save,wait,sleep,txt,append,assert,clients} from './lab.mjs'
export const publish=async(x,name)=>x.post("contacts.show",{id:x.id,material:name})
export async function add(x,y,useUI=false){
 const available=async()=> (await x.post('contacts.list',{id:x.id})).cards?.find(c=>c.invite.inviter.node===y.id)
 const card=await wait(available,'card '+y.tag,23000)
 if(useUI){
  let p=x.page
  await p.click('#scope [data-value="people"]')
  await p.click('#channels [data-ui="people"]')
  await p.waitForSelector('#peopleHub[open]:not([aria-busy])')
  await p.fill('#people-search',card.name)
  await x.shot('discover-'+y.tag)
  await p.locator('#people-rows .person').filter({hasText:card.name}).locator('[data-person=add]').click()
  await p.waitForSelector('#privateMessages')
  await x.shot('added-'+y.tag)
 }else await x.post('contacts.add',{id:x.id,payload:card})
 for(let [a,b] of [[x,y],[y,x]])await wait(async()=>(await a.co()).Peers?.some(p=>p.Peer===b.id),'pair '+a.tag+' '+b.tag,45000)
 log('paired',{a:x.tag,b:y.tag})
}
export async function maps(x,kind,label){
 let page=x.page
 await page.reload({waitUntil:'domcontentloaded'})
 await page.locator('#input').waitFor()
 await sleep(1150)
 await page.click('#dockTabs [data-value="network"]')
 await page.locator('.netMap').waitFor()
 if(kind==='people')await page.click('.netMap [data-ui="map"][data-value="people"]')
 await sleep(1400)
 let snap=await x.snap(label)
 let dom=await page.evaluate(()=>{
 const items=s=>Array.from(document.querySelectorAll('.netMap '+s))
 return {vertices:items('.netVertex').map(e=>({id:e.dataset.key,text:e.innerText,title:e.querySelector('button').title,box:e.getBoundingClientRect().toJSON()})),edges:items('.netWires path').map(e=>({data:{...e.dataset},type:e.getAttribute('class'),shape:e.getAttribute('d'),title:e.textContent})),text:document.querySelector('.netMap').innerText}
 })
 save(label+'-'+x.tag+'-map',dom)
 const screen=await x.shot(label)
 log('map',{tag:x.tag,kind,label,seen:dom.vertices.map(e=>e.text.slice(0,38)),edges:dom.edges.map(e=>e.type),overflow:screen.over})
}
export async function dm(x,y,text,file){
 let p=x.page
 await p.reload({waitUntil:'domcontentloaded'});await p.click('#scope [data-value="people"]')
 const selector='#channelsList [data-ui="direct"][data-value="'+y.id+'"]'
 await p.click(selector)
 await p.waitForSelector('#privateMessages')
 if(text){
   if(file)await p.setInputFiles('#dmPicker',{name:file.name,mimeType:'text/plain',buffer:Buffer.from(file.body)})
   await p.fill('#privateRoom textarea',text)
   await p.click('#privateRoom [data-ui=sendDM]')
   await p.locator('#privateMessages').getByText(text,{exact:true}).first().waitFor()
 }
 await sleep(1250)
 let status=await p.locator('#privateMessages').innerText()
 log('dm',{tag:x.tag,peer:y.tag,status})
 return status
}
export async function start(x,label,Mode,Goal,parties,Project=false){
 let Parties=parties.map(([y,Role=''])=>({Peer:y.id,Role,Preference:''}))
 log('submit',{tag:x.tag,label,Mode,Goal,Project,Parties})
 const id=await x.post('coop.start',{payload:{Mode,Goal,Project,Parties,Previous:"",Inherit:false}})
 log('submitted',{label,id})
 return id
}
export const view=async(x,id)=>(await x.co()).Jobs?.[id]
export async function answer(x,id,decision='accept'){
 let job=await wait(async()=>{let j=await view(x,id);return j&&j.Phase==='invited'&&j},'invite '+x.tag,60000)
 log('invite',{tag:x.tag,id,phase:job.Phase})
 await x.post('coop.'+decision,{id,payload:{Text:""}})
 log(decision,{tag:x.tag,id})
}
export async function board(x,label,id){
 let p=x.page
 await p.reload({waitUntil:'domcontentloaded'});await sleep(1200)
 let ok=await p.locator('#coopOpen').isVisible()
 if(ok)await p.click('#coopOpen')
 else {await p.click('#scope [data-value="people"]');await p.click('#channels [data-co="profile"]')}
 await p.waitForSelector('#coop[open]');await sleep(800)
 let card=p.locator('#coop [data-co=job][data-id="'+id+'"]')
 if(await card.count())await card.first().click()
 await sleep(600)
 let body=await x.shot(label)
 log('board',{tag:x.tag,label,visible:await card.count(),overflow:body.over,text:(await p.locator('#coop').innerText()).slice(-220)})
 await p.locator('#coop [data-co=close]').first().click()
}
export async function monitor(nodes,id,label,ms=750000){
 let past='',terminalAt=0
 const end=Date.now()+ms
 do{
  const jobs=await Promise.all(nodes.map(x=>view(x,id).catch(()=>null)))
  const states=jobs.map(j=>j&&[j.Phase,j.Paused,j.Reason,j.Reports.map(t=>t.State),j.Child,j.Answer?.length])
  if(txt(states)!==past){
   past=txt(states)
   append(label,{at:new Date(),jobs});log('phases',{label,states})
  }
  if(['done','stopped','failed','hung','left'].includes(jobs[0]?.Phase)){
    if(!terminalAt)terminalAt=Date.now()
    if(Date.now()-terminalAt>5500){
      log('terminal',{label,status:jobs[0].Phase,answer:jobs[0].Answer?.slice(0,220),reason:jobs[0].Reason})
      await Promise.all(nodes.map(x=>x.snap(label).catch(()=>{})))
      return jobs
    }
  }else terminalAt=0
  await sleep(1400)
 }while(Date.now()<end)
 log('observation-end',{label})
 return []
}
export async function attempt(label,fn){
 try{return await fn()}catch(e){log('caught',{label,error:String(e.stack).slice(0,390)})}
}
