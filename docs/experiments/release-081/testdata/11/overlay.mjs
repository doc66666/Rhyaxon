import {run,device,beacon,publish,add,dm,invite,respond,log,sleep,wait,assert,collect,supplement,thread,root,join,save} from './ui.mjs'
const goal=`摄影社旧版博客迁移。我想让你们把下面这版完整落地，部署在发起机 /press/ 下，给我能点击访问的网址。保留现有文案和文件布局，先按原稿迁移，保留文章的渐变装饰，实际验收发现故障可以直接修复。读者应能打开全文、关掉重看，左上角有文章数。手机和电脑上读者用手点按钮都要能正常用。补一份简短运维说明。沿用旧的 Node.js 自测。
index.html 原稿
<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>潮声周末</title><link rel="stylesheet" href="./theme.css"><main><small>文章 1</small><h1>潮声周末</h1><article><h2>旧港散步</h2><button type="button" id="read">阅读全文</button><p hidden id="body">黄昏的栈桥上，最后一班轮渡刚刚离岸。</p></article></main><script src="./lib/reader.js"></script></html>
lib/reader.js 原稿
const button=document.querySelector('#read'),detail=document.querySelector('#body');button.onclick=()=>{detail.hidden=!detail.hidden;button.textContent=detail.hidden?'阅读全文':'收起全文'}
theme.css 原稿
article{position:relative;isolation:isolate}@media(max-width:600px){article::after{content:"";position:absolute;inset:0;background:linear-gradient(130deg,transparent 60%,#4299ae15);border-radius:1rem}}body{background:#fbfaf7;color:#192b38;font:18px/1.8 system-ui}main{max-width:38rem;margin:10vh auto;padding:1rem}button{padding:.6rem;border:0;border-radius:6px;background:#243444;color:white}
old.test.cjs 原稿
const test=require('node:test'),fs=require('node:fs'),assert=require('node:assert/strict');test('原稿齐全',()=>{for(const f of ['index.html','theme.css','lib/reader.js'])assert.ok(fs.readFileSync(f,'utf8').length>0)})
`
await run(async()=>{
 const l=await beacon(),a=await device('A','潮声',l,'编辑部'),b=await device('B','海岬',l,'开发社')
 await publish(b);await add(a,b);await dm(b,a)
 await invite(a,goal,true,[],true);await respond(b,goal,true,'card',180000);await thread(b,goal)
 await a.shot('accepted')
 await collect(a,'delivery')
 await a.shot('final');await b.shot('final')
 const {visit}=await import('./visit.mjs')
 await visit(a,"press")
})
