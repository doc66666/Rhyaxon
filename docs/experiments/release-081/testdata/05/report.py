from pathlib import Path
import json, re
D=Path(__file__).resolve().parent
runs=json.loads((D/'audit.json').read_text('utf8'))['runs']
ordered=sorted(runs,key=lambda k:runs[k]['start'])
r=[runs[x] for x in ordered]
ok=[v for v in r if v['passAll']]
failed=[k for k in ordered if not runs[k]['passAll']]
builds={f.read_text('utf-8-sig').strip():f.name.split('.')[0] for f in D.glob('*.exe.sha')}
def fmt(n):
 return '—'if n is None else f'{n:.2f}'
rows=[]
for k,v in zip(ordered,r):
 name='区间票务'if '票务'in v['input']else '图书借阅'if '图书馆'in v['input']else '快递柜计费'
 b=builds[v['build']['sha256']]
 net=v['topology']['settled']
 edges=f"{len(net['observed'])}/{net['completeGraph']}"
 t=fmt(max(v['firstCompleteByTag'].values(),default=None))
 rows.append(f"| [{k}](index.html#{k}) · {b} | {name} | {v['nodes']} · {v['creator']} | {v['cut']}/{v['steps']} | {v['successor'] if v['firstNewTerm'] else '—'} · {fmt(v['firstNewTerm'])} | {fmt(v['rejoin'])} | {t} | {edges} | {v['saved']} | {'通过' if v['passAll'] else '未完成'} |")
permanent=sum(v['rejoin'] is None for v in ok)
meter=[v for v in r if v['calls']['calls']>0]
print('metered', [(k,v['calls']['calls'],v['calls']['tokens'],v['postReturnCalls']) for k,v in zip(ordered,r)if v in meter])
tests=[]
for n in ('full1','full2','full3','bridge-final','meter'):
 log=(D/(n+'.log')).read_text('utf8')
 assert 'WARNING: DATA RACE' not in log and '\nPASS\n' in log and '--- FAIL'not in log and '--- SKIP'not in log
 tests.extend(re.findall(r"^--- PASS: (\w+)",log,re.M))
