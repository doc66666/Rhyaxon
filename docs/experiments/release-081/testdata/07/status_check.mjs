import{createRequire}from'node:module'
import{readFileSync}from'node:fs'
import{fileURLToPath}from'node:url'
import assert from'node:assert/strict'
const {transformSync}=createRequire(import.meta.url)(process.env.LAB_ESBUILD)
const ts=readFileSync('web/src/coop.ts','utf8')
const fragment=ts.slice(ts.indexOf("const labels:"),ts.indexOf("const list ="))+ts.match(/const terminal = .*/)[0]+ '\nfunction project(self,j){data={Self:self};return state(j)}'
const check=new Function(transformSync(fragment,{loader:'ts'}).code+'\nreturn project')()
const results={}
for(const name of ['settle','park','receiver','reselect']){
 const events=readFileSync(fileURLToPath(new URL('./'+name+'/observations.jsonl',import.meta.url)),'utf8').trim().split('\n').map(JSON.parse)
 for(const event of events.filter(e=>e.op==='coop.list'))for(const job of event.data){
   const j={Spec:{Origin:job.origin,Parties:job.parties,Project:job.engineering},Phase:job.phase,Paused:job.paused,Reports:job.reports.map(r=>({State:r.state}))}
   const title=check(job.me,j)
   if(j.Paused)assert.equal(title,'已暂停')
   else if(j.Phase==='done')assert.equal(title,'已完成')
   else if(j.Phase==='running'&&job.me!==job.origin&&job.reports[job.parties.findIndex(p=>p.Peer===job.me)]?.state==='done') assert.equal(title,'本方已交付，等待发起方汇总')
   results[title]=(results[title]||0)+1
 }
}
console.log(results)
for(let k of ['已暂停','已完成','本方已交付，等待发起方汇总','执行中'])assert(results[k]>0)
