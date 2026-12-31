"""Read only public handoff fields after the clients have exited. No state files in export."""
from pathlib import Path
import json,hashlib,zipfile
D=Path(__file__).resolve().parent
for n in ['stage','swap','handoff','clarify']:
 rec={}
 for t in 'ABC':
  j,=json.loads((D/n/t/'state.json.network/collaboration.json').read_bytes())['Jobs'].values()
  code=j['Reports'][1].get('Code') or {}
  rec[t]=dict(id=j['Spec']['ID'],phase=j['Phase'],notes=j.get('Notes'),authors=j.get('NoteBy'),checks=j['Build'].get('Checks'),moves=j['Build'].get('Moves'),starts=j['Build'].get('Starts'),seed=code.get('Seed'),tree=code.get('Tree'))
 # Keep a verifiable snapshot of the prior contributor's published files.
 with zipfile.ZipFile(D/n/'checkpoint.zip','w',compression=zipfile.ZIP_DEFLATED)as z:
  for name,h in sorted(rec['B']['tree'].items()):
   assert not Path(name).is_absolute() and '..' not in Path(name).parts
   b=(D/n/'B/state.json.network/engineering'/rec['B']['id']/h).read_bytes()
   assert hashlib.sha256(b).hexdigest()==h
   z.writestr(zipfile.ZipInfo(name),b)
 (D/n/'records.json').write_text(json.dumps(rec,indent=2,ensure_ascii=False),'utf8')
