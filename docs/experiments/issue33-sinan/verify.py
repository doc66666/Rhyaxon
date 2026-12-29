"""Validate the isolated Sinan trials from the saved task records only."""
import json, re, sys, csv, hashlib
from pathlib import Path
from html.parser import HTMLParser
from decimal import Decimal
from collections import Counter

base=Path(sys.argv[1])
out=Path(sys.argv[2])
out.mkdir(exist_ok=True,parents=True)
def read(p): return p.read_text(encoding="utf8")
def doc(n,f="plan"): return json.loads(read(base/n/(f+".json")))
def events(n): return [json.loads(l) for l in read(base/n/"events.jsonl").splitlines() if l]
def grouped(n,k):return [r for r in events(n) if r["event"]==k]
def checks(n):
    plan=doc(n)
    labels={r["id"]:r["label"] for r in grouped(n,"station")}
    return "".join(labels[s["node"]] for s in plan["steps"] if plan["state"][s["id"]]=="completed")
def extract(s):
    m=re.search(r"(?is)(?:<!doctype\s+html\s*>\s*)?<html\b.*?</html>",s)
    return m.group(0) if m else ""
class Page(HTMLParser):
    def __init__(self,body):
        super().__init__()
        self.tags=Counter()
        self.stack=[]
        self.rows=[]
        self.items=[]
        self.hide=0
        self.text=''
        self.unsafe=[]
        self.feed(body)
    def handle_starttag(self,t,attrs):
        self.tags[t]+=1
        if t in ["script","iframe","object","embed","base","link","form","svg","img"]:self.unsafe.append(t)
        if any(k.startswith("on") or k in ["src","srcdoc"] or k=="href" and not str(v).startswith("#") or k=="http-equiv" and str(v).lower()=="refresh" for k,v in attrs): self.unsafe.append(attrs)
        if t=="style":self.hide+=1
        if t=="tr":self.rows.append([])
        if t in ("td","th"):self.rows[-1].append("")
        if t=="li":self.items.append("")
        if t not in ("meta","br","hr","input","img","wbr","col","source","link"):self.stack.append(t)
    def handle_data(self,s):
        if self.hide:
            if re.search(r'url\(|@import',s,re.I): self.unsafe.append("css")
            return
        self.text+=s
        if any(t in self.stack for t in ("th","td")):self.rows[-1][-1]+=s
        if "li" in self.stack:self.items[-1]+=s
    def handle_endtag(self,t):
        if t=="style": self.hide-=1
        if t in self.stack:
            while self.stack.pop()!=t:pass
def money():
    rows=[]
    for shop,units,price,refund,offer,cost in [('东店',12,'18',2,'6','8'),('西店',15,'16',3,'12','7'),('北店',19,'13.5',4,'10.5','6.2')]:
        net=(units-refund)*Decimal(price)-Decimal(offer)
        margin=net-(units-refund)*Decimal(cost)
        rows.append([shop,net,margin])
    rows.sort(key=lambda x:-x[1])
    rows.append(["合计",sum(x[1] for x in rows),sum(x[2] for x in rows)])
    return [[shop,format(net,'.2f'),format(margin,'.2f'),format(100*margin/net,'.2f')+'%'] for shop,net,margin in rows]
def validate(body,kind):
    page=Page(body)
    if not body or page.unsafe:return False, ["missing HTML or external references"]
    if kind=="blog":
        rows=[[re.sub(r'[\s元￥¥,]','',s) for s in row] for row in page.rows]
        ok=(rows[1:]==money() and page.tags["th"]>0 and page.tags["title"] and "海风周报" in page.text and
            re.search("未达|未能达|不达|低于|没有达|未满足|未过",page.text) and "54" in page.text)
        return bool(ok),rows
    items=[s.strip() for s in page.items]
    expected=[("P1","新潮","2026-12-15"),("P2","星轨","2026-11-07"),("P3","岛屿","2026-11-07"),("P5","松林","2026-10-01")]
    ok=page.tags["ol"]>0 and len(items)==4 and all(all(v in s for v in exp) for s,exp in zip(items,expected))
    monthly = re.findall(r'<dt>\s*<time datetime="(\d{4}-\d\d)"[^>]*>.*?</time>\s*</dt>\s*<dd[^>]*>\s*(\d+)\s*篇',body,re.S)
    ok=ok and monthly==[("2026-12","1"),("2026-11","2"),("2026-10","1")] and not any(t in page.text for t in ["旧潮","沉船","撤稿","P4"])
    return ok,items
def redirect():
    links={"/a":"/b","/b":"/c","/c":"/blog","/u":"/v","/v":"/u","/w":"/u","/s":"/s","/t":"/index"}
    valid={}
    invalid=[]
    for k in links:
        pos=k
        visited=set()
        while pos in links and pos not in visited:
            visited.add(pos)
            pos=links[pos]
        if pos in visited:invalid.append(k)
        else:valid[k]=pos
    return {"redirects":valid,"rejected":sorted(invalid)}


