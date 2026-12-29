//go:build mesh && client

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

type terminal struct {
	*localClient
	input      *os.File
	lines      *bufio.Reader
	out        io.Writer
	tty, color bool
}

func newTerminal(c *localClient, in *os.File, out *os.File) *terminal {
	tty := term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd()))
	_, plain := os.LookupEnv("NO_COLOR")
	return &terminal{c, in, bufio.NewReader(in), out, tty, tty && !plain && os.Getenv("TERM") != "dumb"}
}
func (t *terminal) print(format string, a ...any) { fmt.Fprintf(t.out, format, a...) }
func (t *terminal) heading(name string) {
	if t.color {
		t.print("\033[1;38;5;159m")
	}
	t.print("\n  ▰  %s\n", terminalText(name))
	if t.color {
		t.print("\033[0m")
	}
}
func (t *terminal) prompt(label, def string, private bool) (string, error) {
	if def != "" {
		label += " [" + terminalText(def) + "]"
	}
	t.print("  %s  › ", label)
	if private && term.IsTerminal(int(t.input.Fd())) {
		b, err := term.ReadPassword(int(t.input.Fd()))
		t.print("\n")
		defer clear(b)
		return strings.TrimSpace(string(b)), err
	}
	s, err := t.lines.ReadString('\n')
	if err != nil && len(s) == 0 {
		return "", err
	}
	if s = strings.TrimSpace(s); s == "" {
		s = def
	}
	return s, nil
}

type enrollment struct {
	memberView
	Profile, Offer string
	Waiting        bool
	Expires        time.Time
	Draft          profileDraft
}

