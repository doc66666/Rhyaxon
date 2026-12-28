package rhyax

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const simpleRailGoal = "紧急拆分，请从零自主开发一个多模块 Go 项目，为城际客车公司实现一个内存售票系统。每个班次有唯一编号和一条有序且站名不重复的线路，相邻两站间各有独立的票价和可售座位数，票价以分计。乘客可查询任意正向行程的剩余可售人数和多人报价，报价不占座。购票成功要同时占用所有途经区间，座位在下车站就能再次卖出，不能影响别的班次。原价按途经区间票价之和乘人数，普通订单原价满一万分即一百元减一千分，每单最多减一次。购票凭证需保留订单号、实际行程、人数、原价和实付金额，凭订单号可查到状态。相同订单号相同内容重试返回原凭证，即使余票已经不足也不重复扣座，同号不同内容必须拒绝。退票按原凭证一次性全额退还实付并释放原占用，重复退票不能重复返钱或放座，已退单号不可复用。无效班次、站点、人数、逆行和途中任一区间余量不足时必须拒绝，失败不能污染余座或订单。希望线路、区间库存、计价与订单履约四部分能独立演进并在同一条真实业务链上工作。"
const simpleRailChange = "补充新的团体渠道，订单号以大写 TEAM- 开头的有效订单享受团购价，原价打八五折，整单以分为单位向下取整。运营希望在团购价上继续叠加原来的满减，财务要求两种优惠不能叠加，冲突按财务要求办理，比较团购价和普通满减后的价格取更低者，普通订单规则保持不变。团购重试和退票也必须按当初实际成交价结算，不能重新计算或多释放座位。"

// Capture only response metadata. Never record the API key, requests, text,
// tool arguments, or reasoning in the benchmark trace.
type simpleMeter struct {
	transport http.RoundTripper
	start     time.Time
	mu        sync.Mutex
	path      string
	adapted   Usage // non-streaming requests whose SSE replies this meter consumes
}

func (s *simpleMeter) RoundTrip(r *http.Request) (*http.Response, error) {
	// Discovery and optional token counts must retain their original protocol.
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		return s.transport.RoundTrip(r)
	}
	at := time.Since(s.start).Milliseconds()
	// Keep long responses moving through the test machine's proxy. Preserve
	// the original engine's one-complete-message boundary for tool calls.
	var body map[string]json.RawMessage
	err := json.NewDecoder(r.Body).Decode(&body)
	r.Body.Close()
	if err != nil {
		return nil, err
	}
	adapt := string(body["stream"]) != "true"
	body["stream"] = json.RawMessage("true")
	body["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.GetBody = nil
	r.ContentLength = int64(len(b))
	res, err := s.transport.RoundTrip(r)
	if err != nil && r.Context().Err() == nil {
		fmt.Printf("model connection error %T tls_timeout=%t eof=%t\n", err, strings.Contains(err.Error(), "TLS handshake timeout"), errors.Is(err, io.EOF))
	}
	var code int
	var finish string
	var tools []string
	var payload struct {
		Model   string
		Usage   providerUsage
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Calls []toolCall `json:"tool_calls"`
			}
		}
	}
	if res != nil {
		code = res.StatusCode
		if adapt && code == 200 && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			data, readErr := simpleResponse(res.Body)
			res.Body.Close()
			if readErr != nil {
				fmt.Printf("incomplete stream %T interrupted=%t at %dms\n", readErr, r.Context().Err() != nil, time.Since(s.start).Milliseconds())
				err = readErr
				res = nil
			} else {
				res.Body = io.NopCloser(bytes.NewReader(data))
				res.ContentLength = int64(len(data))
				res.Header.Set("Content-Type", "application/json")
			}
		}
	}
	if res != nil {
		if code == 200 && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
			data, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
			res.Body.Close()
			if readErr != nil {
				return nil, readErr
			}
			res.Body = io.NopCloser(bytes.NewReader(data))
			if json.Unmarshal(data, &payload) == nil && len(payload.Choices) > 0 {
				finish = payload.Choices[0].Finish
				for _, call := range payload.Choices[0].Message.Calls {
					tools = append(tools, call.Function.Name)
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if adapt {
		s.adapted.Calls++
		s.adapted.record(payload.Usage)
	}
	if f, e := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); e == nil {
		json.NewEncoder(f).Encode(map[string]any{"start": at, "end": time.Since(s.start).Milliseconds(), "status": code, "tools": tools, "usage": payload.Usage, "interrupted": r.Context().Err() != nil, "effort": body["reasoning_effort"], "finish": finish, "model": payload.Model, "worker": adapt})
		f.Close()
	}
	return res, err
}

func simpleResponse(src io.Reader) ([]byte, error) {
	sc := bufio.NewScanner(io.LimitReader(src, 32<<20))
	sc.Buffer(make([]byte, 8192), 4<<20)
	msg := wireMessage{Role: "assistant"}
	var output, thinking strings.Builder
	var args []*strings.Builder
	var usage providerUsage
	var reportedModel string
	var finish string
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		line = strings.TrimSpace(line)
		if line == "[DONE]" {
			if finish == "" {
				return nil, io.ErrUnexpectedEOF
			}
			msg.Content = output.String()
			msg.Reasoning = thinking.String()
			for i := range args {
				msg.Calls[i].Function.Arguments = args[i].String()
			}
			return json.Marshal(map[string]any{"model": reportedModel, "usage": usage, "choices": []any{map[string]any{"message": msg, "finish_reason": finish}}})
		}
		var chunk struct {
			Model   string
			Usage   providerUsage
			Choices []struct {
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content   string
					Reasoning string `json:"reasoning_content"`
					Calls     []struct {
						Index int
						toolCall
					} `json:"tool_calls"`
				}
			}
		}
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			return nil, err
		}
		if chunk.Model != "" {
			reportedModel = chunk.Model
		}
		if chunk.Usage.Total > 0 {
			usage = chunk.Usage
		}
		for _, c := range chunk.Choices {
			if c.Finish != "" {
				finish = c.Finish
			}
			output.WriteString(c.Delta.Content)
			thinking.WriteString(c.Delta.Reasoning)
			for _, d := range c.Delta.Calls {
				if d.Index < 0 || d.Index > len(args) {
					return nil, io.ErrUnexpectedEOF
				}
				if d.Index == len(args) {
					args = append(args, new(strings.Builder))
					msg.Calls = append(msg.Calls, toolCall{})
				}
				call := &msg.Calls[d.Index]
				if d.ID != "" {
					call.ID = d.ID
				}
				if d.Type != "" {
					call.Type = d.Type
				}
				call.Function.Name += d.Function.Name
				args[d.Index].WriteString(d.Function.Arguments)
			}
		}
	}
	if sc.Err() != nil {
		return nil, sc.Err()
	}
	return nil, io.ErrUnexpectedEOF
}

