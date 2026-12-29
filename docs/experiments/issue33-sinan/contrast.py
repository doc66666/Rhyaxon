from pathlib import Path
import sys,json
root=Path.cwd()
lab=Path(__file__).resolve().parent
test=root/'cmd/rhyax/issue33_live_mesh_test.go'
# Observers only. The pre-fix executor did not have userRequest. Keep
# measuring it in both arms, without failing on that historical difference.
src=test.read_text(encoding='utf8')
assert src.count('if rawOriginal != stored.Goal {')==1
src=src.replace('if rawOriginal != stored.Goal {','if false && rawOriginal != stored.Goal {')
src=src.replace('if st.Relayed {','if v.session.Relayed() {')
fixture=lab/'contrast.go'
fixture.write_text(src,encoding='utf8')
for arm in ['before','after']:
    overlay={str(test):str(fixture)}
    for item in (lab/'files.txt').read_text(encoding='utf8').split():
        if arm=='before':
            path=lab/'baseline'/item
            assert path.is_file()
            overlay[str(root/item)]=str(path)
    for t in ['cmd/rhyax/plan_handoff_mesh_test.go','internal/bridge/evidence_edge_test.go','internal/mesh/outbound_observation_test.go']:
        if (root/t).is_file():overlay[str(root/t)]=''
    public='internal/mesh/public.go'
    raw=Path(overlay.get(str(root/public),str(root/public))).read_text(encoding='utf8')
    instrument=(lab/'public33.go').read_text(encoding='utf8')
    assert raw.count('&quic.Transport{Conn: sock}')==1
    raw=raw.replace('&quic.Transport{Conn: sock}', '&quic.Transport{Conn: loss33(sock)}')+'\n'+instrument[instrument.index('// Test binary only.'):]
    replacement=lab/(arm+'public.go')
    replacement.write_text(raw,encoding='utf8')
    overlay[str(root/public)]=str(replacement)
    (lab/(arm+'.json')).write_text(json.dumps({'Replace':overlay}),encoding='utf8')
