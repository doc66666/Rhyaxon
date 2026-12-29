// Local labels are never used as grants.
const key=(me:string,id:string)=>JSON.stringify(["contact-label",me,id])
const fallback=new Map<string,string>()
export function contactName(me:string,id:string){
 const k=key(me,id)
 if(fallback.has(k))return fallback.get(k)!
 try{return localStorage.getItem(k)?.trim() || ""}catch{return ""}
}
export function renameContact(me:string,id:string,name:string){
 const k=key(me,id), label=name.trim()
 try{
  if(label)localStorage.setItem(k,label)
  else localStorage.removeItem(k)
  fallback.delete(k)
 }catch{fallback.set(k,label)}
}
