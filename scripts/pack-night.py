"""Build four internal role kits. No controller, credentials other than lightAccess, or grading fixtures."""
from pathlib import Path
import hashlib
import json
import os
import re
import subprocess
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[1]
LAB = ROOT / "lab" / "night"
OUT = ROOT / ".local" / "tonight"
CAM = {
    "A": ("主工作台", "统筹学习任务，汇总实验勘误与集成项目", ["学习统筹", "报告整理"]),
    "B": ("课程资料", "TCP 课件 N2 的 P8，实验 07 现行讲义 G2。也可承担数据导入工作", ["TCP", "课件", "G2", "CSV"]),
    "C": ("代码与复核", "旧笔记与实验 07 归档讲义 G1，程序逻辑与调试", ["归档", "G1", "开发"]),
    "D": ("数据分析", "实验 07 实验记录表 S1 到 S6，统计计算与回放", ["实验记录", "统计", "数据分析"]),
}
PEER = {"C": ("乙的学习桌", "网络课程答疑与条件核对", ["答疑"]), "D": ("丙的学习桌", "讲义勘误与小组交接", ["复核"])}
BASE = {"Start.ps1","Start.cmd","INTERNAL-ONLY.txt","lighthouse.json","rhyaxon.exe"}

def hashed(data):
    return hashlib.sha256(data).hexdigest()

def win(s, bom=False):
    return (s.replace('\r\n','\n').strip('\ufeff').rstrip()+'\n').replace('\n','\r\n').encode('utf-8-sig' if bom else 'ascii')

def read(name):
    return (ROOT / "scripts" / name).read_text(encoding="utf-8-sig")

def lesson(role, stage):
    folder = LAB / 'learning' / role / stage
    inputs = sorted(folder.iterdir())
    if not inputs or any(f.is_symlink() or not f.is_file() or f.suffix not in ('.md','.csv') for f in inputs):
        raise ValueError('unexpected input in '+str(folder))
    name, description, tags = (PEER if stage=='peers' and role in PEER else CAM)[role]
    group = 'night-'+stage+'-'+role.lower()
    manifest = dict(collection=group,current="r1",guides={"r1":"course.md"})
    draft = dict(name=role+' · '+name,role=name,description=description,tags=tags,material=group+'.r1')
    material = '\n\n'.join((('# '+f.stem+'\n\n') if f.suffix=='.csv' else '')+f.read_text(encoding="utf-8-sig").strip() for f in inputs)+'\n'
    files = {"course.md":material,"guides.json":json.dumps(manifest,ensure_ascii=False),"profile.json":json.dumps(draft,ensure_ascii=False)}
    return {'Lab/'+stage+'/'+n:v.encode('utf8') for n,v in files.items()}

def entry(script="Launch.ps1", args=""):
    template = read("night-launch.cmd")
    assert template.count('".\\Launch.ps1"') == 1
    return win(template.replace('".\\Launch.ps1"', ('".\\'+script+'" '+args).rstrip()))

def launchers():
    # Never mix a new native runtime's flags into the small, script-only update.
    return {"Rhyaxon.cmd":entry(), "打开工作台.cmd":entry(args="-OpenDesk"),
            "Launch.ps1":win(read("night-launch.ps1"),True),
            "Local.ps1":win(read("night-local.ps1"),True),
            "1-Campus.cmd":entry(args="-OpenDesk"),
            "2-Classmates.cmd":entry("Start.ps1","-Scene peers"),
            "3-Prepare.cmd":entry("Local.ps1").replace(b'if not "%result%"=="0" pause',b'pause')}

def desktop_files():
    return {**launchers(), 'rhyaxon.exe':(ROOT/'.local/clients/windows-amd64/rhyaxon.exe').read_bytes(),
            'Start.ps1':win(read('windows-lab.ps1'),True)}

