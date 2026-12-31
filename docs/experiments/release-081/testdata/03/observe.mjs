import {device,beacon,run,log,save,sleep,graph,clients,wait,join,root} from './ui.mjs'
await run(async()=>{
 const l=await beacon(),x=await device('X','远洋',l,'远洋协作组')
 const all={X:x}
 for(const [tag,name,via]of [['Y','海云','X'],['Z','白山','X'],['E','杉林','Y'],['F','青藤','Z'],['G','黄河','E'],['H','红叶','F'],['J','竹海','G'],['K','星光','H']])all[tag]=await device(tag,name,l,all[via])
 const online=()=>clients.filter(z=>z.page.url().includes('127.0.0.1'))
 const maps=async label=>{
   log('sampling',{label,tags:online().map(x=>x.tag)})
   await Promise.all(online().map(z=>graph(z,label)))
 }
 await sleep(12500);await maps('baseline')
 log('lighthouse-down');l.stop()
 await Promise.all([all.Y.down(),all.Z.down()])

 const at=Date.now()
 for(const sec of [4,12,22,34,48,63,81]){
   await sleep(Math.max(0,sec*1000+at-Date.now()));await maps('cut'+sec)
 }
 l.start();log('lighthouse-back');await sleep(2500)
 await all.Y.up();await all.Z.up()
 await sleep(14000);await maps('back')
 await sleep(22000);await maps('settled')
})
