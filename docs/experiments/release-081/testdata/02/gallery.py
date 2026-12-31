from pathlib import Path
import json,html,hashlib
from urllib.parse import quote
D=Path(__file__).resolve().parent
data=json.loads((D/'audit.json').read_text('utf-8'))
esc=html.escape
def link(path,label):
 if not (D/path).exists():return ''
 return '<a href="'+quote(path)+'">'+esc(label)+'</a>'
def tile(p,t):
 if not (D/p).exists():return ''
 return f'<a class="image" href="{quote(p)}"><img loading="lazy" alt="{esc(t)}" src="{quote(p)}"><b>{esc(t)}</b></a>'
h=['''<!doctype html><html lang=zh-CN><meta charset=utf-8><meta name=viewport content="width=device-width, initial-scale=1"><title>潮生 · 本机联测 02</title><style>
body{background:#101214;color:#f3f4f6;font:15px/1.65 "Microsoft YaHei",sans-serif;margin:0 auto;padding:36px 5%;max-width:1230px}h1{font-size:34px;margin:5px 0}h2{margin:40px 0 15px;font-size:22px}a{color:#bfdcd3;text-decoration:none;display:inline-block;margin:3px 14px 3px 0}p,small{color:#b0b7c1}section{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,340px),1fr));gap:15px}a:hover{text-decoration:underline}a.image{display:grid;border:1px solid #2e3135;background:#181a1e;overflow:hidden;border-radius:12px;margin:0;color:white}img{width:100%;aspect-ratio:1.6;object-fit:contain;background:#0d0e0f}b{padding:10px 14px;font-weight:500}details{padding:12px 0;border-bottom:1px solid #2e3135}summary{cursor:pointer}small{margin-left:14px}code{color:#a3d1c2}</style><body>
<code>RHYAXON　/　2026.12.31　/　02</code><h1>从聊天接单到文件交付</h1>
<p>本机 Windows 多进程 · 正式工作台前端 · GPT Responses · 页面操作与被动观察。点图查看原始画面，底部可按批次追溯。</p>''']
h.append(link('README.md','阅读报告')+link('audit.json','批次审计')+link('verification.log','独立验算')+link('iteration.patch','本地改动'))
for k,items in [
('01　邀请与接单', [('cards0/cold-missing-B','修复前 · 已送达，重开私聊仍无卡片'),('cards1/cold-B','修复后 · 同一场景'),('search4/filtered-B','小窗口 · 查找历史邀请'),('stacked6/stacked-B','两份待回复邀请同时存在'),('stacked6/one-left-B','拒绝第一份，第二份仍可操作'),('stacked8/downloaded-A','最终版复测 · 第二份交付并保存')]),
('02　同一个七节点子网', [('tree4/network-F','修复前 · 山峰认浅滩为司南'),('tree7/network-F','复测 · 山峰认青石为司南'),('tree7/after-G','复测 · 雨林看到同一司南'),('tree7/task-X','蜂群最终分工'),('chain3/task-X','四节点 · 三设备分工'),('chain3/final-X','四节点 · 审计交付和并发对话')]),
('03　跨子网和本机交付',[('joint7/approval-B','三子网 · 海风接单'),('joint7/approval-C','三子网 · 山雀接单'),('joint7/out-budget-A','发起端 · 联合结果'),('code2/out-project-A','联合工程 · 验收与压缩包'),('solo6/final-X','单机 · 聊天附件'),('solo6/opened-X','单机 · 点击文件查看'),('chain5/final-X','修复前 · 等待尚未生成的下载入口而受阻'),('chain8/final-X','四节点重测 · 发起端对话'),('chain8/opened-X','四节点重测 · 打开成果'),('chain8/task-X','四节点重测 · 任务流程'),('reopen-round8/chat','同一份会话 · 旧版重复表格'),('reopen-round9/chat','同一份会话 · 修正后四个附件')])]:
 h.append('<h2>'+k+'</h2><section>'+''.join(tile(p+'.png',title)for p,title in items)+'</section>')
h.append('<h2>04　逐批原始记录</h2><p>含未完成和环境失败批次。阶段判断以报告和状态记录为准，脚本结束本身不代表任务成功。</p>')
for b,case in sorted(data.items(),key=lambda x:x[1]['build']['at']):
 files=sorted((D/b).glob('*.png'))
 h.append(f'<details><summary>{b}<small>{len(files)} 幅截图　同意 {case["accept"]}　拒绝 {case["decline"]}　构建 {case["build"]["sha256"][:10]}</small></summary>')
 h.append(link(b+'/events.jsonl','操作事件')+link(b+'/observations.jsonl','被动观测')+link(b+'.log','运行日志'))
 h.extend(link(b+'/'+x,x)for x in case['downloads'])
 h.append('<section>'+''.join(tile(b+'/'+p.name,p.stem) for p in files)+'</section></details>')
(D/'index.html').write_text('\n'.join(h)+'</body></html>',encoding='utf-8')
