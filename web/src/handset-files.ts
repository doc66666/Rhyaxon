import { icon } from "./art"
import { esc } from "./station"

// Keep a card open across a poll, but never carry a choice to another identity.
const expanded=new Set<string>()
export function clearFileGroups(){expanded.clear()}
export function groupFiles(key:string,rows:string[]){
 if(rows.length<2)return rows.join("")
 const open=expanded.has(key)
 return `<div class="handFiles"><button type="button" data-filegroup="${esc(key)}" aria-expanded="${open}">${icon("folder")}${rows.length} 个文件<span>${open?"收起":"展开"}</span>${icon("right")}</button><div${open?"":" hidden"}>${rows.join("")}</div></div>`
}
document.addEventListener("click",e=>{
 const button=(e.target as Element)?.closest<HTMLButtonElement>("button[data-filegroup]")
 if(!button)return
 const key=button.dataset.filegroup!,box=button.nextElementSibling as HTMLElement
 const open=box.hidden
 if(open)expanded.add(key);else expanded.delete(key)
 box.hidden=!open
 button.setAttribute("aria-expanded",String(open))
 button.querySelector("span")!.textContent=open?"收起":"展开"
})
