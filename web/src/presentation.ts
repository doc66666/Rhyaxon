// Only for runtime-generated labels and receipts. User messages, files and
// security-sensitive command previews are always rendered from the original.
// Localize standalone role labels. A path, code span or generated directory
// is literal content, including when it occurs in the text copied from chat.
export const prose=(value:string)=>value.replace(
  /`[^`]*`|(?:[a-z]:[\\/]|[\\/]|\b)[^\s`]*[\\/][^\s`]*|\baxon-\d+\b|\b(?:Axons?|Manager)\b/gi,
  token=>/^manager$/i.test(token)?"任务调度":/^axons?$/i.test(token)?"任务":token
)
export function summary(value: string): string {
  const text = value.trim()
  if (!text.startsWith("{") || !/"action"\s*:/.test(text)) return value
  try {
    const obj = JSON.parse(text)
    if (typeof obj.action !== "string") return value
    for (const key of ["text","answer","summary","result","message"])
      if (typeof obj[key] === "string" && obj[key].trim()) return prose(obj[key].trim())
    return "已收到处理结果"
  } catch { return "已收到处理结果" }
}

export function userNotice(input:unknown) {
  const raw=(input instanceof Error?input.message:String(input)).replace(/^Error:\s*/,"").trim()
  if(!raw)return ""
  if(/Failed to fetch|networkerror|connection refused|socket hang up|^offline$/i.test(raw))return "暂时无法连接，请检查设备状态后重试"
  if(/timeout|deadline exceeded|timed out/i.test(raw))return "等待响应超时，请先检查任务进度"
  if(/Unexpected token|SyntaxError|invalid character|^\\?\{/.test(raw))return "收到的内容无法识别，请检查后重试"
  if(/permission denied|forbidden|unauthorized/i.test(raw))return "没有操作权限，请检查设备授权"
  if(!/[\u3400-\u9fff]/.test(raw) || /\bat \S+\s*\(|goroutine |panic:|stack trace/i.test(raw))return "操作未完成，请检查连接后重试"
  return prose(raw).replace(/(?:u-[a-f0-9]{32}\/)?d-[a-f0-9]{32}/gi,identity)
}
export function taskTitle(value = "", fallback = "协作任务") {
  const text = value.replace(/^\[(?:peer|node)\/[^\]]+\]\s*/i,"").trim()
  return !text || /^(?:[a-z]{1,12}[-_:])?[a-f0-9-]{10,}$/i.test(text) || /^[a-z]{1,4}-[a-z0-9_-]{9,}$/i.test(text) ||
    /^(?:axon|manager|run|task|step)[-/.:_]/i.test(text) ? fallback : prose(text)
}
export function actionTitle(tool:string) {
  if (/shell|command|exec/i.test(tool)) return "执行命令"
  if (/delete|remove/i.test(tool)) return "删除文件"
  if (/write|patch|edit/i.test(tool)) return "修改文件"
  if (/read|file/i.test(tool)) return "访问文件"
  if (/network|fetch|http/i.test(tool)) return "访问网络"
  return "使用工具"
}
export function architecture(arch?:string) {
  return ({amd64:"x64",arm64:"ARM64","386":"x86"} as Record<string,string>)[arch||""] || arch || ""
}
export const identity = (id:string) => id.split("/").map(part =>
  /^(u|d)-[0-9a-f]{32}$/i.test(part) ? (part[0]==="u"?"用户 ":"设备 ")+part.slice(-6) : part
).join(" / ")
