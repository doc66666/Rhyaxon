from pathlib import Path
from html import escape as e
import json
D=Path(__file__).resolve().parent
data=json.loads((D/'audit.json').read_bytes())
R=data['runs']
cases={
'baseline':('旧版摄影社博客','上一轮客户端，同样的三篇文章和中途补充。两份候选的十个自测均通过，独立环节要求补齐实际部署。在界面观察期内未交付。'),
'press':('子路径迁移初版','原样输入单独复现了首页 200、脚本 404。初版开发已修路径，但验收浏览器未就绪。'),
'shelf':('读书会初版','原样张的 Node 测试通过，桌面只剩一篇，手机仍能看到两篇。初版多次尝试返工，最终没有浏览器证据。'),
'journal':('摄影社初版','自测和独立 HTTP 检查不足以证明浏览器行为。新账户内 Chromium 无法建立调试连接，未确认交付。'),
'press-fixed':('摄影社旧站迁移','开发分支主动把根路径引用改成相对路径。展开、收起、再次打开均由读者检查。'),
'shelf-fixed':('读书会筛选','第一次合并缺少文件，Node 检查失败。补齐文件后重试。这个返工不记为自测通过后的浏览器纠错。'),
'template':('旧模板兼容性','原稿动态构造函数与站点策略不兼容。开发阶段已用普通函数替换。'),
'migrate':('脚本完整性','旧 HTML 的完整性值按另一种换行生成。开发阶段按交付字节重新计算，保留浏览器校验。'),
'overlay':('手机点击被挡','装饰层覆盖按钮。开发阶段已改成允许指针穿透。Axon 还在 600 与 601 像素两侧做了真实坐标点击。'),
'journal-fixed':('摄影博客和中途改需求','原需求按界面追加 /journal/、深链接、刷新与返回搜索。读者在本机另开干净浏览器。其他机器能否直接打开未得到验证。该轮集成通过 6 项并跳过 5 项。任务结束后用原样 ZIP 单独复跑 11 项通过，Windows 无法创建全部符号链接，相关检查部分覆盖。'),
'archive':('签版博客原样验收','先检查签版原稿，再修复实际观察到的问题。读者以屏幕可见标题判断筛选，不接受仅设置 hidden 属性。'),
'relocate':('旧站先验后迁','分支等着发起机先测原站。合并自测又等着分支提供发布文件，双方相互等待。文档或测试文件变化导致多次重新检查，始终未取得用户可访问的交付。'),
'archive-final':('读书会签版复测','同一份迁移需求。分支可以临时预览，复验可读带版本标记的历史观测，最终仍需独立验收。'),
'relocate-final':('子目录迁站复测','分支两次在原版观测到 404，修复脚本路径后两次复测。发起端再独立验收合并结果。读者 18 项通过，相关过程见分支预览和交付报告。'),
'studio':('独立读者重开','中途追加部署子路径、同机新窗口直接打开文章以及返回恢复搜索。与前组分开，避免把本机入口当成异机分享。')}
ids=[k for k in cases if k in R]
assert len(ids)==len(R)
total=[n for n in ids if R[n]['build'] in 'cdfh']
passed=[n for n in total if R[n]['browserSuccess']]
repair=[n for n in passed if R[n]['confirmedRepair']]
shots=sum(v['shots'] for v in R.values())
calls=sum(v['usage']['calls']for v in R.values())
checks=sum(R[n]['externalChecks'] for n in passed)
resources=sum(R[n]['resourceHashes']for n in passed)
def link(p,name):
 return '<a href="'+e(p)+'">'+e(name)+'</a>' if (D/p).is_file() else ''
