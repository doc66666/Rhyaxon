package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func (s *station) publishSteps(p planProgress) error {
	for id, d := range p.Deliveries {
		if d.Digest != "" && p.Applied[id] != 0 && p.Applied[id] == p.Required[id] {
			if err := s.engine.RecordStepFiles(p.ID, d.Folder, d.Files, d.Digest); err != nil {
				return fmt.Errorf("发布交付文件: %w", err)
			}
		}
	}
	return nil
}
func (s *station) readStepBundle(ctx context.Context, node string, share *bridge.Share) ([]byte, error) {
	if share == nil || !share.Project || !share.Branch || share.Kind != "file" || share.Peer != s.host.Node || share.Artifact == nil || share.Artifact.Bytes <= 0 || share.Artifact.Bytes > workspace.MaxBundle {
		return nil, errSource
	}
	peer, ok := s.link.Identity(node)
	if !ok || peer.Node != node || peer.Subject != s.host.Owner {
		return nil, c.ErrDenied
	}
	receipt, err := s.host.Receive(ctx, s.link, peer, *share)
	if err != nil {
		return nil, err
	}
	peer.TaskID = receipt.TaskID
	file, err := s.host.Inbox.OpenCommitted(ctx, peer, receipt.Operation)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, workspace.MaxBundle+1))
	if err != nil || int64(len(raw)) != share.Artifact.Bytes {
		return nil, errSource
	}
	return raw, nil
}

// Only current, accepted revisions are evidence for a decision. Worker
// paths aren't portable and stale receipts must not justify completion.
func (p planProgress) currentDeliveries() map[string]bridge.Delivery {
	current := map[string]bridge.Delivery{}
	for id, d := range p.Deliveries {
		if p.Applied[id] != 0 && p.Applied[id] == p.Required[id] {
			d.Folder = ""
			current[id] = d
		}
	}
	return current
}

