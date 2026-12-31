"""Offline, relative paths only."""
from pathlib import Path
import json,html,statistics,re
D=Path(__file__).resolve().parent
read=lambda name:(D/name).read_text('utf-8-sig')
runs=json.loads(read('audit.json'))['runs']
s=json.loads(read('suite-summary.json'))
st=s['status']
opt=read('opt-in.log')
rows=[dict(re.findall(r'(\w+)=([\d.]+|[a-z]+)',l)) for l in opt.splitlines() if 'LAB nodes=' in l]
assert len(rows)==72 and not any(int(x['broken'])for x in rows)
assert all('--- PASS: Test'+n in opt for n in ['CoverageLab','SparseWallBurst','SparseWallClock','CoopOutputVersionsReplayReceipts'])
names={
 'restart':('五端 · 票务与退款','原司南在五步中完成三步后退出，杉林接管，原司南在执行期间回到网络。五端各下载六个文件。','back-X','settled-X','project-X'),
 'dialogue':('单端 · 借阅结算','暂停八步工程，连续追问读书会人数，得到 39、41。对话框发送“继续”，沿用原任务编号。','pause-X','chat-1-X','project-X'),
 'interleave':('三端 · 快递柜计费','暂停后聊两轮，再提交读书会分组计划，从任务流程恢复原工程。两项任务均完成。模型把本轮工程分给一台设备，其余两台验证同步。','paused-chat-X','task-final-X','project-G'),
 'after':('六端 · 原司南持续离线','退出前最后一次采样已交付四步，黄河接收在途验收结果后保留五步，继续剩余工作。五个在线端看到相同七条有效边。','active-G','settled-G','project-G')}
commit=read('commit.txt').splitlines()[0]
num=lambda key:sum(x[key]for x in runs.values())
labels={'restart':'执行中回归','dialogue':'对话接续','interleave':'并发新计划','after':'持续离线'}
screens=sum(len(list((D/k).glob('*.png')))for k in runs)
shots=[]
cards=''
for k,v in runs.items():
 title,note,*pics=names[k]
 ms='、'.join(str(x)for x in v['turnMs'])
 label=f"接管采样 {v['takeoverSample']:.2f} 秒" if v['leaders'] else f"对话 {ms} 毫秒"
 shots.append(f"| {title} | {v['steps']} | {len(v['live'])} | {v['downloads']} | {v['cases']} | {v['seconds']} 秒 | {label} |")
 cards+=f'<section id="{k}"><small>{labels[k]}　/　{v["task"]}</small><h2>{title}</h2><p>{note}</p><b>{label}　·　{v["cases"]} 组输入　·　{v["downloads"]} 份下载　·　{v["seconds"]} 秒</b><div class="shots">'
 for pic in pics:
  cards+=f'<a href="{k}/{pic}.png"><img src="{k}/{pic}.png" alt="{pic}" loading="lazy">{pic}</a>'
 cards+=f'</div><details><summary>原始需求、执行摘要与全部截图</summary><p>{html.escape(v["goal"])}</p><p>{html.escape("。".join(v["leaders"]))}</p><p>SHA-256　{v["digest"]}</p><p>最终可见边　'+ '、'.join(' ↔ '.join(t)for t in v['edges'])+'</p>'
 cards+=' '.join(f'<a href="{k}/{f.name}">{f.stem}</a>'for f in sorted((D/k).glob('*.png')) )+'</details><nav>'
 cards+=''.join(f'<a href="{k}/{f}">{t}</a>'for f,t in [('events.jsonl','动作'),('observations.jsonl','各端观测'),('records.json','任务回执'),('routes.json','同步来源'),('checks.json','输入与预期输出')])+'</nav></section>'