summary=f"共记录 {len(ids)} 轮真实 GPT 跨子网博客工程。修正浏览器启动问题后，有 {len(passed)}/{len(total)} 轮通过客户端打开与独立读者复核，合计 {checks} 项检查、{resources} 次资源响应与交付文件摘要一致。"
second=f"有 {len(repair)} 轮记录到自测通过后独立浏览器验收要求返工、候选摘要变化并最终复验通过。"+('对应 '+'、'.join(repair)+'。' if repair else '')
scope="同一台 Windows 电脑运行分属两个子网的独立客户端。真实 OpenAI Responses，gpt-6.2-sol，high。首次身份、模型和网络配置后，由 Playwright 操作工作台页面。接单、修改需求、下载、点开网站、停站与重启均走界面。独立读者检查没有向执行中的任务回写答案。"
limits="验收部署的是发起机 127.0.0.1 上的静态 HTTP 网站。停止或退出后实验地址失效，重新启动可换端口。手机采用窄视口，未验证公网、其他物理设备、真实移动网络或数据库服务。测试涵盖不同构建、输入和多次重跑，比例仅描述本次样本。"
methods="自测通过只说明项目自带用例通过。独立验收用单独的 Axon 会话读取用户原始需求、顺序补充以及本次合并文件，选择挂载点、视口和检查步骤。实验人员的读者脚本另外检查实际交互，不能替代 Axon 自己的返工证据。"
fees=f"各端界面最后记录的调用次数合计 {calls}，只用于追踪实验规模。以服务商账单为准。共归档 {shots} 张截图。"
consistency=f"有 {sum(R[n]['phase']=={'A':'done','B':'done'} for n in passed)} 轮完成了双方状态核对。当前提交对应 h 构建，实际覆盖 {sum(R[n]['build']=='h' for n in passed)} 轮实时迁移。其余成功轮属于生成过程中的不同构建。"
limitation="最终复测中，读书会的 README 仍建议从验收记录复制动态地址。此处应以交付面板实时显示为准，修复补丁已合入，不用再次应用。生成说明的文字仍可能和实际交付不一致。"
head=[summary,second,consistency,scope,methods,limits,limitation,fees]
tests=data['tests']
head.append(f"最终回归记录包含 {tests['suite']['PASS']} 项协作、聊天与工程检查，{tests['race']['PASS']} 项并发检查，{tests['browser']['PASS']} 项浏览器和验收检查。不同集合有交集。工作台另一次检查在重绘时点击超时，随后完整复跑通过。")
md=['# 潮生 · 跨子网博客验收',*head,'## 案例索引']
html=['''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>潮生 · 博客交付实测</title>
<style>body{margin:0;background:#10151b;color:#edf1f5;font:16px/1.75 system-ui,sans-serif}main{max-width:1000px;margin:auto;padding:5vw}small,aside{color:#aab7c5}header{font-weight:650;letter-spacing:.15em;color:#b6d8c9}h1{font-size:clamp(1.8rem,5vw,3rem);line-height:1.25}h2{font-size:1.23rem}a{color:#acd5fa;margin-right:1em;text-decoration-thickness:1px;text-underline-offset:4px}section{padding:1.2em 0 2em;border-top:1px solid #34434f}nav{padding:1em 0;line-height:2.1}table{width:100%;text-align:left;border-collapse:collapse;font-size:.92rem}td,th{padding:.55em .35em;border-bottom:1px solid #34434f}b{color:#a2e4c2}strong{color:#ffd295}article{overflow-wrap:anywhere;white-space:pre-wrap;padding:.9em 1.2em;background:#19222b;border-radius:.6em;margin:1em 0}figure{display:flex;gap:1em;margin:1em 0;flex-wrap:wrap}figure a{flex:1;min-width:145px;margin:0}figure img{display:block;width:100%;max-height:215px;object-fit:cover;object-position:top;border-radius:.4em}code{font-size:90%}p,td,aside{overflow-wrap:anywhere}</style>
<main><header>RHYAXON　/　实验 11　　2026.12.31</header><h1>从项目自测到读者打开博客</h1>''',*(f'<p>{e(line)}</p>'for line in head)]
html.append('<nav>'+''.join(link(f,n)for f,n in [('replay.md','复核流程'),('audit.json','机器可读统计'),('iteration.patch','本地差异'),('commit.txt','版本'),('web-final.log','浏览器回归'),('suite.log','工作台回归'),('station-f.log','工作台超时现场'),('station-h.log','工作台复测'),('journal-offline.log','摄影博客补跑'),('race.log','并发检查'),('profiles.log','启动问题'),('visit.mjs','读者脚本')])+'</nav>')
html.append('<section><h2>同一份博客，三版原包复测</h2><p>测试结束后，从三个原始压缩包分别启动产品自带的静态服务器，向该工程自己的 HTTP 冒烟测试提供实际地址。三版自测和 HTTP 检查全部通过。读者在浏览器点「诗歌」，只有看见《早春》且不再看见《雨声》才算通过。</p><table><tr><th>版本</th><th>自测通过</th><th>390 px</th><th>560 px</th><th>561 px</th><th>1366 px</th></tr>')
for key,v in data['replay'].items():
 row=[link('archive/observe-'+key+'.json',v['sha'][:12]),link('http-'+key+'.log',str(v['nodePassed'])+' 项')]+[link(f'archive/observe-{key}-{w}.png','正常' if v['clicks'][str(w)]else'筛选失效')for w in (390,560,561,1366)]
 html.append('<tr>'+''.join('<td>'+x+'</td>'for x in row)+'</tr>')