// Use the smaller provider input limit plus the shared output allowance.
const comparisonWindow = 922000 + 16384
const comparisonTimeout = 25 * time.Minute
const comparisonGPT = "gpt-6.2-sol"

func comparisonModel(provider, key string) (*ChatModel, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("missing comparison credential")
	}
	var base, name string
	switch provider {
	case "openai":
		base, name = "https://api.openai.com/v1", comparisonGPT
	case "deepseek":
		base, name = "https://api.deepseek.com", "deepseek-flash"
	default:
		return nil, errors.New("unknown comparison provider")
	}
	m, err := NewChatModel(base, name, key)
	if err != nil {
		return nil, err
	}
	m.UseResponses(true)
	if err := m.Configure("", "low", false); err != nil {
		return nil, err
	}
	return m, nil
}

// This checks the interaction flow. A green test still needs an independent
// delivery check. Approvals are restricted to Go files in this fresh task.
func TestLiveSimple(t *testing.T) {
	dir := os.Getenv("RHYAX_SIMPLE_TRIAL")
	if dir == "" {
		t.Skip("opt in with scripts/test-live.ps1 -Live -Simple <basket|mesh|rail>")
	}
	scenario := os.Getenv("RHYAX_SIMPLE_SCENARIO")
	var goal string
	var changes []string
	var marks []int
	switch scenario {
	case "basket":
		goal, changes, marks = basketGoal, basketChanges, []int{1, 3, 5}
	case "mesh":
		goal, changes, marks = meshGoal, []string{meshChange}, []int{2}
	case "rail":
		goal, changes, marks = simpleRailGoal, []string{simpleRailChange}, []int{2}
	default:
		t.Fatal("unknown scenario")
	}
	goal = strings.TrimPrefix(goal, "紧急拆分，")
	provider := os.Getenv("RHYAX_SIMPLE_COMPARE")
	var m *ChatModel
	if provider != "" {
		keyName := "DEEPSEEK_API_KEY"
		if provider == "openai" {
			keyName = "OPENAI_API_KEY"
		}
		var err error
		m, err = comparisonModel(provider, os.Getenv(keyName))
		coldCheck(t, err)
	} else {
		if os.Getenv("DEEPSEEK_API_KEY") == "" {
			t.Fatal("no credentials")
		}
		m = coldModel(t)
		coldCheck(t, m.Configure("", os.Getenv("RHYAX_EFFORT"), false))
	}
	for _, key := range []string{"OPENAI_API_KEY", "DEEPSEEK_API_KEY", "RHYAX_API_KEY"} {
		coldCheck(t, os.Unsetenv(key))
	}
	m.DiscoverContext(t.Context())
	work := filepath.Join(dir, "work")
	coldCheck(t, os.Mkdir(work, 0700))
	w, err := workspace.Open(work)
	coldCheck(t, err)
	defer w.Close()
	e, err := NewAt(filepath.Join(dir, "state.json"), m, w, true)
	coldCheck(t, err)
	defer e.Close()
	if provider != "" {
		n := comparisonWindow
		w := m.windowFor(m.worker, n, m.taskOutputLimit(true, false))
		if w.InputBudget != comparisonWindow-16384 || w.output != 16384 {
			t.Fatal("comparison window mismatch", w)
		}
		_, err = e.Send(Command{Op: "contextWindow", ContextTokens: &n})
		coldCheck(t, err)
	}
	begin := time.Now()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 45 * time.Second
	defer transport.CloseIdleConnections()
	meter := &simpleMeter{transport: transport, start: begin, path: filepath.Join(dir, "requests.jsonl")}
	m.client.Transport = meter
	if provider != "" {
		m.traceResponses = func(receipt responseReceipt) {
			meter.mu.Lock()
			defer meter.mu.Unlock()
			f, err := os.OpenFile(meter.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			if err = json.NewEncoder(f).Encode(receipt); err != nil {
				t.Error(err)
			}
			meter.adapted.Calls++
			meter.adapted.record(receipt.Usage.normalize())
		}
	}
	approved := 0
	ms := func() int64 { return time.Since(begin).Milliseconds() }
	send := func(c Command) { _, err := e.Send(c); coldCheck(t, err) }
	send(Command{Op: "chat", Text: goal, Work: &WorkOptions{}})
	var changesAt []int64
	var sent, latency int64
	var answer, stop, probeID string
	var active bool
	var firstWrite int64
	var lastCount = -1
	var state State
	var a *Axon
	ticker := time.NewTicker(600 * time.Millisecond)
	defer ticker.Stop()
	for stop == "" {
		raw, _, notify := e.Snapshot()
		state = State{}
		coldCheck(t, json.Unmarshal(raw, &state))
		x := state.Sessions[0]
		if len(x.Axons) != 1 || len(state.Timers) != 0 || x.Axons[0].Relay != "" {
			t.Fatal("expected exactly one standalone worker")
		}
		a = x.Axons[0]
		if provider != "" && a.active() && time.Since(begin) >= comparisonTimeout {
			stop = "observation timeout"
			break
		}
		if a.Approval != nil && !a.Unsandboxed {
			op, path, _ := strings.Cut(a.Approval.Tool, " · ")
			base := filepath.Base(path)
			if (op == "write_file" || op == "edit_file") && filepath.IsLocal(path) &&
				strings.HasPrefix(filepath.ToSlash(filepath.Clean(path)), a.ID+"/"+a.Request+"/") &&
				(strings.HasSuffix(base, ".go") || base == "go.mod" || base == "go.sum" || base == "go.work" || base == "go.work.sum") {
				send(Command{Op: "approve", Target: a.ID, Confirm: a.Approval.ID})
				approved++
				fmt.Printf("%s authorized Go file #%d at %dms\n", scenario, approved, ms())
				continue
			}
		}
		if a.Approval != nil || a.Unsandboxed {
			stop = "requires user authorization"
			break
		}
		if probeID != "" && latency == 0 {
			for _, m := range x.Messages {
				if m.ReplyTo == probeID && !m.Failed {
					latency = ms() - sent
					active = a.active()
				}
			}
		}
		if !a.active() || a.Status == "paused" {
			stop = a.Status
			for _, m := range x.Messages {
				if m.ReplyTo == a.Request {
					answer = m.Text
				}
			}
			break
		}
		count := 0
		filepath.WalkDir(work, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				count++
			}
			return nil
		})
		if count != lastCount {
			if count > 0 && firstWrite == 0 {
				firstWrite = ms()
			}
			lastCount = count
			fmt.Printf("%s %dms go=%d changes=%d\n", scenario, ms(), count, len(changesAt))
		}
		i := len(changesAt)
		if i < len(changes) && (count >= marks[i] || firstWrite > 0 && ms()-firstWrite >= int64(30000+i*55000)) && (i == 0 || ms()-changesAt[i-1] > 750) {
			_, sendErr := e.Send(Command{Op: "steer", Request: a.Request, Text: changes[i]})
			if sendErr != nil {
				if sendErr != errTaskGone {
					t.Fatal(sendErr)
				}
			} else {
				changesAt = append(changesAt, ms())
				fmt.Printf("%s added %d at %dms\n", scenario, i+1, ms())
			}
		}
		if firstWrite > 0 && sent == 0 {
			sent = ms()
			send(Command{Op: "chat", Text: "用一句话解释彩虹是怎么形成的？", Work: &WorkOptions{}})
			raw, _, _ = e.Snapshot()
			var follow State
			coldCheck(t, json.Unmarshal(raw, &follow))
			for _, m := range follow.Sessions[0].Messages {
				if m.Role == "user" && strings.Contains(m.Text, "彩虹") {
					probeID = m.ID
				}
			}
		}
		select {
		case <-notify:
		case <-ticker.C:
		}
	}
	elapsed := ms()
	stats := state.Sessions[0].Usage
	data := map[string]any{"scenario": scenario, "goal": goal, "changes": changes, "changeMs": changesAt, "firstWriteMs": firstWrite, "elapsedMs": elapsed, "chatMs": latency, "chatDuring": active, "status": stop, "answer": answer, "usage": stats, "actor": a.ID, "applied": a.Applied, "request": a.Request, "version": a.Revision, "model": m.worker, "effort": m.effort}
	data["approvedGoFiles"] = approved
	if provider != "" {
		data["provider"] = provider
		data["api"] = "responses"
		data["contextWindow"] = comparisonWindow
		data["inputBudget"] = m.windowFor(m.worker, comparisonWindow, m.taskOutputLimit(true, false)).InputBudget
		data["maxOutput"] = m.taskOutputLimit(true, false)
		data["timeoutMs"] = comparisonTimeout.Milliseconds()
		data["changeFileCounts"] = marks
		inputs, _ := json.Marshal([]any{goal, changes, marks})
		data["scenarioHash"] = fmt.Sprintf("%x", sha256.Sum256(inputs))
	}
	// At a permission gate the active worker has not settled its usage.
	// Keep transport receipts separate to avoid charging completed work twice.
	meter.mu.Lock()
	if provider != "" {
		data["allReceipts"] = meter.adapted
	} else {
		data["workerReceipts"] = meter.adapted
	}
	meter.mu.Unlock()
	if a.Approval != nil {
		op, _, _ := strings.Cut(a.Approval.Tool, " · ")
		data["waitingFor"] = op
	}
	data["actions"] = a.Actions
	data["delivery"] = "requires independent check"
	report, err := json.MarshalIndent(data, "", "  ")
	coldCheck(t, err)
	coldCheck(t, os.WriteFile(filepath.Join(dir, "report.json"), report, 0600))
	fmt.Printf("%s status=%s elapsed=%d changes=%d/%d chat=%d active=%t calls=%d tokens=%d hit=%d miss=%d\n", scenario, stop, elapsed, a.Applied, len(changes), latency, active, stats.Calls, stats.Tokens, stats.CacheHit, stats.CacheMiss)

	if stop != "completed" || a.Applied != len(changes) || !active || latency == 0 || firstWrite == 0 {
		t.Fail()
	}
}

