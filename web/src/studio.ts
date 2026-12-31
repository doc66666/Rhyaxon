import highlight from "highlight.js/lib/core"
import javascript from "highlight.js/lib/languages/javascript"
import typescript from "highlight.js/lib/languages/typescript"
import python from "highlight.js/lib/languages/python"
import go from "highlight.js/lib/languages/go"
import json from "highlight.js/lib/languages/json"
import xml from "highlight.js/lib/languages/xml"
import css from "highlight.js/lib/languages/css"
import { md } from "./markup"
import { ask } from "./confirm"
import { icon } from "./art"
import { esc } from "./station"
import { el, bytes, baseName } from "./ui"

export function saveFile(file: File) {
  const url = URL.createObjectURL(file)
  const a = document.createElement("a")
  a.href = url
  a.download = baseName(file.name)
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 30000)
}

// Build static markup in an inert template. Neither a received page nor an
// edited copy may run scripts, load URLs, submit forms or inherit app controls.
function staticPage(text: string) {
  const safe = document.createElement("div")
  const tpl = document.createElement("template")
  tpl.innerHTML = text
  const allowed = new Set(
    "div section main article header footer p span strong em small b i u pre code h1 h2 h3 h4 h5 h6 ul ol li table thead tbody tr th td br hr blockquote figure figcaption details summary time".split(
      " ",
    ),
  )
  let remaining = 12000
  function copy(from: Node, to: HTMLElement, depth: number) {
    if (depth > 48) return
    for (const node of from.childNodes) {
      if (--remaining < 0) return
      if (node.nodeType === Node.TEXT_NODE) to.append(node.textContent ?? "")
      else if (node instanceof HTMLElement && allowed.has(node.localName)) {
        const child = document.createElement(node.localName)
        to.append(child)
        copy(node, child, depth + 1)
      }
    }
  }
  copy(tpl.content, safe, 0)
  return safe
}

for(const [name,grammar] of Object.entries({javascript,typescript,python,go,json,xml,css}))highlight.registerLanguage(name,grammar)
const languages:Record<string,string>={ts:"typescript",tsx:"typescript",js:"javascript",mjs:"javascript",jsx:"javascript",html:"xml",htm:"xml",xml:"xml",py:"python",go:"go",css:"css",json:"json"}
type Draft={file:File; source:string; initial:string; mode:string; writable:boolean}
type Output = { id:string; path:string }
type DesktopFiles={postMessage:(value:string)=>void;addEventListener?:(name:"message",fn:(e:MessageEvent)=>void)=>void}
function linuxFiles():DesktopFiles|undefined{
  if(!(window as Window & {rhyaxonLinux?:boolean}).rhyaxonLinux)return
  const bus=new EventTarget()
  return {
    addEventListener:(name,fn)=>bus.addEventListener(name,fn as EventListener),
    async postMessage(value){
      try{
        const r=await fetch("/_desktop",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(value)})
        if(!r.ok)throw Error()
        const data=await r.json()
        if(data)bus.dispatchEvent(new MessageEvent("message",{data}))
      }catch{
        if(value!=="list-viewers")window.alert("无法打开，请检查文件位置和桌面应用。")
      }
    },
  }
}
const linuxDesktop=linuxFiles()
export const desktopFiles=()=> linuxDesktop ?? (window as Window & {chrome?:{webview?:DesktopFiles}}).chrome?.webview
export async function outputAction(output:Output,open:boolean) {
  const bridge=desktopFiles()
  if(bridge)bridge.postMessage((open?"open-output:":"locate-output:")+output.id)
  else await navigator.clipboard.writeText(output.path)
}
export class Studio {
  onExit?: { label: string; restore: () => void }
  private locations=new WeakMap<File,Output>()
  private tabs:Draft[]=[]
  private files: File[]=[]
  private tree=false
  private remember(){
    const doc=this.tabs.find(t=>t.file===this.file)
    if(doc){doc.source=this.source;doc.mode=this.mode}
  }
  private async remove(i:number){
    this.remember()
    const doc=this.tabs[i]
    if(!doc)return
    if(doc.writable && doc.source!==doc.initial && !await ask("放弃「"+doc.file.name+"」未保存的修改？","放弃修改"))return
    this.tabs.splice(i,1)
    if(!this.tabs.length){this.writable=false;await this.close()}
    else if(this.file===doc.file)await this.open(this.tabs[Math.min(i,this.tabs.length-1)].file)
    else this.render()
  }
  private treeView(){
    const root=document.createElement("div")
    const folders=new Map<string,HTMLElement>()
    for(const [i,f] of this.files.entries()){
      const path=(f.webkitRelativePath||f.name).split("/")
      let key="",parent:HTMLElement=root
      for(const name of path.slice(0,-1)){
        key+="/"+name
        if(!folders.has(key)){
          const group=document.createElement("details")
          group.open=folders.size===0
          const head=document.createElement("summary")
          head.textContent=name
          group.append(head);parent.append(group);folders.set(key,group)
        }
        parent=folders.get(key)!
      }
      const file=document.createElement("button")
      file.dataset.preview="file-"+i
      file.textContent=f.name
      parent.append(file)
    }
    return root.innerHTML
  }
  private file?: File
  private url = ""
  private mode = "source"
  private source = ""
  private initial = ""
  private writable = false
  private generation = 0
  private root = el("studio")
  private returnFocus?: HTMLElement