html.append('</table><figure><a href="archive/observe-candidate-01-390.png"><img src="archive/observe-candidate-01-390.png" style="max-height:450px;object-fit:contain">修复前 · 误留两篇</a><a href="archive/observe-delivery-2-project-390.png"><img src="archive/observe-delivery-2-project-390.png" style="max-height:450px;object-fit:contain">修复后 · 仅《早春》</a></figure><p>首轮改动仅涉及样式和差异说明。原规则把设为隐藏的文章重新显示为网格，修复后仅未隐藏的文章应用网格布局。第二次返工更新了说明与实测报告，自测代码原封不动。</p></section>')
html.append('<section><h2>程序退出后还能打开吗</h2><p>摄影博客交付后结束进程，保持对端和灯塔关闭。此前模型配置只对单次进程有效。未配置模型时工作台停在首次配置页。重新应用临时模型配置，进入历史任务后，旧地址没有被当作可用入口。点击启动后，系统从原验收快照开新端口，页面标题和可见内容与原交付一致。</p>'+link('studio/reopen-no-model.png','配置页')+link('studio/reopen-before.png','停站状态')+link('studio/reopen-content.png','重启实景')+link('studio/reopen.json','复查记录')+'</section>')
html.append('<section><h2>为什么必须实测</h2><p>原版摄影社博客的自测只检查文件存在。部署在子目录时首页能打开，但绝对路径脚本返回 404，正文无法展开。另一份读书会样张的自测只断言隐藏属性，而手机样式仍让被隐藏的卡片显示。</p><p>'+link('press/control.json','脚本 404 对照')+link('shelf/control.json','手机筛选对照')+'</p><p>先验后迁的旧版遇到另一种问题。负责发布的分支必须等站内浏览器先验旧版，合并验收却等全部发布文件通过自测。修订版提供分支临时预览，最终独立验收仍只根据当前候选。复验能够参考先前的观测，不接受历史结论代替实测。</p><p>第一次接入 Chromium 时，隔离账户缺少 Windows 的标准应用数据目录。复核不同环境变量后改为新建专用目录，浏览器启动故障另行报告。旧版、初版、修订版都在下方保留。</p></section>')
def grade(x):
 return '外部复核通过' if x['browserSuccess'] else '观察到期' if not x['end'] else '已挂起' if x['phase']['A']=='hung' else '未通过'
html.append('<table><tr><th>案例</th><th>构建</th><th>候选检查</th><th>结果</th></tr>')
for n in ids:
 x=R[n];title=cases[n][0];gradeTag='b'if x['browserSuccess']else'strong'
 html.append(f'<tr><td><a href="#{n}">{title}</a></td><td>{x["build"]}</td><td>{len(x["checks"])}</td><td><{gradeTag}>{grade(x)}</{gradeTag}></td></tr>')
html.append('</table>')
for n in sorted(ids,key=lambda n:0 if n in repair else 1 if n in total else 2):
 x=R[n];title,desc=cases[n]
 rec=json.loads((D/n/'records.json').read_bytes())['A']
 widths=sorted({str(t['width'])for t in x['trials']}, key=int)
 desc+=' '+('、'.join(widths)+' px 浏览器观测。'if widths else '')
 details=f"{n}　·　构建 {x['build']}　·　{' / '.join(x['phase'].values())}　·　补充 {x['notes']} 条　·　读者检查 {x['externalChecks']} 项　·　资源匹配 {x['resourceHashes']} 次"
 html.append(f'<section id="{n}"><h2>{title}　{grade(x)}</h2><aside>{details}</aside><p>{e(desc)}</p>')
 md.extend(['### '+title+' · '+grade(x),details,desc])
 for i,c in enumerate(x['checks']):
  t=' '.join([c['digest'], ('自测通过 '+str(c['tests'])+' 项'+('，跳过 '+str(c['skipped'])+' 项'if c['skipped']else'') if c['exit']==0 else '自测未通过'),c['review']])
  html.append('<div>'+link(n+'/'+c['zip'],t)+'</div>' if c['zip']else '<div>'+t+'</div>')
  md.append(t)
  if c['digest'] in x['confirmedRepair']:
   evidence=rec['checks'][i][-690:]
   html.append('<article>'+e(evidence)+'</article>');md.append(evidence)
 if x['externalFailed']or rec['reason']:
  txt=' · '.join(x['externalFailed']+[rec['reason']or'']).strip(' ·')
  html.append('<article>'+e(txt)+'</article>');md.append(txt)
 photos=[]
 for f in ['site-1366-home.png','site-390-open.png','site-390-article.png','site-390-switch-1.png','final-A.png','stopped-A.png']:
  p=n+'/'+f
  if (D/p).exists():photos.append(f'<a href="{p}"><img loading="lazy" src="{p}" alt="{f}"></a>')
 html.append('<figure>'+''.join(photos[:3])+'</figure>')
 html.append('<nav>'+''.join(link(n+'/'+f,s)for f,s in [('records.json','两端记录'),('previews.json','分支预览'),('acceptance.json','独立验收'),('versions.json','候选时间线'),('visit.json','读者复核'),('events.jsonl','操作'),('observations.jsonl','界面状态'),('delivery-1-result.md','交付报告'),('delivery-2-project.zip','工程 ZIP')])+'</nav></section>')
 md.append(f'[两端记录]({n}/records.json)　[独立验收]({n}/acceptance.json)　[过程]({n}/events.jsonl)')
html.append('</main></html>')
(D/'README.md').write_text('\n\n'.join(md)+'\n','utf8')
(D/'index.html').write_text('\n'.join(html),'utf8')
