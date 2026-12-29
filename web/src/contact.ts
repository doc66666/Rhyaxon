// Local labels are never used as grants.
const key=(me:string,id:string)=>JSON.stringify(["contact-label",me,id])
export function contactName(me:string,id:string){
 try{return localStorage.getItem(key(me,id))?.trim() || ""}catch{return ""}
}
export function renameContact(me:string,id:string,name:string){
 if(name.trim())localStorage.setItem(key(me,id),name.trim())
 else localStorage.removeItem(key(me,id))
}
