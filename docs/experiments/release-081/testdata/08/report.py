from pathlib import Path
from html import escape as e
import json
D=Path(__file__).resolve().parent
q=json.loads((D/'audit.json').read_bytes())
runs=q['runs']
rev=(D/'commit.txt').read_text('utf-8-sig').splitlines()
cases=[
('before-review','委托 · 初次复现','受阻','B 做出 12 行库存表。C 只收到 215 件的摘要，无法逐行核算。'),
('review','委托 · 换人复核','通过','C 收到与 B 原件摘要相同的 CSV，逐项复核 12 行，合计 170 件、7,047 元。'),
('restart','委托 · 发起方重启','通过','第二轮发出后、C 接单前关闭 A 进程。重启后从接单卡继续，复核 12 行、195 件、3,979 元。'),
('decline','委托 · 拒单再转派','通过','C 拒单，B 重新接单并拿到原表。复核 12 行、210 件、5,357 元。再关闭继承，检查新单未附带文件和摘要，C 拒单未收到文件。'),
('books','共同协作 · 二次复现','受阻','上轮文件已到，但自动安排的“只交四列”被当成用户要求，账目仍缺第五列，交班端停住。'),
('books-fixed','共同协作 · 义卖决算','通过','A、B 建账，A、C 接续。10 笔原订单前四列与顺序不变，第五列逐行正确，原交班说明保留，合计 24 册、390 元。'),
('shop','工程协作 · 变更需求并换人','通过','A、B 的 4 个源文件摘要全部进入 A、C 新一轮。保留摊位名和编号。两包独立执行各 9 组命令行输入，活动价 4 册 72 元、5 册 80 元。')]
checks=[
('实验口径',f'Windows 本机三个独立客户端进程、三个不同子网身份，共用本地灯塔。配置网络、模型和身份能力后，通过工作台界面加联系人、发起、接单、拒绝、续作和下载。未用后台接口派单、修改状态或补交文件。通过界面请求记录、状态快照和运行结束后的交付文件独立验收。'),
('模型与统计',f'使用 gpt-6.2-sol，思考强度 high。7 组共 14 轮有模型参与，初始轮均交付，续作有 2 轮复现受阻。5 组修复验证的 10 轮均完成。另两次主动拒单不计入模型执行轮次。7 组末次状态累计记录 {q["calls"]} 次调用、{q["tokens"]:,} tokens，包含内部步骤，不能据此推算费用。'),
('根因与修正','此前续作只把文字带过去。现在用已发布成果及其摘要建立本轮快照，接单并绑定后按任务传输和校验。未勾选继承时不转交，旧版本与另行共享的附件不自动转交。区分用户指定的职责与运行时分工，目标改变时重新规划，保留源文件，不沿用旧验收状态。无新增提示词规则或专用工具。'),
('用户操作回放','两张协作卡原本会丢失未发补充，修复后分别保留，发送或切换不误清另一张卡。历史成果展开从 2 项变为 3 项，下载摘要逐份匹配，关闭预览返回原任务，收起恢复 2 项。结算表按 Markdown 渲染。修改旧工程目标原来收到 HTTP 400，修复后能创建下一轮等待对方上线，在线完成另见书摊工程。'),
('验收与边界','库存和义卖分别用原表作基准重算金额，不要求不同实验生成相同样本。工程核对源文件快照和下载包，再检查 CLI 的实际输出。生成示例中的 quote(n) 第二版改为返回对象，命令行契约通过，不能据此认定旧程序调用接口兼容。'),
('构建与范围',f'基线 {rev[1][:9]}，本地提交 {rev[0][:9]}。h 为基线，a、b、c 是逐步修正中的构建，d 追加成果显示修复。各次构建 SHA-256 见 audit.json。最终构建通过 {q["station"]} 项客户端联测检查和 {q["ui"]} 条界面断言。另有 {q["tests"]} 项 Go 聚焦测试、{q["race"]} 项竞态检测和 go vet。回归使用本地测试数据和模拟服务，未计入 GPT 实测。'),
('尚未证明','这轮验证了本地跨子网流程。没有测物理异网、移动端和旧版互通。发起端在接单前重启做了真实测试，接收端传输中恢复另有 Go 测试。旧任务没有记录职责来源时，不推断旧的手工选择。补充草稿按任务保存在当前页面内，未验证跨进程保留。'),
('复核方式','解压后打开 index.html。audit.py 可依据随包记录重新核算并比对文件摘要，verify_cli.py 为书摊命令行验收脚本。SHA256SUMS 列出了归档文件摘要。保留了早期脚本失败日志，三次启动准备失败不计入任务结果。未打包模型密钥、设备状态目录或可执行客户端。')]
title='潮生 · 跨子网多轮交付实测 08'
md=['# '+title,'','跨子网继续做上一个任务时，真正的验收点是下一位协作者能否使用上次的文件，并按新的要求交付。','','| 场景 | 续作 | 验收 |','|---|---|---|']
def a(path,label):
 return f'<a href="{e(path)}">{e(label)}</a>'
