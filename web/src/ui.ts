import { icon } from "./art"
import { esc } from "./station"
export const el = (id: string) => document.getElementById(id)!
const rendered = new WeakMap<HTMLElement, string>()
export function patch(id: string, html: string, update?: (html: string) => boolean) {
  const host = el(id)
  if (rendered.get(host) === html) return false
  if (!update?.(html)) host.innerHTML = html
  rendered.set(host, html)
  return true
}
export const button = (action: string, value: string, html: string, cls = "", label = "") =>
  `<button type="button" class="${cls}" data-ui="${action}" data-value="${esc(value)}"${label ? ` ${html.includes(esc(label)) ? "" : `title="${esc(label)}" `}aria-label="${esc(label)}"` : ""}>${html}</button>`
export const empty = (text: string, glyph = "nodes") =>
  `<div class="empty">${icon(glyph)}<span>${esc(text)}</span></div>`
export const when = (t: number) =>
  new Date(t).toLocaleString("zh-CN", {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  })
export const bytes = (n: number) =>
  n < 1024 ? n + " B" : n < 1048576 ? Math.ceil(n / 1024) + " KB" : (n / 1048576).toFixed(1) + " MB"
export { avatar } from "./tide"
export const baseName = (path: string) => path.replaceAll("\\", "/").split("/").pop() || "附件"
export const nickname = (name: string) => {
  const id = name.split("/").pop() || name
  return /^[du]-[a-f0-9]{32}$/.test(id) ? (id.startsWith("u-")?"用户 ":"设备 ")+id.slice(-6) : id
}
