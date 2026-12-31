//go:build mesh && client

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const linuxHelp = `潮生  RHYAXON  ▂▅█▆▃▁▃▆
  rhyaxon                 进入终端工作台，直接输入消息
  rhyaxon gui             打开桌面工作台
  setup · model           接入灯塔和子网 · 修改模型
  invite [renew|revoke]   查看、更新或撤销子网邀请
  members                 查看子网、灯塔和自有设备
  remove 设备名或ID        移除指定的自有设备
  switch · leave · retry  切换子网 · 退出或放弃入网 · 重试
  lighthouse              更换本机灯塔
  contacts [关键词]        我的联系人和同灯塔公开名片
  contact show 名称 | hide 展示或隐藏公开名片
  contact code 名称 | revoke 生成或撤销私下联系码
  contact add [名称或ID]   不填名称时，按提示输入联系码
  dm 联系人ID [消息]       查看最近私聊或发送消息
  attach 联系人ID 路径     私聊发送文件
  save 联系人ID 附件ID 路径 校验并保存收到的附件
  delegate 联系人ID 需求   发起普通委托
  jobs · accept|decline ID 查看委托 · 接收或拒绝
  joint [--project] 联系人ID,联系人ID 需求  联合计划或联合工程
  job ID                 查分工、补充、验收、版本、附件和站点
  job ID add 内容         补充要求，重发用 add --key=原编号 原文
  job ID pause|resume|stop|exit  暂停、继续、终止或退出分支
  job ID replace 原联系人ID 新联系人ID  更换协作者
  job ID next|fresh 需求  开始下一轮，继承或不继承
  job ID save 序号 路径   校验后导出文件，附件用 fetch 附件ID 路径
  job ID site [start|stop|open]  仅发起端可用的已验收静态站
  trust 联系人ID ask|allow 逐次或自动接收普通委托（消耗模型额度）
  status · network        设备概况 · 连接与拓扑
  chat 需求 · send 需求   等待回复 · 提交到后台
  history · results       最近对话 · 按任务查看成果路径
  coordinator [设备或local] 查看或更换默认司南
  project --backup=设备ID  指定工程备份，local 仅保存在本机，省略则自动选择
  plan · project · swarm   司南计划 · 工程协作 · 蜂群协作，命令后填写需求
  limit [数量]            后台 Axon 并行数，0 表示不限
  guide 计划ID/步骤ID 内容  运行中补充、修改排队要求或纠正失败
  redo|extend 计划ID/步骤ID 内容  从该步骤重做或延续分工
  tasks · flow [ID]       任务列表 · 步骤、凭据与本机交付路径
  pause|resume|cancel ID  暂停、继续或终止本机任务与计划
  guide ID 补充内容       给本机任务追加要求
  timers · answer ID 答复 定时任务 · 回应对话卡片
  workspace [路径]        查看或切换工作目录
  transfers · logs        传输进度 · 最近活动
  share 节点ID 文件路径    共享文件
  inbox 节点ID             查看对方共享的文件
  fetch 节点ID 文件ID 路径 保存共享文件，不覆盖已有文件
  start · serve · shutdown 启动后台 · 前台服务 · 停止服务
  start / serve 可加 --resume-committed=false，关闭自动接续。
  查询支持 --json。在工作台中命令前加 /，/q 退出并保留后台。
`

type activeTask struct{ ID, Request, Status, Goal string }
type timeline struct {
	Messages   []rhyax.Message
	Tasks      []activeTask
	Timers     []rhyax.Timer
	Deliveries []rhyax.Delivery
	Workspace  string
}