def allocate():
    # FIFO by expiry then lot number. Costs in cents.
    stock=[('L4',20270110,11,113,False),('L3',20261231,7,119,False),('L8',20261228,90,92,False),('L2',20261231,6,131,False),('L5',20261230,40,75,True),('L1',20261229,5,105,False)]
    stock=sorted([[date,key,n,cost] for key,date,n,cost,locked in stock if date>=20261229 and not locked])
    orders=[('O4',1,1,8,1),('O3',1,2,4,1),('O2',1,1,18,1),('O1',1,2,9,1),('O2',2,1,7,1),('O3',2,2,15,0),('O6',1,3,10,1)]
    latest={o[0]:o for o in sorted(orders,key=lambda o:o[1])}
    result=[]
    shipped=0
    for key,_,priority,need,active in sorted(latest.values(),key=lambda o:(o[2],o[0])):
        if not active:continue
        lots={}
        cost=0
        for row in stock:
            n=min(need,row[2])
            if n:
                lots[row[1]]=n
                cost+=n*row[3]
                row[2]-=n
                need-=n
                shipped+=n
        result.append(dict(id=key,lots=lots,missing=need,costCents=cost))
    return dict(orders=result,shipped=shipped,missing=sum(r["missing"] for r in result),totalCents=sum(r["costCents"] for r in result),remaining=sum(r[2] for r in stock))
def schedule(extra):
    from datetime import datetime,timedelta
    rules={"G":(8,"DE"),"A":(12,""),"H":(5,"FG"),"B":(7,""),"C":(18,"A"),"E":(17,"B"),"F":(13,"C"),"D":(9+extra,"AB"),"I":(5,"H")}
    starts={}
    def finish(task):
        dur,prev=rules[task]
        starts[task]=max((finish(x) for x in prev),default=0)
        return starts[task]+dur
    minutes=max(finish(x) for x in rules)
    latest={}
    def backward(task):
        ends=[backward(x) for x in rules if task in rules[x][1]]
        latest[task]=min(ends,default=minutes)-rules[task][0]
        return latest[task]
    critical=[x for x in sorted(starts,key=starts.get) if starts[x]==backward(x)]
    end=datetime(2026,12,31,23,25)+timedelta(minutes=minutes)
    return dict(starts=starts,minutes=minutes,critical=critical,finish=end.strftime('%Y-%m-%dT%H:%MZ'),onTime=end<=datetime(2027,1,1,0,30))
targets={'remote':redirect(),'orders':allocate(),'release':{'normal':schedule(0),'fault':schedule(22)}}
paid={'blog':'ABC','resume':'BC','remote':'AC','orders':'ABC','release':'ACB','conflict':'ABC'}
artifacts=[]
rows=[]
def pathstats(n,pair):
    seq=[r for r in grouped(n,'link') if r['node']+r['to']==pair and r['online']]
    assert all(r['route']==r['pooled'] for r in seq if r.get('pooled')), (n,pair,'active mux mismatch')
    paths=[r['route'] for r in seq]
    return len(paths),sum(a!=b for a,b in zip(paths,paths[1:])),paths.count('direct'),paths.count('relay')
def planbody(d):return [(s['id'],s['check'],s.get('depends')) for s in d['steps']]
baseline=doc('blog2')
assert "北店" in baseline["goal"] and "南店" in baseline["steps"][0]["check"]
assert not validate(extract(baseline["partial"]["实现"]),"blog")[0]
print("pre-fix",baseline['phase'],baseline['answer'])
assert doc("replay1")["phase"]=="blocked" and doc("replay2")["phase"]=="completed"
assert "依赖结果无法授权" in doc("replay1")["answer"]
assert "执行许可" in doc("resume1","paused")["answer"]
for n in ["blog3","remote1","resume1","replay1","replay2"]:
 print("previous",n,pathstats(n,'BC'),pathstats(n,'CB'))
