"""Render offline report with links to the exact evidence captured for each case."""
import json,html,datetime
from pathlib import Path
D=Path(__file__).resolve().parent
def text(p):return p.read_text('utf-8-sig')
q=json.loads(text(D/'audit.json')); runs=q['runs']
commit=text(D/'commit.txt').splitlines()[0]
def stamp(s):return datetime.datetime.fromisoformat(s.replace('Z','+00:00')).astimezone(datetime.timezone(datetime.timedelta(hours=8))).strftime('%H:%M:%S')
specs={
'authors-before':('三方联合计划 · 修改前','仅发起人有补充入口，两名已接单参与者都无法补充。决算只有一条变更，按旧配额给出 252 瓶。两端仍各有两处「等待同步」。','multi.mjs'),
'authors':('三方同时改价、物资和签到','三个用户从各自页面提交，首末请求相隔 2 毫秒。三端补充及署名顺序一致。126 人、1,386 元、378 瓶，南门小广场与口令正确。交付完成后协作者仍能看到等待和发送提示。','multi.mjs'),
'late':('先完成一个分支再改要求','从页面网络记录确认已有分支完成才补充。发起方的三份分支回执都更新到第 3 版，两张表逐行通过。修正状态展示后已无「等待同步」，两名协作者仍各残留一次发送提示。','multi.mjs'),
'correction':('暂停时共同追加，再覆盖旧要求','三人首批提交相隔 2 毫秒，C 随后将 11 元改为 12 元、南门改到北门大厅。A 看到第 4 条才继续。3 端共用同一顺序，发起方的三个执行分支都在第 4 版。最终 126 人、1,512 元、378 瓶，晨曦-806 保留，三端均无滞留提示。','correction.mjs'),
'stage':('执行中退出 · 首轮换人','A 在 B 退出时变更票价和优惠，随后在界面选择 C。任务编号不变。接手时 3 个文件摘要匹配，最终学生票 19 元，满十张减 25 元。接手候选原来只显示标识，辨识困难。','move.mjs'),
'swap':('两人改价后原协作者退出','A、B 同时改优惠和学生价，B 退出，A 按名字选择 C。C 收到三份已同步源码或文档和两条变更，B 标为原协作者。已退出方无最终交付。项目自测通过 41 项。','move.mjs'),
'handoff':('发现差异 · 自带测试全过，独立检查有 12 项不符','接手后 C 将满十张的优惠改为 28 元，生效。项目自测 29 项通过。原要求写了 adult、student、total 字段名，没有写前两项的单位。独立检查按张数计，执行 3 2 时期待 3、2、176，实际为 138、38、176。还原 B 的已同步源码确认在换人前就计算小计。最终说明和实现一致，13 组合法输入的总价全部正确，8 组非法输入都按要求退出。保留原始失败记录。','handoff.mjs'),
'clarify':('独立重跑 · 接手方明确两个字段的含义','新建独立的三子网联测。保持原始题目，C 在接手后的更正里补充前两个字段分别为两种票的原始张数，只有 total 是金额。按相同预期重新验算。这只验证了澄清能否生效，不能证明模型在含糊需求下会主动询问。','clarify.mjs'),
'redirect':('直接委托 · 执行中改派','B 执行中退出。A 从中断记录重新选 C，沿用补充。旧轮未交付，新轮 24 班、660 册、96 元包装费、总额 4,716 元，收货点和批号正确。这里按新一轮重新委托，不承诺接续未提交文件。','redirect.mjs'),
'pair-names':('不同发起人同时给同一人派活','A 和 C 各发一单给 B，同时更改单价，两单交相同文件名。B 确有双单执行中的记录。分别打开两个联系人，交班文档和私聊中未见对方代号与批次。青柠714 为 3,591 元，松鹤362 为 2,736 元。','parallel.mjs'),
'overlap':('同一对联系人的同名交付','两个任务都在 B 运行。A 暂停左单后分别改价。右单 2,736 元的两份交付均先下载，再恢复左单交付 3,591 元。每份表逐行核对编号、数量和应收额，交班批次独立。','overlap.mjs'),
'draft-before':('对方拒单时仍在打字','接单卡片被拒绝时，发起人未提交的文字消失。','unsent.mjs'),
'draft-after':('拒单时保留未发送草稿','拒单后显示仅供复制的未发送文字。进入重选界面再返回仍能取回，也可主动丢弃。无追加请求，下一轮未混入草稿。此记录只覆盖同一页面内切换。','unsent.mjs'),
'pair':('未完成 · 同时添加联系人','未通过界面公开测试身份的显示名，脚本一直按名字找联系人，未发出任务。随后逐端在界面公布测试身份，重跑见 pair-names。','parallel.mjs'),
'shared-stage':('未完成 · 分支定位歧义','运行中出现两个包含同一人名的区域。脚本同时命中分支标题与上游引用，中止采集。改为按界面分支标题定位，重跑见 swap。已发生的模型请求计入总量。','move.mjs')}
title='潮生 · 跨子网协作第九轮'
results=sum(x['kind']=='delivery' for x in runs.values());screens=sum(x['screens'] for x in runs.values())
tag={'h':'修改前','a':'共同补充','b':'状态同步','c':'交接与草稿'}
intro=[
('如何计数',f'{len(runs)} 组记录中，{results} 组真实 GPT 流程下载了交付件，含有缺陷的对照组。另有两组无模型的界面复现、两次脚本中断。共 {q["downloads"]} 份下载、{screens} 张截图。按各客户端最后一次用量快照合计 {q["usageCalls"]} 次调用、{q["usageTokens"]:,} tokens，包含中断前已记录的请求，缓存和退出时未上报的请求可能影响统计。仅供追溯，不等于账单。'),
('怎样操作','在一台 Windows 主机运行 2 至 3 个独立的客户端进程、各自的子网和浏览器页面，共用本地灯塔。真实 OpenAI Responses，gpt-6.2-sol，high。仅通过初始化接口配置入网、模型和能力身份。脚本在工作台界面添加联系人、提交、接单、暂停、补充、退出、选人和下载。观察浏览器本来收到的响应决定测试时机，未向后台发送任务指令、改状态、指定分工或代交文件。'),
('交付和验收分开看','四轮工程各检查 21 个独立命令行用例。原始独立验收共 84 次，72 次符合预期，12 次字段含义不同，集中在 handoff。复验 clarify 保留原校验标准，只由新协作者从界面补充需求。没有针对剧场题目修改运行时。'),
('改了什么','已接单的联合协作者可以在同一轮追加需求。发起端按收到顺序保存并按作者和请求标识去重。直接委托仍由发起人改要求。协作者看到其他分支的状态，展示数据不充当完成凭据。换人后新邀请重新计时，原参与者不能继续追加，已发送内容保留来源。未发送的补充在任务结束后可复制或丢弃。没有增加模型提示词或审批。'),
('验证边界','只在本地分离的子网验证，未覆盖公网丢包、真实异机和跨版本协作。换人由用户选择。接续只保证发起端已收到的文件。本轮验证的是运行到一半的工程，未实际持续 24 小时，邀请过期由 Go 用例构造时间验证。并行隔离检查可见对话、状态和文件，没有记录模型的内部推理，也不能据此排除所有串单可能。'),
('回归范围','60 个 Go 定向用例、14 个竞态检测用例、230 项界面检查、31 项客户端检查及 go vet 通过。普通测试初次跳过两项，竞态初次跳过一项，已用 0.5.2 灯塔和第四轮下载样本补跑。自动化回归与 GPT 实测分开统计。'),
('复查方式','运行 python audit.py 和 python report.py 即可从离线记录重算结论。events 是操作时间线，observations 是页面收到的数据子集，*-ui.json 为可见界面快照，records 为进程退出后只读抽出的交接字段。按下载摘要核对交付，再分别验算表格和命令行用例。保留的是迭代后的测试脚本，早期定位器差异以当轮日志为准。凭证、客户端私有状态、浏览器档案与可执行程序均不在压缩包内。')]
e=html.escape
def link(name,label):return f'<a href="{e(name)}">{e(label)}</a>'
parts=[f"""<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{title}</title>
<style>
*{{box-sizing:border-box}}body{{background:#101316;color:#e4e9ed;max-width:1120px;padding:4vw;margin:auto;font:16px/1.7 system-ui,"Microsoft YaHei",sans-serif}}h1{{font-size:clamp(24px,4vw,42px);letter-spacing:-.03em;margin:12px 0}}h2{{font-size:23px;margin:8px 0}}p{{margin:7px 0 18px;color:#c4cdd6}}a{{text-decoration:none;color:#95dcd4;display:inline-block;margin:3px 16px 2px 0;overflow-wrap:anywhere;max-width:100%}}a:hover{{text-decoration:underline}}small{{font-size:14px;color:#95b2c1}}article,header{{margin:18px 0;padding:20px 0;border-top:1px solid #343c40}}.k{{display:grid;grid-template-columns:repeat(auto-fit,minmax(130px,1fr));gap:10px;margin:26px 0}}.k section{{background:#1b2228;border-radius:14px;padding:14px 16px}}.k b{{font-size:32px;display:block}}summary{{cursor:pointer;color:#c8d4df}}details{{padding:9px 0}}.pics{{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(220px,100%),1fr));gap:7px}}img{{width:100%;display:block;border-radius:6px}}.pics a{{font-size:12px}}time{{color:#a7d6d0;font-size:14px}}strong{{color:#fff}}.issue{{color:#ffc699}}code{{overflow-wrap:anywhere}}</style>
<small>RHYAXON　 /　 2026.12.31　 /　 本地实验　 /　 {commit[:10]}</small><h1>{title}</h1>
<p>共同修改需求　·　执行中更换协作者　·　并行任务隔离</p><div class="k">"""]
md=[f'# {title}',f'本地提交 `{commit}`，基线 `42a0a19`。未发布。','[离线报告和完整证据索引](index.html)']
for v,label in [(results,'有交付的实测组'),(q['downloads'],'交付文件'),(sum(v.get('cli',0)for v in runs.values()),'独立命令行用例'),(screens,'界面截图')]:
 parts.append(f'<section><b>{v}</b><small>{label}</small></section>')
