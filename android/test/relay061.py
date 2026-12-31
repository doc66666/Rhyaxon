"""Exercise the released NAT fixture through helper loss and recovery via test overlay."""
from pathlib import Path
import os,json,subprocess
src=Path('.local/crossnet/src').resolve()
lab=Path('.local/android-lab').resolve()
original=src/'cmd/rhyax/four_observers_mesh_test.go'
s=original.read_text('utf-8')
head='t.Log("authenticated desk RPC through a common node", hub.WANStatus().PeerBytes)'
tail='t.Log("same desk API reachable after helper removal")'
assert s.count(head)==s.count(tail)==1
s=s.replace(head,head+"""
    h.mu.Lock()
    savedPublic:=h.public
    h.mu.Unlock()
    route := func(phase string){
        for _,peer:=range snap(b).Peers{
            if peer.Node==id(a){
                t.Logf("phase=%s lastRoute=%s connected=%v recentHelper=%v peerBytes=%d peerCircuits=%d direct=%v",phase,peer.Route,peer.Connected,peer.LastHelper==mapKey(id(hub)),hub.WANStatus().PeerBytes,hub.WANStatus().PeerCircuits,b.HasDirectPath(id(a)))
            }
        }
    }
    route("before")
    payload,err:=json.Marshal(rhyax.DeviceInput{Key:"isolated-061-receipt",Text:"single submission"})
    mustPlan(t,err)
    receipt,err:=b.station.callDesk(ctx,id(a),deskRequest{Action:"send",Data:payload})
    mustPlan(t,err)
    if len(receipt.(json.RawMessage))<3{t.Fatal("no receipt")}
""").replace(tail,tail+"""
    route("fallback")
    relayed:=b.WANStatus().RelayStreams
    _,err=b.station.callDesk(ctx,id(a),deskRequest{Action:"schedule"})
    mustPlan(t,err)
    now:=b.WANStatus().RelayStreams
    t.Logf("fallback transport lighthouse streams=%d->%d direct=%v",relayed,now,b.HasDirectPath(id(a)))
    if now<=relayed || b.HasDirectPath(id(a)){t.Fatal("lighthouse fallback not established")}
    check:=func(){
        body,err:=b.station.callDesk(ctx,id(a),deskRequest{Action:"view"})
        mustPlan(t,err)
        var v struct{ View struct{ Messages []struct{ Text string } } }
        mustPlan(t,json.Unmarshal(body.(json.RawMessage),&v))
        n:=0
        for _,m:=range v.View.Messages {if m.Text=="single submission"{n++}}
        t.Logf("messageCopies=%d",n)
        if n!=1{t.Fatal("write missing or duplicated")}
    }
    check()
    h.mu.Lock()
    h.public=savedPublic
    h.mu.Unlock()
    if hub.Pin(id(b))!="" {mustPlan(t,hub.RevokePeer(id(b)))}
    // Only these disposable peers are re-enrolled after the revocation test.
    mustPlan(t,b.ClearRevocation(id(hub)))
    mustPlan(t,hub.ClearRevocation(id(b)))
    pairForProfile(t,hub.station,b.station)
    tick(func()bool{
        helper,release:=b.fileHelper(id(a))
        if release!=nil{release(false)}
        return helper==id(hub)
    })
    initial:=hub.WANStatus().PeerCircuits
    tick(func()bool{
        _,err:=b.station.callDesk(ctx,id(a),deskRequest{Action:"schedule"})
        return err==nil && hub.WANStatus().PeerCircuits>initial
    })
    check()
    route("restored")
    t.Log("single submit receipt confirmed before helper withdrawal, read after fallback and recovery")
""")
target=lab/'061-relay_test.go'
target.write_text(s,'utf-8')
overlay=lab/'061-relay.json'
overlay.write_text(json.dumps({"Replace":{str(original):str(target)}}),'utf-8')
env={k:v for k,v in os.environ.items() if not k.startswith(('RHY','OPENAI','DEEPSEEK'))}
raise SystemExit(subprocess.call(['go','test','-tags','mesh','-overlay',str(overlay),'-count=1','-v','-run','^TestFourObserverPaths$','./cmd/rhyax'],env=env,cwd=src))