rootStats=' · '.join(f'{n} {t}'for n,t in [(num('cases'),'组独立输入'),(num('downloads'),'份下载'),(screens,'张截图')])
archived='本轮只做本地提交，未发布。'
full=read('suite.jsonl')
if 'panic: test timed out' in full:archived+='串行运行在 24 分钟触发测试器超时。覆盖采用分组和补跑结果，不能将该次串行运行记为全绿。'
if s['failures']or s['missing']:archived+='仍有失败或未覆盖用例，见 suite-summary.json。'
report=f"""# 潮生 · 本地可靠性迭代 06

2026-12-31　提交 `{commit}`　基线 `37ac6e6`

{archived} {rootStats}。输入包含 {num('records'):,} 条业务记录。

## 面向使用者的验证

| 实验 | 工程步骤 | 终态在线 | 下载 | 输入 | 提交至各在线端首次均可见完整成果 | 附加观测 |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
{chr(10).join(shots)}

"""+'\n\n'.join('- '+names[k][1]for k in runs)+f"""

两次故障都在运行中直接终止司南进程。旧检查点保留在磁盘供审计。两次新司南都接收了原操作回执，未重发该步。每轮都核对唯一工程编号、同一版本的见证记录、各端步骤与交付摘要，以及逐端“另存为”得到的实际文件。全端一致后才从其中一端重建项目，在新临时目录用 Node 运行 main.js，与独立 Python 计算结果比较。检查覆盖空输入、重复 ID、无效业务、临界收费和固定随机序列，不据此宣称任意业务恰好执行一次。

单机 Windows 上启动独立服务进程与真实工作台网页，通过本地灯塔和不同接入顺序构网。通过配置设置网络、模型和身份能力，执行、暂停、补充、恢复、查看和下载使用界面。只读采集页面响应，进程退出后再读取检查点。没有从后台接口改派、代交结果或补写状态。拓扑允许自适应变化，最终项目路径未强行固定为多跳。接管采样从进程停止记录算到测试器看到新任期，包含等待和截图开销。记录为本机样本，不能外推公网、手机或多主机延迟。

前三轮使用 a.exe，持续离线轮使用 b.exe。后续任务选择、旧司南停查、时钟顺序、心跳解耦与动效修复有独立回归。未在最终提交上重新消耗四轮 GPT。模型 gpt-6.2-sol，高思考强度。各端末次可见累计 {num('calls')} 次调用、1,170,296 tokens，其中缓存命中 994,756。中断时未返回的调用可能缺失，实际计费以服务商账单为准。

## 故障与修改

- before.log 复现历史成果截断、重复发布、暂停后“继续”无效、旧八步提示和三类工程依赖缺失。fix1.log 和 race-final.log 记录修复。移除提示内的八步上限，没有加业务模板。工程验证仍有特定语言及离线环境要求。
- 发布前持久化本次决定。收不到回执或写完文件后中断，重试只接受同一任期、版本和内容。round2.log 保留早期重复发布回归，redo.log 记录更正。部分文件写入失败不暴露半成品目录。
- before-copy.log 中十路并发接收写出多份副本。现在按任务串行完成登记，同任务同内容重用，用户已修改的文件不覆盖。301 份成果及旧同名版本重放通过。
- 任务、定时通知和撤回记录按协议分包，确认范围只覆盖已发送项。147 个计划、610 个通知、610 个撤回、丢失首次回执的回归通过。没有自动丢弃最老成果，历史长期增长的存储与内存压力仍要观察。
- 任务和对话对齐任期、修订、时间的顺序。旧司南看到新任期后停止查询旧回执。并发计划完成后，单一可恢复任务仍能接上。有多个候选时由用户在任务流程选择，避免启动错误任务。明确选择重做时按钮标明下游影响。
- before-stall.log 在阻塞工作台写锁时丢失后续维护。独立调度后 race-network.log 三轮均在约两秒观察到第三次维护。原消息不再因切换页面重新淡入。web-suite.log 记录界面回归。
- round3.log 是首次积压测试构造时遗漏主机初始化，batch.log 已修正。race-recovery.log 首次验证发现过期检查仍在远程请求之后，race-recovery-final.log 记录修复。after-sha-case.log 是跑具摘要大小写不一致，进程与模型均未启动。

## 稀疏网络对照

39、130、520、1,040 个逻辑节点，每种规模用 6 个种子、3 种策略、120 个时间步。72 组共 8,640 次连通性检查，分裂 0 次。下表为 1,040 节点的六个种子均值，代价为模拟量，不代表真实网络耗时。

| 策略 | 平均代价 | 每轮选择变更 | 平均度数 |
| --- | ---: | ---: | ---: |
"""
for key,name in [('stable','保持原选择'),('greedy','即时贪心'),('adaptive','自适应')]:
 vals=[statistics.mean(float(r[field])for r in rows if r['strategy']==key and r['nodes']=='1040')for field in ('mean','changes','degree')]
 report+=f"| {name} | {vals[0]:.2f} | {vals[1]:.1f} | {vals[2]:.2f} |\n"
