import {contactName, contactLabel, setContactLabels, renameContact} from "./contact"
import { summary,identity,userNotice } from "./presentation"
import { ask } from "./confirm"
import { call, esc, stationView, showStation } from "./station"
import { when, el } from "./ui"
import { md } from "./markup"
import type { Studio } from "./studio"
import type { TaskMap, TaskPoint } from "./task-map"

type Party = { Peer: string; Role: string; Preference: string; Depends: number[] | null }
type Rule = { Peer: string; Simple: boolean; Joint: boolean; Project?: boolean }
type Profile = { Name: string; Manual: string; Summary: string }
type Report = {
  Progress?: { Steps:number; Active:number; Done:number }
  Code?: {
    Tree: Record<string, string> | null
    Seed?: Record<string, string>
    Pass: number
    Commands?: string[]
  }
  State: string
  Text: string
  Reason: string
  Reused: boolean
  Graph: { Name: string; Needs: number[] | null }[] | null
}
type Job = {
  Build?: {
    Checks?: string[]
    Web?: { entry: string; mount: string }
    WebURL?: string
    Folder?: string
    Frozen: boolean
    Moves?: { Slot: number; From: string; To: string; Files: number }[]
    Refresh?: Record<number, boolean>
    Missing?: Record<number, number>
  }
  Spec: {
    Project: boolean
    Contract?: string
    ID: string
    Mode: string
    Round: number
    Origin: string
    Parties: Party[]
    Goal: string
  }
  Phase: string
  Reason: string
  Answer: string
  Created?: number
  Updated: number
  Paused: boolean
  Child: string
  NoteBy?: Record<number,string>
  Bound?: boolean
  PeerStates?: string[]
  Notes: string[] | null
  Reports: Report[]
  Files: { Name: string; Size: number }[] | null
  Requested?: Party[]
  HandoffNames?: string[]
  Versions?: { Name: string; Size: number }[]
  Attachments: { Name: string; Local: string; Share: { id: string; expires: string } }[] | null
}
type Snapshot = {
  Key: string
  Self: string
  Profile: Profile
  Auto: Rule[] | null
  Peers: { Peer: string; Owner: string; Online:boolean }[] | null
  Jobs: Record<string, Job>
}
const labels: Record<string, string> = {
  draft: "正在分工，尚未发出邀请",
  asking: "等待各方同意",
  invited: "待你确认",
  accepted: "已同意",
  preparing: "规划分支",
  ready: "计划已提交",
  binding: "同步拓扑",
  bound: "等待依赖",
  updating: "等待修订",
  disconnected: "连接中断",
  running: "执行中",
  review: "汇总中",
  done: "已完成",
  left: "已退出",
  stopped: "已终止",
  hung: "已挂起",
  failed: "受阻",
}
const mode = (j: Job) => (j.Spec.Mode === "simple" ? "直接委托" : j.Spec.Project ? "联合工程" : "联合计划")
const state = (j: Job) => {
  if (stale && !terminal(j)) return "等待同步"
  if (j.Paused && !terminal(j) && j.Phase !== "recovering") return "已暂停"
  if (j.Phase === "asking" && j.Spec.Origin===data?.Self)
    return j.Reports.some(r=>!r.State) ? "正在发送邀请" : "邀请已送达，等待回复"
  if (j.Phase === "recovering") return "待恢复"
  if (j.Phase === "running" && j.Spec.Origin!==data?.Self) {
    const local = j.Spec.Parties.findIndex(p=>p.Peer===data?.Self)
    if (local>=0 && j.Reports[local]?.State==="done") return "本方已交付，等待发起方汇总"
  }
  if (j.Spec.Project && j.Phase === "running" && j.Reports.some((r) => r.State === "left"))
    return "待选接手方"
  if (j.Spec.Project && j.Phase === "review") return "验收中"
  return labels[j.Phase] || "等待"
}
let stale = false
let data: Snapshot | undefined,
  selected = "",
  composing = "",
  signature = "",
  form = "",
  last = ""
const list = () => Object.values(data?.Jobs ?? {}).sort((a, b) => b.Updated - a.Updated)
const btn = (action: string, text: string, id = "") =>
  `<button type="button" data-co="${action}" data-id="${esc(id)}">${esc(text)}</button>`
const short = (s: string) => (s.length > 30 ? s.slice(0, 22) + "…" + s.slice(-6) : s)
const input = (id: string) => el(id) as HTMLInputElement
const who = (id: string) => {
  if (data?.Self===id) return "我的子网"
  const alias=contactLabel(data?.Self || "",id)
  if(alias)return alias
  const owner = id.split("/")[0]
  return /^u-[a-f0-9]{32}$/.test(owner) ? "用户 "+owner.slice(-6) : short(owner)
}
const partyLabel = (j: Job) => j.Spec.Origin===data?.Self
  ? j.Spec.Parties.filter(p=>p.Peer!==data?.Self).map(p=>who(p.Peer)).join("、")
  : who(j.Spec.Origin)
