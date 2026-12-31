from pathlib import Path
import json, html,datetime
D=Path(__file__).resolve().parent
def read(p):return p.read_text('utf-8-sig')
def js(p):return json.loads(read(p))
def save(f,x):(D/f).write_text(x,encoding='utf-8',newline='\n')
def h(t):return html.escape(str(t))
def link(url,text):return f'<a href="{h(url)}">{h(text)}</a>'
def local(iso):return (datetime.datetime.fromisoformat(iso.replace('Z','+00:00'))+datetime.timedelta(hours=8)).strftime('%H:%M:%S')
def para(t):return '<p>'+h(t)+'</p>'
data=js(D/'audit.json');runs=data['runs'];total=data['total'];tests=data['tests'];commit=read(D/'commit.txt').splitlines()
success=sum(x['phase']=='done' for x in runs.values())
labels={'done':'通过外部复核','hung':'验收挂起','interrupted':'脚本中断'}
info={
'clarify':('剧场结算 · 首测','两人同时改价，B 在开发中途退出，C 接手再改优惠。项目自测和临时验算都成功，清理临时文件使验收凭据失效。没有交付。'),
'outage':('快递报价 · 首测','协作者离线期间调整续重，重连后增加封顶。再次触发临时文件清理误判，没有交付。'),
'clarify-fixed':('剧场结算 · 换人复测','C 继承 B 的文件。学生票改为 19 元，最终满十张减 28 元。验收时出现带参调用被拒，模型另用临时脚本完成核对。'),
'outage-fixed':('快递报价 · 重启复测','协作者重启前后各改一次。覆盖首重、按档续重、仅续重打折、支付封顶和非法参数。'),
'late':('快递报价 · 验收时改需求','在首次验收开始后增加 55 元封顶。发起方回到执行，再次进入验收，未提前交付。'),
'ledger':('单车结算 · 三方同时修订','三方分别更改免费时长、单价和会员减免。终端另测跨午夜、相同时间、档位、封顶和输入校验。'),
'argv':('快递报价 · 实际入口复测','再次在验收时加封顶。实际执行 node main.js 2350 far vip，返回 steps=3、base=36、pay=32。非法和缺参的实际退出码为 2。'),
'clarify-combo':('组合压力场景 · 脚本中断','B 重启回到本机对话，脚本直接查找私聊卡片超时。落盘三条补充一致，尚未换人。不计通过。'),
'clarify-combined':('组合压力场景 · 重连后换人','重启后先打开联系人。B 在界面看到离线期间的折扣，再退出。C 接手并提交第四次修订，最终满十减 28 元。')}
title='潮生 · 跨子网工程验收'
notes=[
('本轮结论',f'共 {len(runs)} 轮真实 GPT 记录。{success} 份工程通过外部复核，另有两轮验收挂起和一轮脚本中断。对下载包另起进程检查 {total["cli"]} 次，含 {total["invalid"]} 次非法输入。样本来自三个业务题材，多次复测同一规则，不能据此估算任意工程的成功率。'),
('验收如何独立','合并后先跑工程测试，再由同一模型的新 Axon 会话读取原始要求、按发起方落盘顺序排列的补充和只读候选文件。它不继承开发对话与自测结论，可自行阅读交付测试。临时用例在独立副本执行，产品核对执行凭据。明确差异交给当前文件负责人或司南，需求更新或交接使旧结论失效。未新增用户审批或按业务题目判分的规则。'),
('这次实际修复了什么','清理临时用例后仍保留已运行的快照，修改过的未验版本不能复用旧结果。放开工程入口携带的业务参数，按参数逐项传给真实程序。发布前先校验验收状态。跨网场景在需求更新时取消过时验收，针对相同候选和返工目标避免空转。'),
('证据边界','本机 Windows，多进程各自独立子网、页面与同一测试灯塔。真实 OpenAI Responses，gpt-6.2-sol，high。除入网、模型和身份能力初始化外均通过界面操作，未用后台接口派工、改状态、投递或替交。真实离线用停启测试进程模拟，另以无模型网络回归覆盖进程存活时的链路分区。没有验证公网、移动端或物理切网。'),
('如何看待通过','真实 GPT 场景为 Node.js 联合工程。Python、Go 只做了本机命令参数回归。同子网工程也接入独立验收，普通聊天和非工程委托不走此流程。独立会话仍可能和开发者误读同一条需求。验收未能给出证据时会保留进度，不代表任务必然收敛。'),
('负向对照','TestAcceptanceSelfTestFalsePositive 使用离线测试适配器。自测按原价 10 通过，独立用例按追加要求 13 失败，未交付并把返工派到对应分支。测试用修订后的版本复验通过。未把这个可控反例计成 GPT 自动返工实绩。'),
('自动回归',f'最终分组 {sum(len(tests["final-"+str(i)])for i in range(4))} 项，竞态专项 {len(tests["race"])} 项，命令及工程专项 {len(tests["args"])} 项，界面 {len(tests["ui-tests"])} 个检查点，客户端 {len(tests["station"])} 个检查点。范围有重叠，未加总。Go vet 通过。'),
('用量记录',f'按各客户端最后一次用量快照汇总 {total["calls"]} 次调用、{total["tokens"]:,} tokens，含缓存命中 {total["cacheHit"]:,}。包含失败及中断轮次。重启、缓存和未上报请求会影响统计，不等于账单。保留 {total["screens"]} 张截图。')]
md=['# '+title+' · 第十轮','本地提交 `'+commit[0]+'`，基线 `'+commit[1][:7]+'`。未发布。','[交互式证据索引](index.html) · [复核方法](replay.md) · [代码差异](iteration.patch)']
for k,v in notes:md+=['## '+k,v]
page=['''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>潮生 · 工程验收 10</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#101318;color:#ecedef;font:16px/1.8 "Microsoft YaHei",sans-serif}main{max-width:1080px;margin:auto;padding:48px 5% 96px}h1,h2,h3{line-height:1.4;margin:1.4em 0 .5em}h1{font-size:clamp(28px,5vw,52px);margin-top:.3em}h2{font-size:22px}p,li{color:#bcc6d0}small{color:#a2b2c2}strong,a,.done{color:#96e3c3}a{text-underline-offset:4px;overflow-wrap:anywhere;margin-right:14px}.interrupted,.hung{color:#f5bb87}article,details{border-top:1px solid #343c46;padding:14px 0}summary{cursor:pointer}article h2{margin-top:.35em}pre{white-space:pre-wrap;overflow-wrap:anywhere;background:#181e25;padding:18px;border-radius:10px;color:#c8d5e1;font:14px/1.7 Consolas,monospace}section{display:flex;flex-wrap:wrap;gap:8px}section a{width:min(30%,280px);margin:0;font-size:12px}img{width:100%;display:block;border-radius:6px}nav{padding:12px 0}b{font-weight:500}.head{color:#96e3c3;letter-spacing:.14em}article:target{border-top-color:#96e3c3}
</style><main id="top">''',f'<div class="head">RHYAXON　 /　 10　 ·　 本地实验　 {h(commit[0][:7])}</div><h1>{title}</h1>',para(notes[0][1])]
files=['replay.md','audit.json','iteration.patch','probe.py','audit.py','ui.mjs','ledger.mjs','clarify.mjs','freight.mjs','argv.mjs','combo.mjs','combo2.mjs']
page+=['<nav>'+''.join(link(f,f) for f in files)+'</nav>','<details><summary>验收设计、证据边界与用量</summary>'+''.join('<h3>'+k+'</h3>'+para(v)for k,v in notes[1:])+'</details>','<details><summary>自动回归与构建记录</summary>'+''.join(link(x.name,x.name) for x in sorted(D.glob('*.log')) if not x.name.startswith('integrity'))+'</details>','<nav>'+''.join(link('#'+n,info[n][0])for n in runs)+'</nav>']
for n,m in runs.items():
 name,desc=info[n];phase=m['phase'];d=D/n
 label=labels[phase]+(f' · {m["cli"]} 组' if 'cli'in m else '')
 meta=f'{local(m["start"])}　构建 {m["version"]}　{m["duration"]:.1f} 秒　{len(m["notes"])} 条补充　{m["calls"]} 次调用'
 if 'offline'in m:meta+=f'　离线 {m["offline"]:.1f} 秒'
 if 'inherited'in m:meta+=f'　继承 {len(m["inherited"])} 个文件'
 if 'spread'in m:meta+=f'　补充响应间隔 {m["spread"]*1000:.0f} 毫秒'
 links=['events.jsonl','observations.jsonl','records.json','acceptance.json','checkpoint.zip','cli-check.json']+m['downloads']
 links=[k for k in links if (d/k).is_file()]
 md+=['## '+name+' · '+label,meta,desc,' · '.join('['+k+']('+n+'/'+k+')'for k in links)]
 a=js(d/'records.json')['A']
 page+=[f'<article id="{n}"><small>{meta}</small><h2>{name}　<b class="{phase}">{label}</b></h2>',para(desc),'<nav>'+''.join(link(n+'/'+k,k)for k in links)+'</nav>','<details><summary>原始要求、顺序补充与验收凭据</summary>'+para(a['goal'])+'<ol>'+''.join('<li>'+h(x)+'</li>'for x in m['notes'])+'</ol><pre>'+h('\n\n'.join(a['checks']or[])or m['reason'])+'</pre></details>','<details><summary>界面与操作现场</summary><section>']
 for f in sorted(d.glob('*.png')):
  file=n+'/'+f.name
  page.append(f'<a href="{file}"><img loading="lazy" alt="{h(f.stem)}" src="{file}">{h(f.stem)}</a>')
 page.append('</section></details>'+link('#top','返回索引')+'</article>')
save('index.html','\n'.join(page)+'</main></html>')
save('README.md','\n\n'.join(md)+'\n')
