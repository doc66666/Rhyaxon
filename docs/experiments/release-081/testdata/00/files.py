from pathlib import Path
import re,json,hashlib,zipfile
base=Path(__file__).parent
read=lambda f:json.loads((base/f).read_text(encoding='utf-8-sig'))
tail=lambda f:json.loads((base/f).read_text(encoding='utf-8-sig').splitlines()[-1])
H=lambda b:hashlib.sha256(b).hexdigest()
mistakes=[]
for source,screen in [('solo1/reconcile.jsonl','solo1/final-S'),('mesh2/currency.jsonl','mesh2/conversation-N1'),('star1/answer-T1.json','star1/answer-T1')]:
    p=tail(source)['plan'] if source.endswith('jsonl') else read(source)['flows']['plans'][0]
    text=read(screen+'-ui.json')['text']
    for item in re.findall(r'D:\\[^\n]*?\\work\\axon-\d+(?:\\[\w.]+)?',p['answer']):
        target=Path(item)
        wrong=item.replace('\\axon-','\\任务-')
        files=[a for out in p['deliveries'].values() for a in [Path(out.get('folder',''))] if a.name==target.name or target.name in out.get('files',[])]
        assert target.exists() and wrong in text and not Path(wrong).exists()
        mistakes.append(dict(source=source,screen=screen+'.png',original=item,shown=wrong,actualLocalFolders=[str(f) for f in files],shownExists=False))
assert len(mistakes)==4
project=next(base.glob('cross2/E/state.json.network/deliveries/*/project.zip'))
rows=tail('cross2/partition.jsonl')['jobs']
assert H(project.read_bytes())==next(f['Hash'] for f in rows[0]['Files'] if f['Name']=='project.zip')
with zipfile.ZipFile(project) as z:
    assert z.testzip()==None and sorted(z.namelist())==['README.md','merge.js','merge.test.js']
    for f in z.namelist():assert z.read(f)==next(base.glob('cross2/E/work/sinan-*/'+f)).read_bytes()
data={'badPaths':mistakes,'projectZipIdentical':True,'archiveHash':H(project.read_bytes()),'files':[]}
for pat in ['*/*/work/axon-*/*','*/*/work/sinan-*/*','cross3/J/state.json.network/deliveries/*/*','cross2/E/state.json.network/deliveries/*/*']:
 for x in sorted(base.glob(pat)):
    if x.is_file() and x.name in 'ledger.csv review.md schedule-audit.js schedule.json fee.cjs fee.test.cjs README.md merge.js merge.test.js payable_details.csv reconciliation_report.md boxes.csv calc.cjs totals.json pack.js best.json result.md part-1.js part-2.json project.zip'.split():
        data['files'].append(dict(path=x.relative_to(base).as_posix(),sha256=H(x.read_bytes()),size=x.stat().st_size))
(base/'files.json').write_text(json.dumps(data,ensure_ascii=False,indent=2),encoding='utf8')
print(len(mistakes),len(data['files']),data['archiveHash'])
