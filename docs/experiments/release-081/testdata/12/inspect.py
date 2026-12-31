"""Offline after all clients stopped. No read of network keys or request credentials."""
import subprocess,json,re
from pathlib import Path
root=Path(__file__).resolve().parent
for d in sorted(root.glob('r[1-4]')):
    rows=[]
    for device in 'ABC':
        p=d/device/'state.json.pool.git'
        def git(*args):
            return subprocess.check_output(['git','--git-dir='+str(p),*args],creationflags=0x08000000).decode('utf8')
        for ref in git('for-each-ref','--format=%(refname)','refs/heads/runs').splitlines():
            rows1=json.loads(git('show',ref+':context.json'))
            tools=[]
            for v in rows1:
                t=v.get('Text','')
                if t.startswith(('gather · ','handoff · ','run_command · ','list_network_tasks · ','read_file · ','write_file · ','edit_file · ','list_files · ')):
                    action=t.split(' · ')[0]
                    tools.append({'op':action,'relativePathError':'请使用工作区内的相对路径' in t, 'id':v.get('ID')})
            rows.append({'node':device,'run':ref.split('/')[-1],'records':len(rows1),'tools':tools})
    (d/'tool-audit.json').write_text(json.dumps(rows,ensure_ascii=False,indent=2),'utf8')
    print(d.name,'path-errors',sum(t['relativePathError']for x in rows for t in x['tools']), 'lookups',sum(t['op']=='list_network_tasks'for x in rows for t in x['tools']))
