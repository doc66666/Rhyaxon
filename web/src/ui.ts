import { icon } from "./art"
import { esc } from "./station"
export const el = (id: string) => document.getElementById(id)!
const rendered = new WeakMap<HTMLElement, string>()
export function patch(id: string, html: string) {
  const host = el(id)
  if (rendered.get(host) === html) return false
  host.innerHTML = html
  rendered.set(host, html)
  return true
}
export const button = (action: string, value: string, html: string, cls = "", label = "") =>
  `<button type="button" class="${cls}" data-ui="${action}" data-value="${esc(value)}"${label ? ` title="${esc(label)}" aria-label="${esc(label)}"` : ""}>${html}</button>`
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
// A node keeps the same silhouette across chat, handoffs and device changes.
// Open shapes with a single accent stay readable even in a narrow channel list.
const emblems = [
  "M4 21 16 3l12 18H4ZM11 21l5-8 5 8M8 26h16",
  "M4 16 16 4l12 12-12 12ZM10 16h12M16 10v12",
  "M3 11 16 4l13 7-13 7ZM4 17l12 6 12-6M4 23l12 6 12-6",
  "M11 24l2-14h6l2 14M10 10h12L16 4ZM5 13l3-1m16 0 3 1M3 26q3-3 7 0t7 0 7 0 5 0",
  "M6 6h11a9 9 0 0 1 0 18H6ZM12 12h5a3 3 0 1 1 0 6h-5z",
  "M3 15h6l4-10 6 22 4-12h6",
  "M15 4 5 20h10ZM19 10l8 10h-8ZM3 24h26l-4 4H7Z",
  "M7 6h18v6H7zM7 20h18v6H7zM12 12v8m8-8v8",
  "M16 5a11 11 0 1 0 11 11H16ZM21 3v8h8a10 10 0 0 0-8-8Z",
  "M16 3l11 6v14l-11 6-11-6V9ZM5 9l11 7 11-7M16 16v13",
  "M16 3l3 10 10 3-10 3-3 10-3-10-10-3 10-3Z",
  "M5 9q5-5 11 0t11 0M5 16q5-5 11 0t11 0M5 23q5-5 11 0t11 0",
  "M4 23a12 12 0 1 1 24 0ZM10 23a6 6 0 0 1 12 0ZM16 5V2M5 9 3 7m24 2 2-2",
  "M4 26V13l6-6v19m6 0V4l6 6v16M2 26h28",
  "M5 14 16 5l11 9M5 20l11-9 11 9M5 26l11-9 11 9",
  "M4 22 13 7l5 9 4-6 7 12ZM10 27h14",
]
export function avatar(name: string) {
  const hash = Array.from(name).reduce((a, c) => (Math.imul(a, 31) + c.charCodeAt(0)) >>> 0, 0)
  const shape = ((hash ^ (hash >>> 12)) >>> 0) % emblems.length
  return `<span class="orb tone${(hash >>> 5) & 3}"><svg viewBox="0 0 32 32" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="${emblems[shape]}"/></svg></span>`
}
export const baseName = (path: string) => path.replaceAll("\\", "/").split("/").pop() || "附件"
export const nickname = (name: string) => name.split("/").pop() || name
