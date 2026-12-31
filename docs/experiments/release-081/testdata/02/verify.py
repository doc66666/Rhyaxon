"""Read-only checks of retained task outputs; no application requests."""
from pathlib import Path
import json, hashlib, zipfile, csv, itertools, math, re, subprocess, tempfile, os, sys
from decimal import Decimal as M, ROUND_HALF_UP
from xml.etree import ElementTree as ET
D = Path(__file__).resolve().parent
def cents(x):return x.quantize(M('.01'), rounding=ROUND_HALF_UP)
def read(p):return p.read_text(encoding='utf-8-sig')
def table(p):return list(csv.reader(read(p).splitlines()))
def sha(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def sole(a):
 fs=list(a)
 assert len(fs)==1,fs
 return fs[0]
def log(msg):print('PASS',msg)
for name in ['solo0','solo5','solo6']:
 d=D/name
 out=list((d/'X/work').rglob('*.csv'))
 assert (len(out)==2 if name=='solo0' else len(out)==1)
 expected=[]
 for a,b,c in itertools.product(range(4),repeat=3):
  n=19*a+33*b+47*c
  if a+b+c<=5 and n>=117:expected.append([a,b,c,a+b+c,n,n-117,470*a+750*b+1080*c])
 expected.sort(key=lambda row:(row[-1],row[-2]))
 for f in out:
  rows=[list(map(int,r)) for r in table(f)[1:]]
  assert rows==[[i]+r for i,r in enumerate(expected,1)],name
 if name!='solo0':
  assert sha(sole(d.glob('download-*.csv')))==sha(out[0])
  assert '最' in json.loads(read(d/'return-X-ui.json'))['text']
 log(f'{name} all {len(expected)} combinations, first two {expected[:2]}, physical files {len(out)}')
for name in ['before','direct3','stacked6','stacked8']:
 p=sole((D/name/'A/state.json.network/deliveries').rglob('*.csv'))
 if name!="before":assert sha(p)==sha(sole((D/name).glob('download-*.csv')))
 lines=table(p)[1:]
 net=[]
 for x,r in zip([16*M('16.8'),9*M('29.9')-18],lines):
  fee=cents(x*M('0.025'))
  assert [fee,x-fee]==list(map(M,r[-2:]))
  net.append(x-fee)
 assert M(lines[2][-1])==sum(net)==M('506.90')
 log(f'{name} refunds, coupon and rounded platform fees, total {sum(net)}')
for name in ['join1','joint4','joint7']:
 text=read(D/name/'download-result.md').replace('−','-').replace(',','')
 for price,base in [(M(48),2100),(M('44.60'),3600)]:
  point=math.ceil(base/price)
  assert str(point) in text
  for n in [42,96,150]:
   target=f'{n*price-base:.2f}'
   assert any(str(n) in line and target in line.replace(' ','') for line in text.splitlines()),target
 log(name+' 6 profit figures + both break-even points 44 and 81')
a,b=275*36-4200,205*59-5850
p=cents(M(2600)*275/480)
cols=table(sole((D/'star1/X/work').rglob('*.csv')))
assert list(map(M,next(r for r in cols if r[0]=='利润')[2:]))==[a-p,b-(2600-p),a+b-2600]
log('star1 marketing costs split by tickets, profits 4210.42 / 5134.58, total 9345')

n=[112,85,130]
sales=[n[i]*v for i,v in enumerate([25,32,18])]
ad=[cents(M(x)*920/sum(sales)) for x in sales[:2]]
ad.append(920-sum(ad))
net=[s*M('.97')-m-c*q-f for s,m,c,q,f in zip(sales,ad,[10,14,7],n,[240,300,180])]
for case in ('tree4','tree7'):
 t=table(sole((D/case/'X/work').rglob('*.csv')))
 for i,row in enumerate(t[1:4]):
  assert M(row[-3])==ad[i] and M(row[-2])==net[i] and M(row[-1].strip('%'))==cents(net[i]*100/sales[i])
 assert M(t[-1][-2])==sum(net)
 log(f'{case} verified 3 store profits, shares, margins, net {sum(net)}')
def inspect_book(p):
 with zipfile.ZipFile(p) as z:
  assert z.testzip() is None
  sheets=[ET.fromstring(z.read(n)) for n in z.namelist() if re.fullmatch(r'xl/worksheets/sheet\d+.xml',n)]
  numbers=[v.text for sh in sheets for v in sh.findall('.//{*}v')]
  print('OOXML',p.name,len(sheets),'sheets;',sum(len(sh.findall('.//{*}f')) for sh in sheets),'formulas;',numbers[:62])
  assert sheets
  return [M(x) for x in numbers if x and re.fullmatch(r'[-+]?\d+(?:\.\d+)?',x)]
book=sole((D/'chain3/X/work').glob('*/*.xlsx'))
vals=inspect_book(book)
diff=[(d-(a+b-c))*M(unit) for a,b,c,d,unit in [(125,18,36,106,'12.8'),(90,42,21,112,'23.5'),(37,33,58,11,'46')]]
for x in diff+[sum(diff),sum(map(abs,diff))]:
 assert x in vals
rows=table(sole((D/'chain3/X/work').glob('*/*.csv')))
assert list(map(lambda r:M(r[-2]),rows[1:4]))==diff
assert list(map(M,rows[4][-2:]))==[sum(diff),sum(map(abs,diff))]
assert all(x in read(sole((D/'chain3/X/work').glob('*/*.txt')))for x in ['35.30','82.30'])
log('chain3 cached Excel results, independent CSV and memo, net -35.30 absolute 82.30')
zfile=D/'code2/download-project.zip'
assert sha(zfile)==sha(sole((D/'code2/A/state.json.network/deliveries').rglob('project.zip')))
with tempfile.TemporaryDirectory() as temp, zipfile.ZipFile(zfile) as z:
 assert sorted(z.namelist())==['README.md','test/freight.test.js','运单.js']
 z.extractall(temp)
 def call(*args):
  r=subprocess.run(['node',*args],cwd=temp,capture_output=True,encoding='utf-8',timeout=30,env={k:v for k,v in os.environ.items() if k.upper() in ['PATH','SYSTEMROOT','TEMP','TMP','COMSPEC','WINDIR']})
  print(r.stdout,r.stderr)
  r.check_returncode()
 call('--test')
 call('-e',"""const {freight}=require('./运单.js'), a=require('node:assert/strict')
 for(const [z,b,r] of [['同城',800,200],['异地',1200,350]]){
   for(let i=1;i<=10000;i++)a.equal(freight(i,z),b+r*(i<=1000?0:Math.floor((i-1001)/500)+1))
   for(const i of [-1,0,0.1,500.2,'2',false,Infinity,null,NaN])a.throws(()=>freight(i,z))
 }
 for(const z of ['异市',' 同城',0,null,undefined,{},''])a.throws(()=>freight(3,z))
 """)
log('code2 actual downloaded bytes, node --test and independent 20,000 valid + 25 invalid cases')


# Real blocked run, independent evidence only. Do not count these as chat downloads.
initial=D/'chain5/initial'
book=sole(initial.glob('*.xlsx'))
for f in (D/'chain5/X/work').glob('*/*.xlsx'):
 assert sha(f)==sha(book)
with zipfile.ZipFile(book)as z:
 def cells(i):return {el.attrib['r']:el.findtext('{*}v')for el in ET.fromstring(z.read(f'xl/worksheets/sheet{i}.xml')).findall('.//{*}c')}
 main,alt=cells(1),cells(2)
 for i,val in enumerate(diff,5):
  assert M(main['I'+str(i)])==M(alt['D'+str(i)])==val
  assert M(main['J'+str(i)])==abs(val)
 assert M(main['I8'])==M(alt['B12'])==sum(diff)
 assert M(main['J8'])==M(alt['B13'])==sum(map(abs,diff))
def brief(file,updated):
 with zipfile.ZipFile(file)as z:
  assert z.testzip()is None
  assert ('word/_rels/document.xml.rels'in z.namelist())==updated
  body=''.join(ET.fromstring(z.read('word/document.xml')).itertext())
  assert all(u in body for u in ['北仓','南仓','西仓','12.80','23.50','46.00','35.30','82.30'])
  print(file.name,updated,sha(file))
brief(sole(initial.glob('*.docx')),False)
versions=list((D/'chain5/X/work').glob('*/*_新版.docx'))
assert len(set(map(sha,versions)))==1
brief(versions[0],True)
assert not list((D/'chain5').glob('download-*'))
print("BLOCKED chain5 2-sheet workbook and revised Word contents verified independently. No user download. Not a pass.")

# The independent verifier uses the files downloaded from the real chat, never
# any values passed back into the client or supplied to the collaborating agents.
batch=D/'chain8'
book=sole(batch.glob('download-*.xlsx'))
with zipfile.ZipFile(book)as z:
 assert z.testzip()is None
 sheet=ET.fromstring(z.read('xl/worksheets/sheet1.xml'))
 vals={el.attrib['r']:el.findtext('{*}v') for el in sheet.findall('.//{*}c')}
 fun={el.attrib['r']:el.findtext('{*}f') for el in sheet.findall('.//{*}c') if el.findtext('{*}f')}
 assert len(fun)==20
 for i,(a,b,c,fact,price)in enumerate([(125,18,36,106,'12.80'),(90,42,21,112,'23.50'),(37,33,58,11,'46.00')],5):
  counted=a+b-c
  amount=(fact-counted)*M(price)
  assert [M(vals[k+str(i)]) for k in "BCDEFGHIJ"]==[a,b,c,fact,M(price),counted,fact-counted,amount,abs(amount)]
  assert [fun[k+str(i)]for k in "GHIJ"]==[f"B{i}+C{i}-D{i}",f"E{i}-G{i}",f"H{i}*F{i}",f"ABS(I{i})"]
 for k in 'BCDEGHIJ':
  assert fun[k+'8']==f"SUM({k}5:{k}7)"and M(vals[k+'8'])==sum(M(vals[k+str(i)])for i in [5,6,7])
 assert M(vals['I8'])==sum(diff) and M(vals['J8'])==sum(map(abs,diff))
csv_file=sole(batch.glob('download-*.csv'))
rows=table(csv_file)
assert [M(r[-2])for r in rows[1:4]]==diff
assert [M(r[-1])for r in rows[1:4]]==list(map(abs,diff))
assert list(map(M,rows[-1][-2:]))==[sum(diff),sum(map(abs,diff))]
assert all(x in read(sole(batch.glob("download-*.txt")))for x in ["35.30","82.30"])
for f in batch.glob("download-*"):
 src=f.name.removeprefix('download-')
 assert any(sha(f)==sha(p)for p in (batch/'X/work').glob('*/'+src)),f
 print('SAVED',src,sha(f))
log('chain8 downloaded XLSX 20 formulas, individual inputs and totals, independent CSV and text matched originals')

doc=sole(batch.glob('download-*.docx'))
with zipfile.ZipFile(doc)as z:
 assert z.testzip()is None
 xml=ET.fromstring(z.read('word/document.xml'))
 assert len(xml.findall('.//{*}tbl'))==1
 assert all(x in ''.join(xml.itertext())for x in ['北仓','南仓','西仓','12.80','23.50','46.00','35.30','82.30'])
log('chain8 saved DOCX has the three warehouse lines, totals and one table')

expected={sha(p) for p in batch.glob('download-*')}
assert len(expected)==4
for stage,num in [('round8',5),('round9',4)]:
 root=D/('reopen-'+stage)
 check=json.loads(read(root/'diff.json'))
 assert not check['errors'] and len(check['downloads'])==num
 assert check['sha']==read(D/(stage+'.exe.sha')).strip()
 assert {d['digest']for d in check['downloads']}==expected
 for i,d in enumerate(check['downloads']):assert sha(root/(str(i)+'-'+d['name']))==d['digest']
 log(f'{stage} reopened same user dialogue, {num} displayed downloads, 4 distinct SHA256 values matched original')