def write_kit(dest, files):
    dest.parent.mkdir(parents=True, exist_ok=True)
    temp=dest.with_suffix('.zip.part')
    with zipfile.ZipFile(temp,'w',zipfile.ZIP_DEFLATED,compresslevel=5) as z:
        for name,data in sorted(files.items()):
            z.writestr(name,data)
    with zipfile.ZipFile(temp) as z:
        assert not z.testzip() and set(z.namelist())==set(files)
        for name in z.namelist():
            if name.endswith(".cmd"):
                assert b'-ExecutionPolicy Bypass -File' in z.read(name),name
            if name.endswith(".ps1"):
                assert z.read(name).startswith(b'\xef\xbb\xbf'),name
    os.replace(temp,dest)
    print(hashed(dest.read_bytes()),dest)

def update():
    """Common patch, usable over all four assigned kits. Never include a profile or a light key."""
    share=OUT/'Share'
    write_kit(share/'Rhyaxon-Quick.zip', launchers())
    files=desktop_files()
    files['SHA256SUMS.txt']=''.join(hashed(b)+'  '+n+'\r\n' for n,b in sorted(files.items())).encode("utf8")
    # A launcher-only change must also change the update identifier.
    dest=share/('Rhyaxon-Desk-'+hashed(files['SHA256SUMS.txt'])[:10]+'.zip')
    write_kit(dest,files)
    latest=share/'Rhyaxon-Update.zip'
    tmp=latest.with_suffix('.zip.part')
    tmp.write_bytes(dest.read_bytes())
    os.replace(tmp, latest)

def stage_public():
    # Only generated public files may enter the installer worktree. Never copy a role ZIP.
    target=ROOT/'.local/windows-lab-public'
    if not (target/'.git').exists() or subprocess.check_output(
            ['git','branch','--show-current'],cwd=target,text=True).strip()!='windows-lab':
        raise ValueError('expected the dedicated windows-lab checkout')
    expected=desktop_files()
    with zipfile.ZipFile(OUT/'Share/Rhyaxon-Update.zip') as z:
        assert set(z.namelist()) == set(expected)|{'SHA256SUMS.txt'}
        files={p:z.read(p) for p in expected}
        assert files==expected
    quick=OUT/'Share/Rhyaxon-Quick.zip'
    with zipfile.ZipFile(quick) as z:
        assert {p:z.read(p) for p in z.namelist()} == launchers()
    files[quick.name]=quick.read_bytes()
    files['SHA256SUMS.txt']=''.join(hashed(b)+'  '+n+'\r\n' for n,b in sorted(files.items())).encode('utf8')
    for name,data in files.items():
        (target/name).write_bytes(data)

def build():
    env = {k:v for k,v in os.environ.items() if k.upper() != 'PSMODULEPATH'}
    subprocess.run(["powershell.exe","-NoProfile","-ExecutionPolicy","Bypass","-File",str(ROOT/'scripts/package-windows-lab.ps1')],cwd=ROOT,check=True,env=env)
    with zipfile.ZipFile(OUT/'Rhyaxon-Windows-x64.zip') as base:
        assert set(base.namelist())==BASE
        files = {key:base.read(key) for key in BASE if key!='Start.cmd'}
    assert b'-Scene' in files['Start.ps1'] or b'$Scene' in files['Start.ps1']
    docs = (ROOT/'docs/night-operator.md').read_text(encoding="utf8")
    files["INTERNAL-ONLY.txt"] = win(docs,True)
    files.update(desktop_files())
    sums=[]
    for role in 'ABCD':
        current = dict(files)
        current['Lab/role.txt']=role.encode()
        for stage in ('campus','peers'):
            current.update(lesson(role,stage))
        dst=OUT/('Rhyaxon-'+role+'-x64.zip')
        assert not any(re.search(r'answer|organizer|private|controller|\.key$|\.pem$',p,re.I) for p in current)
        write_kit(dst,current)
        sums.append(hashed(dst.read_bytes())+'  '+dst.name)
    (OUT/'SHA256-roles.txt').write_text('\n'.join(sums)+'\n',encoding='ascii')
    print('\n'.join(sums))
if __name__=='__main__':
    if sys.argv[1:]==['--update']:
        update()
    elif sys.argv[1:]==['--public']:
        stage_public()
    elif len(sys.argv)==1:
        build()
        update()
    else:
        raise SystemExit('pack-night.py [--update|--public]')
