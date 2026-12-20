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
export function avatar(name: string) {
  const hash = Array.from(name).reduce((a, c) => (Math.imul(a, 31) + c.charCodeAt(0)) >>> 0, 0)
  const n = (hash ^ (hash >>> 6) ^ (hash >>> 15)) & 3
  // Parallel cuts through a disc. Different nodes have a stable angle and fold.
  const lines = Array.from({ length: 11 }, (_, i) => {
    const h = (i - 5) * 2.86
    const d = Math.sqrt(16 ** 2 - h ** 2)
    const fold = (1 - (h / 16) ** 2) * (7 + n * 1.9)
    return `<path d="M${(20 - d).toFixed(1)} ${(20 + h).toFixed(1)} q${(d / 2).toFixed(1)} ${-fold.toFixed(1)} ${d.toFixed(1)} 0 t${d.toFixed(1)} 0"/>`
  }).join("")
  return `<span class="orb tone${n}"><svg viewBox="0 0 40 40" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round"><g transform="rotate(${[22, -36, 65, -7][n]} 20 20)">${lines}</g></svg></span>`
}
export const baseName = (path: string) => path.replaceAll("\\", "/").split("/").pop() || "附件"
export const nickname = (name: string) => name.split("/").pop() || name
