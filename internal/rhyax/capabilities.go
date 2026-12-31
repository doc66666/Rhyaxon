package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// The application supplies a local read port, never an arbitrary MCP client.
type CapabilityPort func(context.Context, string, json.RawMessage) (string, error)

// ExternalTool binds the exact schema shown to the model to its local call.
// Registration details and the callable never cross a node boundary.
type ExternalTool struct {
	Version           [32]byte
	Name, Description string
	Parameters        json.RawMessage
	Available         func() bool
	Run               func(context.Context, json.RawMessage) (string, error)
}

func (e *Engine) SetExternalTools(snapshot func() []ExternalTool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.externalTools = snapshot
}

func (in Input) withExternal(specs []any) []any {
	if in.selection != nil {
		if in.selection.root < len(in.external) {
			specs = append(specs, in.selection.spec(in.external))
		}
		names := in.selection.active
		if in.selection.timeline {
			names = names[:in.selection.root]
		}
		for _, name := range names {
			for _, t := range in.external {
				if name == t.Name {
					specs = append(specs, externalSpec(t))
					break
				}
			}
		}
		return specs
	}
	for _, t := range in.external {
		specs = append(specs, externalSpec(t))
	}
	return specs
}

func (in Input) readCapability(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if name == loadMCP {
		return in.loadExternal(args)
	}
	for _, t := range in.external {
		if t.Name == name {
			if in.selection != nil && !slices.Contains(in.selection.active, name) {
				return "", errors.New("请先用 load_mcp_tools 加载该工具")
			}
			if t.Available != nil && !t.Available() {
				return "", errors.New("工具暂不可用或授权已变更")
			}
			if scope := in.delegatedTools; scope != nil && scope.BeforeTool != nil {
				if err := scope.BeforeTool(); err != nil {
					return "", err
				}
			}
			result, err := t.Run(ctx, args)
			if err == nil && ctx.Err() == nil {
				in.mcpSession.used(in.mcpScope, name)
			}
			return result, err
		}
	}
	if strings.HasPrefix(name, "mcp__") {
		return "", errors.New("工具不在授权范围内")
	}
	out, err := in.Capabilities(ctx, name, args)
	if err == nil && name == "list_capabilities" && len(in.external) > 0 && in.selection == nil {
		var catalog map[string]json.RawMessage
		if json.Unmarshal([]byte(out), &catalog) == nil && catalog != nil {
			methods := map[string]string{}
			for _, m := range in.external {
				methods[m.Name] = m.Description
			}
			catalog["mcp"], _ = json.Marshal(methods)
			data, _ := json.Marshal(catalog)
			out = string(data)
		}
	}
	return out, err
}

// DelegatedTools describes only the receiver's grant for this turn. The
// receiver also enforces authorization at every call, independently of schemas.
type DelegatedTools struct {
	BeforeTool      func() error
	Run             *StepRun
	External        []ExternalTool
	Call            CapabilityPort
	Skills, Devices bool
}

func networkReference(text string) bool {
	return anyText(text, "跨设备", "协作任务", "网络任务", "蜂群", "司南", "跨节点", "多节点", "其他设备", "协作进度")
}

func (e *Engine) SetTaskDesk(newDesk func(string) CapabilityPort) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.taskDesk = newDesk
}

func taskDeskSpecs() []any {
	var specs []any
	for _, spec := range []struct{ name, description string }{
		{"list_network_tasks", "查看当前可见的跨设备任务、各步骤状态、负责设备和结果摘要。"},
		{"guide_network_step", "仅在明确补充一个正在执行的环节时使用本轮列表返回的 select。将用户原话发送一次。"},
	} {
		props := map[string]any{}
		required := []string{}
		if spec.name == "guide_network_step" {
			required = append(required, "select")
			props["select"] = map[string]string{"type": "string"}
		}
		specs = append(specs, map[string]any{"type": "function", "function": map[string]any{"name": spec.name, "description": spec.description, "parameters": map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}}})
	}
	return specs
}

func (e *Engine) SetCapabilities(port CapabilityPort) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.capabilities = port
}

var readTools = []struct{ name, desc, key string }{
	{"list_capabilities", "列出可读取的本机设备、状态、教材和技能。", ""},
	{"list_peers", "仅在已连接网络时，按需读取本机已配对的节点与在线状态。", ""},
	{"inspect_device", "用目录 ref 查看最新设备状态，不采样。", "ref"},
	{"invoke_capability", "用目录 ref 请求一次已授权的模拟温度读数。", "ref"},
	{"search_guides", "检索本机已挂载的当前版本讲义，返回带出处的片段。", "text"},
	{"search_experience", "按主题查找本人设备近期成功用过或同意分享的协作能力。仅作线索，不能替代授权与实时状态。", "text"},
	{"load_skill", "按目录 id 读取适用的本机技能全文和业务规则。", "id"},
	{"lab07_report", "读取本机已开始的实验 07 复核结果和依据。", ""},
}

func builtinRead(name string) bool {
	for _, t := range readTools {
		if t.name == name {
			return true
		}
	}
	return false
}

func (in Input) isCapabilityCall(name string) bool {
	if name == loadMCP || strings.HasPrefix(name, "mcp__") {
		return true
	}
	if builtinRead(name) {
		return true
	}
	return slices.ContainsFunc(in.external, func(t ExternalTool) bool { return t.Name == name })
}

// A read batch can return in the same exchange. Never mix local reads
// with dispatch, routing or approval decisions.
func (in Input) capabilityBatch(calls []toolCall) bool {
	if in.Capabilities == nil || len(calls) == 0 {
		return false
	}
	for _, c := range calls {
		if !in.isCapabilityCall(c.Function.Name) {
			return false
		}
	}
	return true
}
func capabilitySpecs() []any {
	return localReadSpecs(nil)
}
func localReadSpecs(scope *DelegatedTools) []any {
	if scope != nil && !scope.Devices && !scope.Skills {
		// Native tools already have their own directory.
		return nil
	}
	var out []any
	for _, t := range readTools {
		if scope != nil && t.name != "list_capabilities" &&
			!(scope.Skills && t.name == "load_skill") &&
			!(scope.Devices && (t.name == "inspect_device" || t.name == "invoke_capability")) {
			continue
		}
		props := map[string]any{}
		req := []string{}
		if t.key != "" {
			props[t.key] = map[string]string{"type": "string"}
			req = append(req, t.key)
		}
		out = append(out, map[string]any{"type": "function", "function": map[string]any{"name": t.name, "description": t.desc, "parameters": map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}}})
	}
	return out
}