func TestSimpleStreamAssembly(t *testing.T) {
	const events = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"list_files","arguments":"{"}}]}}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}},{"index":1,"id":"b","type":"function","function":{"name":"read_file","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}
data: {"choices":[],"usage":{"total_tokens":90,"prompt_cache_hit_tokens":63,"prompt_cache_miss_tokens":16}}
`
	if _, err := simpleResponse(strings.NewReader(events)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("partial stream accepted")
	}
	data, err := simpleResponse(strings.NewReader(events + "data: [DONE]\n"))
	coldCheck(t, err)
	var response struct {
		Usage   providerUsage
		Choices []struct {
			Message wireMessage
			Finish  string `json:"finish_reason"`
		}
	}
	coldCheck(t, json.Unmarshal(data, &response))
	if response.Usage.Total != 90 || response.Usage.Hit != 63 || response.Usage.Miss != 16 || len(response.Choices) != 1 || response.Choices[0].Finish != "tool_calls" {
		t.Fatal("missing stream metadata")
	}
	calls := response.Choices[0].Message.Calls
	if len(calls) != 2 || calls[0].Function.Arguments != "{}" || calls[1].ID != "b" || calls[1].Function.Name != "read_file" {
		t.Fatal("incorrect calls")
	}
}

// Exercise the same adapter used by a paid run, with network access replaced
// by deterministic responses. Provider wire keys may differ, task inputs may not.
func TestSimplePairedRequests(t *testing.T) {
	var reference []string
	for _, provider := range []string{"deepseek", "openai"} {
		m, err := comparisonModel(provider, "fake-test-only")
		coldCheck(t, err)
		w := m.windowFor(m.worker, comparisonWindow, m.taskOutputLimit(true, false))
		if w.InputBudget != comparisonWindow-16384 || w.output != 16384 {
			t.Fatal(w)
		}
		var calls []string
		path := filepath.Join(t.TempDir(), "requests.jsonl")
		fake := countFixture(func(req *http.Request) (*http.Response, error) {
			var body map[string]json.RawMessage
			coldCheck(t, json.NewDecoder(req.Body).Decode(&body))
			if !strings.HasSuffix(req.URL.Path, "/responses") || string(body["stream"]) != "true" || string(body["store"]) != "false" || string(body["reasoning"]) != `{"effort":"low"}` || string(body["max_output_tokens"]) != "16384" || body["thinking"] != nil || body["messages"] != nil {
				t.Fatal("wrong Responses protocol", provider)
			}
			// The provider-hosted tools differ on the wire. Compare every client
			// function byte for byte and check the hosted types separately.
			var tools []json.RawMessage
			coldCheck(t, json.Unmarshal(body["tools"], &tools))
			var local []json.RawMessage
			var hosted []string
			for _, v := range tools {
				var tool struct{ Type string }
				coldCheck(t, json.Unmarshal(v, &tool))
				if tool.Type == "function" {
					if !bytes.Contains(v, []byte(lookupName)) {
						local = append(local, v)
					}
				} else {
					hosted = append(hosted, tool.Type)
				}
			}
			want := []string{"web_search"}
			if provider == "deepseek" {
				want = nil
				if !bytes.Contains(body["tools"], []byte(lookupName)) {
					t.Fatal("optional lookup missing")
				}
			}
			if !slices.Equal(hosted, want) {
				t.Fatalf("%s web tools %v", provider, hosted)
			}
			schema, err := json.Marshal(local)
			coldCheck(t, err)
			calls = append(calls, string(body["input"])+string(schema))
			if len(calls) > 1 && (!bytes.Contains(body["input"], []byte("function_call_output")) || !bytes.Contains(body["input"], []byte("same result"))) {
				t.Fatal("tool return missing")
			}
			usage := `{"input_tokens":1800,"output_tokens":50,"total_tokens":1850,"input_tokens_details":{"cached_tokens":1024}}`
			choice := `{"type":"function_call","call_id":"one","name":"list_files","arguments":"{}"}`
			if len(calls) > 1 {
				choice = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}`
			}
			events := "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"model\":\"served\",\"output\":[" + choice + "],\"usage\":" + usage + "}}\n\n"
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events))}, nil
		})
		m.client.Transport = &simpleMeter{transport: fake, path: path, start: time.Now()}
		m.traceResponses = func(r responseReceipt) {
			b, err := json.Marshal(r)
			coldCheck(t, err)
			coldCheck(t, os.WriteFile(path, b, 0600))
		}
		var usage Usage
		got, err := m.Generate(t.Context(), Input{Role: "execute", Goal: strings.TrimPrefix(simpleRailGoal, "紧急拆分，"), Guidance: simpleRailChange, contextOverride: comparisonWindow, Simple: true, Usage: &usage,
			Tool: func(_ context.Context, f functionCall) (string, error) {
				if f.Name != "list_files" {
					t.Fatal(f.Name)
				}
				return "same result", nil
			},
			Compact: func(string) (string, error) { t.Fatal("unexpected compaction"); return "", nil }})
		if err != nil || got != "done" || len(calls) != 2 || usage.Tokens != 3700 || usage.CacheHit != 2048 || usage.CacheMiss != 1552 {
			t.Fatal(provider, err, usage)
		}
		trace, err := os.ReadFile(path)
		coldCheck(t, err)
		if !bytes.Contains(trace, []byte(`"model":"served"`)) || bytes.Contains(trace, []byte("fake-test-only")) || bytes.Contains(trace, []byte(simpleRailChange)) {
			t.Fatal("bad trace")
		}
		if reference != nil && !slices.Equal(reference, calls) {
			t.Fatal("unequal messages or tool schemas")
		}
		reference = calls
	}
}
