import qrcode from "qrcode-generator"
import jsQR from "jsqr"

// Receipts stay local. QR input is never submitted automatically.
export function pairing(id:string, readonly=false) {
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
  function ready(){
    hide()
    save.hidden=show.hidden=copy.hidden=!field.value
    save.disabled=show.disabled=copy.disabled=!field.value
    save.textContent=field.value.includes('"accepter"')?"保存回执":"保存邀请"
    if(field.value)status.textContent="配对码已就绪，请核对设备后继续"
  }
  field.oninput=ready
  field.addEventListener("paste",e=>{
    const s=e.clipboardData?.getData("text")
    if(s){e.preventDefault();field.value=s.trim();ready()}
  })
  copy.onclick=async()=>{
    field.select()
    try{await navigator.clipboard.writeText(field.value);status.textContent="配对码已复制"}
    catch{status.textContent="请手动复制选中的配对码"}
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
    file.onchange=async()=>{
      const image=file.files?.[0]
      file.value=""
      if(!image)return
      try{
        if(image.size>16*1024*1024)throw Error()
        if(!image.type.startsWith("image/")){
          if(image.size>64*1024)throw Error()
          const data=JSON.parse(await image.text())
          if(!data?.inviter&&!data?.accepter)throw Error()
          field.value=JSON.stringify(data)
          ready()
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
        field.value=JSON.stringify(data)
        ready()
      }catch{status.textContent="未识别到配对信息，请选择邀请文件、回执或清晰的二维码图片"}
    }
  }
  field.closest("details")?.addEventListener("toggle",()=>{if(!field.closest("details")?.open)hide()})
  document.addEventListener("visibilitychange",()=>{if(document.hidden)hide()})
  ready()
  return ready
}
