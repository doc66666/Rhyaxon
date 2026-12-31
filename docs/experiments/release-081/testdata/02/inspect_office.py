"""Post-run inspection. Does not modify documents or contact the tested client."""
from pathlib import Path
from docx import Document
import sys, os, hashlib
D=Path(__file__).resolve().parent
from openpyxl import load_workbook
for p in (D/'chain8').glob('download-*.xlsx'):
 first=load_workbook(p,data_only=True).active
 print('openpyxl',p.name,first['I8'].value,first['J8'].value)
 assert (first['I8'].value,first['J8'].value)==(-35.3,82.3)
extra=Path(os.environ['TEMP'])/'audit-render-python'
if (extra/'aspose_words-26.12.0.dist-info').is_dir():sys.path.append(str(extra))
try:import aspose.words as aw
except ImportError:aw=None
seen=set()
for label,files in [('initial',(D/'chain5/initial').glob('*.docx')),('revision',(D/'chain5/X/work').glob('*/*_新版.docx')),('saved',(D/'chain8').glob('download-*.docx'))]:
 for p in files:
  digest=hashlib.sha256(p.read_bytes()).hexdigest()
  if digest in seen:continue
  seen.add(digest)
  d=Document(p)
  body='\n'.join([t.text for t in d.paragraphs]+[c.text for table in d.tables for r in table.rows for c in r.cells])
  print('python-docx',label,p.name,len(d.tables),'tables',len(d.paragraphs),'paras',digest[:12])
  assert all(x in body for x in ['北仓','南仓','西仓','35.30','82.30'])
  if aw is not None:
   try:
    doc=aw.Document(str(p))
    print('Aspose.Words',label,doc.page_count,'pages')
    doc.save(str(D/('preview-'+label+'.png')))
   except Exception as err:print('renderer error',label,type(err).__name__,str(err)[:125])
