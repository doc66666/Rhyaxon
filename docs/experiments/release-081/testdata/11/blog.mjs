import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,assert,collect,supplement,thread,root,join,save} from './ui.mjs'
const goal='给摄影社做一个叫「潮汐手记」的中文博客网站，开发好、部署到我这台发起机，我要用浏览器点开就能看。纯静态，不依赖外部资源。首页要有《港口日出》《雨夜电车》《山间步道》三篇短文，分别带海岸、城市、山野标签。支持实时搜索、无匹配提示、打开全文和返回列表。手机也要好用。附中文说明和实际可跑的 Node.js 自动测试。'
const change='上线地址改到 /journal/ 子目录。能把某篇文章的链接发给别人，刷新仍是那篇；从正文返回时刚才的搜索词和筛选结果要保留。'
await run(async()=>{
 const l=await beacon(),a=await device('A','潮声',l,'编辑部'),b=await device('B','海岬',l,'开发社')
 await publish(b);await add(a,b);await dm(b,a)
 await invite(a,goal,true,[],true);await respond(b,goal,true,'card',180000);await thread(b,goal)
 await wait(()=>a['coop.list']?.some(j=>j.phase==='running'&&j.reports.some(r=>Object.keys(r.code||{}).length)),'first file',240000)
 await a.shot('building');await supplement(a,change);await a.shot('revision')
 await collect(a,'delivery')
 await a.shot('final');await b.shot('final')
 const url=await a.page.locator('#coMain a').evaluateAll(els=>els.map(e=>e.href).find(x=>/^http:\/\/127\.0\.0\.1:\d+\/journal\//.test(x))||'')
 log('website',{url})
})
