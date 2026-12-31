export async function exercise({cur,check,width,home,snap}){
 check(width+' 原始两篇可见',home.text.includes('早春')&&home.text.includes('雨声'))
 let i=0
 for(const choice of ['诗歌','散文','全部']){
  await cur.getByRole('button',{name:choice}).click()
  const text=(await snap(width+'-switch-'+(++i))).text
  check(width+' 可见内容 '+choice,text.includes('雨声')===(choice!=='诗歌')&&text.includes('早春')===(choice!=='散文'),text)
 }
}