func (t *terminal) execute(args []string) error {
	op, rest := args[0], args[1:]
	raw := len(rest) > 0 && (rest[0] == "--json" || rest[0] == "-json")
	if raw {
		rest = rest[1:]
	}
	arg := strings.Join(rest, " ")
	switch op {
	case "tui":
		return t.loop()
	case "help":
		t.print("%s", linuxHelp)
		return nil
	case "model":
		return t.model()
	case "setup":
		return t.setup()
	case "members", "switch", "leave", "lighthouse", "remove", "retry":
		return t.membership(op, arg, raw)
	}
	var s consoleStatus
	if err := t.call("/api/console/status", nil, &s); err != nil {
		return err
	}
	if op == "status" {
		if raw {
			return json.NewEncoder(t.out).Encode(s)
		}
		if s.Setup {
			if st, e := t.enroll(setupRequest{Op: "status"}); e == nil {
				t.setupNotice(st)
			}
			t.print("  待配置 · 运行 rhyaxon setup\n")
			return nil
		}
		t.heading(terminalText(s.Name) + "   ·   " + s.Platform)
		capacity := fmt.Sprintf("%d 个空闲执行位", s.Free)
		if s.Unlimited {
			capacity = "Axon 并行不限"
		} else if s.Queueable {
			capacity = "执行位已满，可排队"
		}
		t.print("  %s\n  %d 核    %s    %d / %d 台保持连接\n", terminalText(s.Node), s.CPU, capacity, s.Connected, s.Paired)
		return nil
	}
	if s.Setup {
		if st, e := t.enroll(setupRequest{Op: "status"}); e == nil {
			t.setupNotice(st)
		}
		return errors.New("请先用 rhyaxon setup 完成入网，终端内使用 /setup")
	}
	switch op {
	case "joint", "job", "contacts", "contact", "dm", "attach", "save", "jobs", "trust", "delegate", "accept", "decline":
		return t.people(s.Node, op, arg, raw)
	case "invite":
		return t.invitation(arg)
	case "chat", "send":
		if arg == "" {
			return errors.New("请输入需求")
		}
		var r struct{ Request string }
		if err := t.call("/api/command", rhyax.Command{Op: "chat", Text: arg, Work: &rhyax.WorkOptions{}}, &r); err != nil {
			return err
		}
		if r.Request == "" {
			return errors.New("未收到消息编号，请检查 history")
		}
		if op == "send" {
			t.print("%s\n", terminalText(r.Request))
			return nil
		}
		return t.wait(r.Request)
	case "limit":
		if arg != "" {
			n, err := strconv.Atoi(arg)
			if err != nil || n < 0 {
				return errors.New("用法  limit [非负整数]，0 表示不限")
			}
			if err = t.call("/api/command", rhyax.Command{Op: "axonLimit", AxonLimit: &n}, nil); err != nil {
				return err
			}
		}
		var limits struct {
			AxonLimit int `json:"axonLimit"`
		}
		if err := t.call("/api/state", nil, &limits); err != nil {
			return err
		}
		if raw {
			return json.NewEncoder(t.out).Encode(limits)
		}
		if limits.AxonLimit == 0 {
			t.print("  Axon 并行不限\n")
		} else {
			t.print("  Axon 并行上限 %d，超出后排队\n", limits.AxonLimit)
		}
		return nil
	case "coordinator":
		return t.coordinator(arg, raw)
	case "plan", "project", "swarm":
		if arg == "" {
			return errors.New("请输入计划目标")
		}
		var id string
		key, goal, err := linuxRequestKey(arg)
		if err != nil {
			return err
		}
		q := planInput{Goal: goal, Discover: true, Swarm: op == "swarm", Project: op == "project"}
		if q.Project && strings.HasPrefix(goal, "--backup=") {
			backup, text, ok := strings.Cut(strings.TrimPrefix(goal, "--backup="), " ")
			q.Goal = strings.TrimSpace(text)
			if !ok || backup == "" || q.Goal == "" {
				return errors.New("用法  project --backup=设备ID或local 需求")
			}
			if backup == "local" {
				backup = s.Node
			}
			q.Backup = backup
		}
		if err := t.call("/api/station", map[string]any{"op": "plan", "id": key, "payload": q}, &id); err != nil {
			return fmt.Errorf("%w（如需重试同一请求，沿用 %s --key=%s 和原文）", err, op, key)
		}
		t.print("  已提交计划  %s\n", terminalText(id))
		return nil
	case "network", "transfers":
		return t.network(op, raw)
	case "share", "inbox", "fetch":
		return t.files(op, arg, raw)
	case "flow":
		return t.flow(arg, raw)
	case "tasks", "logs":
		var items []consoleItem
		if err := t.call("/api/console/"+op, nil, &items); err != nil {
			return err
		}
		if raw {
			return json.NewEncoder(t.out).Encode(items)
		}
		if len(items) == 0 {
			t.print("  暂无记录\n")
			return nil
		}
		for _, v := range items {
			t.print("  %s  %-8s  %s  %s\n", clockText(v.Updated), terminalText(v.ID), terminalText(v.Kind), terminalText(v.Phase))
		}
		return nil
	case "answer":
		id, answer, ok := strings.Cut(arg, " ")
		if !ok || answer == "" {
			return errors.New("用法  answer 消息编号 答复")
		}
		q := rhyax.Command{Op: "answer", Target: id, Text: answer}
		if answer == "否" {
			q.Confirm = "decline"
		}
		return t.call("/api/command", q, nil)
	case "workspace":
		if arg != "" {
			path, err := filepath.Abs(arg)
			if err != nil {
				return err
			}
			if err = t.call("/api/command", rhyax.Command{Op: "workspace", Text: path}, nil); err != nil {
				return err
			}
		}
	case "guide", "redo", "extend", "pause", "resume", "cancel", "timers", "results", "history":
	default:
		return errors.New("使用 /help 查看命令")
	}
	var st timeline
	if err := t.call("/api/state", nil, &st); err != nil {
		return err
	}
	switch op {
	case "workspace":
		t.print("  %s\n", terminalText(st.Workspace))
	case "guide", "redo", "extend", "pause", "resume", "cancel":
		id, text, _ := strings.Cut(arg, " ")
		edit := op == "guide" || op == "redo" || op == "extend"
		if (op == "redo" || op == "extend") && !strings.Contains(id, "/") {
			return errors.New("请填写 计划ID/步骤ID 和补充内容")
		}
		if id == "" || edit && text == "" {
			return errors.New("请使用任务列表中的编号，补充时请附上内容")
		}
		for _, a := range st.Tasks {
			if a.Request == id {
				q := rhyax.Command{Op: op, Target: a.ID, Request: a.Request}
				if op == "guide" {
					q.Op = "steer"
					q.Text = text
				}
				return t.call("/api/command", q, nil)
			}
		}
		planID, stepID, stepGiven := strings.Cut(id, "/")
		if !edit || stepGiven {
			var plans []planProgress
			if err := t.call("/api/station", map[string]string{"op": "plans"}, &plans); err != nil {
				return err
			}
			for _, p := range plans {
				if p.ID == planID {
					if edit {
						return t.editStep(p, stepID, op, text)
					}
					if stepGiven {
						return errors.New("暂停、恢复或终止请使用完整计划编号")
					}
					if op == "cancel" {
						op = "stop"
					}
					return t.call("/api/station", map[string]string{"op": op + "Plan", "id": id}, nil)
				}
			}
		}
		return errors.New("未找到可操作的任务，请刷新任务列表")
	case "history":
		if raw {
			return json.NewEncoder(t.out).Encode(st.Messages)
		}
		if len(st.Messages) == 0 {
			t.print("  暂无消息\n")
		}
		for _, m := range st.Messages[max(0, len(st.Messages)-12):] {
			t.message(m)
		}
	case "results":
		if raw {
			return json.NewEncoder(t.out).Encode(st.Deliveries)
		}
		if len(st.Deliveries) == 0 {
			t.print("  暂无交付文件\n")
		}
		groups := map[string][]string{}
		var order []string
		for _, f := range st.Deliveries {
			if _, ok := groups[f.Task]; !ok {
				order = append(order, f.Task)
			}
			path := f.Path
			if !filepath.IsAbs(path) {
				path = filepath.Join(st.Workspace, path)
			}
			groups[f.Task] = append(groups[f.Task], path)
		}
		for _, id := range order {
			t.heading(id)
			for _, p := range groups[id] {
				t.print("  └─ %s\n", terminalText(p))
			}
		}
	case "timers":
		if raw {
			return json.NewEncoder(t.out).Encode(st.Timers)
		}
		if len(st.Timers) == 0 {
			t.print("  暂无定时任务\n")
		}
		for _, v := range st.Timers {
			t.print("  %s  %s  %s  %s\n", terminalText(v.ID), clockText(v.Next), terminalText(v.When), terminalText(v.Goal))
		}
	}
	return nil
}

