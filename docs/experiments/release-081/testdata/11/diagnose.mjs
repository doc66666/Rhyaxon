import {spawn}from 'node:child_process'
import {join}from 'node:path'
import {fileURLToPath}from 'node:url'
import {mkdtempSync,mkdirSync,readFileSync,existsSync,rmSync}from 'node:fs'
import {tmpdir}from 'node:os'
import {setTimeout as delay}from 'node:timers/promises'
const dir=fileURLToPath(new URL('.',import.meta.url)),home=join(dir,'isolated-profile')
mkdirSync(home,{recursive:true})
for (const mode of ['normal','isolated','isolated-app']){
 const test=mkdtempSync(join(tmpdir(),'site-lab-'))
 const env={...process.env}
 if(mode!=='normal')Object.assign(env,{HOME:home,USERPROFILE:home,LOCALAPPDATA:home,APPDATA:home})
 const p=spawn(mode==='isolated-app'?join(dir,'webtest.exe'):join(env.ProgramFiles,'Google/Chrome/Application/chrome.exe'),mode==='isolated-app'?['-test.v','-test.run','TestBrowser/real']:['--user-data-dir='+test,'--headless','--remote-debugging-port=0','--disable-gpu','--disable-extensions','--no-first-run','--disable-background-networking','about:blank'],{env,windowsHide:true,cwd:dir,stdio:['ignore','pipe','pipe']})
 let out=''
 for(let st of [p.stdout,p.stderr])st.on('data',v=>out+=v.toString())
 for(let i=0;i<(mode==='isolated-app'?260:35);i++){await delay(100);if(p.exitCode!==null)break}
 console.log(mode,p.exitCode,'port file',existsSync(join(test,'DevToolsActivePort')),out.slice(0,220),out.slice(-140))
 if(p.exitCode===null)p.kill()
 await delay(220);if(test.startsWith(join(tmpdir(),'site-lab-')))try{rmSync(test,{recursive:true})}catch{}
}