  private menu(location:Output,anchor:HTMLElement,position?:MouseEvent) {
    fileMenu(location,anchor,()=>this.root.querySelector<HTMLButtonElement>('[data-preview="save"]')?.click(),
      this.mode==="media" || this.mode==="unavailable" ? undefined : async()=>this.source,position)
  }
  constructor() {
    this.root.addEventListener("contextmenu",e=>{
      if(!this.file || !(e.target as Element).closest(".studioTop,.docTab:has([aria-pressed=true])"))return
      const location=this.locations.get(this.file)
      if(!location)return
      e.preventDefault()
      this.menu(location,e.target as HTMLElement,e)
    })
    this.root.addEventListener("click", (e) => {
      const op = (e.target as HTMLElement).closest<HTMLElement>("[data-preview]")?.dataset.preview
      if (!op || !this.file) return
      if(op.startsWith("file-")){this.tree=false;void this.open(this.files[Number(op.slice(5))]);return}
      if(op.startsWith("tab-")){void this.open(this.tabs[Number(op.slice(4))].file);return}
      if(op.startsWith("remove-")){void this.remove(Number(op.slice(7)));return}
      if(op==="tree"){this.tree=!this.tree;this.render();return}
      if(op==="openOutput"||op==="locateOutput"){
        const location=this.locations.get(this.file)
        if(location && op==="openOutput"){
          const anchor=(e.target as HTMLElement).closest<HTMLElement>("[data-preview]")!
          this.menu(location,anchor)
          return
        }
        if(location) void outputAction(location,false).catch(()=>window.alert("复制失败，请选择文件路径复制"))
        return
      }
      if(op==="add"||op==="folder"){
        const input=document.createElement("input")
        input.type="file"
        input.multiple=true
        if(op==="folder")input.setAttribute("webkitdirectory","")
        input.onchange=async()=>{
          const files=Array.from(input.files??[])
          if(!files.length || this.root.hidden)return
          this.files.push(...files)
          this.tree=op==="folder"
          // Folders are indexed by name. File contents are opened on demand.
          for(const file of op==="folder"?files.slice(0,1):files){
            if(this.root.hidden)break
            await this.open(file)
          }
        }
        input.click()
        return
      }
      if (op === "close") {
        this.close()
        return
      }
      if (op === "save") {
        const file =
          this.mode === "media" || !this.writable || this.source === this.initial
            ? this.file
            : new File([this.source], baseName(this.file.name), { type: "text/plain" })
        saveFile(file)
        return
      }
      this.mode = op
      this.render()
    })
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !document.querySelector(".fileMenu:popover-open,dialog[open]") && !this.root.hidden)
        this.close()
    })
  }
  get visible() {
    return !this.root.hidden
  }
  async close(navigating = false) {
    this.remember()
    const dirty=this.tabs.filter(t=>t.writable&&t.source!==t.initial)
    if (dirty.length && !await ask("以下副本有未保存的修改，退出预览将丢弃修改。\\n"+dirty.map(t=>t.file.name).join("、"),"放弃修改并退出"))
      return false
    this.generation++
    this.files=[];this.tabs=[];this.tree=false
    if (this.url) URL.revokeObjectURL(this.url)
    this.url = ""
    this.file = undefined
    this.initial = this.source = ""
    this.root.hidden = true
    this.root.replaceChildren()
    el("shell").classList.remove("previewing")
    this.returnFocus?.focus({ preventScroll: true })
    const exit=this.onExit
    this.onExit=undefined
    if (!navigating) exit?.restore()
    return true
  }
  async open(file: File, writable = true, location?:Output) {
    if(location)this.locations.set(file,location)
    this.remember()
    const tab=this.tabs.find(t=>t.file===file)
    if(!this.visible)this.returnFocus=document.activeElement as HTMLElement
    const gen = ++this.generation
    const name = file.name
    const media =
      /^(image\/(png|jpeg|gif|webp|avif|bmp)|audio\/|video\/)/.test(file.type) ||
      /\.(png|jpe?g|webp|gif|avif|bmp|mp4|webm|mov|m4v|mp3|wav|ogg)$/i.test(name)
    const html = /\.(html?|md|markdown)$/i.test(name)
    let source = ""
    if (!tab && !media && file.size <= 2 * 1024 * 1024) {
      try {
        const text = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer())
        if (!text.includes("\0")) source = text
      } catch {
        /* non-text format */
      }
    }
    if (gen !== this.generation) return
    if(!this.files.includes(file))this.files.push(file)
    const doc=tab??{file,source,initial:source,writable,mode:media ? "media" : !source && file.size ? "unavailable" : html ? "web" : "source"}
    if(!tab)this.tabs.push(doc)
    this.file=file
    this.initial=doc.initial
    this.source=doc.source
    this.mode=doc.mode
    this.writable=doc.writable && doc.mode!=="unavailable"
    this.root.hidden = false
    el("shell").classList.add("previewing")
    this.render()
    this.root.querySelector("button")?.focus({ preventScroll: true })
  }
  private render() {
    this.remember()
    if(this.url){URL.revokeObjectURL(this.url);this.url=""}
    const f = this.file!
    const ext=f.name.split(".").pop()?.toLowerCase()??""
    const syntax=Object.hasOwn(languages,ext)&&this.source.length<180000?languages[ext]:""
    const html = /\.(html?|md|markdown)$/i.test(f.name)
    const markdown=/\.(md|markdown)$/i.test(f.name)
    const output=this.locations.get(f)
    const ctrl = (op: string, title: string, glyph: string) =>
      `<button data-preview="${op}" aria-pressed="${this.mode === op}" title="${title}" aria-label="${title}">${icon(glyph)}<span>${title}</span></button>`
    const code = this.mode === "source" || this.mode === "both"
    const web = this.mode === "web" || this.mode === "both"
    this.root.innerHTML = `<div class="studioTop">${icon("file")}<b>${esc(baseName(f.name))}</b><span class="edited" ${this.source === this.initial ? "hidden" : ""}>已修改</span><small>${bytes(f.size)}</small><div class="spacer"></div>${output ? (desktopFiles()?ctrl("openOutput","打开方式","file")+ctrl("locateOutput","打开所在目录","folder"):ctrl("locateOutput","复制路径","copy")):ctrl("add","选择文件","file")+ctrl("folder","选择文件夹","attach")}${ctrl("save", "另存为", "fetch")}${ctrl("close", this.onExit?.label ?? "返回对话", "close")}</div>
    <div class="studioTabs">${ctrl("tree","文件列表","view")}${this.tabs.map((t,i)=>`<div class="docTab"><button data-preview="tab-${i}" aria-pressed="${t.file===f}" title="${esc(t.file.webkitRelativePath||t.file.name)}">${esc(t.file.name)}${t.initial!==t.source?" •":""}</button><button aria-label="关闭 ${esc(t.file.name)}" data-preview="remove-${i}">${icon("close")}</button></div>`).join("")}</div>
    ${this.tree?`<nav class="studioTree" aria-label="本次打开的文件">${this.treeView()}</nav>`:""}
    ${syntax&&code?`<button class="syntaxView" data-preview="syntax">语法高亮</button>`:""}
    ${this.mode==="syntax"?ctrl("source","返回源码","code"):""}
    ${html && (code || web) ? `<div class="segments studioModes">${ctrl("source", this.writable ? "编辑器" : "源文件", "code")}${ctrl("web", markdown?"文档预览":"网页预览", "web")}${ctrl("both", "分栏", "view")}</div>` : ""}
    <div class="studioBody">${code ? `<textarea aria-label="文件内容" class="source" spellcheck="false" ${this.writable ? "" : "readonly"}></textarea>` : ""}${web ? `<div class="paper"></div>` : ""}</div>
    <small class="studioHint"><span>${output ? `<span class="outputPath" title="${esc(output.path)}">${esc(output.path)}</span>` : ""}${web && !markdown ? (output && this.source===this.initial?"隔离预览 · 仅加载同一项目的本地资源":"静态预览 · 已禁用脚本、样式和外部资源") : ""}${web && code ? "　" : ""}${code ? (this.writable ? "编辑副本，可另存为新文件" : "仅查看") : ""}</span>${code ? '<output class="cursorInfo" aria-live="off"></output>' : ""}</small>`
    const area = this.root.querySelector("textarea")
    const paper = this.root.querySelector(".paper")
    const render = () => {
      if(!paper)return
      if(markdown){
        paper.classList.add("documentPage")
        paper.innerHTML=md.render(this.source)
      }else if(output && this.source===this.initial) {
        const frame=document.createElement("iframe")
        frame.setAttribute("sandbox","allow-scripts")
        frame.referrerPolicy="no-referrer"
        frame.title="项目预览"
        frame.src="/api/project-preview/"+encodeURIComponent(output.id)
        paper.replaceChildren(frame)
      }else paper.replaceChildren(staticPage(this.source))
    }
    if (area) {
      area.value = this.source
      area.setSelectionRange(0, 0)
      const status = this.root.querySelector<HTMLElement>(".cursorInfo")!
      const edited = this.root.querySelector<HTMLElement>(".edited")!
      const updateCursor = () => {
        const end = area.selectionDirection === "backward" ? area.selectionStart : area.selectionEnd
        const text = area.value
        let row = 1, start = 0
        for (let i = text.indexOf("\n"); i >= 0 && i < end; i = text.indexOf("\n", start)) {
          start = i + 1
          row++
        }
        status.textContent = `行 ${row}　列 ${end - start + 1}`
      }
      area.addEventListener("selectionchange", updateCursor)
      updateCursor()
      let timer = 0
      area.oninput = () => {
        this.source = area.value
        edited.hidden = this.source === this.initial
        clearTimeout(timer)
        if (paper) timer = window.setTimeout(render, 140)
      }
    }
    render()
    const body = this.root.querySelector(".studioBody")!
    if(this.mode==="syntax"){
      const pre=document.createElement("pre")
      pre.className="studioCode"
      if(syntax)pre.innerHTML=highlight.highlight(this.source,{language:syntax,ignoreIllegals:true}).value
      else pre.textContent=this.source
      body.append(pre)
    }
    if (this.mode === "media") {
      const tag =
        /^video/.test(f.type) || /\.(mp4|webm|mov|m4v)$/i.test(f.name)
          ? "video"
          : /^audio/.test(f.type) || /\.(mp3|wav|ogg)$/i.test(f.name)
            ? "audio"
            : "img"
      const player = document.createElement(tag)
      if (player instanceof HTMLMediaElement) player.controls = true
      if (player instanceof HTMLImageElement) player.alt = f.name
      this.url = URL.createObjectURL(f)
      player.onerror = () => {
        body.textContent = "无法预览此格式，请另存后查看。"
      }
      player.src = this.url
      body.append(player)
    }
    if (this.mode === "unavailable")
      body.textContent = "此文件格式或大小暂不支持在线预览，可另存后查看。"
  }
}


