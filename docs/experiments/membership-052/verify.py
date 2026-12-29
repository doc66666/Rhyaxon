"""Recompute acceptance counts and cross-check invariant-bearing lines."""
from pathlib import Path
from collections import Counter
import re, hashlib, json

root = Path(__file__).resolve().parent

def text(name):
    return (root/'checks'/(name+'.log')).read_text(encoding='utf8')

def check(value, message):
    if not value:
        raise ValueError(message)

def passed(name):
    log=text(name)
    check("WARNING: DATA RACE" not in log and "--- FAIL" not in log and "\nPASS\nok" in log and "--- SKIP" not in log, name)
    return Counter(re.findall(r'^--- PASS: (\w+) ', log, re.M))

def results():
    boundary=passed('race-final')
    check(len(boundary)==7 and set(boundary.values())=={4}, 'four rounds')
    check(passed('bridge-race')=={'TestMembershipRemoveBridgeAndRestart':3}, 'bridge removal')
    check(passed('busy-race')=={'TestMembershipExecuting':4}, 'in-flight tests')
    for phase in ('replaceLight worker_calls=1 phase=completed resumable=false','remove worker_calls=1 phase=blocked resumable=true'):
        check(text('busy-race').count(phase)==4,phase)
    check(text('race-final').count("4 leaves -> 3 paired edges")==4,'sparse star')
    for suite in ('regress','regress-final'):
        check(len(passed(suite))==26, suite)
        check(text(suite).count('duplicate=0 files=3 deliveries old=0 new=1')==2,'duplicate project')
        check(text(suite).count('file=6291473 verified offsets=')==2,'file resume')
    check(passed('regress')==passed('regress-final'),'same suite')
    check(text('ui-bundle').count('PASS ')==5 and text('ui2').count('PASS ')==5,'UI')
    check('exit=0' in text('installer') and 'vet 0' in text('vet-final'),'installer or vet')
    for suite in ('internal-final','queue-final','light'):
        check('FAIL' not in text(suite) and 'ok  ' in text(suite),suite)
    marks={}
    for suite in ('regress','regress-final'):
        line=re.search(r'scale nodes=48 .*',text(suite)).group(0)
        marks[suite]=dict(re.findall(r'([a-z0-9]+)=([^ ]+)',line))
        check(marks[suite]['cuts']==marks[suite]['recovered']=='18','partition recovery')
    return {'race_cases':sum(boundary.values())+4*2+3, 'boundary':boundary,
            'same_name_evictions':3,'during_execution':{'replaceLight':4,'remove':4},
            'regressions_per_run':len(passed('regress')), 'scale':marks,
            'asset_sha256':re.search('sha256=([a-f0-9]{64})',text('installer')).group(1)}

if __name__=='__main__':
    for line in (root/'SHA256SUMS').read_text().splitlines():
        digest, rel=line.split('  ',1)
        file=(root/rel).resolve()
        check(file.is_relative_to(root) and hashlib.sha256(file.read_bytes()).hexdigest()==digest,rel)
    found=results()
    check(found==json.loads((root/'metrics.json').read_text(encoding='utf8')),'metrics')
    print(json.dumps(found,indent=2))
