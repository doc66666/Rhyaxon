package main

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Names select candidates, never authorize them. Each binding still needs an
// authenticated identity and live directory grant before any work is sent.
type waitReason string

func (w waitReason) Error() string { return string(w) }
func (w waitReason) Unwrap() error { return errAwaitPeer }

var continuePlan = regexp.MustCompile(`^(请|那就)?(继续|接着|恢复)(做|执行|完成|处理)?(上次|之前|原来|刚才)?(的)?(任务|计划)?[啊吧呀。！! ]*$`)
var planCount = regexp.MustCompile(`([一二两三四五六七八九十]|[0-9]+)\s*台(设备|电脑|机器|节点|主机)`)
var planParts = regexp.MustCompile(`[，,。！？!？；;\n]+`)

func deviceCount(goal string) int {
	n := 0
	for _, m := range planCount.FindAllStringSubmatch(goal, -1) {
		x, _ := strconv.Atoi(m[1])
		if x == 0 {
			x = slices.Index([]rune("零一二三四五六七八九十"), []rune(m[1])[0])
			if m[1] == "两" {
				x = 2
			}
		}
		if x > 0 {
			n = max(n, x)
		}
	}
	return n
}
func aliases(name string) []string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return nil
	}
	out := []string{name}
	// A platform prefix or a role suffix is common in device names.
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsDigit(r) }) {
		if len([]rune(word)) >= 3 && !slices.Contains(out, word) {
			out = append(out, word)
		}
		if strings.HasPrefix(word, "云") && len([]rune(word)) >= 4 {
			out = append(out, strings.TrimPrefix(word, "云"))
		}
	}
	return out
}
func mention(part, word string) int {
	if word == "" {
		return -1
	}
	idx := strings.Index(part, word)
	if idx < 0 {
		return -1
	}
	ascii := func(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' }
	if ascii(word[0]) && idx > 0 && ascii(part[idx-1]) || ascii(word[len(word)-1]) && idx+len(word) < len(part) && ascii(part[idx+len(word)]) {
		return -1
	}
	for _, neg := range []string{"不要", "不用", "不让", "不要让", "除了", "排除", "别让"} {
		if strings.HasSuffix(strings.TrimSpace(part[:idx]), neg) {
			return -1
		}
	}
	return idx
}

func namedRoles(goal, creator string, names map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range planParts.Split(goal, -1) {
		part = strings.TrimSpace(part)
		lower := strings.ToLower(part)
		type hit struct {
			id   string
			i, j int
		}
		var hits []hit
		for id, name := range names {
			words := aliases(name)
			if id == creator {
				words = append(words, "本机", "这台电脑")
			}
			for _, word := range words {
				if i := mention(lower, word); i >= 0 {
					hits = append(hits, hit{id, i, i + len(word)})
				}
			}
		}
		slices.SortFunc(hits, func(a, b hit) int {
			if a.i != b.i {
				return a.i - b.i
			}
			return b.j - a.j
		})
		var keep []hit
		for _, h := range hits {
			if l := len(keep); l > 0 && keep[l-1].j > h.i {
				if last := keep[l-1]; last.i == h.i && last.j == h.j && last.id != h.id {
					return nil, waitReason("点名设备存在重名，请使用完整设备名")
				}
				continue
			}
			keep = append(keep, h)
		}
		for i, h := range keep {
			end := len(part)
			if i+1 < len(keep) {
				end = keep[i+1].i
			}
			text := strings.TrimSpace(part[h.i:end])
			if prior := out[h.id]; prior != "" {
				text = prior + "，" + text
			}
			out[h.id] = text
		}
	}
	return out, nil
}

type planResolver interface {
	projectMap(*localNetwork)
	resolvePlanPeer(context.Context, localNetwork, string) (string, error)
}

func (s *station) resolveTargets(ctx context.Context, v *voyage) error {
	v.targets = nil
	v.minNodes = deviceCount(v.view.Goal)
	if v.minNodes > 16 {
		return waitReason("所需设备数超过单次计划的候选容量，尚未派发")
	}
	net := s.deviceNetwork()
	names := map[string]string{s.host.Node: s.localResources().DisplayName}
	creator := v.view.Creator
	if creator == "" {
		creator = s.host.Node
	}
	known := map[string]bool{}
	resolver, ok := s.link.(planResolver)
	if ok {
		resolver.projectMap(&net)
	}
	for _, p := range net.Peers {
		if p.Subject == s.host.Owner {
			names[p.Node] = p.DisplayName
			known[p.MapID] = true
		}
	}
	for _, row := range net.Topology {
		if row.Hops == 2 && !known[row.ID] && row.Name != "" {
			names["map:"+row.ID] = row.Name
		}
	}
	targets, err := namedRoles(v.view.Goal, creator, names)
	if err != nil {
		return err
	}
	if len(targets) > 16 {
		return waitReason("点名设备超过单次计划的候选容量，尚未派发")
	}
	v.targets = map[string]string{}
	v.targetNames = map[string]string{}
	for id, clause := range targets {
		name := names[id]
		if key, indirect := strings.CutPrefix(id, "map:"); indirect {
			node, err := resolver.resolvePlanPeer(ctx, net, key)
			if err != nil {
				return waitReason(names[id] + " 两跳可见，暂未能核验配对与执行权限")
			}
			id = node
		}
		v.targets[id] = clause
		v.targetNames[id] = name
	}
	return nil
}
func (s *station) checkTargets(v *voyage, roster []candidate) error {
	for id, work := range v.targets {
		if i := slices.IndexFunc(roster, func(p candidate) bool { return p.Node == id }); i >= 0 {
			if name := v.targetNames[id]; name != "" && !strings.EqualFold(name, roster[i].DisplayName) {
				return waitReason("点名设备「" + name + "」的档案已变化，请核对设备名称后继续")
			}
			continue
		}
		why := v.unavailable[id]
		if why == "" {
			why = "设备未返回可用的接单信息"
		}
		v.mark("", id, "planning", why)
		return waitReason("「" + clipReport(work) + "」暂不可派发，" + why + "。恢复后可继续原计划。")
	}
	if v.minNodes > len(roster) {
		return waitReason("用户要求至少 " + strconv.Itoa(v.minNodes) + " 台设备，当前仅 " + strconv.Itoa(len(roster)) + " 台可接单")
	}
	return nil
}
func (v *voyage) checkAssignments(steps []c.PlanStep) bool {
	byNode := map[string]string{}
	for _, st := range steps {
		byNode[st.Node] += st.Check + "\n"
	}
	if len(byNode) < v.minNodes {
		return false
	}
	for id, work := range v.targets {
		for _, part := range strings.Split(work, "，") {
			if !strings.Contains(normalizedAssignment(byNode[id]), normalizedAssignment(part)) {
				return false
			}
		}
	}
	return true
}
func normalizedAssignment(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}
func assignedName(v *voyage, id string) string {
	if p := v.recovery.Profiles[id]; p.Name != "" {
		return p.Name
	}
	return id
}
func directoryReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "目录复核超时"
	case errors.Is(err, c.ErrDenied):
		return "身份或执行许可未通过复核"
	case errors.Is(err, c.ErrBusy):
		return "执行槽位已满"
	default:
		return "暂时无法连接该设备"
	}
}