const viewerTitles:Record<string,string>={code:"VS Code",cursor:"Cursor",zed:"Zed",idea:"IntelliJ IDEA",pycharm:"PyCharm",notepad:"记事本",terminal:"终端",wsl:"WSL"}
let viewers:string[]=[]
desktopFiles()?.addEventListener?.("message",({data})=>{
  if(data?.type==="viewers" && Array.isArray(data.apps))
    viewers=Object.keys(viewerTitles).filter(id=>data.apps.includes(id))
})
desktopFiles()?.postMessage("list-viewers")

export function fileMenu(output:Output,anchor:HTMLElement,save:()=>void,read:(()=>Promise<string>)|undefined,position?:MouseEvent){
  document.querySelector(".fileMenu")?.remove()
  const host=desktopFiles()
  const menu=document.createElement("div")
  menu.popover="auto"
  menu.className="fileMenu"
  menu.setAttribute("role","menu")
  menu.setAttribute("aria-label","文件操作")
  document.body.append(menu)
  const rect=anchor.getBoundingClientRect()
  const x=position?.clientX??rect.left,y=position?.clientY??rect.bottom+6
  const app=(id:string)=>host?.postMessage("open-with:"+id+":"+output.id)
  function draw(sub=false){
    menu.replaceChildren()
    function add(label:string,glyph:string,action:()=>unknown,nav=false){
      const button=document.createElement("button")
      button.type="button"
      button.setAttribute("role","menuitem")
      button.innerHTML=icon(glyph)+"<span>"+esc(label)+"</span>"+(nav&&!sub?icon("right"):"")
      button.onclick=()=>{
        if(!nav)menu.hidePopover()
        void Promise.resolve().then(action).catch(()=>window.alert("文件操作失败，请检查文件位置或剪贴板权限。"))
      }
      menu.append(button)
    }
    if(sub){
      add("返回文件操作","back",()=>draw(),true)
      menu.append(document.createElement("hr"))
      for(const id of viewers)add(viewerTitles[id],id==="terminal"||id==="wsl"?"folder":"code",()=>app(id))
      add("系统默认应用","file",()=>outputAction(output,true))
      add("选择其他应用…","more",()=>app("choose"))
    }else{
      if(host){
        add("打开文件","file",()=>outputAction(output,true))
        if(viewers.includes("code"))add("在 VS Code 中打开","code",()=>app("code"))
        add("打开方式","more",()=>draw(true),true)
        menu.append(document.createElement("hr"))
      }
      add("另存为…","fetch",save)
      add("复制路径","copy",()=>navigator.clipboard.writeText(output.path))
      if(read)add("复制文件内容","copy",async()=>navigator.clipboard.writeText(await read()))
      if(host)add("在资源管理器中显示","folder",()=>outputAction(output,false))
    }
    menu.style.left=Math.max(8,Math.min(x,window.innerWidth-menu.offsetWidth-8))+"px"
    menu.style.top=Math.max(8,Math.min(y,window.innerHeight-menu.offsetHeight-8))+"px"
    menu.querySelector("button")?.focus({preventScroll:true})
  }
  menu.addEventListener("keydown",e=>{
    const list=Array.from(menu.querySelectorAll("button"))
    const i=list.indexOf(document.activeElement as HTMLButtonElement)
    if(e.key==="ArrowDown"||e.key==="ArrowUp"){
      e.preventDefault()
      list[(i+(e.key==="ArrowUp"?-1:1)+list.length)%list.length].focus()
    }
    if(e.key==="ArrowLeft")draw()
    if(e.key==="ArrowRight"&&list[i]?.textContent==="打开方式")draw(true)
  })
  menu.addEventListener("toggle",()=>{if(!menu.matches(":popover-open"))menu.remove()})
  menu.showPopover()
  draw()
}
