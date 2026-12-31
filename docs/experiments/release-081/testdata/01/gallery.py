from pathlib import Path
import json,html
b=Path(__file__).parent
old='../潮生-1231-多网实测/'
pairs=[
 ('直接委托 · 双机接单','相同输入在发起端重新运行。甲 120，乙 290，合计 410。两个原始文件逐字节对上发送端。',old+'cross3/done-multi-J.png','delegated/done-multi-J.png'),
 ('直接委托 · 单机接单','接单端独立执行并回传原文件。发起端运行 calc.cjs，结果与 totals.json 相同。',old+'cross3/done-single-J.png','delegated/done-single-J.png'),
 ('单设备工程','本机可独立进入工程流程。交付计费代码经 10 个自带用例与 1,445 个独立输入验证。',old+'pair1/idle-P.png','single/final-S.png'),
 ('跨网联合工程','分开实现与测试的文件归属。收件方解压得到 3 个文件，8 个项目测试通过。',old+'cross2/final-code-E.png','joint/end-code-A.png'),
 ('远端中断 · 写入前','前次重连后仍在等回执。本轮执行端重启后自动接续，装箱最优解 ACEF，收益 39。',old+'fault1/status-R.png','crash2/after-R.png'),
 ('十节点 · 中心离线','前次抽查三个叶节点均失联。这轮检查所有剩余节点，九台均在同一连通分量中。',old+'star1/isolated-T1.png','ring/isolated-T1.png'),
 ('七节点 · 中间设备离线','前次分为四台和两台。本轮六台之间保持互通。灰色离线标记不计作有效边。',old+'mesh2/lost28-N1.png','chain/lost28-N1.png'),
 ('同名设备与默认司南','边提示和下一跳使用短标识区分两台复核站。图中标注的是观察端的默认司南。',old+'mesh2/branch-N1.png','chain/branch-N1.png'),
 ('历史消息中的实际路径','本轮中途发现前端仍会改写目录名。同一份对话在最终构建重载，路径与发起端文件一致。','hub/answer-T1.png','current/restored-T1.png'),
 ('跨网拒绝','保留对方的显示名和结果，消除内部用户标识。',old+'cards1/declined-stay-U.png','decline/declined-stay-U.png'),
 ('两次离线 · 同一轮的两个时刻','先关闭中心 T0，再关闭 T5，分别从 T1 观察。','double/isolated-T1.png','double/double-T1.png'),
 ('写入边界 · 两种故障','左侧在已写入时中断，记录 713 仅出现一次。右侧是写入前中断并接续的任务重载后。','effect/final-R.png','current/restored-R.png')]
header='''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name=viewport content="width=device-width,initial-scale=1"><title>潮生 · 本地迭代 01</title>
<style>
*{box-sizing:border-box}body{margin:auto;max-width:1410px;padding:4vw;background:#101214;color:#f1f2f3;font:16px/1.65 system-ui,"Microsoft Yahei",sans-serif}
b,small{color:#91d9be;letter-spacing:.05em}h1{font-size:clamp(28px,4vw,50px);margin:.25em 0}p,figcaption{color:#bdc4ca}a{color:inherit;text-underline-offset:5px}nav{display:flex;gap:12px 24px;flex-wrap:wrap}article{padding:28px 0;border-top:1px solid #34383e;margin-top:26px}h2{font-size:22px;line-height:1.35;margin:0}section{display:grid;grid-template-columns:1fr 1fr;gap:20px}figure{margin:0;min-width:0}img{width:100%;border-radius:10px;border:1px solid #363b40}img:hover{border-color:#91d9be}figcaption{font-size:14px;margin-bottom:6px}small{font:14px monospace} @media(max-width:820px){section{grid-template-columns:1fr}}
</style><b>RHYAXON　/　0.6.2　/　LOCAL 01</b><h1>交付、恢复与拓扑实测</h1><p>本地多进程实测 · 2026 年 12 月 31 日 · 点击截图可查看原图。每组只比较标明的行为，分批构建的差异见实验记录。</p><nav><a href="README.md">实验记录</a><a href="results.json">交付复核</a><a href="audit-results.json">故障与连通性</a><a href="go-results.json">回归明细</a></nav>'''
for i,(name,desc,left,right) in enumerate(pairs,1):
 header+=f'<article><h2><small>{i:02d}　</small>{name}</h2><p>{desc}</p><section>'
 for j,img in enumerate([left,right]):
  assert (b/img).is_file(),img
  title=('0.6.2 原版' if img.startswith(old) else '修正展示前' if i==9 and j==0 else '本轮')+'　/　'+img.split('/')[-1]
  header+=f'<figure><figcaption>{title}</figcaption><a href="{img}"><img loading="lazy" src="{img}" alt="{html.escape(title)}"></a></figure>'
 header+='</section></article>'
(b/'index.html').write_text(header+'</html>',encoding='utf8')