report+=f"""
真实时间的本机测试中，49 次热点读取复用了同一连接，12 次目录轮询没有留住冷链路。在 32 秒突发实验中，活动连接从 2 条增至 9 条再回落至 3 条，热点读 66 次，首次建连 2 次、复用 64 次。日志见 opt-in.log。下一轮优先验证长期历史压力、不同物理网络和接管期间见证端同时故障。

## 证据与复核

- Go 以包和顶层测试名去重，{st['pass']} 通过、{st.get('skip',0)} 跳过、{st.get('fail',0)} 失败。客户端清单有 309 项，包含条件跳过。不同轮次、子测试及重复次数不叠加。跳过项含公网联测、GPU、可选回放和额外付费接口，详见 suite-summary.json。界面测试 {s['web']} 项输出 OK。go vet 和 go mod verify 通过。
- suite.jsonl 是迭代中全仓运行，suite-final.jsonl 是运行时与工作区复测，shard*.log 为补充分组。combined.log 为最后 27 项客户端重点回归，含接管、断网恢复和稀疏连接。测试耗时上限仅用于测试进程。
- index.html 可离线浏览。每个目录的 events.jsonl 保存动作，observations.jsonl 保存页面响应投影，records.json、routes.json 只留任务与路径摘要。checks.json 逐条保留输入输出。真实运行日志、界面回归、源码差异、脚本与构建摘要一并收录。打包排除身份私钥、模型凭据、工作区状态与可执行文件。旧代码审查覆盖本轮改动路径及其调用点，不能据此证明整个仓库没有潜在缺陷。
- 离线校验用 Python 3 和 Node 24。在已审阅的材料目录运行 `python verify.py restart dialogue interleave after`，再运行 `python audit.py`。它们不需要联网和模型。原始 UI 试验脚本依赖当时的本机工具路径与环境配置。
"""
(D/'README.md').write_text(report,encoding='utf8')
page=f'''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>潮生 / 可靠性迭代 06</title>
<style>*{{box-sizing:border-box}}body{{background:#101315;color:#eceff0;max-width:1090px;margin:auto;padding:6vw 4vw;font:15px/1.8 system-ui,"Microsoft YaHei";overflow-wrap:anywhere}}small,b{{color:#96d9c4}}h1{{font-size:clamp(32px,5vw,56px);letter-spacing:-.04em;margin:.2em 0}}h2{{font-size:25px;margin:.3em 0}}p{{color:#c1c9cb}}nav,.shots{{display:flex;flex-wrap:wrap;gap:12px}}a{{color:#b1d9ee;text-decoration:none}}a:hover{{text-decoration:underline}}section{{border-top:1px solid #34393b;margin-top:34px;padding-top:26px}}.shots{{margin:18px 0}}.shots a{{flex:1;min-width:210px;font-size:13px}}img{{display:block;width:100%;border-radius:8px;border:1px solid #323739;margin-bottom:5px}}details{{margin:16px 0}}summary{{cursor:pointer}}details a{{margin-right:15px}}</style>
<small>RHYAXON　/　2026.12.31　/　LOCAL　{commit[:7]}</small><h1>从中断到交付</h1>
<p>4 轮 GPT 实测　·　{rootStats}<br>本机多进程，非公网性能基准。接管时间含采样等待。最后一次调度和界面修改使用独立回归。</p>
<p>按包和顶层用例合并　{st["pass"]} 项通过　·　{st.get("skip",0)} 项条件跳过　·　{s["web"]} 项界面检查通过</p><nav><a href="README.md">完整报告</a><a href="audit.json">逐端核验</a><a href="suite-summary.json">测试与跳过项</a><a href="opt-in.log">网络对照</a><a href="race-network.log">阻塞回归</a><a href="iteration.patch">本地补丁</a></nav>{cards}</html>'''
(D/'index.html').write_text(page,encoding='utf8')
