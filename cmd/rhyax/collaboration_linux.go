//go:build mesh && client

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// A transport timeout is not a rejection. Allow the user to submit the same
// request identity again without creating a second task or amendment.
func linuxRequestKey(input string) (string, string, error) {
	text := strings.TrimSpace(input)
	key := uuid.NewString()
	if strings.HasPrefix(text, "--key=") {
		var ok bool
		key, text, ok = strings.Cut(strings.TrimPrefix(text, "--key="), " ")
		if !ok || !changeIDPattern.MatchString(key) {
			return "", "", errors.New("请保留原请求编号和原文")
		}
		text = strings.TrimSpace(text)
	}
	if text == "" {
		return "", "", errors.New("请输入内容")
	}
	return key, text, nil
}

func (t *terminal) coopAction(op, id string, q coopCommand, out any) error {
	return t.call("/api/station", map[string]any{"op": "coop." + op, "id": id, "payload": q}, out)
}

func (t *terminal) launchJoint(state linuxCoop, arg string) error {
	project := strings.HasPrefix(arg, "--project ")
	arg = strings.TrimSpace(strings.TrimPrefix(arg, "--project "))
	keys, goal, _ := strings.Cut(arg, " ")
	goal = strings.TrimSpace(goal)
	if keys == "" || goal == "" {
		return errors.New("用法  joint [--project] 联系人ID,联系人ID 需求")
	}
	q := coopCommand{Mode: "joint", Project: project, Goal: goal}
	for _, key := range strings.Split(strings.ReplaceAll(keys, "，", ","), ",") {
		// A full contact node ID or unambiguous suffix, plus optional :role.
		who, role, _ := strings.Cut(key, ":")
		var eligible []linuxPerson
		for _, p := range state.Peers {
			eligible = append(eligible, linuxPerson{Node: p.Peer})
		}
		i, err := personIndex(eligible, who)
		if err != nil {
			return err
		}
		q.Parties = append(q.Parties, coopParty{Peer: eligible[i].Node, Role: role})
	}
	return t.startJoint(q)
}

func (t *terminal) startJoint(q coopCommand) error {
	var id string
	if err := t.coopAction("start", "", q, &id); err != nil {
		return err
	}
	t.print("  %s\n", terminalText(id))
	return nil
}

func (t *terminal) collaboration(state linuxCoop, op, arg string, raw bool) error {
	if op == "joint" {
		return t.launchJoint(state, arg)
	}
	id, tail, _ := strings.Cut(arg, " ")
	j := state.Jobs[id]
	if j == nil || id == "" || j.Spec.ID != id {
		return errors.New("请通过 jobs 核对任务编号")
	}
	action, text, _ := strings.Cut(strings.TrimSpace(tail), " ")
	text = strings.TrimSpace(text)
	owner := j.Spec.Origin == state.Self
	var q coopCommand
	switch action {
	case "":
		if raw {
			return json.NewEncoder(t.out).Encode(j)
		}
		t.showJob(j, state.Self)
		return nil
	case "site":
		return t.localSite(state.Self, j, text)
	case "next", "fresh":
		if !owner || !j.terminal() || text == "" {
			return errors.New("请由发起人在本轮结束后填写下一轮需求")
		}
		q = coopCommand{Previous: id, Mode: j.Spec.Mode, Project: j.Spec.Project, Goal: text, Inherit: action == "next"}
		for _, party := range j.Spec.Parties {
			next := coopParty{Peer: party.Peer}
			for _, r := range j.Requested {
				if r.Peer == next.Peer {
					next.Role, next.Preference = r.Role, r.Preference
				}
			}
			q.Parties = append(q.Parties, next)
		}
		return t.startJoint(q)
	case "replace":
		old, next, _ := strings.Cut(text, " ")
		if !owner || old == "" || next == "" {
			return errors.New("请由发起人填写原协作者和接手方的完整 ID")
		}
		q.Text = old
		q.Parties = []coopParty{{Peer: strings.TrimSpace(next)}}
	case "save", "fetch":
		key, path, _ := strings.Cut(text, " ")
		if key == "" || strings.TrimSpace(path) == "" {
			return errors.New("请填写文件序号或附件 ID 和本地保存路径")
		}
		all := slices.Concat(j.Files, j.Versions)
		if action == "save" {
			index, err := strconv.Atoi(key)
			if err != nil || index < 1 || index > len(all) {
				return errors.New("请通过 job 查看当前文件序号")
			}
			return t.saveJobFile(id, all[index-1], path)
		}
		for _, a := range j.Attachments {
			if a.Share.ID != key || a.Share.Artifact == nil {
				continue
			}
			var name string
			if err := t.coopAction("fetch", id, coopCommand{Text: key}, &name); err != nil {
				return err
			}
			return t.saveJobFile(id, coopFile{Name: name, Hash: a.Share.Artifact.SHA256, Size: int(a.Share.Artifact.Bytes)}, path)
		}
		return errors.New("请通过 job 核对本任务的附件 ID")
	case "add":
		key, body, err := linuxRequestKey(text)
		if err != nil {
			return err
		}
		q.ChangeID, q.Text = key, body
		if err = t.coopAction(action, id, q, nil); err != nil {
			return fmt.Errorf("%w（如需重试，沿用 job %s add --key=%s 和原文）", err, terminalText(id), key)
		}
		t.print("  已提交补充  %s\n", key)
		return nil
	case "pause", "resume", "stop", "exit":
		if text != "" || (action == "exit") == owner {
			return errors.New("发起人可暂停、继续或终止任务，协作者用 exit 退出自己的分支")
		}
	default:
		return errors.New("未知协作操作，请用 help 查看命令")
	}
	if err := t.coopAction(action, id, q, nil); err != nil {
		return err
	}
	t.print("  已提交  %s · %s\n", terminalText(id), action)
	return nil
}