parts.append('</div><p>首轮只能由发起人修改。最后一轮三人都能追加，接手方也能修订已接收的要求。不同构建分别列出，未将早期缺陷计为最终版通过。</p>')
for label,paragraph in intro:
 parts.append(f'<p><strong>{label}</strong>　{paragraph}</p>')
 md.extend([f'## {label}',paragraph])
files='replay.md audit.json audit.py report.py commit.txt iteration.patch ui.mjs verify_cli.py extract.py shards.py final-0.log final-1.log final-2.log final-3.log extra.log race-final.log race-extra.log vet.log fixtures.log ui-tests.log station-final.log'.split()
parts.append('<header><h2>代码和回归记录</h2>'+''.join(link(p,p) for p in files)+'</header>')
md.append(' '.join(f'[{p}]({p})' for p in files))
for i,(n,r) in enumerate(runs.items(),1):
 h,body,script=specs[n];k=r['build']
 if r.get('cli'):
  body+=f' 交接文件 {len(r["inherited"])} 个，独立命令行检查符合预期 {r["cli"]-r["cliFailed"]}/{r["cli"]}。'
 meta=f'{n}　·　{k} / {tag[k]}　·　{stamp(r["start"])} – {stamp(r["end"])} 北京时间　·　{r["calls"]} 次调用'
 parts.append(f'<article id="{n}"><time>{i:02}　{meta}</time><h2>{e(h)}</h2><p>{e(body)}</p>')
 md.extend([f'## {i:02}　{h}',meta,body])
 fns=['events.jsonl','observations.jsonl']+[p for p in ['records.json','checkpoint.zip','cli-check.json'] if (D/n/p).exists()]+r['downloads']
 parts.append(link(script,script)+''.join(link(n+'/'+p,p)for p in fns))
 md.append(' '.join(f'[{p}]({n}/{p})'for p in fns))
 pics=sorted((D/n).glob('*.png'),key=lambda p:p.name)
 parts.append(f'<details><summary>界面记录 · {len(pics)} 张</summary><div class="pics">')
 for p in pics:
  rel=e(n+'/'+p.name)
  parts.append(f'<div><a href="{rel}"><img loading="lazy" src="{rel}" alt="{e(p.stem)}">{e(p.name)}</a>')
  if (D/n/(p.stem+'-ui.json')).exists():parts.append(link(n+'/'+p.stem+'-ui.json','可见文字和控件'))
  parts.append('</div>')
 parts.append('</div></details></article>')
parts.append('<footer>每组运行的构建摘要以及用量快照见 audit.json。所有时间线原件保留 UTC 时间。</footer></html>')
(D/'README.md').write_text('\n\n'.join(md)+'\n','utf-8',newline='\n')
(D/'index.html').write_text('\n'.join(parts),'utf-8',newline='\n')