// The coordinator keeps the verified files, never a path on a worker.
// Only explicit dependencies get a receiver-bound ticket.
func (s *station) sendDependencies(ctx context.Context, v *voyage, node string, st c.PlanStep, w *bridge.TextWork) error {
	w.Delivery = st.Delivery
	v.mu.Lock()
	var inputs = map[string]bridge.Delivery{}
	for key, d := range v.upstream {
		inputs[key] = d
	}
	for _, id := range st.Depends {
		if d := v.view.Deliveries[id]; d.Digest != "" && v.view.Applied[id] == v.view.Required[id] {
			inputs[id] = d
		}
	}
	// A revision starts in a fresh directory with only this step's own
	// previously accepted files. The empty import key means the new cwd.
	if d := v.view.Deliveries[st.ID]; st.Delivery == "files" && w.Feedback != "" && d.Kind == "files" && d.Digest != "" && v.view.Applied[st.ID] == 0 {
		inputs[""] = d
	}
	v.mu.Unlock()
	for id, d := range inputs {
		data, err := s.engine.ReadStepFiles(d.Folder, d.Files, d.Digest)
		if err != nil {
			// An absent or modified old version is not a required dependency.
			if id == "" {
				continue
			}
			return err
		}
		h := bridge.Handoff{Digest: d.Digest}
		if node == s.host.Node {
			h.Local = d.Folder
			h.Names = d.Files
		} else {
			file, err := s.host.ShareBranch(ctx, node, data)
			if err != nil {
				return err
			}
			h.Ticket = &file
		}
		if w.Handoffs == nil {
			w.Handoffs = map[string]bridge.Handoff{}
		}
		w.Handoffs[id] = h
	}
	return nil
}
func (s *station) prepareStep(ctx context.Context, peer string, w bridge.TextWork) (*rhyax.StepRun, error) {
	if w.Proof == nil || !s.engine.CanRunSteps() {
		return nil, c.ErrDenied
	}
	run, err := s.engine.NewStepRun(w.Delivery)
	if err != nil {
		return nil, err
	}
	// Only the executing station can identify its local environment.
	device := s.localResources()
	run.Node, run.DisplayName = device.Node, device.DisplayName
	for id, h := range w.Handoffs {
		var data []byte
		if peer == s.host.Node {
			data, err = s.engine.ReadStepFiles(h.Local, h.Names, h.Digest)
		} else {
			data, err = s.readStepBundle(ctx, peer, h.Ticket)
		}
		if err == nil {
			err = run.Import(id, data, h.Digest)
		}
		if err != nil {
			run.Space.Close()
			return nil, fmt.Errorf("依赖 %s 接收失败: %w", id, err)
		}
	}
	return run, nil
}
func (s *station) startNativeStep(ctx context.Context, lane *rhyax.PlanLane, peer string, work bridge.TextWork, tools *rhyax.DelegatedTools, policy, body string, finish func(string, *bridge.Share, error)) {
	fail := func(err error) { finish("BLOCKED: "+workspace.Redact(err.Error()), nil, nil) }
	run, err := s.prepareStep(ctx, peer, work)
	if err != nil {
		fail(err)
		return
	}
	defer run.Space.Close()
	if tools == nil {
		tools = &rhyax.DelegatedTools{}
	}
	if work.Swarm != nil && work.Swarm.Kind == "worker" && work.Swarm.Discover && managedOwner(s.host.Owner) && validManagedNode(peer, s.host.Owner) && (s.host.Node == peer || s.planPin(peer) != "") {
		tools.External = append(tools.External, s.readOnlyTaskLookup())
	}
	tools.Run = run
	tools.BeforeTool = work.BeforeTool
	ch, err := lane.StartDelegated(ctx, policy, body, nil, tools)
	if err != nil {
		finish("", nil, err)
		return
	}
	r := <-ch
	if r.Err != nil {
		finish("", nil, r.Err)
		return
	}
	if strings.HasPrefix(r.Text, "BLOCKED:") {
		finish(r.Text, nil, nil)
		return
	}
	report, err := run.Report(r.Text)
	if err != nil {
		fail(err)
		return
	}
	if report.Status == "blocked" {
		fail(errors.New(report.Result))
		return
	}
	proof := work.Proof
	proof.Kind = work.Delivery
	proof.Checks = run.Checks
	var ticket *bridge.Share
	// Attachment transfer is not permission to repeat a successful action.
	// A required file step must still prove the entire delivery.
	note := func(message string) {
		if work.Delivery == "swarm" {
			var obj map[string]any
			if json.Unmarshal([]byte(report.Result), &obj) == nil && obj != nil {
				obj["text"] = fmt.Sprint(obj["text"]) + "\n" + message
				b, _ := json.Marshal(obj)
				report.Result = string(b)
			}
		} else {
			report.Result += "\n" + message
		}
	}
	attachmentFailure := func(err error) {
		if work.Delivery != "action" || len(proof.Checks) == 0 {
			fail(err)
			return
		}
		proof.Digest, proof.Files, proof.Folder = "", nil, ""
		note("执行已完成，附件未交付：" + workspace.Redact(err.Error()))
		finish(report.Result, nil, nil)
	}
	if len(report.Files) > 0 {
		files, omitted, err := run.CollectDelivery(report.Files)
		if len(omitted) > 0 {
			note(fmt.Sprintf("未附加 %d 个非项目文件或无效条目。", len(omitted)))
		}
		if err == nil && len(files) == 0 && len(omitted) > 0 {
			finish(report.Result, nil, nil)
			return
		}
		if err != nil {
			attachmentFailure(err)
			return
		}
		data, digest, err := files.Pack()
		if err != nil {
			attachmentFailure(err)
			return
		}
		proof.Digest, proof.Files = digest, files.Names()
		if peer == s.host.Node {
			proof.Folder = run.Space.Path()
		} else {
			f, err := s.host.ShareBranch(ctx, peer, data)
			if err != nil {
				attachmentFailure(err)
				return
			}
			ticket = &f
			if validDeskPlanID(work.OriginTask) && validManagedNode(peer, s.host.Owner) {
				if err := s.engine.RememberStepOrigin(work.OriginTask, run.Space.Path(), digest); err != nil {
					note("本机未能登记原件，接收同步时将重新核验副本。")
				}
			}
		}
	}
	finish(report.Result, ticket, nil)
}

func (s *station) acceptStepDelivery(ctx context.Context, node, kind string, info bridge.WorkResult) (bridge.Delivery, error) {
	d := info.Proof
	if d == nil || d.Kind != kind {
		return bridge.Delivery{}, workerBlock{"节点未返回本步执行凭据，需同步支持执行交付的客户端"}
	}
	if (kind == "action" || kind == "verify") && len(d.Checks) == 0 {
		return *d, workerBlock{"缺少执行或验收记录"}
	}
	if d.Digest == "" {
		if kind == "files" || info.Output != nil || len(d.Files) > 0 || d.Folder != "" {
			return *d, workerBlock{"未收到本步文件"}
		}
		return *d, nil
	}
	if node == s.host.Node {
		_, err := s.engine.ReadStepFiles(d.Folder, d.Files, d.Digest)
		return *d, err
	}
	raw, err := s.readStepBundle(ctx, node, info.Output)
	if err != nil {
		return *d, fmt.Errorf("%w: %v", errSource, err)
	}
	run, err := s.engine.NewStepRun(kind)
	if err != nil {
		return *d, err
	}
	defer run.Space.Close()
	if err = run.Import("", raw, d.Digest); err != nil {
		return *d, err
	}
	d.Folder = run.Space.Path()
	var files rhyax.StepFiles
	if err = json.Unmarshal(raw, &files); err != nil {
		return *d, err
	}
	d.Files = files.Names()
	return *d, nil
}