def links(name):
 items=[]
 for f in sorted((D/name).iterdir(),key=lambda f:f.name):
  if f.is_file() and (f.suffix=='.png' or f.name.startswith(('original-','revised-','saved-')) or f.name in ['events.jsonl','observations.jsonl','records.json','cli-check.json']):
   items.append(a(name+'/'+f.name,f.name))
 return ' '.join(items)
html=['''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>潮生 · 跨子网交付实测</title>
<style>
*{box-sizing:border-box}body{margin:auto;max-width:1060px;background:#101417;color:#e8ebe9;font:16px/1.75 "Segoe UI","Microsoft Yahei",sans-serif;padding:clamp(18px,5vw,60px)}h1,h2{line-height:1.35}h1{font-size:clamp(27px,4vw,42px);margin:.6em 0}h2{margin:2em 0 .45em;font-size:22px}p{color:#c6ced1;margin:6px 0}article{margin:13px 0;padding:16px 20px;background:#1b2226;border-radius:12px}small,summary{color:#99b4bb}summary{cursor:pointer}strong{margin-right:14px;color:#85e4c5}strong.warn{color:#ffb489}a{color:#a2d5ff;text-underline-offset:4px;overflow-wrap:anywhere;display:inline-block;margin:4px 12px 4px 0;font-size:14px}details{margin:8px 0}header{padding-bottom:22px;border-bottom:1px solid #354045}b{font-weight:600}
</style><header><small>RHYAXON　 /　用户体验回归　 /　08</small>''',f'<h1>{e(title)}</h1><p>{e(md[2])}</p><p>7 组真实 GPT 实验　·　2 次受阻复现　·　5 组修复验证通过</p></header>']
for n,label,status,body in cases:
 r=runs[n]
 md.append(f'| [{label}]({n}/events.jsonl) | {status} | {body} |')
 html.append(f'<article><strong class="{"warn" if status=="受阻" else ""}">{status}</strong><b>{label}</b><p>{body}</p><details><summary>记录及下载件　·　{r["screenshots"]} 张截图　·　构建 {r["binary"][:9]}</summary>{links(n)}</details></article>')
for heading,body in checks:
 md.extend(['','## '+heading,'',body])
 html.append(f'<h2>{heading}</h2><p>{e(body)}</p>')
html.append('<h2>界面与历史任务回放</h2>')
for n in list(runs)[7:]:
 html.append(f'<details><summary>{n}　·　{runs[n]["screenshots"]} 张截图</summary>{links(n)}</details>')
html.append('<h2>本地回归与审计</h2>')
for f in ['README.md','commit.txt','iteration.patch','audit.json','audit.py','verify_cli.py','station-verified.log','ui-d.log','race-final.log','vet.log','SHA256SUMS']:
 html.append(a(f,f))
html.append('</html>')
(D/'README.md').write_text('\n'.join(md)+'\n','utf-8',newline='\n')
(D/'index.html').write_text('\n'.join(html),'utf-8',newline='\n')
