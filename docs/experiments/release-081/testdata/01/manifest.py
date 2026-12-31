from pathlib import Path
import hashlib,re
base=Path(__file__).parent
def sha(f):return hashlib.sha256(f.read_bytes()).hexdigest()
files=set()
for pat in ('*.md','*.py','*.patch','*.log','*.html','*.json','tests.txt','suite*/*.txt','*/events.jsonl','*/*-map.json','*/*-ui.json','*/*.png','iteration-current.exe'):
 for f in base.glob(pat):
  if f.is_file() and f.name!='SHA256SUMS.txt' and not (f.parent==base and f.suffix=='.json' and f.name not in {'audit-results.json','results.json','graphs.json','go-results.json','checked.json'}): files.add(f)
lines=[sha(f)+'  '+f.relative_to(base).as_posix() for f in sorted(files)]
(base/'SHA256SUMS.txt').write_text('\n'.join(lines)+'\n',encoding='utf-8')
links=re.findall(r'\]\((.*?)\)',(base/'README.md').read_text(encoding='utf-8-sig'))+re.findall(r'(?:src|href)="(.*?)"',(base/'index.html').read_text(encoding='utf-8'))
assert not [f for f in links if not (base/f).exists()], [f for f in links if not (base/f).exists()]
print(len(lines),'hashes',len(links),'links valid')