func clockText(ms int64) string { return time.UnixMilli(ms).Local().Format("01-02 15:04") }
func (t *terminal) message(m rhyax.Message) {
	t.print("\n  %s  %s  %s\n", clockText(m.At), terminalText(m.Role), terminalText(m.ID))
	if m.PlanID != "" {
		t.print("  %s · %s · %s · 任期 %d · 修订 %d\n", terminalText(m.PlanMode), terminalText(m.PlanID), terminalText(m.PlanPhase), m.PlanTerm, m.PlanRevision)
	}
	for _, line := range strings.Split(m.Text, "\n") {
		t.print("  %s\n", terminalText(line))
	}
	if m.Card != nil {
		if s := m.Card.Fields; s != nil {
			t.print("  %s  %s\n", terminalText(s.When), terminalText(s.Goal))
		}
		for _, v := range m.Card.Choices {
			t.print("  %s   %s\n", terminalText(v.Key), terminalText(v.Label))
		}
		t.print("  /answer %s 答复\n", terminalText(m.ID))
	}
}
func (t *terminal) wait(id string) error {
	if t.tty {
		t.print("  %s · 等待回复，退出终端后任务仍会继续\n", terminalText(id))
	}
	deadline := time.Now().Add(90 * time.Second)
	delay := 100 * time.Millisecond
	for {
		var s timeline
		if err := t.call("/api/state", nil, &s); err != nil {
			return err
		}
		for i := len(s.Messages) - 1; i >= 0; i-- {
			m := s.Messages[i]
			if m.Role == "assistant" && !m.Pending && (m.ReplyTo == id || m.Card != nil && m.Card.Source == id) {
				t.message(m)
				if m.Failed {
					return errors.New("本次请求未完成")
				}
				return nil
			}
		}
		for _, a := range s.Tasks {
			if a.Request == id && a.Status == "paused" {
				t.print("  任务 %s · %s  用 flow %s 查看进度\n", terminalText(id), terminalText(a.Status), terminalText(id))
				return nil
			}
		}
		if time.Now().After(deadline) {
			t.print("  %s 已提交，稍后用 history 查看回复\n", terminalText(id))
			return nil
		}
		time.Sleep(delay)
		delay = min(2*time.Second, delay*2)
	}
}

