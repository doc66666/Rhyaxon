from pathlib import Path
from html import escape as h
import json
D=Path(__file__).resolve().parent
runs=json.loads((D/'audit.json').read_text(encoding='utf8'))['runs']
titles={
'leader4':'司南与灯塔离线，提交失败','leader5':'首次派单前回退','leader6':'已确认离线时直接接手','healthy6':'默认司南在线对照',
'origin0':'等接单时发起端重启','origin1':'重启后保留原邀请','receiver0':'接单者重启后被判退出','receiver1':'接单者恢复原决定',
'late2':'联合分工前设备离线','late3':'重新上线后自动分工','combined4':'等待时发起端也重启',
'decline1':'拒单时另一端离线','decline2':'补送结束通知','receipt2':'重启后补送结束通知',
'busy0':'工作中发起端重启','offline0':'普通委托等待上线','canopy0':'九端基线','canopy2':'九端蜂群与断网','outage2':'持续断网与恢复'}
parts=['''<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>潮生 · 联测记录 03</title><style>
*{box-sizing:border-box}body{margin:auto;max-width:1160px;background:#111315;color:#e4e5e6;font:15px/1.65 system-ui;padding:32px 4vw}h1{font-size:32px;letter-spacing:1px}a{color:#abd6ea;text-decoration:none;margin-right:13px}a:hover{text-decoration:underline}small,p,figcaption{color:#a9b0bb}details{border-top:1px solid #353941;padding:15px 0}summary{cursor:pointer;display:flex;gap:14px;align-items:center;flex-wrap:wrap}summary b{font-size:17px;font-weight:550}summary small{margin-left:auto}span{color:#91d6b9}span.bad{color:#f2b790}div{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(100%,300px),1fr));gap:14px}figure{margin:0}img{border-radius:8px;width:100%;height:auto;display:block}figure a{margin:0}figcaption{font-size:13px}nav{padding-bottom:20px}code{color:#c6ccd6}</style><body><small>RHYAXON　/　2026.12.31　/　WINDOWS</small><h1>故障复现与修复对照</h1><p>展开查看客户端画面和原始记录。截图按发生顺序排列，点击可查看原图。复现组保留了当时的错误。</p>
<nav><a href="README.md">实验报告</a><a href="audit.json">独立核验</a><a href="iteration.patch">本地补丁</a><a href="SHA256SUMS">文件校验</a></nav>''']
for k,title in titles.items():
 a=runs[k];status=a['classification'];bad='bad' if status=='故障复现' else ''
 shots=[]
 for line in (D/k/'events.jsonl').read_text(encoding='utf-8-sig').splitlines():
  e=json.loads(line)
  if e['event']!='screenshot':continue
  file=e['label']+'-'+e['tag']
  if not (D/k/(file+'.png')).is_file():continue
  p=h(k+'/'+file)
  shots.append(f'<figure><a href="{p}.png"><img loading="lazy" alt="{h(file)}" src="{p}.png"></a><figcaption><a href="{p}-ui.json">{h(file)}</a>{e["at"][11:19]} UTC</figcaption></figure>')
 assert len(shots)==a['shots'],(k,len(shots),a['shots'])
 links=''.join(f'<a href="{k}/{h(p)}">{h(p[9:])}</a>' for p,_,_ in a['artifacts'])
 parts.append(f'<details><summary><span class="{bad}">{status}</span><b>{title}</b><small>{k}　·　{len(shots)} 张　＋</small></summary><p><a href="{k}/events.jsonl">操作记录</a><a href="{k}/observations.jsonl">客户端观察</a>{links}</p><div>{"".join(shots)}</div></details>')
(D/'index.html').write_text(''.join(parts)+'</body></html>',encoding='utf8')
print(len(titles),'scenarios')
