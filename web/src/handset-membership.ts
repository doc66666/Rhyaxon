import { button as btn } from "./ui"
import { esc } from "./station"
import { icon } from "./art"

export type Member={Node:string;Name:string;Pin:string;Online:boolean;Leader:boolean}
export type Enrollment={
 address:string;network:string;mode:string;done:boolean;device?:string;offer?:string;expires?:string
 node?:string;profile?:string;leader?:boolean;members?:Member[]|null;active?:number;shares?:number
 pending?:boolean;lastChange?:string;draft?:{name?:string}
}
const titles={leave:"退出子网",remove:"移除设备",switch:"切换子网",replaceLight:"更换灯塔",renew:"更换邀请码",revoke:"撤销邀请",back:"放弃入网"}
export type Change=keyof typeof titles
export const networkKey=(s:Enrollment)=>s.node||s.profile||""
export const label=(op:Change,s:Enrollment)=>op==="leave"&&!s.done?"放弃入网":op==="renew"&&!s.offer?"添加设备":titles[op]
const short=(node?:string)=>node?.slice(-8)||""
export function membership(s:Enrollment){
 const name=s.device||"手机"
 const list=(s.members||[]).slice().sort((a,b)=>a.Node.localeCompare(b.Node))
 const group=(name:string,info:string,op:Change)=>`<div class="netLine"><div><small>${name}</small><b>${esc(info)}</b></div>${btn("netAsk",op,label(op,s),"netBtn")}</div>`
 const invite=s.offer?`<section class="netCard netInvite"><div class="netLine"><div><b>子网邀请码</b><small>${s.expires?esc(new Date(s.expires).toLocaleString())+" 前可重复使用":"24 小时内可重复使用"}</small></div>${btn("copyNet","",icon("copy")+"复制","netBtn")}</div><code id="netCode">${esc(s.offer)}</code>
 <div class="netButtons">${btn("netAsk","renew","更换邀请码","netBtn")}${btn("netAsk","revoke","撤销邀请","netBtn warn")}</div></section>`:""
 const peers=list.map(p=>`<div class="netLine"><i class="presence ${p.Online?"online":""}"></i><div><b>${esc(p.Name||"未命名设备")}</b><small>${p.Online?"在线":"离线"} · ${esc(short(p.Node))}${p.Leader?" · 默认司南":""}</small></div>${p.Pin?btn("netRemove",p.Node,"移除","netBtn warn","移除 "+(p.Name||"设备")+" "+short(p.Node)):""}</div>`).join("")
 return `<section class="netCard">${group("这台手机所在的子网",s.network,"switch")}${group("灯塔",s.address,"replaceLight")}</section>
 <div class="netLine netHeading"><h3>我的设备 · ${list.length+1}</h3>${s.offer?"":btn("netAsk","renew",icon("plus")+"添加设备","netBtn primary")}</div>
 <section class="netCard"><div class="netLine"><i class="presence online"></i><div><b>${esc(name)}</b><small>本机 · ${esc(short(s.node))} · 只读</small></div></div>${peers}</section>
 ${invite}
 <output id="netMessage" role="status"></output>
 <div class="netButtons">${btn("close","","返回工作台","netBtn")}${btn("netAsk","leave","退出子网","netBtn warn")}</div>`
}
export function changeForm(s:Enrollment,op:Change,p?:Member){
 const name=label(op,s)
 const stats=[s.active?s.active+" 项进行中的任务":"",s.shares?s.shares+" 项共享":""].filter(Boolean).join("、")
 const effects=(stats?"当前有 "+stats+"。":"")+"将停止共享，执行中的任务保留进度供核对。手机聊天、文件和模型设置保留，群体记忆不会带入新网。"
 const text=op==="replaceLight"?"验证通过后将替换当前灯塔 "+s.address+"。子网身份和任务保留，旧邀请失效。其他设备需分别更换灯塔。":
  op==="switch"?"先验证新邀请码，再退出「"+s.network+"」。沿用手机档案，新网使用新身份。"+effects:
  op==="remove"&&p?"将「"+(p.Name||"未命名设备")+" · "+short(p.Node)+"」移出「"+s.network+"」并撤销共享。离线设备将在下次连接时同步。已保存的文件和有效邀请码会保留。"+(p.Leader?"将重新选择司南。":""):
  op==="revoke"?"撤销这台手机在「"+s.network+"」签发的邀请码，已加入的设备不受影响。":
  op==="renew"?(s.offer?"旧邀请码将失效，已加入的设备不受影响。":"为「"+s.network+"」生成可在 24 小时内重复使用的子网邀请码。请只分享给自己的设备。"):
  !s.done?"放弃加入「"+s.network+"」，回到选择子网页。保留灯塔登记，不恢复已退出的子网。":
  "让「"+s.device+"」退出「"+s.network+"」。保留灯塔登记，可以重新创建或加入子网。"+effects
 const light=op==="replaceLight"
 const addr=light?'<label>新灯塔地址<input required id="newAddress" placeholder="公网 IPv4 或 IPv4:端口" autocapitalize="off" spellcheck="false"></label>':""
 const code=light||op==="switch"?`<label>${light?"灯塔邀请码":"新子网邀请码"}<input required id="newTicket" placeholder="${light?"LH1":"NET1"}-…" autocapitalize="off" spellcheck="false"></label>`:""
 return `<form id="changeNetwork" class="networkPane" autocomplete="off"><p>${esc(text)}</p>${addr}${code}<output id="netMessage" role="alert"></output>
 <div class="netButtons">${btn("netCancel","","取消","netBtn")}<button type="submit" class="netBtn ${["leave","back","remove","revoke"].includes(op)?"danger":"primary"}">${name}</button></div></form>`
}
