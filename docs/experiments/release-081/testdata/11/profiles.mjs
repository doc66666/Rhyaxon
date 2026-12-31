import {spawn}from 'node:child_process'
import {join}from 'node:path'
import {fileURLToPath}from 'node:url'
import {mkdtempSync,mkdirSync,readFileSync,existsSync,rmSync}from 'node:fs'
import {tmpdir}from 'node:os'
import {setTimeout as delay}from 'node:timers/promises'
const dir=fileURLToPath(new URL('.',import.meta.url)),home=join(dir,'isolated-profile')
mkdirSync(home,{recursive:true})
for (const mode of ['USERPROFILE','LOCALAPPDATA','APPDATA','HOME','all-other','new']){
 const test=mkdtempSync(join(tmpdir(),'site-lab-'))
 const env={...process.env}
 if(mode==='all-other')Object.assign(env,{HOME:home,LOCALAPPDATA:home,APPDATA:home})
 else if(mode==='new'){Object.assign(env,{HOME:home,USERPROFILE:home,LOCALAPPDATA:home,APPDATA:home});mkdirSync(join(home,'AppData/Local'),{recursive:true});mkdirSync(join(home,'AppData/Roaming'),{recursive:true})}
 else env[mode]=home
 const p=spawn(mode==='isolated-app'?join(dir,'webtest.exe'):join(env.ProgramFiles,'Google/Chrome/Application/chrome.exe'),mode==='isolated-app'?['-test.v','-test.run','TestBrowser/real']:['--user-data-dir='+test,'--headless','--remote-debugging-port=0','--disable-gpu','--disable-extensions','--no-first-run','--disable-background-networking','about:blank'],{env,windowsHide:true,cwd:dir,stdio:['ignore','pipe','pipe']})
 let out=''
 for(let st of [p.stdout,p.stderr])st.on('data',v=>out+=v.toString())
 for(let i=0;i<(mode==='isolated-app'?260:18);i++){await delay(100);if(p.exitCode!==null)break}
 console.log(mode,p.exitCode,'port file',existsSync(join(test,'DevToolsActivePort')),out.includes('requires a non-default'))
 if(p.exitCode===null)p.kill()
 await delay(220);if(test.startsWith(join(tmpdir(),'site-lab-')))try{rmSync(test,{recursive:true})}catch{}
}
