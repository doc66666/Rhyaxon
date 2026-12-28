import { call,refreshStation,stationView, type Peer } from "./station"
import { methodRecords } from "./work-methods"


export type Attachment = { id: string; name: string; bytes: number }
export type Conversation = { kind: "direct" | "nodes"; peer: string }
export type SharedSchedule = { title: string; next: number; task?: string; paused?: boolean }
export type Entry = {
  id: string
  at: number
  from: string
  mine: boolean
  state?: "out" | "sent" | "failed"
  text: string
  task?: string
  attachments?: Attachment[]
}
export type Knowledge = {
  id: string
  summary: string
  source: string
  adoptedBy: string[]
  // Authorized, confirmed handoffs only, using the same node IDs as source/adoptedBy.
  // Omission means only the adoption relation is known. [] means no visible hops.
  hops?: readonly { from: string; to: string; at?: number }[]
  route?:boolean
  localKey?:string
  method?: string
  lastUsed?: number
  expiresAt?: number
}
export interface Collaboration {
  history(room: Conversation): History
  older(room: Conversation): Promise<void>
  read?(peer:string):void
  retry?(peer:string,id:string):Promise<void>
  send(peer: string, text: string, files: readonly File[], id: string): Promise<void>
  attachment(room: Conversation, id: string, mine: boolean): Promise<File>

  // Undefined means no schedule access. An authorized list can be empty.
  schedules?(peer: string): readonly SharedSchedule[] | undefined
  memory?(): readonly Knowledge[]
  forget?(id: string): Promise<void>
  subscribe?(changed: () => void): () => void
}

type History = { items: Entry[]; version: number; before: number; loading?: boolean; error?: string }
// Synced contacts are message routes, never candidate nodes or capability grants.
export const chatPeers = () => {
  const {peers,chatMirrors,device}=stationView()
  return [...peers.filter(p=>p.subject && p.subject!==device?.resources.subject),...chatMirrors]
}
const peerInfo = (id: string) => stationView().peers.find(p => p.node === id) ?? stationView().chatMirrors.find(p=>p.node===id)
export const contactKey = (p:Peer) => p.subject && /^u-[a-f0-9]{32}$/.test(p.subject) ? p.subject : p.node
export function contactRoutes(peer:string) {
  const p=peerInfo(peer)
  return p ? chatPeers().filter(route=>contactKey(route)===contactKey(p)) : []
}
const sources=(room:Conversation):Conversation[]=>room.kind==="direct" ? contactRoutes(room.peer).map(p=>({kind:"direct",peer:p.node})) : [room]