func (t *terminal) network(op string, raw bool) error {
	var n localNetwork
	if err := t.call("/api/station", map[string]string{"op": "network", "id": "visible"}, &n); err != nil {
		return err
	}
	if op == "transfers" {
		if raw {
			return json.NewEncoder(t.out).Encode(n.Transfers)
		}
		if len(n.Transfers) == 0 {
			t.print("  暂无传输记录\n")
		}
		for _, f := range n.Transfers {
			t.print("  %s · %s · %s  %d/%d B  %s\n", terminalText(f.Direction), terminalText(f.Peer), terminalText(f.Status), f.Bytes, f.Total, terminalText(f.Name))
		}
		return nil
	}
	if raw {
		return json.NewEncoder(t.out).Encode(n)
	}
	t.heading("网络   ·   已配对设备")
	if len(n.Peers) == 0 {
		t.print("  等待其他设备 · /invite 查看邀请\n")
	}
	for _, p := range n.Peers {
		dot := "○"
		if p.Connected {
			dot = "●"
		} else if p.Online {
			dot = "◐"
		}
		t.print("  %s  %s  %s\n     %s\n", dot, terminalText(p.DisplayName), connectionLabel(p), terminalText(p.Node))
		if note := routeComparison(p.Sample, time.Now().UnixMilli()); note != "" {
			t.print("     %s\n", note)
		}
	}
	t.printMap(n)
	return nil
}

func (t *terminal) flow(id string, raw bool) error {
	var data struct {
		Node  string        `json:"node"`
		Flows []c.Flow      `json:"flows"`
		Plans []desktopPlan `json:"plans"`
	}
	if err := t.call("/api/flows", nil, &data); err != nil {
		return err
	}
	if id != "" {
		data.Flows = slices.DeleteFunc(data.Flows, func(f c.Flow) bool { return id != f.TaskID })
		data.Plans = slices.DeleteFunc(data.Plans, func(p desktopPlan) bool { return id != p.ID })
	}
	if raw {
		return json.NewEncoder(t.out).Encode(data)
	}
	for _, f := range data.Flows {
		t.heading(f.TaskID + "  " + f.Phase)
		for _, s := range f.Steps {
			t.print("  ├─ %s  %s  %s\n", terminalText(s.StepID), terminalText(f.Workers[s.StepID]), terminalText(s.State))
		}
	}
	for _, p := range data.Plans {
		t.printPlan(p, data.Node, id != "")
	}
	if len(data.Flows)+len(data.Plans) == 0 {
		t.print("  暂无对应流程\n")
	}
	return nil
}

func (t *terminal) loop() error {
	if t.color {
		t.print("\033[38;5;152m")
	}
	t.print("\n  ▂▅█▇▄▁▃▆   RHYAXON   潮生\n  ▆▃▁▂▅█▆▃   TERMINAL  ────\n")
	if t.color {
		t.print("\033[0m")
	}
	var s consoleStatus
	if err := t.call("/api/console/status", nil, &s); err != nil {
		return err
	}
	if s.Setup {
		for {
			if err := t.setup(); err != nil {
				if errors.Is(err, io.EOF) {
					return err
				}
				t.print("  %s\n", terminalText(err.Error()))
				v, e := t.prompt("回车重试，q 退出", "", false)
				if v == "q" || e != nil {
					return e
				}
				continue
			}
			break
		}
	}
	if err := t.execute([]string{"status"}); err != nil {
		return err
	}
	t.print("\n  /tasks  任务   /network  子网   /results  成果\n  /members 成员  /switch 切网  /leave 退网\n  /contacts 联系人   /dm 私聊   /jobs 跨网协作\n  /history 对话  /help  命令      /q  离开\n")
	for {
		line, err := t.prompt("潮生", "", false)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if line == "" {
			continue
		}
		args := []string{"chat", line}
		if strings.HasPrefix(line, "/") {
			op, tail, _ := strings.Cut(line[1:], " ")
			if op == "q" || op == "quit" {
				return nil
			}
			if op == "tui" {
				continue
			}
			args = []string{op}
			if tail != "" {
				args = append(args, strings.TrimSpace(tail))
			}
		}
		if err := t.execute(args); err != nil {
			t.print("  %s\n", terminalText(err.Error()))
		}
	}
}
