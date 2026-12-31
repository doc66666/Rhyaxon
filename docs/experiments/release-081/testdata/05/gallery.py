"""Generate an offline index using only sanitized records."""
from pathlib import Path
import json,html
D=Path(__file__).resolve().parent
runs=json.loads((D/'audit.json').read_text('utf-8'))['runs']
esc=html.escape
out=['''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>潮生 · 司南中断与接管记录</title>
<style>
body{background:#101215;color:#eaedf0;max-width:1150px;margin:4vw auto;padding:0 20px;font:16px/1.72 system-ui,"Microsoft Yahei",sans-serif}h1{font-size:clamp(27px,4vw,42px);letter-spacing:-.03em;margin:0}h2{font-size:22px;margin-top:0}p,summary{color:#b5bec8}a{color:#b9d9ee;text-decoration:none}a:hover{text-decoration:underline}nav,aside{display:flex;flex-wrap:wrap;gap:7px 20px}nav{margin:1.5rem 0}section{border-top:1px solid #343a42;padding:24px 0}span{font-weight:500;color:#9edac0}.fail{color:#f3ba95}main{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(245px,100%),1fr));gap:14px;margin:18px 0}img{border-radius:8px;width:100%;border:1px solid #2e353a}code{color:#d7e1ea;overflow-wrap:anywhere}article{background:#191d22;border-radius:10px;padding:12px 18px;margin-bottom:12px}small{color:#aab4c1}summary{cursor:pointer}
</style><body><small>RHYAXON　/　迭代 05　/　2026.12.31</small><h1>司南离线后，工程由谁完成</h1>
<p>单机运行多个独立客户端进程。每轮从输入框提交一次工程需求，直接结束当轮司南进程。时间均相对断线时刻，点击图片查看原图。</p>
<aside><a href="README.md">实验说明</a><a href="audit.json">核验明细</a><a href="iteration.patch">代码改动</a><a href="SHA256SUMS">文件清单</a></aside><nav>''']
for k in sorted(runs,key=lambda k:runs[k]['start']):
 out.append(f'<a href="#{k}">{k}</a>')
out.append('</nav>')
def moment(v):return f'{v:.1f} 秒'if v is not None else '未观测到'
for k in sorted(runs,key=lambda k:runs[k]['start'],reverse=True):
 r=runs[k];ts=r['firstCompleteByTag']; tag=r['successor'] or 'G'
 good=r['passAll'];badge='<span>通过</span>'if good else '<span class="fail">未完成</span>'
 topo=r['topology'].get('settled',{})
 net=f"{len(topo.get('observed',[]))} / {topo.get('completeGraph','—')}"
 name='区间票务'if '票务'in r['input']else '图书借阅'if '图书馆'in r['input']else '快递柜计费'
 mode='不回归'if r['rejoin']is None else '回归于 '+moment(r['rejoin'])
 msg=' · '.join(f'{k} {v:.1f}s' for k,v in sorted(ts.items()))or'未完成'
 note='，'.join(r['inherited']) or '未记录'
 redo='，'.join(r['requeued'])or'无明细'
 out.append(f"""<section id="{k}"><h2>{k}　{name}　{badge}</h2><small>{r['nodes']} 台　·　{r['creator']} 发起　·　{r['old']} 断线　·　{mode}　·　最初触发时已完成 {r['cut']} / {r['steps']} 步</small>
 <article>首次看到新司南　{moment(r['firstNewTerm'])}　　接管设备　{tag if r['firstNewTerm'] else '—'}　　收尾观测边 / 完全图　{net}<br>
 各端首次完成　{msg}<br>在途回执复用　{esc(note)}<br>重新排队　{esc(redo)}<br>下载 {r['saved']} 份　·　独立输入 {r['passed']}/{r['vectors']} 通过</article>
 <details><summary>本轮原始需求与核验信息</summary><p>{esc(r['input'])}</p><code>{esc(str(r['states']))}</code><p>摘要　<code>{esc(str(r['digest']))}</code></p></details><main>""")
 for phase,t,label in [('baseline',r['creator'],'初始拓扑'),('active',tag,'司南断线'),('back',r['old'],'原司南回归'),('results',tag,'成果列表'),('project',tag,'工程目录'),('answer',r['creator'],'提交端对话')]:
  file=f'{k}/{phase}-{t}.png'
  if (D/file).exists():out.append(f'<a href="{file}"><img loading="lazy" alt="{label}" src="{file}">{t} · {label}</a>')
 out.append('</main><aside>')
 for f,l in [('events.jsonl','操作时间线'),('observations.jsonl','各端观测'),('records.json','检查点摘要'),('routes.json','传播路径'),('checks.json','验收输入和输出')]:
  if (D/k/f).exists():out.append(f'<a href="{k}/{f}">{l}</a>')
 out.append('</aside></section>')
out.append('</body></html>')
(D/'index.html').write_text('\n'.join(out),encoding='utf8')
