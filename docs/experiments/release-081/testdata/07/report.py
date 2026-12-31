import json,html,re
from pathlib import Path
D=Path(__file__).resolve().parent
runs=json.loads((D/'audit.json').read_text('utf8'))['runs']
titles=['接单前补充盘点批次','四端联合工程','重启后任务挂起','采集器失去卡片','互发委托与聊天','分工已恢复，回执不明','首次完成重启接续','暂停时接单端重启','联合工程重启','拒单后换人','直接委托接单端重启','双向卡片顺序复测','分工期间重启','离线发单与补充','双向公开名与拒单','三子网重启复验']
e=html.escape
out="""<!doctype html><html lang=zh-CN><meta charset=utf-8><meta name=viewport content="width=device-width, initial-scale=1"><title>潮生 · 跨子网实测</title>
<style>body{background:#101213;color:#eaece8;max-width:1060px;margin:auto;font:16px/1.8 system-ui;padding:5vw}small,p{color:#b1bbbd}h1{font-size:clamp(24px,4vw,42px);letter-spacing:-1px;line-height:1.4}h2{font-size:19px}section{border-top:1px solid #393d40;padding:14px 0 28px}span,b{font-size:14px;color:#8cd5b9;margin-right:14px}b{color:#ffad95}a{color:#9dc9ef;text-underline-offset:4px;margin-right:18px;overflow-wrap:anywhere}summary{cursor:pointer}img{width:100%;margin-top:18px}details{margin-top:15px}nav{display:flex;flex-wrap:wrap;gap:8px;line-height:2}code{color:#86c0e5}strong{color:#ededed}</style>
<small>RHYAXON　/　2026.12.31　/　ITERATION 07</small>
<h1>跨子网协作能否接着做完？</h1>
<p>直接委托 · 联合计划 · 联合工程　｜　Windows 本机独立工作台与灯塔</p>
<p>14 组 GPT 实测，12 组完成交付。两组故障发生在同一重启场景，修复后该场景两次通过。另保留一次采集失败和一组无模型界面核验。不同构建与重复用例分列，不能据此估算线上成功率。</p>
<nav><a href="README.md">实验说明</a><a href="audit.json">结构化记录</a><a href="iteration.patch">代码差异</a><a href="SHA256SUMS">文件校验</a></nav>
<h2>重启故障对照</h2><nav><a href="#market">01　原始失败</a><a href="#market2">02　第二处断点</a><a href="#market3">03　接续通过</a><a href="#settle">04　复验通过</a></nav><h2>按用例查看</h2>"""
for (n,r),title in zip(runs.items(),titles):
 tag='b' if '失败'in r['classification']else 'span'
 desc=' · '.join(k+' / '+','.join(v)for k,v in r['phases'].items()if v)
 out+=f'<section id="{n}"><h2><{tag}>{r["classification"]}</{tag}>{title}</h2><small>{n}　·　{r["build"]}　·　含准备与取证 {r["seconds"]} 秒　·　模型记录 {r["calls"]} 次</small><p>{e(desc)}<br>{" ".join(map(e,r["notes"]))}</p><nav>'
 for key,label in [('events.jsonl','用户操作'),('observations.jsonl','客户端状态'),('cli-check.json','40 组命令行核验')]:
  if (D/n/key).is_file():out+=f'<a href="{n}/{key}">{label}</a>'
 for f in sorted((D/n).glob('download-*')):out+=f'<a href="{n}/{e(f.name)}" download>{e(f.name[9:])}</a>'
 out+=f'</nav><details><summary>现场截图 · {r["captures"]} 张</summary>'
 for f in sorted((D/n).glob('*.png')):out+=f'<img loading=lazy alt="{e(f.stem)}" src="{n}/{e(f.name)}"><small>{e(f.stem)}</small>'
 out+='</details></section>'
(D/'index.html').write_text(out+'</html>',encoding='utf8')
