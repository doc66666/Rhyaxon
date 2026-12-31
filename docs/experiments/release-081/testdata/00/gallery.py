from pathlib import Path
from html import escape
import json
base=Path(__file__).parent
sets=json.loads((base/'display.json').read_text(encoding='utf8'))['sets']
pairs=[
('跨网直接委托','未交齐','同一项核算，委托方要求可直接使用的 calc.cjs 和 totals.json。单机端给了代码片段。双机端生成原文件，但委托方只收到 result.md。','cross3/done-single-J','单机接单 · 委托方','cross3/done-multi-J','双机接单 · 委托方'),
('工程文件归属','需修复','左侧测试分支没有写出文件仍被标记完成，集成失败四次。右侧明确分支归属后发起端收齐工程，独立复跑通过。','cross1/end-code-A','分支冲突 · 0 个测试方文件','cross2/final-code-E','独立对照 · 3 个工程文件'),
('执行中断恢复','受阻','执行端重启后已恢复直连。继续观察 105 秒仍未收到原回执，未重复派发，任务图为 0 / 1。','fault1/after-R','聊天 · 已暂停','fault1/status-R','任务流程 · 待核对'),
('十节点星形网络','路径错误','T1 点名 T9 成功，三端文件一致。对话写的是 T0 的路径，目录名又从 axon- 变成了任务-。文件清单对应 T1 的 axon-2173569933。','star1/star-T0','中心 T0 · 9 个直接邻居','star1/answer-T1','发起端 T1 · 错误路径'),
('单机工程与双机对照','需修复','同一个计费需求。单机空闲仍返回 400，增加一台同网设备后通过，计费模块通过 1,441 个整数分钟和 4 组非法输入检查。','pair1/idle-P','单机空闲 · 拒绝受理','pair1/result-P','加入 Q · 13 项测试通过'),
('七机链路分区','局部可见','同一时段，连接两侧的 N3 已退出。分区左侧只剩 4 台活跃节点，右侧只剩 2 台。两边都保留离线的 N3。','mesh2/lost28-N1','N1 · 左侧','mesh2/lost28-N5','N5 · 右侧'),
('原节点回来之后','恢复','N3 以原身份回来，七机重新可见。灯塔短暂停机期间，抽样时既有直连保持。','mesh2/heal-N5','N5 · 桥接点已上线','mesh2/dark-N1','N1 · 灯塔停止'),
('跨用户通信','通过','副机 G 能预览带中文和空格的原件。E 离线时的 ID-991 消息，在恢复后每端各出现一次。','cross2/preview-G','G · 镜像附件','cross2/after-online-E','E · 离线消息补送'),
('任务和对话并发','通过','核账与排班并行期间，对话仍能回答业务代号及 703。刷新后能复述已完成数值，未将未受理的工程当成已完成。','solo1/concurrent-S','任务进行中','solo1/final-S','重载后追问'),
('三网联合采购审核','通过','A 汇总，B 与 C 各算一种情景。128 包剩 754.40 元，供货受限时 120 包剩 1,316 元。','cross1/during-joint-A','执行中 · 角色分工','cross1/end-joint-A','发起端 · 联合结果')]
s="""<!doctype html><html lang=zh-CN><meta charset=utf-8><meta name=viewport content="width=device-width, initial-scale=1"><title>潮生 0.6.2 · 多网现场对照</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#101214;color:#eff3f6;font:16px/1.7 system-ui,"Microsoft YaHei",sans-serif}main{width:min(1320px,94%);margin:40px auto 120px}a{color:#abdcde;text-decoration:none}a:hover{text-decoration:underline}h1{font-size:clamp(30px,4.5vw,54px);letter-spacing:-.04em;margin:6px 0}header{padding:2em 0 1em}header small,figure small{color:#abc3cb;letter-spacing:.04em}p{color:#bcc4cb;max-width:65em}header nav{display:flex;gap:1em;flex-wrap:wrap}nav a{border:1px solid #3b464b;padding:6px 14px;border-radius:7px}section,details{border-top:1px solid #30363a;padding:26px 0}section h2{display:flex;align-items:center;gap:.7em;font-size:23px;margin:0}h2 em{color:#738892;font:18px monospace}b{color:#f1be8c;font:14px system-ui}b.ok{color:#91dbc4}.grid{display:grid;grid-template-columns:1fr 1fr;gap:18px}figure{margin:0;min-width:0}img{display:block;width:100%;aspect-ratio:8 / 5;object-fit:contain;background:#0c0e10;border-radius:9px;border:1px solid #32383e;cursor:zoom-in}img:hover{border-color:#85bfc2}figcaption{padding:5px 0;color:#dbe0e3}small{font-size:13px}summary{cursor:pointer}details a{display:inline-block;margin:5px 14px 4px 0} @media(max-width:760px){.grid{grid-template-columns:1fr}section h2{font-size:19px}header{padding-top:0}}
</style><main><header><small>RHYAXON　/　0.6.2　　2026.12.31　　WINDOWS · LOCAL</small><h1>多设备与跨网任务实测</h1><p>10 批实验，182 张界面截图，90 个拓扑视角。<strong>完整交付验收未通过。</strong> 点击截图查看原图。页面底部可逐批打开所有截图和时间线。</p><nav><a href="README.md">详细报告</a><a href="files.json">原件与路径</a><a href="graphs.json">逐端核对</a><a href="checked.json">独立验算</a><a href="#archive">全部截图</a></nav></header>"""
for i,(title,status,detail,a,ca,b,cb) in enumerate(pairs,1):
 cl='ok' if status in ('通过','恢复') else 'warn'
 s+=f'<section><h2><em>{i:02}</em>{title}<b class={cl}>{status}</b></h2><p>{detail}</p><div class=grid>'
 for file,cap in [(a,ca),(b,cb)]:
    assert (base/(file+'.png')).exists()
    s+=f'<figure><a href="{file}.png"><img alt="{cap}" loading=lazy src="{file}.png"></a><figcaption>{cap}　<small><a href="{file}-ui.json">文本与控件</a></small></figcaption></figure>'
 s+='</div></section>'
s+='<h2 id=archive>全部现场记录</h2>'
for name,rec in sets.items():
 s+=f'<details><summary>{name}　·　{rec["screens"]} 张</summary><a href="{name}/events.jsonl">事件记录</a>'
 for f in sorted((base/name).glob('*.png')):
    s+=f'<a href="{name}/{f.name}">{escape(f.stem)}</a>'
 s+='</details>'
s+='</main></html>'
(base/'index.html').write_text(s,encoding='utf8')