func (t *terminal) enroll(req setupRequest) (enrollment, error) {
	var s enrollment
	err := t.call("/api/setup", req, &s)
	return s, err
}
func (t *terminal) model() error {
	t.heading("模型服务   1  DeepSeek    2  OpenAI    3  兼容接口")
	preset, err := t.prompt("选择服务", "1", false)
	if err != nil {
		return err
	}
	base, name, protocol := "https://api.deepseek.com", "deepseek-flash", "chat"
	switch preset {
	case "1":
	case "2":
		base, name, protocol = "https://api.openai.com/v1", "gpt-6.2-sol", "responses"
	case "3":
		if base, err = t.prompt("API 根地址", "", false); err != nil {
			return err
		}
		if protocol, err = t.prompt("协议 chat / responses", "chat", false); err != nil {
			return err
		}
		name = ""
	default:
		return errors.New("请选择 1、2 或 3")
	}
	if name, err = t.prompt("模型名", name, false); err != nil {
		return err
	}
	key, err := t.prompt("API 密钥（隐藏输入，本地服务可留空）", "", true)
	if err != nil {
		return err
	}
	save, err := t.prompt("为当前账户在本机加密保存？Y/n", "Y", false)
	if err != nil {
		return err
	}
	return t.call("/api/local-model", map[string]any{"action": "apply", "base": base, "protocol": protocol, "name": name, "key": key, "effort": "high", "save": strings.EqualFold(save, "y")}, nil)
}
func (t *terminal) setup() error {
	s, err := t.enroll(setupRequest{Op: "status"})
	if err != nil {
		return err
	}
	t.setupNotice(s)
	if s.Address == "" {
		t.heading("01   灯塔与模型")
		address, e := t.prompt("灯塔 IP（非默认端口请带端口号）", "", false)
		if e != nil {
			return e
		}
		code, e := t.prompt("灯塔邀请码 LH1-…（隐藏输入）", "", true)
		if e != nil {
			return e
		}
		if s, err = t.enroll(setupRequest{Op: "register", Address: address, Code: code}); err != nil {
			return err
		}
	}
	if !s.Configured {
		var p struct{ Config providerConfig }
		if err = t.call("/api/local-model", map[string]string{"action": "status"}, &p); err != nil {
			return err
		}
		if p.Config.Name == "" {
			if err = t.model(); err != nil {
				return err
			}
		}
		if s, err = t.enroll(setupRequest{Op: "status"}); err != nil {
			return err
		}
	}
	if s.Done {
		t.print("  已入网  %s · %s\n", terminalText(s.Network), terminalText(s.Device))
		return nil
	}
	resumingJoin := s.Mode == "join"
	if s.Network == "" {
		t.heading("02   子网")
		choice := "1"
		if s.Mode != "upgrade" {
			choice, err = t.prompt("1 创建子网   2 加入已有子网", "1", false)
			if err != nil {
				return err
			}
		}
		var q setupRequest
		switch choice {
		case "1":
			q.Op = "create"
			q.Name, err = t.prompt("子网名称", "", false)
		case "2":
			q.Op = "join"
			q.Code, err = t.prompt("子网邀请码 NET1-…（隐藏输入）", "", true)
		default:
			return errors.New("请选择 1 或 2")
		}
		if err != nil {
			return err
		}
		if s, err = t.enroll(q); err != nil {
			return err
		}
	}
	if s.Mode == "create" && s.Offer == "" {
		if s, err = t.enroll(setupRequest{Op: "renew"}); err != nil {
			return err
		}
	}
	if resumingJoin {
		replace, e := t.prompt("已选 "+terminalText(s.Network)+"，回车继续，r 换码，b 放弃本次加入", "", false)
		if e != nil {
			return e
		}
		if replace == "b" {
			return t.changeMembership(s, "leave", "")
		}
		if replace == "r" {
			code, e := t.prompt("子网邀请码", "", true)
			if e != nil {
				return e
			}
			if s, err = t.enroll(setupRequest{Op: "join", Code: code}); err != nil {
				return err
			}
		}
	}
	t.heading("03   设备档案 · " + s.Network)
	q := setupRequest{Op: "retry"}
	if !s.Pending {
		d := s.Draft
		if d.Name == "" {
			d.Name, _ = os.Hostname()
		}
		if d.Name, err = t.prompt("设备名称", d.Name, false); err != nil {
			return err
		}
		hint, e := t.prompt("用途（回车自动生成档案，- 手动填写）", "", false)
		if e != nil {
			return e
		}
		if hint != "-" {
			t.print("  正在扫描本机能力…\n")
			var ai profileDraft
			if e = t.call("/api/setup", setupRequest{Op: "scan", Draft: profileDraft{Name: d.Name}, Hint: hint}, &ai); e == nil {
				d.Role, d.Description, d.Tags = ai.Role, ai.Description, ai.Tags
			} else {
				t.print("  %s\n", terminalText(e.Error()))
			}
		}
		if d.Role, err = t.prompt("职责", d.Role, false); err != nil {
			return err
		}
		if d.Description, err = t.prompt("简介", d.Description, false); err != nil {
			return err
		}
		tags, e := t.prompt("能力标签（逗号分隔）", strings.Join(d.Tags, ", "), false)
		if e != nil {
			return e
		}
		d.Tags = strings.FieldsFunc(tags, func(r rune) bool { return strings.ContainsRune(" ,，、", r) })
		q = setupRequest{Op: "finish", Draft: d}
	}
	return t.finishJoin(q)
}

func (t *terminal) finishJoin(q setupRequest) error {
	for i := 0; i < 4; i++ {
		s, err := t.enroll(q)
		if err != nil {
			return err
		}
		if s.Done {
			t.print("  已加入 %s · %s\n  用 rhyaxon invite 查看可重复使用的子网邀请。\n", terminalText(s.Network), terminalText(s.Device))
			return nil
		}
		if !s.Waiting {
			break
		}
		t.print("  正在等待邀请设备回执…\n")
		time.Sleep(2 * time.Second)
		q = setupRequest{Op: "retry"}
	}
	return errors.New("档案已保留。邀请设备上线后可用 rhyaxon retry 继续，或用 rhyaxon leave 放弃")
}
func (t *terminal) invitation(action string) error {
	if action == "" {
		action = "status"
	}
	if action != "status" && action != "renew" && action != "revoke" {
		return errors.New("用法  invite [renew|revoke]")
	}
	s, err := t.enroll(setupRequest{Op: action})
	if err != nil {
		return err
	}
	if action == "revoke" {
		t.print("  邀请已撤销\n")
		return nil
	}
	if s.Offer == "" {
		return errors.New("暂无有效邀请。用 rhyaxon invite renew 生成")
	}
	fmt.Fprintln(t.out, terminalText(s.Offer))
	if t.tty {
		t.print("  允许多台设备加入 · 有效至 %s · 请保持本机在线\n", s.Expires.Local().Format("01-02 15:04 MST"))
	}
	return nil
}
