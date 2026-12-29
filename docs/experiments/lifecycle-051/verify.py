"""Recompute business answers and inspect raw in-process virtual network traces. No API calls."""
from collections import Counter
from pathlib import Path
import json, re, sys

root = Path(sys.argv[1]) if len(sys.argv)>1 else Path(__file__).parent/'trials'
def load(p):
    return json.loads(p.read_text(encoding="utf-8-sig"))
def expected(case):
    if case in ('cut','recover'):
        rows=[('a1',1,6,275,0,0,1),('a2',1,10,199,2,25,1),('a1',2,6,275,1,40,1),('a3',1,5,300,0,0,0),
              ('b1',1,7,343,1,58,1),('b2',1,8,520,2,120,1),('b3',1,3,500,0,0,1),('b2',2,8,520,2,120,0)]
        last={}
        for k,v,n,u,r,d,ok in rows:
            if k not in last or v>last[k][0]: last[k]=v,(n-r)*u-d,ok
        paid={k:a for k,(_,a,ok) in last.items() if ok}
        a,b=[sum(v for k,v in paid.items() if k[0]==prefix) for prefix in 'ab']
        duration=dict(zip('ABCDEFG',[4,6,5,3,7,2,4]))
        preds=dict(zip('ABCDEFG',['','','A','AB','C','D','EF']))
        start,path={},{}
        for k in duration:
            f=max(preds[k],key=lambda p:start[p]+duration[p],default=None)
            start[k]=0 if f is None else start[f]+duration[f]
            path[k]=path.get(f,[])+[k]
        return (dict(eastCents=a,westCents=b,totalCents=a+b,validOrders=len(paid),meets=a+b>=6500),
                dict(days=start['G']+duration['G'],critical=path['G'],start=start))
    if case=='ledger':
        rows=[('U',1,4,199,1,20,1),('V',1,2,210,0,0,1),('U',2,5,199,2,47,1),('W',1,8,308,0,0,0),
              ('P',1,3,377,1,4,1),('Q',1,5,220,1,0,1),('Q',2,5,220,1,0,0),('S',1,8,100,1,0,1)]
        last={}
        for k,v,n,u,r,d,ok in rows:
            if k not in last or v>last[k][0]: last[k]=v,(n-r)*u-d,ok
        amounts={k:a for k,(_,a,ok) in last.items() if ok}
        fee={k:(a*15+500)//1000 for k,a in amounts.items()}
        net={k:a-fee[k] for k,a in amounts.items()}
        total=sum(net.values())
        deps=dict(zip('ABCDEFGHIJKLM',['','','AB','B','CD','G','H','F','EF','I','K','KJ','D']))
        left=set(deps); levels=[]
        while level:=sorted(k for k in left if not left.intersection(deps[k])):
            levels.append(level);left.difference_update(level)
        reach={k:left.intersection(deps[k]) for k in left}
        for pivot in sorted(left):
            for k in left:
                if pivot in reach[k]: reach[k].update(reach[pivot])
        cycle={k for k in left if k in reach[k]}
        return (dict(onlineNet=net['U']+net['V'],shopNet=net['P']+net['S'],fee=sum(fee.values()),orders=len(net),totalNet=total,meets=total>=2400),
                dict(cycle=sorted(cycle),blocked=sorted(left-cycle),levels=levels))
    den=3*(1440-30)+2*(1440-15)
    failed=3*15+2*9
    pct=100*(den-failed)/den
    chain={'/old':'/tmp','/tmp':'/blog','/v1':'/old','/x':'/y','/y':'/x','/z':'/y','/ok':'/home','/loop':'/loop'}
    redirects={};reject=[]
    for k in chain:
        seen=set();s=k
        while s in chain and s not in seen: seen.add(s);s=chain[s]
        if s in seen: reject.append(k)
        else: redirects[k]=s
    return (dict(eligibleMinutes=den,failureMinutes=failed,availabilityPct=round(pct,3),meets=pct>=99.10),
            dict(redirects=redirects,rejected=sorted(reject)))

def check(case):
    p=root/case
    trials=[json.loads(s) for s in (p/'events.jsonl').read_text(encoding="utf-8-sig").splitlines()]
    def rows(kind): return [r for r in trials if r['event']==kind]
    def one(kind):
        a=rows(kind)
        assert len(a)==1,(case,kind,len(a))
        return a[0]
    cmd=load(p/'tasks.json')
    a,b=[load(p/(k+'.json')) for k in ['sinan','swarm']]
    assert (a['goal'],b['goal'])==(cmd['Plan'],cmd['Swarm'])
    assert one('chat-answer')['answer'].strip()==cmd['Expected']
    assert one('chat-submit')['load']['Running']>0
    end=one('end')
    assert end['chat'] and end['overlap'] and end['calls']==len(rows('request'))==len(rows('response'))
    assert all(r['status']==200 for r in rows('response'))
    assert len(rows('submit'))==2 and rows('submit')[1]['load']['Running']>0
    assert one('final-pair')['B_knows_C']==one('final-pair')['C_knows_B']==False
    assert len(rows('station'))==4
    assert (one('release-response')['ms']-one('hold-response')['ms'])>=dict(cut=915000,recover=420000,ledger=910000,repeat=930000,soak=930000)[case]-10
    calls=Counter(r['node'] for r in rows('request'))
    snap=[r['snapshot'] for r in rows('progress')]
    result={'case':case,'end_ms':end['ms'],'chat_ms':one('chat-answer')['latency_ms'],
            'second_submit_ms':rows('submit')[1]['latency_ms'],'calls':dict(calls),
            'input_tokens':sum(r['input'] for r in rows('response')),
            'cached_tokens':sum(r['cached'] for r in rows('response')),
            'output_tokens':sum(r['output'] for r in rows('response')),
            'hold':one('hold-response')['duration'],'phase':[a['phase'],b['phase']]}
    if cmd['Limit']:
        assert end['queued'] and all(s[4]['Running']<=cmd['Limit'] for s in snap)
        result['pause_ms']=one('resumed')['ms']-one('paused')['ms']
        assert result['pause_ms']>15*60000
    else:
        fault=one('disconnect')
        assert rows('outage-retry') and calls['B']==1
        assert any('recovering' in s[1].values() for s in snap)
        assert any('已找回原回执' in e for e in a['events'])
        result['reconnect_ms']=next(r['ms']-fault['ms'] for r in rows('tcp') if r['ms']>fault['ms'])
        assert result['reconnect_ms']>=fault['duration_ms']
    nodes={r['id']:r['label'] for r in rows('station')}
    assert nodes[b['steps'][0]['node']]=='A'
    for i,(job,expected_answer) in enumerate(zip([a,b],expected(case))):
        if i==0 and case=='soak':
            assert job['phase']=='blocked' and not job['steps']
            result['known_failure']=job['answer']
            continue
        assert job['phase']=='completed'
        answer=re.sub(r"^```(?:json)?\s*|\s*```$","",job['answer'].strip(),flags=re.I)
        got=json.loads(answer)
        assert got==expected_answer,(case,got,expected_answer)
        if i==0:
            assert set(nodes[s['node']] for s in job['steps'])==set('ABC')
    return result

if __name__=='__main__':
    for case in (sys.argv[2:] or ['soak','repeat','cut','ledger','recover']):
        print(json.dumps(check(case),ensure_ascii=False))
