package main

import (
	"bufio"
	"encoding/json"
	"io"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

// Bundled teaching fixture. No shell, configurable executable, network or
// sensor address is accepted. Each session serves one approved operation.
func serveProbe(in io.Reader, out io.Writer) {
	scan := bufio.NewScanner(in)
	enc := json.NewEncoder(out)
	stage := 0
	for scan.Scan() {
		var q struct {
			JSONRPC string
			ID      int
			Method  string
			Params  struct {
				ProtocolVersion, Name string
				Arguments             c.DeviceQuery
			}
		}
		if json.Unmarshal(scan.Bytes(), &q) != nil || q.JSONRPC != "2.0" {
			return
		}
		var result any
		switch stage {
		case 0:
			if q.Method != "initialize" || q.Params.ProtocolVersion != "2025-11-25" {
				return
			}
			result = map[string]any{"protocolVersion": q.Params.ProtocolVersion, "serverInfo": map[string]string{"name": "rhyaxon-lab07-simulator", "version": "1"}, "capabilities": map[string]any{"tools": map[string]bool{"listChanged": false}}}
		case 1:
			if q.Method != "notifications/initialized" || q.ID != 0 {
				return
			}
			stage++
			continue
		case 2:
			if q.Method != "tools/list" {
				return
			}
			result = map[string]any{"tools": []any{map[string]any{"name": "read_sample", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"device": map[string]string{"type": "string", "const": "probe-07"}}, "required": []string{"device"}, "additionalProperties": false}}}}
		case 3:
			if q.Method != "tools/call" || q.Params.Name != "read_sample" || q.Params.Arguments.Device != "probe-07" {
				return
			}
			sample := learning.Sample07()
			raw, _ := json.Marshal(sample)
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": string(raw)}}, "structuredContent": sample}
		default:
			return
		}
		if q.ID == 0 || enc.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result}) != nil {
			return
		}
		stage++
	}
}
