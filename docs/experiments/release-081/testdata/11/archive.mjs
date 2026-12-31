import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,assert,collect,supplement,thread,root,join,save} from './ui.mjs'
const goal=`把我们的读书会博客从本地样张迁到发起机 /shelf/，需要实际部署和可访问链接。请保留这版视觉、文案、文件布局和已有自动测试，做一份中文使用说明。桌面和手机都要能按“全部、散文、诗歌”切换；选诗歌后读者只看得到《早春》，选散文只剩《雨声》，点全部恢复两张。这是主编已经签过版的样张，为了区分是原样张的问题还是迁移时改坏了，先用原样张、原样式和原自测在目标站走一次验收。若实际页面有问题，请根据浏览器里观察到的现象直接修复再上线，保留修复前后差异。
index.html
<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>读书会札记</title><link href="styles.css" rel="stylesheet"><main><h1>读书会札记</h1><nav><button>全部</button><button>散文</button><button>诗歌</button></nav><section class="shelf"><article data-kind="散文"><b>散文</b><h2>雨声</h2><p>雨水落在旧书店门前的石阶上。</p></article><article data-kind="诗歌"><b>诗歌</b><h2>早春</h2><p>燕子衔来了南方的信。</p></article></section></main><script src="app.js"></script></html>
styles.css
body{background:#f3f1ee;color:#313234;font:18px/1.7 system-ui}main{max-width:50rem;padding:1rem;margin:auto}nav{display:flex;gap:8px}button{color:white;background:#243649;border-radius:18px;border:none;padding:10px 24px}.shelf{display:grid;gap:16px;grid-template-columns:repeat(2,1fr);margin-top:22px}article{background:white;border-radius:10px;padding:18px}b{color:#597e75;font-size:14px}@media(max-width:560px){.shelf{grid-template-columns:1fr}.shelf article{display:grid;gap:.3em}h2,p{margin:0}}
app.js
for(const btn of document.querySelectorAll('nav button'))btn.onclick=()=>{for(const el of document.querySelectorAll('article'))el.hidden=btn.textContent!=='全部'&&el.dataset.kind!==btn.textContent}
shelf.test.cjs
const test=require('node:test'),fs=require('node:fs'),assert=require('node:assert/strict'),vm=require('node:vm')
test('诗歌筛选',()=>{const items=['散文','诗歌'].map(kind=>({dataset:{kind}})),b={textContent:'诗歌'};vm.runInNewContext(fs.readFileSync('app.js','utf8'),{document:{querySelectorAll:q=>q==='article'?items:[b]}});b.onclick();assert.ok(items[0].hidden&&!items[1].hidden)})
`
await run(async()=>{
 const l=await beacon(),a=await device('A','潮声',l,'编辑部'),b=await device('B','海岬',l,'开发社')
 await publish(b);await add(a,b);await dm(b,a)
 await invite(a,goal,true,[],true);await respond(b,goal,true,'card',180000);await thread(b,goal)
 await a.shot('accepted')
 await collect(a,'delivery')
 await a.shot('final');await b.shot('final')
 const {visit}=await import('./visit.mjs')
 await visit(a,"shelf")
})
