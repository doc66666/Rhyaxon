package rhyax

import (
	"context"
	"encoding/json"
)

// The application supplies a local read port, never an arbitrary MCP client.
type CapabilityPort func(context.Context, string, json.RawMessage) (string, error)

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
	{"load_skill", "按目录 id 读取内置技能说明。", "id"},
	{"lab07_report", "读取本机已开始的实验 07 复核结果和依据。", ""},
}

func isCapabilityCall(name string) bool {
	for _, t := range readTools {
		if t.name == name {
			return true
		}
	}
	return false
}

// A read batch can return in the same exchange. Never mix local reads
// with dispatch, routing or approval decisions.
func capabilityBatch(port CapabilityPort, calls []toolCall) bool {
	if port == nil || len(calls) == 0 {
		return false
	}
	for _, c := range calls {
		if !isCapabilityCall(c.Function.Name) {
			return false
		}
	}
	return true
}
func capabilitySpecs() []any {
	var out []any
	for _, t := range readTools {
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
