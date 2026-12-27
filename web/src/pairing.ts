import qrcode from "qrcode-generator"
import jsQR from "jsqr"

// Receipts stay local. QR input is never submitted automatically.
type PairOptions = {
  inputOnly?: boolean
  dropZone?: HTMLElement
  change?: (data:unknown, reading:boolean) => void
}
export function pairing(id:string, readonly=false, options:PairOptions={}) {
  const field=document.getElementById(id) as HTMLInputElement
  const root=document.createElement("div")
  root.className="pairTools"
  root.innerHTML=`<div class="pairButtons">
    <button type="button" data-save>保存配对文件</button>
    <button type="button" data-copy>复制配对码</button>
    ${readonly?"":'<button type="button" data-scan>导入文件或二维码</button><input type="file" hidden accept=".rhyaxon,.txt,.json,image/png,image/jpeg,image/webp">'}
    <button type="button" data-show>显示二维码</button>
    </div><small role="status"></small><canvas aria-label="设备配对二维码" hidden></canvas>`
  field.after(root)
  field.classList.add("pairSecret")
  const canvas=root.querySelector("canvas")!
  const status=root.querySelector("small")!
  const show=root.querySelector<HTMLButtonElement>("[data-show]")!
  const copy=root.querySelector<HTMLButtonElement>("[data-copy]")!
  const save=root.querySelector<HTMLButtonElement>("[data-save]")!
  save.onclick=()=>{
    try{
      const data=JSON.parse(field.value)
      if (!data?.inviter && !data?.accepter) throw Error()
      const a=document.createElement("a")
      a.href=URL.createObjectURL(new Blob([JSON.stringify(data)],{type:"application/octet-stream"}))
      a.download=data.inviter?"潮生邀请.rhyaxon":"配对回执.rhyaxon"
      a.click()
      setTimeout(()=>URL.revokeObjectURL(a.href),60000)
      status.textContent="文件含配对信息，请仅私发给目标设备"
    }catch{status.textContent="请先生成或导入配对信息"}
  }
  let timer=0
  function hide() {
    canvas.hidden=true
    canvas.width=canvas.height=0
    show.textContent="显示二维码"
    status.textContent=""
    clearTimeout(timer)
  }
  // Only the most recent paste, drop, or selection may populate the form.
  let revision=0
  function ready(reading=false, generated=true){
    revision++
    hide()
    let data
    try { data=JSON.parse(field.value) } catch {}
    const output=generated && !options.inputOnly && !!(data?.inviter || data?.accepter)
    save.hidden=show.hidden=copy.hidden=!output
    save.disabled=show.disabled=copy.disabled=!output
    save.textContent=data?.accepter?"保存回执":"保存邀请"
    if(reading)status.textContent="正在识别…"
    else if(output)status.textContent="请将配对信息私发给对方"
    options.change?.(generated?undefined:data??null,reading)
  }
  field.oninput=()=>ready(false,false)
  copy.onclick=async()=>{
    const value=field.value
    try{await navigator.clipboard.writeText(value);status.textContent="配对码已复制"}
    catch{
      if (field.value!==value) return
      field.hidden=false
      field.select()
      status.textContent="请手动复制选中的配对码"
    }
  }
  show.onclick=()=>{
    if(!canvas.hidden)return hide()
    try{
      const data=JSON.stringify(JSON.parse(field.value)).replace(/[^\x00-\x7f]/g,c=>"\\u"+c.charCodeAt(0).toString(16).padStart(4,"0"))
      const code=qrcode(0,"M")
      code.addData(data,"Byte")
      code.make()
      const n=code.getModuleCount()
      canvas.width=canvas.height=(n+8)*5
      const ctx=canvas.getContext("2d")!
      ctx.fillStyle="#fff"
      ctx.fillRect(0,0,canvas.width,canvas.height)
      ctx.fillStyle="#000"
      for(let y=0;y<n;y++)for(let x=0;x<n;x++)if(code.isDark(y,x))ctx.fillRect(5*(x+4),5*(y+4),5,5)
      canvas.hidden=false
      show.textContent="收起二维码"
      status.textContent="仅向配对方展示，60 秒后自动收起"
      timer=window.setTimeout(hide,60000)
    }catch{status.textContent="无法生成二维码，请使用完整配对码"}
  }
  const file=root.querySelector("input")
  if(file){
    root.querySelector<HTMLButtonElement>("[data-scan]")!.onclick=()=>file.click()
    async function read(image:File){
      field.value=""
      ready(true,false)
      const seq=revision
      try{
        if(image.size>16*1024*1024)throw Error()
        if(!image.type.startsWith("image/")){
          if(image.size>64*1024)throw Error()
          const data=JSON.parse(await image.text())
          if(!data?.inviter&&!data?.accepter)throw Error()
          if(seq!==revision)return
          field.value=JSON.stringify(data)
          ready(false,false)
          return
        }
        const bmp=await createImageBitmap(image)
        const scale=Math.min(1,1800/Math.max(bmp.width,bmp.height))
        const c=document.createElement("canvas")
        c.width=bmp.width*scale;c.height=bmp.height*scale
        const ctx=c.getContext("2d")!
        ctx.drawImage(bmp,0,0,c.width,c.height)
        bmp.close()
        const result=jsQR(ctx.getImageData(0,0,c.width,c.height).data,c.width,c.height)
        const data=JSON.parse(result?.data??"")
        if(!data?.inviter&&!data?.accepter)throw Error()
        if(seq!==revision)return
        field.value=JSON.stringify(data)
        ready(false,false)
      }catch{
        if(seq!==revision)return
        ready(false,false)
        status.textContent="无法识别，请选择潮生配对文件或清晰的二维码图片"
      }
    }
    file.onchange=()=>{
      const image=file.files?.[0]
      file.value=""
      if(image)void read(image)
    }
    const zone=options.dropZone ?? field
    function receive(e:Event, transfer:DataTransfer|null){
      e.preventDefault()
      e.stopPropagation()
      if(field.disabled || field.matches(":disabled"))return
      const image=transfer?.files[0]
      if(image){void read(image);return}
      const s=transfer?.getData("text").trim() ?? ""
      field.value=s.length<=65536?s:""
      ready(false,false)
      if(!field.value)status.textContent="请使用完整的邀请或回执"
    }
    zone.addEventListener("paste",e=>receive(e,e.clipboardData))
    // Ctrl+V also works before the user focuses a field. Never capture a
    // paste into a chat, another form, or a hidden dialog.
    document.addEventListener("paste",e=>{
      if (!e.defaultPrevented && e.target===document.body && zone.getClientRects().length)
        receive(e,e.clipboardData)
    })
    zone.addEventListener("dragover",e=>{
      e.preventDefault()
      e.stopPropagation()
      zone.classList.add("dragging")
    })
    zone.addEventListener("dragleave",()=>zone.classList.remove("dragging"))
    zone.addEventListener("drop",e=>{
      zone.classList.remove("dragging")
      receive(e,e.dataTransfer)
    })
  }
  field.closest("details")?.addEventListener("toggle",()=>{if(!field.closest("details")?.open)hide()})
  document.addEventListener("visibilitychange",()=>{if(document.hidden)hide()})
  ready()
  return ()=>ready()
}
