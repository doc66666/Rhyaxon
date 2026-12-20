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

export class Studio {
  private file?: File
  private url = ""
  private mode = "source"
  private source = ""
  private initial = ""
  private writable = false
  private mobile = false
  private generation = 0
  private root = el("studio")
  private returnFocus?: HTMLElement

  constructor() {
    this.root.addEventListener("click", (e) => {
      const op = (e.target as HTMLElement).closest<HTMLElement>("[data-preview]")?.dataset.preview
      if (!op || !this.file) return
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
      if (op === "width") this.mobile = !this.mobile
      else this.mode = op
      this.render()
    })
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !document.querySelector("dialog[open]") && !this.root.hidden)
        this.close()
    })
  }
  get visible() {
    return !this.root.hidden
  }
  close() {
    if (this.writable && this.source !== this.initial && !confirm("本地副本有未保存的修改，确认关闭？"))
      return false
    this.generation++
    if (this.url) URL.revokeObjectURL(this.url)
    this.url = ""
    this.file = undefined
    this.initial = this.source = ""
    this.root.hidden = true
    this.root.replaceChildren()
    el("shell").classList.remove("previewing")
    this.returnFocus?.focus({ preventScroll: true })
    return true
  }
  async open(file: File, writable = true) {
    if (this.visible && !this.close()) return
    const gen = ++this.generation
    const name = file.name
    const media =
      /^(image\/(png|jpeg|gif|webp|avif|bmp)|audio\/|video\/)/.test(file.type) ||
      /\.(png|jpe?g|webp|gif|avif|bmp|mp4|webm|mov|m4v|mp3|wav|ogg)$/i.test(name)
    const html = /\.html?$/i.test(name)
    let source = ""
    if (!media && file.size <= 2 * 1024 * 1024) {
      try {
        const text = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer())
        if (!text.includes("\0")) source = text
      } catch {
        /* non-text format */
      }
    }
    if (gen !== this.generation) return
    this.returnFocus = document.activeElement as HTMLElement
    this.file = file
    this.initial = this.source = source
    this.mode = media ? "media" : !source && file.size ? "unavailable" : html ? "web" : "source"
    this.writable = writable && this.mode !== "unavailable"
    this.mobile = false
    this.root.hidden = false
    el("shell").classList.add("previewing")
    this.render()
    this.root.querySelector("button")?.focus({ preventScroll: true })
  }
  private render() {
    const f = this.file!
    const html = /\.html?$/i.test(f.name)
    const ctrl = (op: string, title: string, glyph: string) =>
      `<button data-preview="${op}" aria-pressed="${this.mode === op}" title="${title}" aria-label="${title}">${icon(glyph)}<span>${title}</span></button>`
    const code = this.mode === "source" || this.mode === "both"
    const web = this.mode === "web" || this.mode === "both"
    this.root.innerHTML = `<div class="studioTop">${icon("file")}<b>${esc(baseName(f.name))}</b><small>${bytes(f.size)}</small><div class="spacer"></div>${ctrl("save", "另存为", "fetch")}${ctrl("close", "返回对话", "close")}</div>
    ${html && (code || web) ? `<div class="segments studioModes">${ctrl("source", this.writable ? "编辑器" : "源文件", "code")}${ctrl("web", "网页预览", "web")}${ctrl("both", "分栏", "view")}<div class="spacer"></div>${ctrl("width", this.mobile ? "桌面" : "手机", this.mobile ? "pc" : "phone")}</div>` : ""}
    <div class="studioBody">${code ? `<textarea aria-label="文件内容" class="source" spellcheck="false" ${this.writable ? "" : "readonly"}></textarea>` : ""}${web ? `<div class="paper ${this.mobile ? "portrait" : ""}"></div>` : ""}</div>
    <small class="studioHint">${web ? "静态正文预览 · 不加载脚本、样式及外部资源　" : ""}${code ? (this.writable ? "编辑本地副本，可另存为新文件" : "仅查看") : ""}</small>`
    const area = this.root.querySelector("textarea")
    const paper = this.root.querySelector(".paper")
    const render = () => paper?.replaceChildren(staticPage(this.source))
    if (area) {
      area.value = this.source
      let timer = 0
      area.oninput = () => {
        this.source = area.value
        clearTimeout(timer)
        timer = window.setTimeout(render, 140)
      }
    }
    render()
    const body = this.root.querySelector(".studioBody")!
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
