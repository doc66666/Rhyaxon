import {presets} from './src/provider'
import {mountBrand} from './src/brand'
import {threads} from './src/threads'
const $=id=>document.getElementById(id)
let state={}, busy=false, waiting, mode='create', editing=false, provider
const note=(message='',bad=false)=>{$('note').textContent=message;$('note').classList.toggle('error',bad)}
async function post(path,data){
 const res=await fetch(path,{method:'POST',headers:{'Content-Type':'application/json','X-Rhyaxon-Local':'settings'},body:JSON.stringify(data)})
 if(!res.ok)throw new Error(await res.text()||'连接中断，请重试')
 return res.json()
}
const api=(op,values={})=>post('/api/setup',{op,...values})
async function run(action,label){
 if(busy)return
 busy=true
 clearTimeout(waiting)
 note(label)
 const disabled=[...document.querySelectorAll('button:not(:disabled)')]
 disabled.forEach(b=>b.disabled=true)
 try{await action()}catch(e){note(e.message,true)}
 finally{disabled.forEach(b=>b.disabled=false);busy=false}
}
function show(id,step){
 document.querySelectorAll('section').forEach(s=>s.hidden=s.id!==id)
 $('steps').hidden=!step
 $('summary').hidden=!!step
 document.querySelectorAll('li').forEach((li,i)=>{
  if(i+1===step)li.setAttribute('aria-current','step')
  else li.removeAttribute('aria-current')
  li.classList.toggle('complete',i+1<step)
 })
}
function drawOffer(parent){
 $(parent).append($('offer'))
 $('offer').hidden=false
 $('valid').hidden=$('revoke').hidden=!state.offer
 $('value').textContent=state.offer||''
 $('copy').textContent='复制'
 $('renew').textContent=state.offer?'换一个邀请码':'生成子网邀请码'
 $('until').textContent=state.offer?'可供多台设备重复使用，有效至 '+new Date(state.expires).toLocaleString('zh-CN',{hour12:false})+'。入网时请保持本机在线。':''
}
function choose(m){
 mode=m
 const create=m==='create'
 $('nameLabel').hidden=!create
 $('codeLabel').hidden=create
 $('code').required=!create
 $('networkName').required=create
 $('create').setAttribute('aria-pressed',String(create))
 $('join').setAttribute('aria-pressed',String(!create))
 $('networkHelp').textContent=create?'创建后生成子网邀请码，可邀请你的其他设备加入。':'从已有设备的「灯塔与子网」复制 24 小时内有效的子网邀请码。'
 $('choose').textContent=create?'创建并获取邀请码':'验证并继续'
 note()
}
function preset(){
 const s=presets[$('service').value]
 $('model').value=s.name
 $('base').value=s.base
 $('protocol').value=s.protocol
 $('key').value=''
 advanced(!s.base)
}
function advanced(on){$('advanced').hidden=!on;$('options').setAttribute('aria-expanded',String(on));$('options').textContent=on?'收起接口设置':'接口设置'}
function fill(d){
 $('role').value=d.role||''
 $('description').value=d.description||''
 $('tags').value=(d.tags||[]).join('，')
 $('draft').hidden=false
 $('scan').classList.remove('primary')
 $('scan').textContent='重新生成'
 $('privacy').hidden=true
}
function render(data){
 state=data
 note()
 $('offer').hidden=true
 if(!state.configured||editing){
  show('connect',1)
  $('lighthouseForm').hidden=!!state.address
  $('registered').hidden=$('provider').hidden=!state.address
  $('registeredIP').textContent=state.address||''
  $('dismiss').hidden=!editing
  $('remember').hidden=!provider.canSave
  return
 }
 if(state.done){
  show('manage',0)
  $('myNetwork').textContent=state.network
  $('myDevice').textContent=state.device
  $('current').textContent=state.address
  drawOffer('existingInvite')
  return
 }
 if(!state.network){
  show('network',2)
  $('light').textContent='已登记 · '+state.address
  $('modes').hidden=state.mode==='upgrade'
  choose(state.mode==='upgrade'?'create':mode)
  if(state.mode==='upgrade'){
   $('networkHelp').textContent='为原有子网命名，保留已有设备身份与连接。'
   $('choose').textContent='沿用原有子网'
  }
  return
 }
 show('profile',3)
 $('joining').textContent='即将加入「'+state.network+'」'
 if(state.mode==='create')drawOffer('newInvite')
 $('change').hidden=state.mode!=='join'
 if(state.draft?.name){
  $('deviceName').value=state.draft.name
  fill(state.draft)
 }
 if(state.pending)waitForPair()
}
function waitForPair(){
 $('finish').textContent="立即重试"
 $('note').scrollIntoView({block:"nearest"})
 note('正在等待发出邀请的设备上线，将自动继续，无需再次填码。')
 waiting=setTimeout(()=>run(()=>finish(true),'正在恢复连接…'),6000)
}
async function finish(retry){
 const data=retry?await api('retry'):await api('finish',{draft:{name:$('deviceName').value,role:$('role').value,description:$('description').value,tags:$('tags').value.split(/[，、,\s]+/u).filter(Boolean)}})
 if(data.waiting){state.pending=true;waitForPair();return}
 if(data.done)location.replace('/')
}
$('lighthouseForm').onsubmit=e=>{
 e.preventDefault()
 run(async()=>{
  const data=await api('register',{address:$('address').value,code:$('ticket').value})
  $('ticket').value=''
  render(data)
 },'正在验证灯塔…')
}
$('service').onchange=preset
$('options').onclick=()=>advanced($('advanced').hidden)
$('base').oninput=()=>{$('key').value=''}
$('editModel').onclick=()=>{editing=true;render(state)}
$('dismiss').onclick=()=>{editing=false;render(state)}
$('provider').onsubmit=e=>{
 e.preventDefault()
 run(async()=>{
  await post('/api/local-model',{action:'apply',base:$('base').value,name:$('model').value,protocol:$('protocol').value,effort:'high',key:$('key').value,save:$('save').checked})
  $('key').value=''
  editing=false
  const data=await api('status')
  if(data.done)location.replace('/')
  else render(data)
 },'正在应用模型设置…')
}
$('create').onclick=()=>choose('create')
$('join').onclick=()=>choose('join')
$('networkForm').onsubmit=e=>{
 e.preventDefault()
 run(async()=>{
  try{render(await api(mode,mode==='create'?{name:$('networkName').value}:{code:$('code').value}))}
  catch(e){render(await api('status'));throw e}
  $('code').value=''
  $('deviceName').focus()
 },'正在验证网络…')
}
$('change').onclick=()=>run(async()=>{
 if(state.pending||state.draft?.name){
  choose('join');show('network',2);$('create').hidden=true
  $('light').textContent='请输入同一子网的新邀请码。'
 }else render(await api('back'))
})
$('scan').onclick=()=>{
 if(!$('deviceName').reportValidity())return
 run(async()=>{
  try{
   const d=await api('scan',{draft:{name:$('deviceName').value},hint:$('hint').value})
   fill(d);note('档案已生成，可以直接修改。');$('finish').scrollIntoView({block:'nearest'})
  }catch(e){if($('draft').hidden)fill({});throw e}
 },'正在扫描本机环境并生成档案…')
}
$('deviceForm').onsubmit=e=>{
 e.preventDefault()
 if($('draft').hidden){$('scan').click();return}
 run(()=>finish(false),'正在保存设备档案并加入子网…')
}
$('copy').onclick=async()=>{try{await navigator.clipboard.writeText(state.offer);$('copy').textContent='已复制'}catch{$('value').focus();const range=document.createRange();range.selectNodeContents($('value'));const sel=getSelection();sel.removeAllRanges();sel.addRange(range);note('已选中邀请码，按 Ctrl+C 复制。')}}
for(const op of ['renew','revoke','check']){
 $(op).onclick=()=>run(async()=>{render(await api(op));note({renew:'已生成有效期 24 小时的新邀请码，旧码已失效。',revoke:'已撤销邀请。',check:'当前灯塔连接正常。'}[op])},'正在连接灯塔…')
}
$('home').onclick=()=>location.replace('/')
mountBrand($('signature'))
threads($('waves'), undefined, 3).dock(true)
preset()
run(async()=>{
 provider=await post('/api/local-model',{action:'status'})
 $('save').checked=!!provider.canSave
 render(await api('status'))
},'正在读取本机配置…')