func (t *terminal) saveJobFile(id string, f coopFile, path string) error {
	params := url.Values{"id": {id}, "name": {f.Name}}
	res, err := t.http.Get("http://localhost/api/delivery?" + params.Encode())
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("交付文件尚未就绪或校验失败")
	}
	return t.storeDownload(path, res.Body, int64(f.Size), f.Hash)
}

func currentWebsite(self string, j *coopJob) bool {
	return j != nil && self != "" && self == j.Spec.Origin && j.Phase == "done" && j.Build != nil && j.Build.Web != nil
}

func (t *terminal) localSite(self string, j *coopJob, action string) error {
	if !currentWebsite(self, j) {
		return errors.New("仅发起端可操作已通过验收的本机站点")
	}
	switch action {
	case "start", "stop":
		if err := t.coopAction("site", j.Spec.ID, coopCommand{Text: action}, nil); err != nil {
			return err
		}
		var latest linuxCoop
		if err := t.coopAction("list", "", coopCommand{}, &latest); err != nil {
			return err
		}
		j = latest.Jobs[j.Spec.ID]
		if latest.Self != self || !currentWebsite(self, j) {
			return errors.New("任务或身份已变化，请重新查看")
		}
		if (action == "start") != (j.Build.WebURL != "") {
			return errors.New("站点状态尚未更新，请重新查看")
		}
	case "open", "":
	default:
		return errors.New("用法  job ID site [start|stop|open]")
	}
	addr := j.Build.WebURL
	if addr == "" {
		if action == "open" {
			return errors.New("请先启动本机站点")
		}
		t.print("  本机网站未运行 · job %s site start\n", terminalText(j.Spec.ID))
		return nil
	}
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Port() == "" {
		return errors.New("未获得有效的本机站点地址")
	}
	t.print("  本机网站  %s\n", terminalText(addr))
	if action == "open" {
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("当前会话没有图形桌面，地址仅在本机可用")
		}
		return exec.Command("gio", "open", addr).Run()
	}
	return nil
}

func (t *terminal) showJob(j *coopJob, self string) {
	t.heading(fmt.Sprintf("%s · 第 %d 轮 · %s", j.Spec.ID, j.Spec.Round, j.Phase))
	t.print("  %s\n  发起端  %s\n", terminalText(j.Spec.Goal), terminalText(j.Spec.Origin))
	if j.Paused {
		t.print("  已暂停\n")
	}
	for i, p := range j.Spec.Parties {
		phase := ""
		if i < len(j.PeerStates) {
			phase = j.PeerStates[i]
		}
		if i < len(j.Reports) && j.Reports[i].State != "" {
			phase = j.Reports[i].State
		}
		t.print("  %s   %s   %s\n", terminalText(p.Peer), terminalText(phase), terminalText(p.Role))
		if i < len(j.Reports) && j.Reports[i].Reason != "" {
			t.print("    %s\n", terminalText(j.Reports[i].Reason))
		}
	}
	for i, n := range j.Notes {
		author := j.NoteBy[i]
		if author == "" {
			author = j.Spec.Origin
		}
		t.print("  补充 %d · %s   %s\n", i+1, terminalText(author), terminalText(n))
	}
	for _, s := range []string{j.Reason, j.Answer} {
		if s != "" {
			for _, line := range strings.Split(s, "\n") {
				t.print("  %s\n", terminalText(line))
			}
		}
	}
	if j.Build != nil {
		for _, s := range j.Build.Checks {
			t.print("  验收  %s\n", terminalText(s))
		}
		if self == j.Spec.Origin && j.Build.Folder != "" {
			t.print("  工程目录  %s\n", terminalText(j.Build.Folder))
		}
	}
	for i, f := range slices.Concat(j.Files, j.Versions) {
		kind := "交付"
		if i >= len(j.Files) {
			kind = "历史版本"
		}
		t.print("  %d · %s   %s   %d B   %s\n", i+1, kind, terminalText(f.Name), f.Size, terminalText(f.Hash))
	}
	for _, a := range j.Attachments {
		t.print("  附件  %s   %s\n", terminalText(a.Share.ID), terminalText(a.Name))
	}
	for _, s := range j.HandoffNames {
		t.print("  继承  %s\n", terminalText(s))
	}
	if currentWebsite(self, j) {
		if err := t.localSite(self, j, ""); err != nil {
			t.print("  %s\n", terminalText(err.Error()))
		}
	}
}