export function collaboration(): Collaboration {
  const windows = new Map<string, History>()
  let refresh = () => {}
  function request(room: Conversation, op: string, values: Record<string,string>, body?: FormData) {
    const epoch = peerInfo(room.peer)?.chatEpoch
    if (!epoch) throw Error("请先确认设备配对")
    const query = new URLSearchParams({ ...room, epoch, op, ...values })
    return fetch("/api/chat?" + query, { method: "POST", headers: {"X-Rhyaxon-Chat":"1"}, body })
      .then(async res => {
        if (peerInfo(room.peer)?.chatEpoch !== epoch) throw Error("设备配对已变化，请重新打开对话")
        if (!res.ok) throw Error((await res.text()).trim() || "消息服务暂时不可用")
        return res
      })
  }

  function history(room: Conversation) {
    const peer = peerInfo(room.peer)
    const key = room.kind + "/" + peer?.chatEpoch
    let view = windows.get(key)
    if (!view) {
      view = {items:[], version:-1, before:0}
      windows.set(key,view)
    }
    const version = room.kind === "nodes" ? peer?.nodeVersion : peer?.chatVersion
    if (peer?.chatEpoch && !view.loading && !view.error && view.version < (version ?? 0))
      void load(room,view)
    return view
  }

  async function load(room: Conversation, view: History, before = 0) {
    if (view.loading) return
    view.loading = true
    try {
      const page: History = await (await request(room,"history",{before:String(before)})).json()
      // Order is local commit order. Keep previously opened pages, including
      // messages with the same external ID from opposite directions.
      if (before) {
        view.items = [...page.items, ...view.items]
        view.before = page.before
      } else {
        const previous = view.items.length ? view.before : page.before
        const keep = page.before - previous
        if (keep > view.items.length || keep < 0) {
          view.items = page.items
          view.before = page.before
        } else {
          view.items = [...view.items.slice(0,keep), ...page.items]
          view.before = previous
        }
        view.version = page.version
      }
      view.error = undefined
    } catch (e) {
      view.error = e instanceof Error ? e.message : "消息读取失败"
    } finally {
      view.loading = false
      refresh()
    }
  }

  const marking = new Set<string>()
  let calendar: {key:string;expires:number;list?:SharedSchedule[]} | undefined
  return {
    schedules(peer){
      const s=stationView(),p=s.device?.desk?.peers?.find(item=>item.node===peer)
      if(!p?.allowed || !p.online || !peerInfo(peer)?.online){
        calendar=undefined
        return
      }
      const key=peer+"/"+peerInfo(peer)?.chatEpoch
      if(calendar?.key!==key || Date.now()>=calendar.expires){
        const target={key,expires:Date.now()+10000,list:calendar?.key===key?calendar.list:undefined}
        calendar=target
        void call<SharedSchedule[]>("desk.schedule",{peer}).then(list=>{target.list=list},()=>{target.list=undefined}).finally(()=>{if(calendar===target)refresh()})
      }
      return calendar.list
    },
    memory(){
      const {device,snapshotStale}=stationView()
      const d=device?.desk
      if(!d || snapshotStale)return []
      const hints=(d.knowledge??[]).map(k=>({...k,route:true,id:k.source+"/"+k.id,localKey:k.source===d.node?k.id:undefined,adoptedBy:[],
        hops:k.source===d.node?[]:[{from:k.source,to:d.node}]}))
      return [...hints,...(device.managed ? methodRecords(d) : [])]
    },
    async forget(id){
      const d=stationView().device?.desk
      const record=d?.knowledge?.find(k=>k.source===d.node&&k.source+"/"+k.id===id)
      if(!record)throw Error("此条经验已更新，请刷新后重试")
      await call("routes.forget",{id:record.id})
      refreshStation()
    },
    read(peer){
      for(const p of contactRoutes(peer)){
        const key=p.chatEpoch,n=p.incoming??0
        if(!key || !n || (p.readCount??0)>=n || marking.has(key))continue
        marking.add(key)
        void request({kind:"direct",peer:p.node},"read",{count:String(n)})
          .then(()=>{if(peerInfo(p.node)?.chatEpoch===key)p.readCount=n})
          .catch(()=>localStorage.removeItem("chat.read."+key)).finally(()=>marking.delete(key))
      }
    },
    async retry(peer,id){
      const src=sources({kind:"direct",peer}).find(r=>history(r).items.some(e=>e.mine&&e.id===id&&e.state==="failed"))
      if(!src)throw Error("消息已更新，请查看最新状态")
      await request(src,"retry",{id})
      const view=history(src)
      view.version=-1
      view.items=[]
      await load(src,view)
    },
    history(room) {
      const parts=sources(room).map(history)
      if(parts.length===1)return parts[0]
      const items=new Map<string,Entry>()
      for(const entry of parts.flatMap(p=>p.items)) {
        const key=String(entry.mine)+entry.id
        if(!items.has(key)||entry.state==="sent")items.set(key,entry)
      }
      return {
        items:[...items.values()].sort((a,b)=>a.at-b.at||a.id.localeCompare(b.id)),
        version:parts.reduce((n,p)=>n+p.version,0),before:parts.reduce((n,p)=>n+p.before,0),
        error:parts.find(p=>p.error)?.error,loading:parts.some(p=>p.loading),
      }
    },
    async older(room) {
      await Promise.all(sources(room).map(src=>{
        const view=history(src)
        if(view.before||view.error)return load(src,view,view.error ? 0 : view.before)
      }))
    },
    async send(peer,text,files,id) {
      const body = new FormData()
      body.append("text",text)
      files.forEach(f => body.append("file",f))
      const live=contactRoutes(peer).find(p=>p.online||p.connected)
      const room: Conversation = {kind:"direct",peer:live?.node ?? peer}
      const view = history(room)
      await request(room,"send",{id},body)
      await load(room,view)
    },
    async attachment(room,id,mine) {
      const src=sources(room).find(r=>history(r).items.some(e=>e.mine===mine && e.attachments?.some(a=>a.id===id)))
      if(!src)throw Error("附件不属于当前对话")
      const meta = history(src).items.find(e => e.mine === mine && e.attachments?.some(a => a.id === id))
        ?.attachments?.find(a => a.id === id)
      if (!meta) throw Error("附件不属于当前对话")
      const res = await request(src,"file",{id,mine:String(mine)})
      const blob = await res.blob()
      if (blob.size !== meta.bytes) throw Error("文件接收不完整，请重试")
      return new File([blob],meta.name)
    },
    subscribe(change) { refresh = change; return () => { refresh = () => {} } },
  }
}