assert len(tests)==102
print('results',len(r),len(ok),failed,len(tests))
paired=""
if 'race6' in runs:
 v=runs['race6']
 assert v['build']['sha256']==runs['gone5']['build']['sha256'] and v['input']==runs['gone5']['input']
 paired=f"""gone5 与 race6 使用同一个 g 构建、相同六节点邀请关系、相同原始需求。两轮均由 X 从对话发起，计划和实际分工由运行时决定。

race6 触发断线时完成 {v['cut']}/{v['steps']} 步，{fmt(v['firstNewTerm'])} 秒时看到新司南 {v['successor']}，在断线后 {fmt(v['rejoin'])} 秒重新打开 X。重启后 X 的记录中可见任期 {v['oldTerms']}，其本机报告的调用数增量为 {v['postReturnCalls']}。核对到的原操作交付有{'、'.join(v['inherited']) or '零项'}。明确记录重新排队 {len(v['requeued'])} 项。各端最晚首次看到完成用时 {fmt(max(v['firstCompleteByTag'].values(),default=None))} 秒。验收结果为{'通过' if v['passAll'] else '未通过，请查阅 audit.json 中的 exceptions'}。"""
summary=f"""# 潮生单机多进程联测 · 司南在执行期间退出

2026-12-31　|　本地迭代 05　|　[逐轮截图和时间线](index.html) · [核验数据](audit.json) · [源代码补丁](iteration.patch) · [文件清单](SHA256SUMS)

## 结论

共 {len(r)} 轮真实 GPT 工程任务，{len(ok)} 轮完成并通过独立验收。{permanent} 轮原司南从断线到收尾一直未启动，{len(ok)-permanent} 轮原司南在接管期间或工程完成后重新加入。未完成的场次为 {', '.join(failed)}。不同字母代表逐步修改后的构建，不能把汇总通过率当作最终版本的可靠性估计。

通过的场次合计核对了 {sum(len(v['states'])for v in ok)} 个在线节点实例，从各自的成果界面保存 {sum(v['saved']for v in ok)} 份文件并核对 SHA-256。每轮只观察到一个任务 ID、一任继任者和一个终态交付版本，未发现已提交步骤重派、旧任回滚状态或多发最终回复。对每个工程的一份逐字节等价副本重新运行入口，独立对照 {sum(v['passed']for v in ok)} 组输入全部通过。工程自身的测试输出另有 {sum(sum(v['testPass'])for v in ok)} 项通过，两组口径分开。

## 逐轮记录

每轮最先实际调度的司南都是 X。“节点 · 提交”给出进程数和发消息的设备。切断点是首次触发故障条件时已完成的步数，忙碌场景切断前有短暂观察窗口，实际落盘进度和未决操作以各轮 records.json 为准。秒数从操作系统结束 X 的记录算起。“新任”取任意客户端首次观察到第二任的时刻，可能包含核对回执时间。“全端完成”取所有应在线节点各自首次显示完成的最晚值，包含原司南重新加入后的同步。边数是收尾时各工作台已连接边的并集与在线节点完全图的比值。破折号表示未观察到或未重新上线。

| 场次 · 构建 | 需求 | 节点 · 提交 | 切断点 | 新任 · 秒 | 回归秒 | 全端完成秒 | 边数 | 下载份数 | 结果 |
|---|---|---|---|---|---|---|---|---|---|
{chr(10).join(rows)}

## 复现、修正和复查

1. **before** 在切断前保留了任务摘要。原司南消失后，剩余四台在约 73 秒的观察期内一直停在第一任，没有可用的交付结果。原设计缺少能从已提交文件自主复原执行的节点。
2. **gone1 到 race1** 加入任务级检查点和自动接管。第一组离线通过，但回归组出现第二任已经落盘、前端仍有四台受阻和一台运行的分歧。接管端缺少通往部分执行者的已核验回程，无法安全判断旧操作能否重派。现在在工作被接收前准备回程，并在核对操作期间同步新任与恢复状态。不会把拓扑传闻直接当作执行授权。
3. **race2 到 race5** 首轮回归耗时中包含回执等待。调整探测节奏、续约交接及恢复状态展示。race3 有两项未提交操作到期重排。race4 切断时没有待核对的远端操作，不能据此宣称租约问题已经消失。race5 保留了四个在途操作的原交付，均未重发，X 回来后本机累计调用没有增加。这里的续约窗口用于区分旧操作是否还能执行，不限制工程运行时长。
4. **gone4 与 gone5** 提交端也是原司南。gone4 核对到一项原交付，两项原执行已停并重新排队。补齐原司南消失后的依赖读取路径，按原尝试、步骤版本、授权和内容摘要核对。gone5 在 3/6 步时切断，原库存步骤的交付被继承，其余五端全部取得相同成果。两轮由模型自由规划，耗时差异不能单独归因于此改动。离线读取与错误摘要拒收由独立通信测试证明，GPT 场次没有对每次读取的分支做追踪。
5. **再次上线** 重新启动同一状态目录。只改变本任务的任期，默认司南设置保持不变。新任先核对已提交模块及在途回执，原任失去本任务的发布权。断线前未提交的本地工作、确认停止或租约已结束的操作仍有可能重算。没有为任意脚本、第三方接口或外部写入提供全局恰好一次语义。

## 最终构建对照

{paired}

## 范围与方法

- 本机 Windows 运行独立客户端进程、独立数据目录和本地灯塔。五节点由 X 邀请，其余组从 X 经 Y 到 Z、E 及 F、G 分支，七节点再经 E 加入 H。邀请关系仅定义初始条件，运行时可自主调整连接。部分五节点收尾达到 9/10 条边，仍然较密。gone3 和 gone5 等的持久化传播记录可见两跳，具体见 routes.json。未以强制全连接解决同步，未模拟物理异网 NAT。
- 只用配置入口完成网络、身份能力、模型和重启后恢复模型配置。工作模型及主模型均为 gpt-6.2-sol，强度 high。通过 Playwright 操作当前工作台的工程模式、输入框和发送按钮。每轮发送一次原始需求，记录任务写入为一次 plan。没有调用后台接口来指派、接管、修复、继续或重试。通过结束进程与重启制造故障。观测数据来自工作台自行发出的状态和流程请求、截图、界面下载物以及停止后的本地记录摘要。
- 核验各在线端的任务标识、任期、协调者、步骤、已应用版本、最终答复、交付摘要和文件字节，并检查任期是否倒退。提交端未回归的场次只验证其余设备，不能声称离线提交端已收到回复。每个工程从 G 端下载后按成果路径复原，在临时目录调用 Node 入口，以独立规则生成期望值，检查退出状态及单行 JSON 的业务字段。覆盖空输入、边界、重试和固定随机序列。未把模型自报成功当作验收。
- 早期构建未把独立会话的用量汇总回工作台，计数 0 不代表无调用。修正后有计数的 {len(meter)} 轮合计记录 {sum(v['calls']['calls']for v in meter)} 次调用与 {sum(v['calls']['tokens']for v in meter):,} 个报告 token。只汇总本地可见已记录用量，不能据此推算所有场次账单或被中断请求的费用。
- 自动接管范围为同一用户子网、自动选设备的顶层工程任务。已有远端发起端时由它保存检查点，发起端就是司南时按能力和连接收益选一个同用户节点。只向该设备额外传递已提交的工程文件，增加了传输和存储成本。明确指定设备的任务、跨用户、普通对话和蜂群没有在本轮 GPT 故障实验中验证。未覆盖首份检查点前退出、司南和接管端同时丢失、连续多次换任、长时间分区与发布瞬间崩溃。

## 复核

本地分支 p4/local-062-iteration1，基线 a4d319d，提交 {(D/'commit.txt').read_text('utf-8-sig').split()[0]}。只保留本地提交，未发布。各构建与灯塔的 SHA-256 见每轮 events.jsonl 首行和根目录的 .exe.sha 文件。包内不含安装程序、密钥和可恢复身份的节点数据目录。

针对性回归共 102 项，full1 至 full3 为客户端 86 项，bridge-final 为通信层 8 项，meter 为运行时 8 项。首次 regression.log 暴露测试传输替换与后台线程的数据竞争，已改在启动后台服务前安装测试传输。保留原失败记录、重复验证及最终日志。其他日志包含无标签编译检查和 go vet。测试名称筛选见同名 suite 文件。这些测试和真实模型实验分别计数。

解压后打开 index.html 逐轮查看。运行 python -X utf8 check_archive.py 可在同目录存在 evidence.zip 时校验归档并离线重算审计，不调用模型。也可单独运行 audit.py、gallery.py。verify.py 会执行下载的项目，适用于已审阅代码后的独立验收。routes.py 只用于从本机原始目录抽取脱敏记录，请勿在仅有证据包的目录中重跑。pilot.mjs 和 ui.mjs 是最终实验驱动，在线重跑会产生模型费用。
"""
(D/'README.md').write_text(summary,encoding='utf-8',newline='\n')