for n in [*paid,'check1','after1','paired1','paired2','before','after','final1','final2','final3']:
    d=doc(n)
    goal=grouped(n,'goal')[0]
    if n in ("blog","conflict","resume","remote"):
        assert d["goal"]==doc({"blog":"blog2","conflict":"blog2","resume":"resume1","remote":"remote1"}[n])["goal"]
    if n in ("orders","release"):
        assert d["goal"]==read(base/(n+".task")).strip()
    end=grouped(n,'end')[-1]
    resp=grouped(n,'response')
    requests=grouped(n,'request')
    assert len(grouped(n,'tcp'))==4 and end['tcp']==4
    assert d["id"]==end["id"]==grouped(n,"resubmit")[0]["id"] and d["phase"]=="completed"
    assert d["goal"]==goal["text"] and d["answer"]==read(base/n/'answer.md')
    workers=checks(n)
    assert workers==paid.get(n,"ABC"),(n,workers)
    for i,step in enumerate(d["steps"]):
        assert (step.get("depends") or [])==([d["steps"][i-1]["id"]] if i else [])
    if n in paid:
        for step in d["steps"]:
            receipt=step["id"]+" "+step["node"]+" 接手"
            done=step["id"]+" "+step["node"]+" 已交付"
            assert d["events"].count(receipt)==d["events"].count(done)==1 and d["events"].index(receipt)<d["events"].index(done)
    assert not [r for r in grouped(n,'link') if r['node']=='A' and (not r['online'] or r["route"]!={"C":"direct","B":"relay","D":"relay"}[r["to"]])]
    init=grouped(n,'pair-test')[0]
    pre=n in ('paired1','paired2','before','after')
    assert init["B_knows_C"]==init["C_knows_B"]==pre
    if n!='check1':
        final=grouped(n,'final-pair')[0]
        assert final['tcp']==4 and final['B_knows_C']==final['C_knows_B']==(pre or n=='remote')
    if n in paid:
        assert len(resp)==len(requests) and all(r["status"]==200 and r['model']=='gpt-6.2-sol' for r in resp)
        received=''.join(r['node'] for r in requests if r['original']==goal['text'])
        assert received==workers,(n,received)
        if n in targets:
            assert json.loads(d['answer'])==targets[n],(n,d['answer'],targets[n])
            fn=n+'.json'
            (out/fn).write_bytes(d['answer'].encode('utf8'))
        else:
            fn=n+'.html'
            kind='resume' if n=='resume' else 'blog'
            html=extract(d['answer'])
            ok,data=validate(html,kind)
            print(n,'html',ok,data)
            assert ok,n
            (out/fn).write_bytes(html.encode('utf8'))
        artifacts.append(fn)
        if n=='conflict':
            assert d['goal']==baseline['goal'] and planbody(d)==planbody(baseline)
            first=extract(d["partial"]["实现"])
            assert validate(first,"blog")[0]
            print("conflict initial worker verified")
            if first:
                (out/'first-worker.html').write_bytes(first.encode())
        if n=='resume':
            p=doc(n,'paused')
            assert p['id']==d['id'] and p['resumable'] and p['phase']=='blocked' and not p['steps'] and '暂停接单' in p['answer'] and grouped(n,'end')[0]['calls']==0
        if n=='remote':assert grouped(n,'twohop') and goal['leader']=='B'
    else:
        assert not resp and not requests and planbody(d)==planbody(baseline)
        assert all(d["partial"][k]==v for k,v in baseline["partial"].items())
        assert "verified audit received by C" in d["partial"].values()
        if n!='check1':
            assert len(grouped(n,"replayed"))==3 and all(r['original']==(n!='before') for r in grouped(n,"replayed"))
    row=dict(run=n,workers=workers,elapsed_ms=end['ms']-goal['ms'],calls=len(resp),initial_pair=pre,**{k:sum(r[k] or 0 for r in resp) for k in ['input','cached','output']})
    for pair in ['AB','AC','AD','BC','CB']:
        row.update({pair+'_'+k:v for k,v in zip(['online','changes','direct','relay'],pathstats(n,pair))})
    if n in ("before","after","paired2"):
        origin=grouped(n,"observe")[0]["ms"]
        for pair in ["BC","CB"]:
            labels=[r['route'] for r in grouped(n,'link') if origin<=r['ms']<origin+105000 and r["node"]+r["to"]==pair and r["online"]]
            changes=sum(x!=y for x,y in zip(labels,labels[1:]))
            print("105s",n,pair,len(labels),dict(Counter(labels)),changes)
            if n!="before":assert changes==0 and len(labels)>100
    rows.append(row)
    print(n,workers,row['elapsed_ms'],'ms','calls',len(resp),'BC',pathstats(n,'BC'),'CB',pathstats(n,'CB'))
with (out/'summary.csv').open('w',encoding="utf-8-sig",newline="") as f:
    w=csv.DictWriter(f,fieldnames=list(rows[0]))
    w.writeheader()
    w.writerows(rows)
print("totals",{key:sum(r[key] for r in rows) for key in ('calls','input','cached','output')})
# Verify that the exact saved files are served on loopback with no outbound traffic.
from http.server import ThreadingHTTPServer, SimpleHTTPRequestHandler
from threading import Thread
from urllib.request import build_opener, ProxyHandler
class EvidenceServer(SimpleHTTPRequestHandler):
    def __init__(self,*args,**kw):super().__init__(*args,directory=str(out),**kw)
    def log_message(self,*args):pass
with ThreadingHTTPServer(("127.0.0.1",0),EvidenceServer) as server:
    thread=Thread(target=server.serve_forever,daemon=True)
    thread.start()
    try:
        for file in artifacts:
            with build_opener(ProxyHandler({})).open("http://127.0.0.1:%s/%s"%(server.server_port,file),timeout=4) as response:
                content=response.read()
                assert response.status==200 and content==(out/file).read_bytes()
                print("loopback HTTP",file,200,len(content),hashlib.sha256(content).hexdigest())
    finally:
        server.shutdown()
        thread.join()
