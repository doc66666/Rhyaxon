"""Build a standalone, local-only index of evidence. No online access."""
from pathlib import Path
import json,html
from urllib.parse import quote
from datetime import datetime,timedelta,timezone
D=Path(__file__).resolve().parent
audit=json.loads((D/'audit.json').read_text('utf-8'))
runs=audit['runs']
def esc(v):return html.escape(str(v))
def link(url,text):return '<a href="'+quote(url)+'">'+esc(text)+'</a>'
def time(t):return datetime.fromisoformat(t).astimezone(timezone(timedelta(hours=8))).strftime('%H:%M:%S')
names=dict(leader1='司南离线，灯塔中断',leader2='重复验证本机接手',chain1='蜂群发起端重启后缺记录',chain2='蜂群恢复与新节点补齐',chain3='最终构建复测九节点',boss1='规划阶段司南重启',shop1='发起端掉线与结算程序复算',joint1='接单后重启',late1='接单端离线后补收',dual1='复核缺原件',dual2='保留互补的两份成果',review1='原件正确，验收单重复',review2='复核把原件重复打进 ZIP',review3='三方复核与归档重跑')
names.update({'before-late3':'上轮 · 两份相似报告','before-leader6':'上轮 · 仅四站看到任务'})
def cl(j):return 'ok' if j['usable']else'bad'
current=[v for k,v in runs.items() if not k.startswith('before-')]
parts=['''<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>潮生 · 任务与网络验证</title>
<style>body{font:16px/1.65 system-ui,"Microsoft Yahei",sans-serif;max-width:1160px;margin:auto;background:#111417;color:#e1e4e7;padding:4vw}a{color:#abd4ff;text-decoration:none}a:hover{text-decoration:underline}h1,h2{letter-spacing:.025em;line-height:1.35}small,summary,dt{color:#adb6c1}section{border-top:1px solid #343a42;margin:40px 0;padding:18px 0}div{overflow-wrap:anywhere}table{width:100%;border-collapse:collapse}td,th{text-align:left;padding:8px 10px;border-bottom:1px solid #303741}th,code{font-size:13px}tr:hover{background:#1a2027}.ok{color:#8cdfbe}.bad{color:#ffbc85}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,225px),1fr));gap:16px}.grid img{display:block;width:100%;height:150px;object-fit:contain;object-position:center;background:#0b0c0e;border-radius:7px}details{margin:15px 0}summary{cursor:pointer}code{overflow-wrap:anywhere;color:#b3beca}.timeline{background:#1a2027;padding:10px 15px}p{max-width:85ch}.tab{overflow:auto}td{white-space:nowrap}</style><body id="top">
<small>RHYAXON　/　迭代 04　/　本机多进程联测　/　UTC+8</small>
<h1>断线后，任务和文件到齐了吗？</h1>''']
emit=parts.append
emit(f'<p>本轮 {len(current)} 次实测中，{sum(v["usable"]for v in current)} 次符合验收条件。下表保留失败和对照。点击编号可以检查操作、各端视图、下载件与哈希。跨子网的文件从发起端下载，同子网从每台设备分别下载。</p>')
emit('　'.join(link(f,f)for f in ['README.md','audit.json','iteration.patch','commit.txt','SHA256SUMS']))
emit('<div class=tab><table><tr><th>场次</th><th>场景</th><th>设备</th><th>验收</th><th>截图</th><th>提交时间</th></tr>')
for k in names:
 if k not in runs:continue
 v=runs[k]
 emit(f'<tr><td><a href="#{k}">{k}</a></td><td>{esc(names[k])}</td><td>{len(v["devices"])}</td><td class={cl(v)}>{"通过" if v["usable"]else"未通过"}</td><td>{v["screenshots"]}</td><td>{time(v["start"])}</td></tr>')
emit('</table></div>')
for k in names:
 if k not in runs:continue
 d=D/k;v=runs[k]
 emit(f'<section id="{k}"><a href="#top">↑ 汇总</a><h2>{k}　{esc(names[k])}</h2>')
 emit('<div><code>'+esc(v['job'])+'　'+esc(v['build'].get("model"))+'　'+esc(v['build'].get("sha256"))+'</code></div>')
 act={'submit':'提交','decision':'接单选择','up':'重启','down':'掉线','lighthouse-back':'灯塔恢复','lighthouse-down':'灯塔掉线','incomplete':'未收齐','error':'运行报错','withoutOrigin':'在发起端离线时核验','interrupt':'故障注入'}
 for x in v['actions']:
  if x['event']=='submit':emit('<p>'+esc(x.get('text')or x.get('goal')or '')+'</p>')
 emit('<div class="timeline">'+'　→　'.join(esc(time(x['at'])+' '+x.get('tag','')+' '+act.get(x['event'],x['event']))for x in v['actions'])+'</div>')
 emit('<p>'+'　'.join(esc(t+' · '+(','.join(p)or'缺失' if isinstance(p,list) else p))for t,p in v['phase'].items())+'</p>')
 if 'network'in v:
  emit('<div>各阶段的有效边集合种数　'+esc('　'.join(a+' '+str(n) for a,n in v['uniqueViews'].items()))+'</div>')
  emit('<details><summary>逐站边集合与任务副本路径</summary>')
  for a,g in v['network'].items():
   for t,m in g.items():emit('<div>'+link(f'{k}/{a}-{t}-map.json',a+' / '+t)+'　'+esc(str(m['links'])+' 条边　'+'，'.join(m['edges']))+'</div>')
  for t,r in v.get('routes',{}).items():
   for row in r: emit('<div>'+esc(' → '.join(row['route']))+'</div>')
  emit('</details>')
 if 'receipt'in v:emit('<p>验收单与下载原件　'+esc(v['receipt'])+'</p>')
 for f,h in {**v['downloads'],**v.get('alternateDownloads',{})}.items():emit('<div>'+link(k+'/'+f,f)+'　<code>'+esc(h)+'</code></div>')
 emit('<p>'+link(k+'/events.jsonl','操作记录')+'　'+link(k+'/observations.jsonl','界面请求与状态采样')+'</p>')
 if (d/'bundle-hashes.json').is_file():emit(link(k+'/bundle-hashes.json','汇总前各包内文件的哈希'))
 emit('<div class=grid>')
 for p in sorted(d.glob('*.png')):
  url=quote(k+'/'+p.name)
  emit(f'<a href="{url}"><img loading="lazy" src="{url}" alt="{esc(p.stem)}">{esc(p.stem)}</a>')
 emit('</div></section>')
emit('<h2>工程回归</h2>')
for n,s in audit['suites'].items():
 emit('<div>'+link(n+'.log',n)+'　'+esc(f"通过 {len(s['PASS'])}　失败 {len(s['FAIL'])}　跳过 {len(s['SKIP'])}")+'</div>')
emit('</body></html>')
(D/'index.html').write_text('\n'.join(parts),encoding='utf-8')
print('indexed',len(runs),'runs')