const displayReason = (text: string) => text.replace(/u-[a-f0-9]{32}\/d-[a-f0-9]{32}/g,who)
const url = (id: string, name: string) => "/api/delivery?" + new URLSearchParams({ id, name })
const terminal = (j: Job) => ["left", "stopped", "hung", "done"].includes(j.Phase)
const coopKey = (id: string) => JSON.stringify(["coop",id,"subnets"])
const jobPhase = (j: Job) => {
  if (stale && !terminal(j)) return "waiting"
  if (j.Paused && !terminal(j)) return "paused"
  if (j.Phase === "done") return "completed"
  if (["left","stopped"].includes(j.Phase)) return "cancelled"
  if (j.Phase === "hung") return "blocked"
  return j.Phase
}
// Parties have stable slot numbers even when the responding subnet changes.
// A Graph in a receipt describes a plan, not live telemetry about its steps.
function collaborationMap(j: Job): TaskMap {
  const simple = j.Spec.Mode === "simple"
  const phase = jobPhase(j)
  const points: TaskPoint[] = j.Spec.Parties.map((p,i) => {
    const r = j.Reports[i]
    const replaced = j.Build?.Moves?.some(m => m.Slot === i)
    const lost = r.State === "disconnected" || j.Build?.Missing?.[i] != null || j.Reason === "等待连接恢复 · "+p.Peer
    const refresh = r.State === "updating" || !!j.Build?.Refresh?.[i]
    let status = labels[r.State] || (j.Spec.Origin === data?.Self ? "待确认" : "未同步")
    let current = r.State === "done" ? "completed" : r.State === "left" ? "cancelled" : r.State || "waiting"
    if (lost) {
      current = "blocked"
      status = "连接中断"
    } else if (refresh) {
      current = "waiting"
      status = "等待上游"
    } else if (current === "running" && phase !== "running") {
      current = phase === "paused" ? "paused" : "waiting"
      status = state(j)
    } else if (current === "running" && r.Progress) {
      const {Active,Steps,Done} = r.Progress
      status = Active ? (Active>1 ? Active+" 项并行" : "执行中") : "等待接续"
      if (!Active) current = "waiting"
      status += " · 已完成 "+Done+"/"+Steps+" 步"
    } else if (current === "running" && (r.Code?.Pass || 0)>1) {
      status = "第 "+r.Code!.Pass+" 次开发"
    }
    return {
      id:String(i), name:who(p.Peer), identity:p.Peer, subnet:true, state:current,
      actor:simple ? "接单方" : p.Role || "协作方", status:r.Reused ? "已继承 · "+status : status,
      deps:simple ? ["request"] : (p.Depends ?? []).map(String), reassigned:replaced,
    }
  })
  if (simple) points.unshift({
    id:"request",name:who(j.Spec.Origin),identity:j.Spec.Origin,actor:"发起方",
    status:"已委托",state:"completed",deps:[],subnet:true,
  })
  return {id:coopKey(j.Spec.ID),points,empty:state(j)}
}
export function coopTasks() {
  return list().map(j => ({
    id:coopKey(j.Spec.ID), goal:j.Spec.Goal, updated:j.Updated, phase:jobPhase(j),
    mode:"跨子网 · "+mode(j)+" · "+partyLabel(j), status:state(j),
    round:j.Spec.Round, job:j.Spec.ID, child:j.Child, map:()=>collaborationMap(j)
  }))
}
// A conversation may include several devices. Only invitations actually
// addressed to this desk are actionable. Mirror-only routes carry no grants.
export function pendingInvites() {
  return new Set(list().filter(j=>j.Phase==="invited" && j.Spec.Origin!==data?.Self).map(j=>j.Spec.Origin))
}
const sharedNotes = (j: Job) => (j.Notes || []).map((text,i) => {
  const author = j.NoteBy?.[i]
  const label = author === "former" ? "原协作者" : who(author || j.Spec.Origin)
  return `<p>补充 ${i+1} · ${esc(label)}　${esc(text)}</p>`
}).join("")
export function coopCards(routes: string[], query: string) {
  const peers = new Set(routes)
  const cards = list().filter(j => peers.has(j.Spec.Origin) ||
    (j.Spec.Origin === data?.Self && j.Spec.Parties.some(p=>peers.has(p.Peer))))
    .filter(j => !query || [j.Spec.Goal, mode(j), state(j), j.Answer, ...(j.Notes || []), ...(j.Files || []).map(f=>f.Name)]
      .some(text=>text?.toLocaleLowerCase().includes(query)))
    .reverse().sort((a,b)=>Number(a.Phase==="invited")-Number(b.Phase==="invited"))
  return cards.map(j => {
    const peer = j.Spec.Origin
    const invite = peers.has(peer) && j.Phase==="invited" && peer!==data?.Self
    const part = j.Spec.Parties.find(p=>p.Peer===data?.Self)
    const actions = invite ? `<div class="co-invite" data-origin="${esc(peer)}" data-round="${j.Spec.Round}">
      <p>${esc(part?.Role || "协助完成此任务")} · ${j.Spec.Project?"在沙箱内执行工程，回传源码和结果":"由自己的子网执行，回传结果"}</p>
      ${j.Spec.Mode==="joint"?"<p>参与方可共同追加本轮需求。</p>":""}${sharedNotes(j)}
      <div class="co-reply">${btn("chatAccept","同意",j.Spec.ID)}${btn("chatDecline","拒绝",j.Spec.ID)}${btn("job","查看分工",j.Spec.ID)}</div><small role="status"></small></div>` : ""
    const direction = peer===data?.Self ? "我发起" : "对方发起"
    const reason = j.Reason && j.Phase!=="done" ? `<p>${esc(displayReason(j.Reason))}</p>` : ""
    const label = j.Files?.length || j.Answer ? (peer===data?.Self?"查看成果":"查看我的交付") : "查看分工"
    const html = `<div class="co-thread"><article><small>${direction} · ${mode(j)} · ${state(j)} · ${when(j.Updated)}</small><p>${esc(j.Spec.Goal)}</p>${reason}${j.Answer ? `<p>${esc(summary(j.Answer).slice(0,180))}</p>` : ""}${actions || btn("job",label,j.Spec.ID)}</article></div>`
    return {at:invite?Infinity:j.Created||j.Updated,html}
  })
}
function notice(text: string) {
  el("coNotice").textContent = text
}
function content(html: string) {
  delete el("coMain").dataset.job
  el("coMain").parentElement!.scrollTop = 0
  el("coMain").innerHTML = html
  el("coActions").replaceChildren()
  form = ""
  signature = ""
  notice("")
}
// Unsent text belongs to its task even while the panel is showing a
// different task, or a poll replaces the pause/resume controls.
const submittedNotes = new Map<string, { text: string; offset: number }>()
const noteRequests = new Map<string, { text: string; id: string }>()
const noteDrafts = new Map<string, string>()
let versionsOf = ""
function resultMarkup(text: string) {
  // Use the same inert Markdown renderer as chat. Local paths in a remote
  // answer are not downloads. Only verified files get file controls.
  const body = document.createElement("div")
  body.className = "co-result"
  body.innerHTML = md.render(summary(text))
  for (const link of body.querySelectorAll("a")) {
    if (!/^https?:\/\//i.test(link.getAttribute("href") || "")) link.replaceWith(...link.childNodes)
  }
  return body.outerHTML
}
function showJob(j: Job) {
  const owner = j.Spec.Origin === data?.Self
  const vacancies =
    owner && j.Spec.Project && j.Phase === "running"
      ? j.Spec.Parties.filter(
          (_, i) => j.Reports[i].State === "left" || (j.Build?.Missing?.[i] ?? Infinity) <= Date.now(),
        )
      : []
  const sent = submittedNotes.get(j.Spec.ID)
  if (sent && (terminal(j) || j.Notes?.some((n,i) => i >= sent.offset && n === sent.text && j.NoteBy?.[i] === data?.Self))) {
    submittedNotes.delete(j.Spec.ID)
  }
  const awaiting = submittedNotes.has(j.Spec.ID)
  const unsent = terminal(j) ? noteDrafts.get(j.Spec.ID) : ""
  const main = JSON.stringify([j, awaiting, unsent, stale, versionsOf === j.Spec.ID, vacancies, vacancies.length ? data?.Peers : null])
  if (main === signature) return
  signature = main
  const panel = el("coMain")
  if (panel.dataset.job !== j.Spec.ID) {
    panel.parentElement!.scrollTop = 0
    panel.dataset.job = j.Spec.ID
  }
  const meta = `<small>跨子网 · ${mode(j)}　/　第 ${j.Spec.Round} 轮　/　${state(j)}</small><h2>${esc(j.Spec.Goal)}</h2><small>发起方　${esc(who(j.Spec.Origin))} · ${when(j.Updated)}</small> ${btn("graph","查看任务拓扑",j.Spec.ID)}`
  const rows = j.Spec.Parties.map((p, i) => {
    const r = j.Reports[i]
    const moves = j.Build?.Moves?.filter((m) => m.Slot === i) ?? []
    const missing = j.Build?.Missing?.[i]
    const deps = p.Depends?.map((d) => who(j.Spec.Parties[d].Peer)).join("、")
    return `<div class="co-step" data-slot="${i}"><header><strong>${i + 1}　${esc(who(p.Peer))}</strong><small>${r.Reused ? "已继承 · " : ""}${missing ? "连接中断" : r.State==="invited" && owner ? "已送达，待回复" : labels[r.State] || (j.Phase==="draft"?"等待分工":"等待同步")}</small></header>
   <p>${esc(p.Role || "等待分工")}</p>
   ${r.Progress && r.State==="running" && !missing && !j.Paused && j.Phase==="running" ? `<p>已接单 ${Number(r.Progress.Steps)} 步 · 执行中 ${Number(r.Progress.Active)} 步 · 已完成 ${Number(r.Progress.Done)} 步</p>` : ""}
  ${moves.map((m) => `<small>${esc(who(m.From))} → ${esc(who(m.To))} · 保留 ${m.Files} 个文件</small><br>`).join("")}
  ${j.Build?.Refresh?.[i] ? `<small class="co-warn">等待上游确认最新文件</small><br>` : ""}${deps ? `<small>上游　${esc(deps)}</small>` : ""}
   ${
     r.Code
       ? `<p><small>第 ${r.Code.Pass} 次开发 · ${Object.keys(r.Code.Tree ?? {}).length} 个文件${r.Code.Seed && Object.keys(r.Code.Seed).length ? " · 接续 " + Object.keys(r.Code.Seed).length + " 个文件" : ""}</small></p><small>${Object.keys(
           r.Code.Tree ?? {},
         )
           .map(esc)
           .join(" · ")}</small>`
       : ""
   }
   ${r.Graph?.length ? `<ol>${r.Graph.map((g) => `<li>${esc(g.Name)}${g.Needs?.length ? "　← " + g.Needs.map((k) => esc(r.Graph?.[k]?.Name)).join("、") : ""}</li>`).join("")}</ol>` : ""}
   ${r.Text && j.Spec.Mode === "joint" ? `<details><summary>分项成果</summary>${resultMarkup(r.Text)}</details>` : ""}</div>`
  }).join("")
  const renderFiles = (items: NonNullable<Job["Files"]>) => items.map((f) => {
        const href = esc(url(j.Spec.ID, f.Name))
        const title = j.Attachments?.find((a) => a.Local === f.Name)?.Name || f.Name
        const image = /\.(png|jpe?g|gif|webp)$/i.test(f.Name)
          ? `<img src="${href}" width="82" loading="lazy" alt="预览">`
          : ""
        return `<div class="co-file">${image}<span>${esc(title)}　${f.Size} B</span>${f.Name.endsWith(".zip") ? "" : btn("preview", "预览", f.Name)}<a href="${href}" download>保存</a>${btn("folder", "所在文件夹", f.Name)}</div>`
      })
      .join("")
  const live = j.Build?.WebURL
  const website = owner && j.Phase === "done" && j.Build?.Web
    ? live && /^http:\/\/127\.0\.0\.1:\d+\//.test(live)
      ? `<div class="co-file"><span>本机网站 · 已运行<br><small>${esc(live)}</small></span><a data-site-link href="${esc(live)}" target="_blank" rel="noopener noreferrer">打开网站</a>${btn("copySite","复制地址")}${btn("stopSite","停止")}</div>`
      : `<div class="co-file"><span>本机网站 · 未运行</span>${btn("startSite","启动网站")}</div>`
    : ""
  const files = website + renderFiles(j.Files || []) +
    (j.Versions?.length ? btn("versions", versionsOf === j.Spec.ID ? "收起其他版本" : `其他版本（${j.Versions.length}）`,j.Spec.ID) +
      (versionsOf === j.Spec.ID ? renderFiles(j.Versions) : "") : "") +
    (j.Attachments || [])
      .filter((a) => !a.Local)
      .map(
        (a) =>
          `<div class="co-file"><span>${esc(a.Name)} · ${when(Date.parse(a.Share.expires))} 前可取</span>${btn("fetch", "接收并预览", a.Share.id)}</div>`,
      )
      .join("") +
    (!owner && j.Phase === "done" ? btn("attach", "向发起方补交文件或图片") : "")
  el("coMain").innerHTML =
    meta +
    (j.Reason ? `<p class="co-warn">${esc(displayReason(j.Reason))}</p>` : "") +
    (j.Answer || files ? `<h3>${owner?"交付成果":j.Spec.Mode==="joint"?"我的分支交付 · 汇总成果由发起方接收":"我的交付"}</h3>${files}${j.Answer ? resultMarkup(j.Answer) : ""}` : "") +
    (j.Spec.Contract
      ? `<details><summary>模块衔接</summary><pre>${esc(j.Spec.Contract)}</pre></details>`
      : "") +
    (j.Build?.Checks?.length ? `<h3>集成与验收记录</h3><pre>${esc(j.Build.Checks.join("\n"))}</pre>` : "") +
    `<div class="co-path">${rows}</div>${sharedNotes(j)}${awaiting ? "<small role=\"status\">发起方已收到，按依赖顺序同步。</small>" : ""}`
  const edit = j.Spec.Mode === "joint" && j.Bound && !!j.PeerStates?.length && !terminal(j)
  const editor = `<textarea id="coNote" rows="2" placeholder="补充需求，发送给本轮参与者"></textarea>${btn("add", "追加需求")}`
  const key = [j.Spec.ID, owner, edit, !!unsent, j.Phase === "invited", terminal(j), j.Paused, j.Phase === "hung"].join("-")
  if (form !== key) {
    form = key
    el("coActions").innerHTML = owner
      ? terminal(j)
        ? btn("reselect", j.Phase === "hung" ? "重新选择协作者" : "引用并继续") +
          (j.Phase === "hung" ? btn("stop", "完全终止") : "")
        : `<div id="coSlots"></div>${editor}${j.Paused ? btn("resume", j.Phase === "recovering" ? "恢复工程" : "继续") : btn("pause", "暂停")}${btn("stop", "终止")}`
      : terminal(j)
        ? ""
        : j.Phase === "invited"
          ? `<p>${j.Spec.Project ? "同意后在离线沙箱中运行工程代码。已保存的源码会同步给发起方，按依赖交给下游，换人后可由替补继续。" : "同意后将由本子网处理，结果会返回发起方及获准的下游分支。"}</p>${btn("accept", "同意")}${btn("exit", "拒绝")}`
          : (edit ? editor : "") + btn("exit", "退出协作")
    if (unsent) {
      el("coActions").insertAdjacentHTML("beforeend", `<label for="coUnsent">本轮已结束，以下补充尚未发送</label><textarea readonly id="coUnsent" rows="2"></textarea>${btn("copyNote","复制补充")}${btn("discard","丢弃草稿")}`)
      input("coUnsent").value = unsent
    }
  }
  const note = document.getElementById("coNote") as HTMLTextAreaElement | null
  if (note && note.dataset.job !== j.Spec.ID) {
    note.dataset.job = j.Spec.ID
    note.value = noteDrafts.get(j.Spec.ID) ?? ""
    note.oninput = () => {
      if (note.value) noteDrafts.set(j.Spec.ID, note.value)
      else noteDrafts.delete(j.Spec.ID)
    }
  }
  const slots = document.getElementById("coSlots")
  if (!slots) return
  const used = new Set(
    [...j.Spec.Parties.map((p) => p.Peer), ...(j.Build?.Moves || []).map((m) => m.From)].map(
      (p) => p.split("/")[0],
    ),
  )
  const choices = (data?.Peers || []).filter((p) => !used.has(p.Owner))
  const fragment = vacancies
    .map(
      (
        p,
      ) => `<div class="co-person"><label>${esc(who(p.Peer))} ${j.Reports[j.Spec.Parties.indexOf(p)].State === "left" ? "已退出" : "持续失联，换人将收回原权限"} · 独立分支可继续
  <select aria-label="选择接手方"><option value="">${choices.length ? "选择接手方…" : "暂无其他联系人"}</option>${choices.map((c) => `<option value="${esc(c.Peer)}">${esc(who(c.Peer))} · ${esc(c.Peer.slice(-6))}</option>`).join("")}</select></label>${btn("replace", "邀请接手", p.Peer)}</div>`,
    )
    .join("")
  if (slots.dataset.version !== fragment) {
    slots.innerHTML = fragment
    slots.dataset.version = fragment
  }
}
function history() {
  const items = list()
  const next = items
    .map(
      (j) =>
        `<button data-co="job" data-id="${esc(j.Spec.ID)}" aria-pressed="${j.Spec.ID === selected}"><small>${mode(j)} · ${state(j)}</small><strong>${esc(partyLabel(j))}</strong><span title="${esc(j.Spec.Goal)}">${esc(j.Spec.Goal)}</span></button>`,
    )
    .join("")
  if (el("coHistory").innerHTML !== next) el("coHistory").innerHTML = next
  if (data?.Jobs[selected]) showJob(data.Jobs[selected])
}
function compose(previous?: Job, peer = "") {
  if (!data) return
  selected = ""
  composing = previous?.Spec.ID || ""
  const peers = [{ Peer: data.Self, Owner: "我的子网" }, ...(data.Peers || [])]
  const simple = previous?.Spec.Mode !== "joint"
  const inherited = previous?.Spec.Project ? [] : previous?.Phase === "done"
    ? (previous.Files ?? []).filter(f => !previous.Attachments?.some(a => a.Local === f.Name)).map(f => f.Name)
    : previous?.HandoffNames ?? []
  const row = ({ Peer: id }: (typeof peers)[number]) => {
    const own = id === data?.Self
    const old = previous?.Spec.Parties.find((p) => p.Peer === id)
    const request = previous?.Requested?.find(p => p.Peer === id)
    const preference = request?.Preference || old?.Preference
    const active = old && previous?.Reports[previous.Spec.Parties.indexOf(old)].State !== "left"
    return `<div class="co-person" data-peer="${esc(id)}" ${own ? 'data-own="yes"' : ""}>
   <label title="${esc(identity(id))}"><input type="checkbox" ${own ? "checked disabled" : active || peer === id ? "checked" : ""}> ${esc(who(id))} <small>${own ? "" : (data?.Peers?.find(p=>p.Peer===id)?.Online?"在线":"暂离")+" · "+esc(id.slice(-6))}</small></label>
   ${own ? "" : btn("card", "能力说明", id)}<small class="co-desc"></small>
   <div class="co-job"><select aria-label="分工方式"><option value="auto">自主分工</option><option value="fixed" ${request?.Role ? "selected" : ""}>指定负责</option><option value="prefer" ${preference ? "selected" : ""}>优先负责</option></select>
   <input type="text" placeholder="可指定负责内容" value="${esc(request?.Role || preference || "")}"></div></div>`
  }
  content(`<h2>${previous ? "重新组织协作" : "发起协作"}</h2>
 <div class="coModes" role="group" aria-label="协作方式">
    <button type="button" data-mode="simple" ${previous?"disabled":""}>直接委托<small>交给一位联系人</small></button>
    <button type="button" data-mode="joint" ${previous?"disabled":""}>联合计划<small>我的子网与对方共同完成</small></button>
 </div>
 <input type="hidden" id="coMode" value="${simple?"simple":"joint"}">
 <label id="coProjectLine"><input type="checkbox" id="coProject" ${previous?.Spec.Project ? "checked" : ""} ${previous ? "disabled" : ""}> 工程开发 · 同步源码，在沙箱运行和集成测试</label>
 <label class="co-label" for="coGoal">任务目标</label>
 <textarea id="coGoal" rows="4" placeholder="描述要解决的问题和期望的交付物…">${esc(previous?.Spec.Goal || "")}</textarea>
 <h3>选择协作对象</h3>${peers.length === 1 ? "<p>添加联系人后即可邀请对方协作。</p>" + btn("pair", "添加联系人") : ""}
 <div id="coPeople">${peers.map(row).join("")}</div>
 ${previous ? `<label><input type="checkbox" id="coInherit" checked> 向本轮协作者共享上轮补充和成果${inherited.length ? `（含 ${inherited.length} 个文件）` : ""}</label>${inherited.length ? `<small>${inherited.map(esc).join("、")}</small>` : ""}` : ""}
 <div class="co-send"><p>仅向所选用户发送，对方不能再次转委托。<span id="coEditHint">参与方可共同追加本轮需求。</span></p>${btn("start", "发送协作请求")}</div>`)
  const mode = input("coMode")
  const choices = () =>
    Array.from(el("coPeople").querySelectorAll<HTMLInputElement>('input[type="checkbox"]:not(:disabled)'))
  el("coMain").querySelectorAll<HTMLButtonElement>(".coModes button").forEach(b=>b.onclick=()=>{
    mode.value=b.dataset.mode!
    adapt()
  })
  const adapt = () => {
    el("coMain").querySelectorAll<HTMLButtonElement>(".coModes button").forEach(b=>b.setAttribute("aria-pressed",String(mode.value===b.dataset.mode)))
    el("coEditHint").hidden = mode.value !== "joint"
    el("coProjectLine").hidden = mode.value !== "joint"
    el("coPeople").classList.toggle("co-simple", mode.value === "simple")
    if (mode.value === "simple")
      choices()
        .filter((x) => x.checked)
        .slice(1)
        .forEach((x) => (x.checked = false))
  }
  mode.onchange = adapt
  adapt()
  el("coPeople").onchange = (e) => {
    const t = e.target as HTMLInputElement
    if (t.type !== "checkbox" || !t.checked) return
    const owner = (x: HTMLElement) => x.closest<HTMLElement>("[data-peer]")?.dataset.peer?.split("/")[0]
    choices().forEach((x) => {
      if (x !== t && (mode.value === "simple" || owner(x) === owner(t))) x.checked = false
    })
  }
  history()
}
function settings() {
  if (!data) return
  selected = ""
  composing = ""
  const p = data.Profile
  content(`<div class="coPeopleHead"><h2>联系人与权限</h2>${btn("pair","添加联系人")}</div>
 <p>默认逐项询问。允许自动接收后，对方能直接使用你的模型执行普通委托，可能产生费用。联合计划与工程仍需确认。</p>
 ${(data.Peers||[]).map(p=>{
 const auto=data?.Auto?.some(r=>r.Peer===p.Peer && r.Simple)
 return `<div class="co-person co-contact" data-peer="${esc(p.Peer)}">
 <label title="${esc(identity(p.Peer))}">${esc(who(p.Peer))} · ${esc(p.Peer.slice(-6))}<small>${p.Online?"在线":"暂离"}</small></label>
 <div class="co-label"><input aria-label="本机备注" placeholder="本机备注" value="${esc(contactName(data!.Self,p.Peer))}">${btn("rename","保存备注",p.Peer)}</div>
 <button type="button" data-co="${auto?"ask":"allow"}" data-id="${esc(p.Peer)}" role="switch" aria-checked="${!!auto}">自动接收 · ${auto?"开":"关"}</button></div>`
 }).join("")||"<p>还没有联系人。</p>"}
 <div class="coMyProfile"><h3>我的子网档案</h3><label>对外称呼<input id="coName" value="${esc(p.Name)}"></label>
 <label>能力说明<textarea id="coManual" rows="2" placeholder="向联系人介绍可以协助的工作">${esc(p.Manual)}</textarea></label>
 ${p.Summary?`<p>${esc(p.Summary)}</p>`:""}
 ${btn("settings","保存档案")}</div>`)
  history()
}

export function setupCoop(studio: Studio) {
  const dialog = el("coop") as HTMLDialogElement
  const station = el("station") as HTMLDialogElement
  let previewGeneration = 0
  dialog.addEventListener("close", () => { previewGeneration++ })
  let pending: Promise<void> | undefined
  let directoryKey = ""
  function resolveContacts(next:Snapshot) {
    if (!stationView().device?.networkSetup) return
    const peers=(next.Peers||[]).filter(p=>!contactName(next.Self,p.Peer))
    const key=JSON.stringify([next.Self,peers.map(p=>p.Peer).sort()])
    if (directoryKey===key) return
    directoryKey=key
    setContactLabels(next.Self,{})
    if (!peers.length) return
    void call<Record<string,string>>("contacts.labels",{id:next.Self}).then(labels=>{
      if (directoryKey!==key || data?.Self!==next.Self) return
      setContactLabels(next.Self,labels)
      signature=""
      document.dispatchEvent(new Event("cooprefresh"))
      if(dialog.open)history()
    }).catch(()=>{if(directoryKey===key)directoryKey=""})
  }
  async function sync() {
    if (pending) return pending
    pending = call<Snapshot | false>("coop.list", { payload: { Text: data?.Key || "" } })
      .then((next) => {
        const recovered = stale
        stale = false
        if (!next) {
          if (recovered) document.dispatchEvent(new Event("cooprefresh"))
          if (dialog.open) history()
          return
        }
        if (data?.Self !== next.Self) { noteDrafts.clear(); noteRequests.clear(); submittedNotes.clear() }
        for (const id of noteDrafts.keys()) {
          const job = next.Jobs?.[id]
          if (!job) noteDrafts.delete(id)
          if (!job || terminal(job)) noteRequests.delete(id)
        }
        for (const id of submittedNotes.keys()) {
          const job = next.Jobs?.[id]
          if (!job || terminal(job)) submittedNotes.delete(id)
        }
        data = next
        resolveContacts(next)
        el("coopOpen").hidden = false
        el("coopOpen").querySelector("i")!.hidden = !list().some((j) => j.Phase === "invited")
        const key = list()
          .map((j) => j.Spec.ID + j.Updated + j.Phase)
          .join()
        if (key !== last || recovered) {
          last = key
          document.dispatchEvent(new Event("cooprefresh"))
        }
        if (dialog.open) history()
      })
      .catch(err=>{
        if (data && !stale) {
          stale = true
          document.dispatchEvent(new Event("cooprefresh"))
        }
        throw err
      })
      .finally(() => {
        pending = undefined
      })
    return pending
  }
  const poll = () => {
    if (stationView().device?.enabled) void sync().catch(() => {})
  }
  // Fetch immediately on first station readiness and conversation entry.
  // sync coalesces requests already in flight. Poll remains for quiet tabs.
  document.addEventListener("cooprequest",poll)
  document.addEventListener("coopinvitation",()=>{
    // A snapshot already being fetched might predate this invitation.
    if (pending) void pending.then(poll,poll)
    else poll()
  })
  document.addEventListener("visibilitychange",()=>{ if (!document.hidden) poll() })
  poll()
  setInterval(poll, 1600)
  async function act(op: string, id: string, target: HTMLElement) {
    const slot = target.dataset.slot
    if (op === "close") {
      dialog.close()
      return
    }
    if (op === "graph") {
      dialog.close()
      document.dispatchEvent(new CustomEvent("cooptask",{detail:coopKey(id)}))
      return
    }
    if (op==="chatAccept" || op==="chatDecline") {
      const card=target.closest<HTMLElement>(".co-invite")
      if(!card)return
      const status=card.querySelector("small")!
      const buttons=card.querySelectorAll("button")
      buttons.forEach(b=>b.disabled=true)
      try{
        const job=data?.Jobs[id]
        if(!job||job.Phase!=="invited"||job.Spec.Origin!==card.dataset.origin||String(job.Spec.Round)!==card.dataset.round)throw Error("这条邀请已更新")
        await call(op==="chatAccept"?"coop.accept":"coop.decline",{id,payload:{Text:""}})
        status.textContent=op==="chatAccept"?"已同意，等待协作开始":"已拒绝"
        await sync()
      }catch(e){status.textContent=userNotice(e);buttons.forEach(b=>b.disabled=false)}
      return
    }
    if (op === "pair") {
      dialog.close()
      if(stationView().device?.networkSetup)document.dispatchEvent(new Event("openpeople"))
      else showStation("pair")
      return
    }
    if (!dialog.open) {
      if (station.open) station.close()
      dialog.showModal()
      await sync()
    }
    if (!data) return
    if (op === "home") {
      selected = list().find((j) => j.Phase === "invited")?.Spec.ID || list()[0]?.Spec.ID || ""
      if (!selected) compose()
      else history()
      return
    }
    if (op === "job") {
      selected = id
      notice("")
      history()
      el("coMain").querySelector("[aria-current=step]")?.removeAttribute("aria-current")
      if (slot && /^\d+$/.test(slot)) {
        const part = el("coMain").querySelector<HTMLElement>(`.co-step[data-slot="${slot}"]`)
        part?.scrollIntoView({block:"nearest"})
        part?.setAttribute("aria-current","step")
      }
      return
    }
    if (op === "direct" || op === "new") return compose(undefined, id)
    if (op === "profile") return settings()
    if (op === "card") {
      const desc = target.parentElement!.querySelector(".co-desc")!
      desc.textContent = "读取中…"
      const p = await call<Profile>("coop.profile", { peer: id })
      desc.textContent = [p.Name, p.Manual, p.Summary].filter(Boolean).join(" · ") || "暂无能力说明"
      return
    }
    if(op==="rename"){
      const field=target.closest(".co-contact")?.querySelector("input")
      if(field instanceof HTMLInputElement){
        renameContact(data.Self,id,field.value)
        document.dispatchEvent(new Event("cooprefresh"))
        settings()
        notice("备注已保存")
      }
      return
    }
    if(op==="allow" || op==="ask"){
      await call("coop.trust",{peer:id,payload:{Text:op}})
      await sync()
      settings()
      notice(op==="allow"?"已开启自动接收":"已恢复逐项询问")
      return
    }
    if (op === "settings") {
      await call("coop.settings", {
        payload: { Auto: [], Name: input("coName").value, Manual: input("coManual").value },
      })
      notice("已保存子网身份")
      await sync()
      return
    }
    if (op === "start") {
      const Mode = input("coMode").value
      const Goal = input("coGoal").value.trim()
      const Parties = Array.from(el("coPeople").querySelectorAll<HTMLElement>(".co-person")).flatMap((r) => {
        if (!r.querySelector("input")!.checked || (Mode === "simple" && r.dataset.own)) return []
        const value = r.querySelector<HTMLInputElement>('input[type="text"]')!.value.trim()
        const rule = r.querySelector("select")!.value
        if (Mode !== "simple" && rule !== "auto" && !value) throw Error("请填写指定的职责")
        return [
          {
            Peer: r.dataset.peer,
            Role: rule === "fixed" ? value : "",
            Preference: rule === "prefer" ? value : "",
          },
        ]
      })
      if (!Goal || Parties.length < (Mode === "simple" ? 1 : 2)) throw Error("请输入需求并选择协作者")
      const payload = {
        Mode,
        Goal,
        Project: Mode === "joint" && input("coProject").checked,
        Parties,
        Previous: composing,
        Inherit: !!composing && input("coInherit").checked,
      }
      const editor = el("coGoal")
      const created = await call<string>("coop.start", { payload })
      if (!dialog.open || !editor.isConnected) { await sync(); return }
      selected = created
      notice("")
      await sync()
      return
    }
    const j = data.Jobs[selected]
    if (!j) return
    if (op === "copySite" && j.Build?.WebURL) {
      await navigator.clipboard.writeText(j.Build.WebURL)
      notice("已复制本机访问地址")
      return
    }
    if (op === "startSite" || op === "stopSite") {
      await call("coop.site", { id: selected, payload: { Text: op === "startSite" ? "start" : "stop" } })
      await sync()
      return
    }
    if (op === "discard" && terminal(j)) {
      noteDrafts.delete(selected)
      notice("")
      history()
      return
    }
    if (op === "copyNote" && terminal(j)) {
      const field = input("coUnsent")
      field.select()
      try {
        await navigator.clipboard.writeText(field.value)
        if (field.isConnected) notice("已复制补充。")
      } catch { if (field.isConnected) notice("已选中补充，可按 Ctrl+C 复制。") }
      return
    }
    if (op === "reselect") return compose(j)
    if (op === "replace") {
      const Peer = target.closest(".co-person")?.querySelector("select")?.value
      if (!Peer) throw Error("请选择接手方")
      await call("coop.replace", { id: selected, payload: { Text: id, Parties: [{ Peer }] } })
      notice("已发出邀请，接手方同意后可接续已保存的文件")
      await sync()
      return
    }
    if (op === "attach") {
      const picker = document.createElement("input")
      picker.type = "file"
      const job = selected
      picker.onchange = async () => {
        const f = picker.files?.[0]
        if (!f) return
        try {
          const result = await fetch(
            "/api/station/delivery?" + new URLSearchParams({ id: job, name: f.name }),
            { method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: f },
          )
          if (!result.ok) throw Error(await result.text())
          notice("已发送文件领取通知")
        } catch (e) {
          notice(String(e))
        }
      }
      picker.click()
      return
    }
    if (op === "fetch") {
      const job = selected
      id = await call<string>("coop.fetch", { id: job, payload: { Text: id } })
      await sync()
      if (selected !== job) return
      op = "preview"
    }
    if (op === "versions") {
      versionsOf = versionsOf === selected ? "" : selected
      if (data?.Jobs[selected]) showJob(data.Jobs[selected])
      return
    }
    if (op === "preview") {
      const job = selected
      const generation = ++previewGeneration
      const res = await fetch(url(job, id))
      if (!res.ok) throw Error("文件已变更或不可用")
      const blob = await res.blob()
      if (generation !== previewGeneration || !dialog.open || selected !== job || !target.isConnected && target.dataset.co !== "fetch") return
      const section = el("coMain").parentElement!
      const scroll = section.scrollTop
      dialog.close()
      studio.onExit = { label: "返回协作成果", restore: () => {
        if (dialog.open || !data?.Jobs[job] || selected !== job || document.querySelector("dialog[open]")) return
        dialog.showModal()
        history()
        if (target.isConnected) target.focus({preventScroll: true})
        section.scrollTop = scroll
      }}
      const mime = id.endsWith(".png") ? "image/png" : /\.jpe?g$/.test(id) ? "image/jpeg" : blob.type
      await studio.open(new File([blob], id, { type: mime }), false)
      return
    }
    const job = selected
    const draft = op === "add" ? input("coNote").value : ""
    const Text = op === "add" ? draft.trim() : op === "folder" ? id : ""
    if (op === "add" && !Text) return
    if (op === "stop" && !await ask("终止本次协作？已交付的成果会保留。")) return
    if (
      op === "exit" &&
      !await ask(
        j.Spec.Project && ["bound", "running"].includes(j.Phase)
          ? "退出后将停止你的分支，已同步的文件可由接手方继续使用。确定退出？"
          : j.Spec.Project
            ? "确定退出此次工程协作？发起方将收到通知。"
            : "退出后，发起方的任务将挂起。确定退出？",
      )
    )
      return
    let change = op === "add" ? noteRequests.get(job) : undefined
    if (op === "add" && change?.text !== Text) {
      change = {text: Text, id: crypto.randomUUID()}
      noteRequests.set(job, change)
    }
    await call("coop." + (op === "folder" ? "open" : op), { id: job, payload: { Text, ChangeID: change?.id } })
    if (change && noteRequests.get(job) === change) noteRequests.delete(job)
    if (op === "add" && noteDrafts.get(job) === draft) {
      noteDrafts.delete(job)
      const note = document.getElementById("coNote") as HTMLTextAreaElement | null
      if (note?.dataset.job === job && note.value === draft) note.value = ""
    }
    if (op === "add" && j.Spec.Origin !== data.Self)
      submittedNotes.set(job, {text: Text, offset: j.Notes?.length ?? 0})
    if (selected === job) notice("")
    await sync()
  }
  const click = (e: MouseEvent) => {
    const btn = (e.target as Element).closest<HTMLButtonElement>("button[data-co],#coopOpen")
    if (!btn) return
    e.preventDefault()
    btn.disabled = true
    void act(btn.dataset.co || "home", btn.dataset.id || "", btn)
      .catch((err) => notice(userNotice(err)))
      .finally(() => (btn.disabled = false))
  }
  document.addEventListener("click", click)
}
